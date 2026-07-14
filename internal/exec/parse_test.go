package exec

import (
	"reflect"
	"strings"
	"testing"
)

func TestParseArgs_Exec_DoubleDashSeparatesLabFlags(t *testing.T) {
	// lab exec --store AT -- codecept run -g Foo
	o, err := ParseArgs(KindExec, []string{"--store", "AT", "--", "codecept", "run", "-g", "Foo"})
	if err != nil {
		t.Fatal(err)
	}
	if o.Store != "AT" {
		t.Errorf("Store = %q, want AT", o.Store)
	}
	if o.Bin != "codecept" || !reflect.DeepEqual(o.Args, []string{"run", "-g", "Foo"}) {
		t.Errorf("Bin/Args = %q/%v, want codecept [run -g Foo]", o.Bin, o.Args)
	}
	if o.Interactive {
		t.Error("exec must be non-interactive by default")
	}
}

func TestParseArgs_Exec_NoDoubleDash(t *testing.T) {
	o, err := ParseArgs(KindExec, []string{"spryker-ci", "spryker-ci", "--current"})
	if err != nil {
		t.Fatal(err)
	}
	if o.Bin != "spryker-ci" || !reflect.DeepEqual(o.Args, []string{"spryker-ci", "--current"}) {
		t.Errorf("Bin/Args = %q/%v", o.Bin, o.Args)
	}
}

func TestParseArgs_Console_ForcesConsoleBin(t *testing.T) {
	o, err := ParseArgs(KindConsole, []string{"transfer:generate"})
	if err != nil {
		t.Fatal(err)
	}
	if o.Bin != "console" || !reflect.DeepEqual(o.Args, []string{"transfer:generate"}) {
		t.Errorf("Bin/Args = %q/%v, want console [transfer:generate]", o.Bin, o.Args)
	}
}

func TestParseArgs_Testing_SetsTestingAndBin(t *testing.T) {
	o, err := ParseArgs(KindTesting, []string{"codecept", "run"})
	if err != nil {
		t.Fatal(err)
	}
	if !o.Testing {
		t.Error("testing kind must set Testing=true")
	}
	if o.Bin != "codecept" || !reflect.DeepEqual(o.Args, []string{"run"}) {
		t.Errorf("Bin/Args = %q/%v", o.Bin, o.Args)
	}
}

