package exec

import (
	"io"
	"os"
	osexec "os/exec"
)

// Runner shells out to Docker. commandFn is injectable so tests can substitute a
// fake process and never touch Docker.
type Runner struct {
	Stdin     io.Reader
	Stdout    io.Writer
	Stderr    io.Writer
	commandFn func(name string, arg ...string) *osexec.Cmd
}

// NewRunner wires real stdio + os/exec.
func NewRunner(stdin io.Reader, stdout, stderr io.Writer) Runner {
	return Runner{Stdin: stdin, Stdout: stdout, Stderr: stderr, commandFn: osexec.Command}
}

// isInteractiveTTY reports whether the calling process's own stdin AND
// stdout are both real terminals. It is a function variable (not a
// parameter) because the thing being probed is genuinely global process
// state, not something callers pass around — tests stub it out so they never
// need a real pty. Deliberately stdlib-only (Stat + os.ModeCharDevice); no
// third-party isatty dependency.
var isInteractiveTTY = func() bool {
	return isCharDevice(os.Stdin) && isCharDevice(os.Stdout)
}

func isCharDevice(f *os.File) bool {
	info, err := f.Stat()
	if err != nil {
		return false
	}
	return info.Mode()&os.ModeCharDevice != 0
}

// resolveInvocation decides the final argv and whether to wire stdin, given
// the caller's interactive intent and a tty probe. Plan() already decided
// whether to bake -T into argv based on Options.Interactive, but it has no
// way to know if the *actual* calling process is attached to a real
// terminal — only the runner, at the point it is about to exec, can know
// that. So an interactive plan gets one more check here: if the process
// isn't attached to a real terminal on both stdin and stdout, the run is
// downgraded to non-interactive (docker compose exec -T) instead of docker
// failing with "the input device is not a TTY". A non-interactive plan never
// consults the probe at all — Plan() already made the call.
func resolveInvocation(argv []string, interactive bool, tty func() bool) ([]string, bool) {
	if !interactive {
		return argv, false
	}
	if tty() {
		return argv, true
	}
	return insertNoTTY(argv), false
}

// insertNoTTY adds -T immediately after the "exec" argument, matching where
// Plan() would have put it had Options.Interactive been false to begin with.
// This splice relies on Plan()'s fixed argv shape (docker's "exec" subcommand always precedes user tokens).
func insertNoTTY(argv []string) []string {
	out := make([]string, 0, len(argv)+1)
	inserted := false
	for _, a := range argv {
		out = append(out, a)
		if !inserted && a == "exec" {
			out = append(out, "-T")
			inserted = true
		}
	}
	if !inserted {
		out = append(out, "-T")
	}
	return out
}

// Run executes the plan and returns the child's exit code. interactive
// carries the same bit Plan() used to decide -T; the runner re-derives
// whether stdin actually gets wired (and whether -T needs adding after all)
// from the real isatty probe rather than trusting the caller's intent
// blindly.
func (r Runner) Run(p ExecPlan, interactive bool) int {
	fn := r.commandFn
	if fn == nil {
		fn = osexec.Command
	}
	argv, wireStdin := resolveInvocation(p.Argv, interactive, isInteractiveTTY)
	cmd := fn(argv[0], argv[1:]...)
	cmd.Stdout = r.Stdout
	cmd.Stderr = r.Stderr
	if wireStdin {
		cmd.Stdin = r.Stdin
	}
	if err := cmd.Run(); err != nil {
		if ee, ok := err.(*osexec.ExitError); ok {
			return ee.ExitCode()
		}
		// Failure to even start docker (not the child's own non-zero).
		return 1
	}
	return 0
}
