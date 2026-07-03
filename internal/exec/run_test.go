package exec

import (
	"bytes"
	"os"
	osexec "os/exec"
	"strings"
	"testing"
)

// TestHelperProcess is the fake `docker` binary. It prints its args and exits
// with the code from HELPER_EXIT.
func TestHelperProcess(t *testing.T) {
	if os.Getenv("GO_WANT_HELPER_PROCESS") != "1" {
		return
	}
	args := os.Args
	for i, a := range args {
		if a == "--" {
			args = args[i+1:]
			break
		}
	}
	os.Stdout.WriteString(strings.Join(args, " "))
	code := 0
	if os.Getenv("HELPER_EXIT") == "7" {
		code = 7
	}
	os.Exit(code)
}

// capturingCommand behaves like fakeCommand but also stashes the constructed
// *osexec.Cmd via out so tests can assert what Run() wired onto it (e.g.
// Stdin) after Run() returns.
func capturingCommand(exitCode string, out **osexec.Cmd) func(string, ...string) *osexec.Cmd {
	return func(name string, arg ...string) *osexec.Cmd {
		cs := append([]string{"-test.run=TestHelperProcess", "--", name}, arg...)
		cmd := osexec.Command(os.Args[0], cs...)
		cmd.Env = append(os.Environ(), "GO_WANT_HELPER_PROCESS=1", "HELPER_EXIT="+exitCode)
		*out = cmd
		return cmd
	}
}

func fakeCommand(exitCode string) func(string, ...string) *osexec.Cmd {
	var discard *osexec.Cmd
	return capturingCommand(exitCode, &discard)
}

func TestRun_PassesArgvAndReturnsZero(t *testing.T) {
	var out bytes.Buffer
	r := Runner{Stdout: &out, Stderr: &out, commandFn: fakeCommand("0")}
	p := ExecPlan{Argv: []string{"docker", "compose", "exec", "-T", "cli", "console", "cache:empty-all"}}
	code := r.Run(p, false)
	if code != 0 {
		t.Fatalf("Run exit = %d, want 0", code)
	}
	if !strings.Contains(out.String(), "console cache:empty-all") {
		t.Fatalf("child did not receive argv, got %q", out.String())
	}
}

func TestRun_PropagatesNonZeroExit(t *testing.T) {
	var out bytes.Buffer
	r := Runner{Stdout: &out, Stderr: &out, commandFn: fakeCommand("7")}
	p := ExecPlan{Argv: []string{"docker", "true"}}
	if code := r.Run(p, false); code != 7 {
		t.Fatalf("Run exit = %d, want 7 (propagated)", code)
	}
}

// --- Amendment 5: real isatty probe with injectable stub ---

func withStubTTY(t *testing.T, isTTY bool) {
	t.Helper()
	orig := isInteractiveTTY
	isInteractiveTTY = func() bool { return isTTY }
	t.Cleanup(func() { isInteractiveTTY = orig })
}

func TestRun_Interactive_RealTTY_NoDashTAdded(t *testing.T) {
	withStubTTY(t, true)
	var out bytes.Buffer
	var captured *osexec.Cmd
	r := Runner{Stdin: strings.NewReader("hi"), Stdout: &out, Stderr: &out, commandFn: capturingCommand("0", &captured)}
	// Plan() would not have added -T for an interactive plan.
	p := ExecPlan{Argv: []string{"docker", "compose", "exec", "cli", "bash"}}
	code := r.Run(p, true)
	if code != 0 {
		t.Fatalf("Run exit = %d, want 0", code)
	}
	if strings.Contains(out.String(), "-T") {
		t.Fatalf("real-tty interactive run must not add -T, got argv %q", out.String())
	}
	if captured.Stdin != r.Stdin {
		t.Fatalf("real-tty interactive run must wire Stdin")
	}
}

func TestRun_Interactive_NoTTY_DowngradesWithDashT(t *testing.T) {
	withStubTTY(t, false)
	var out bytes.Buffer
	var captured *osexec.Cmd
	r := Runner{Stdin: strings.NewReader("hi"), Stdout: &out, Stderr: &out, commandFn: capturingCommand("0", &captured)}
	p := ExecPlan{Argv: []string{"docker", "compose", "exec", "cli", "bash"}}
	code := r.Run(p, true)
	if code != 0 {
		t.Fatalf("Run exit = %d, want 0", code)
	}
	if !strings.Contains(out.String(), "exec -T cli bash") {
		t.Fatalf("no-tty interactive run must downgrade with -T right after exec, got argv %q", out.String())
	}
	if captured.Stdin != nil {
		t.Fatalf("no-tty downgraded run must not wire Stdin, got %v", captured.Stdin)
	}
}

func TestRun_NonInteractive_IgnoresTTYProbe(t *testing.T) {
	// Even when the process IS attached to a real terminal, a non-interactive
	// plan (Plan() already added -T) must not be altered and must not wire
	// stdin: the tty probe is only consulted when interactive is requested.
	withStubTTY(t, true)
	var out bytes.Buffer
	var captured *osexec.Cmd
	r := Runner{Stdin: strings.NewReader("hi"), Stdout: &out, Stderr: &out, commandFn: capturingCommand("0", &captured)}
	p := ExecPlan{Argv: []string{"docker", "compose", "exec", "-T", "cli", "console", "cache:empty-all"}}
	code := r.Run(p, false)
	if code != 0 {
		t.Fatalf("Run exit = %d, want 0", code)
	}
	if strings.Count(out.String(), "-T") != 1 {
		t.Fatalf("non-interactive argv must keep exactly one -T, got argv %q", out.String())
	}
	if captured.Stdin != nil {
		t.Fatalf("non-interactive run must not wire Stdin, got %v", captured.Stdin)
	}
}

// --- resolveInvocation: pure decision logic, unit-tested without exec ---

func TestResolveInvocation_InteractiveRealTTY_Unchanged(t *testing.T) {
	argv := []string{"docker", "compose", "exec", "cli", "bash"}
	got, wireStdin := resolveInvocation(argv, true, func() bool { return true })
	if !strings.Contains(strings.Join(got, " "), "exec cli bash") || strings.Contains(strings.Join(got, " "), "-T") {
		t.Fatalf("argv mutated unexpectedly: %v", got)
	}
	if !wireStdin {
		t.Fatalf("wireStdin = false, want true for real-tty interactive")
	}
}

func TestResolveInvocation_InteractiveNoTTY_InsertsDashTAfterExec(t *testing.T) {
	argv := []string{"docker", "compose", "exec", "cli", "bash"}
	got, wireStdin := resolveInvocation(argv, true, func() bool { return false })
	want := []string{"docker", "compose", "exec", "-T", "cli", "bash"}
	if strings.Join(got, " ") != strings.Join(want, " ") {
		t.Fatalf("got %v, want %v", got, want)
	}
	if wireStdin {
		t.Fatalf("wireStdin = true, want false for downgraded no-tty run")
	}
}

func TestResolveInvocation_NonInteractive_ProbeNeverConsulted(t *testing.T) {
	argv := []string{"docker", "compose", "exec", "-T", "cli", "console", "cache:empty-all"}
	probeCalled := false
	got, wireStdin := resolveInvocation(argv, false, func() bool { probeCalled = true; return true })
	if strings.Join(got, " ") != strings.Join(argv, " ") {
		t.Fatalf("non-interactive argv must pass through untouched, got %v", got)
	}
	if wireStdin {
		t.Fatalf("wireStdin = true, want false for non-interactive")
	}
	if probeCalled {
		t.Fatalf("tty probe must not be called for a non-interactive run")
	}
}
