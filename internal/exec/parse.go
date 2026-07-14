package exec

import (
	"fmt"
	"strconv"
	"strings"
)

type Kind int

const (
	KindExec Kind = iota
	KindConsole
	KindCli
	KindTesting
)

// ParseArgs turns the raw arguments of one subcommand into Options.
//
// Shared flags (--store, --env, -e, --project, --out, --xdebug, and
// -i/--interactive on exec/cli only) are consumed until the first non-flag
// token or an explicit "--". Everything after is the binary + its args,
// passed through verbatim, so the target binary's own flags are never eaten.
// A leading-dash token that isn't a recognised shared flag is an error naming
// the flag — it is never silently treated as the start of the command (use
// "--" for that).
func ParseArgs(kind Kind, args []string) (Options, error) {
	o := Options{}
	i := 0
	for i < len(args) {
		a := args[i]
		if a == "--" {
			i++
			break
		}
		if !strings.HasPrefix(a, "-") {
			break // first non-flag token → start of the command
		}
		consumed, err := parseSharedFlag(kind, &o, a, args, &i)
		if err != nil {
			return o, err
		}
		if !consumed {
			return o, fmt.Errorf("unknown flag: %s", a)
		}
	}
	rest := args[i:]

	switch kind {
	case KindConsole:
		o.Bin = "console"
		o.Args = rest
	case KindCli:
		o.Interactive = true
		if len(rest) > 0 {
			o.Bin = rest[0]
			o.Args = rest[1:]
		} else {
			o.Bin = "bash"
		}
	case KindTesting:
		o.Testing = true
		if len(rest) > 0 {
			o.Bin = rest[0]
			o.Args = rest[1:]
		}
	default: // KindExec
		if len(rest) > 0 {
			o.Bin = rest[0]
			o.Args = rest[1:]
		}
	}

	if kind != KindCli && o.Bin == "" {
		return o, fmt.Errorf("no command given; usage: lab %s -- <cmd> [args...]", kindName(kind))
	}
	return o, nil
}

// parseSharedFlag consumes one shared flag at args[*i]; returns false (without
// advancing) if a is not a recognised shared flag (a value flag advances *i by 2,
// a bool flag by 1). kind gates the flags that are not shared by all four
// subcommands (-i/--interactive).
func parseSharedFlag(kind Kind, o *Options, a string, args []string, i *int) (bool, error) {
	valueOf := func(name string) (string, error) {
		if *i+1 >= len(args) {
			return "", fmt.Errorf("flag %s needs a value", name)
		}
		v := args[*i+1]
		*i += 2
		return v, nil
	}
	switch a {
	case "--store":
		v, err := valueOf(a)
		if err != nil {
			return false, err
		}
		o.Store = v
	case "--env", "-e":
		v, err := valueOf(a)
		if err != nil {
			return false, err
		}
		o.Env = v
	case "--project":
		v, err := valueOf(a)
		if err != nil {
			return false, err
		}
		o.Project = v
	case "--service":
		// Target another app-family service (app/worker) that shares cli's
		// /data mount + reconciled SPRYKER_* env; default is "cli".
		v, err := valueOf(a)
		if err != nil {
			return false, err
		}
		o.Service = v
	case "--out":
		v, err := valueOf(a)
		if err != nil {
			return false, err
		}
		o.OutDir = v
	case "--command-timeout":
		// CI gap #4: bound the in-container command's wall clock (seconds).
		v, err := valueOf(a)
		if err != nil {
			return false, err
		}
		secs, err := strconv.Atoi(v)
		if err != nil || secs <= 0 {
			return false, fmt.Errorf("flag %s needs a positive integer number of seconds, got %q", a, v)
		}
		o.CommandTimeout = secs
	case "-i", "--interactive":
		// Only `lab cli` and `lab exec -i` may allocate a TTY; console/testing
		// are always non-interactive so they can never reopen the docker-exec
		// stall-without-TTY trap. On cli the flag is a redundant no-op (cli is
		// already forced interactive) — accepted silently for muscle memory.
		if kind == KindConsole || kind == KindTesting {
			return false, fmt.Errorf("flag %s is not supported for %s (always non-interactive)", a, kindName(kind))
		}
		o.Interactive = true
		*i++
	case "--xdebug", "-x":
		// Amendment 7 (per-exec Xdebug): the core primitive is `exec`, but
		// accepting it as a shared flag makes it harmless on console/testing/cli
		// too instead of requiring four separate flag tables. The client host
		// is auto-detected in Plan(), not settable here.
		o.XDebug = true
		*i++
	default:
		return false, nil
	}
	return true, nil
}

func kindName(k Kind) string {
	switch k {
	case KindConsole:
		return "console"
	case KindCli:
		return "cli"
	case KindTesting:
		return "testing"
	default:
		return "exec"
	}
}