func TestParseArgs_Cli_Interactive(t *testing.T) {
	o, err := ParseArgs(KindCli, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !o.Interactive {
		t.Error("cli must be interactive")
	}
	if o.Bin != "bash" {
		t.Errorf("cli default Bin = %q, want bash", o.Bin)
	}
}

func TestParseArgs_SharedFlags(t *testing.T) {
	o, err := ParseArgs(KindConsole, []string{"--project", "lab-cc", "--out", "custom", "--env", "docker.dev", "queue:worker:start"})
	if err != nil {
		t.Fatal(err)
	}
	if o.Project != "lab-cc" || o.OutDir != "custom" || o.Env != "docker.dev" {
		t.Errorf("shared flags not parsed: %+v", o)
	}
	if o.Bin != "console" || !reflect.DeepEqual(o.Args, []string{"queue:worker:start"}) {
		t.Errorf("Bin/Args = %q/%v", o.Bin, o.Args)
	}
}

// --- CI gap #4: --command-timeout bounds the child's wall clock ---

func TestParseArgs_CommandTimeoutFlag(t *testing.T) {
	o, err := ParseArgs(KindExec, []string{"--command-timeout", "300", "--", "install", "-r", "docker"})
	if err != nil {
		t.Fatal(err)
	}
	if o.CommandTimeout != 300 {
		t.Errorf("CommandTimeout = %d, want 300", o.CommandTimeout)
	}
	if o.Bin != "install" || !reflect.DeepEqual(o.Args, []string{"-r", "docker"}) {
		t.Errorf("Bin/Args = %q/%v", o.Bin, o.Args)
	}
}

func TestParseArgs_CommandTimeout_RejectsNonPositive(t *testing.T) {
	for _, v := range []string{"0", "-5", "abc"} {
		if _, err := ParseArgs(KindExec, []string{"--command-timeout", v, "--", "console", "x"}); err == nil {
			t.Errorf("expected error for --command-timeout %s", v)
		}
	}
}

// --- Amendment 7: per-exec Xdebug must be reachable from the parser ---

func TestParseArgs_Exec_XDebugFlag(t *testing.T) {
	o, err := ParseArgs(KindExec, []string{"--xdebug", "--", "console", "cache:empty-all"})
	if err != nil {
		t.Fatal(err)
	}
	if !o.XDebug {
		t.Error("--xdebug must set Options.XDebug = true")
	}
	if o.Bin != "console" || !reflect.DeepEqual(o.Args, []string{"cache:empty-all"}) {
		t.Errorf("Bin/Args = %q/%v", o.Bin, o.Args)
	}
}

func TestParseArgs_Exec_NoXDebug_LeavesFieldZero(t *testing.T) {
	o, err := ParseArgs(KindExec, []string{"--", "console", "cache:empty-all"})
	if err != nil {
		t.Fatal(err)
	}
	if o.XDebug {
		t.Error("XDebug must default to false when --xdebug is not given")
	}
	if o.XDebugHost != "" {
		t.Errorf("XDebugHost = %q, want zero value (Plan/Resolve default it, not the parser)", o.XDebugHost)
	}
}

func TestParseArgs_Console_XDebugFlagHarmless(t *testing.T) {
	// The brief's flag matrix doesn't list --xdebug for console, but accepting it
	// there is harmless (amendment 7 only mandates it on exec).
	o, err := ParseArgs(KindConsole, []string{"--xdebug", "cache:empty-all"})
	if err != nil {
		t.Fatal(err)
	}
	if !o.XDebug {
		t.Error("--xdebug should also be accepted on console")
	}
	if o.Bin != "console" || !reflect.DeepEqual(o.Args, []string{"cache:empty-all"}) {
		t.Errorf("Bin/Args = %q/%v", o.Bin, o.Args)
	}
}

// --- -i/--interactive is exec/cli-only: console/testing are ALWAYS non-interactive ---

func TestParseArgs_Console_InteractiveFlag_Errors(t *testing.T) {
	_, err := ParseArgs(KindConsole, []string{"-i", "transfer:generate"})
	if err == nil {
		t.Fatal("console must reject -i (always non-interactive)")
	}
	if !strings.Contains(err.Error(), "-i") || !strings.Contains(err.Error(), "console") {
		t.Errorf("error %q must name the flag and the subcommand", err.Error())
	}
}

func TestParseArgs_Testing_InteractiveFlag_Errors(t *testing.T) {
	_, err := ParseArgs(KindTesting, []string{"--interactive", "codecept", "run"})
	if err == nil {
		t.Fatal("testing must reject --interactive (always non-interactive)")
	}
	if !strings.Contains(err.Error(), "--interactive") || !strings.Contains(err.Error(), "testing") {
		t.Errorf("error %q must name the flag and the subcommand", err.Error())
	}
}

func TestParseArgs_Cli_InteractiveFlag_RedundantNoError(t *testing.T) {
	o, err := ParseArgs(KindCli, []string{"-i"})
	if err != nil {
		t.Fatalf("cli must accept a redundant -i silently: %v", err)
	}
	if !o.Interactive {
		t.Error("cli must stay interactive")
	}
	if o.Bin != "bash" {
		t.Errorf("cli default Bin = %q, want bash", o.Bin)
	}
}

func TestParseArgs_Exec_InteractiveFlag_Works(t *testing.T) {
	o, err := ParseArgs(KindExec, []string{"-i", "--", "bash"})
	if err != nil {
		t.Fatal(err)
	}
	if !o.Interactive {
		t.Error("exec -i must set Interactive=true")
	}
	if o.Bin != "bash" {
		t.Errorf("Bin = %q, want bash", o.Bin)
	}
}

// --- Unknown flags must error, never be silently swallowed or treated as Bin ---

func TestParseArgs_UnknownFlag_Errors(t *testing.T) {
	_, err := ParseArgs(KindExec, []string{"--bogus", "--", "console"})
	if err == nil {
		t.Fatal("expected an error for an unrecognized flag")
	}
	if !strings.Contains(err.Error(), "--bogus") {
		t.Errorf("error %q must name the offending flag --bogus", err.Error())
	}
}

func TestParseArgs_UnknownFlag_NoDoubleDash_StillErrors(t *testing.T) {
	// Without "--", a leading-dash token is still a candidate lab flag, not the
	// start of the command — an unrecognized one must error, not become Bin.
	_, err := ParseArgs(KindConsole, []string{"--nope", "transfer:generate"})
	if err == nil {
		t.Fatal("expected an error for an unrecognized flag")
	}
	if !strings.Contains(err.Error(), "--nope") {
		t.Errorf("error %q must name the offending flag --nope", err.Error())
	}
}

func TestParseArgs_UnknownFlagAfterDoubleDash_PassesThroughVerbatim(t *testing.T) {
	// Anything after "--" belongs to the target binary and must never be
	// mistaken for an unknown lab flag.
	o, err := ParseArgs(KindExec, []string{"--", "codecept", "run", "--bogus"})
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(o.Args, []string{"run", "--bogus"}) {
		t.Errorf("Args = %v, want [run --bogus] passed through verbatim", o.Args)
	}
}

func TestParseArgs_MissingCommand_Errors(t *testing.T) {
	_, err := ParseArgs(KindExec, []string{"--store", "AT"})
	if err == nil {
		t.Fatal("expected an error when no command is given")
	}
}

func TestParseArgs_FlagMissingValue_Errors(t *testing.T) {
	_, err := ParseArgs(KindExec, []string{"--store"})
	if err == nil {
		t.Fatal("expected an error when --store has no value")
	}
}
