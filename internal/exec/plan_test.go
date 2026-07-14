package exec

import (
	"reflect"
	"strings"
	"testing"
)

func TestPlan_NonInteractive_HasDashTAndStoreEnv(t *testing.T) {
	p := Plan(Options{
		Project: "lab", OutDir: ".lab",
		Bin: "console", Args: []string{"cache:empty-all"},
		Env: "docker.dev", Store: "DE", Interactive: false,
	})
	want := []string{
		"docker", "compose", "-p", "lab", "-f", ".lab/compose.yml", "exec",
		"-T",
		"-e", "APPLICATION_ENV=docker.dev",
		"-e", "APPLICATION_STORE=DE",
		"--workdir", "/data", // suite mount (amendment 1)
		"cli",
		"console", "cache:empty-all",
	}
	if !reflect.DeepEqual(p.Argv, want) {
		t.Errorf("Argv mismatch\n got: %v\nwant: %v", p.Argv, want)
	}
}

// TestPlan_CommandTimeout_WrapsChildInTimeout proves a positive
// CommandTimeout prefixes the in-container command with `timeout <secs>` —
// in-container enforcement, because killing the docker-compose-exec CLIENT
// would leave the container-side process running. Plain `timeout SECS CMD`
// is the syntax both busybox (alpine app image) and GNU coreutils accept.
func TestPlan_CommandTimeout_WrapsChildInTimeout(t *testing.T) {
	p := Plan(Options{
		Project: "lab", OutDir: ".lab",
		Bin: "console", Args: []string{"queue:worker:start"},
		Env: "docker.dev", Store: "DE", CommandTimeout: 2000,
	})
	joined := strings.Join(p.Argv, " ")
	if !strings.Contains(joined, "cli timeout 2000 console queue:worker:start") {
		t.Errorf("expected `timeout 2000` to wrap the child, got: %v", p.Argv)
	}
}

func TestPlan_NoCommandTimeout_NoTimeoutToken(t *testing.T) {
	p := Plan(Options{
		Project: "lab", OutDir: ".lab",
		Bin: "console", Args: []string{"cache:empty-all"},
		Env: "docker.dev", Store: "DE",
	})
	for _, a := range p.Argv {
		if a == "timeout" {
			t.Fatalf("timeout token must not appear without CommandTimeout: %v", p.Argv)
		}
	}
}

// TestPlan_Service_TargetsNamedService proves --service (Options.Service)
// swaps the exec target from the default "cli" to another app-family service,
// keeping the shared /data workdir + APPLICATION_* env.
func TestPlan_Service_TargetsNamedService(t *testing.T) {
	p := Plan(Options{
		Project: "lab", OutDir: ".lab", Service: "app",
		Bin: "console", Args: []string{"queue:worker:start"},
		Env: "docker.dev", Store: "DE",
	})
	joined := strings.Join(p.Argv, " ")
	if !strings.Contains(joined, "--workdir /data app console queue:worker:start") {
		t.Errorf("expected exec target 'app', got: %v", p.Argv)
	}
	if strings.Contains(joined, " cli ") {
		t.Errorf("must not target cli when --service app given: %v", p.Argv)
	}
}

func TestPlan_Interactive_NoDashT(t *testing.T) {
	p := Plan(Options{
		Project: "lab", OutDir: ".lab",
		Bin: "bash", Env: "docker.dev", Store: "DE", Interactive: true,
	})
	for i, a := range p.Argv {
		if a == "-T" {
			t.Fatalf("interactive plan must not contain -T (at %d): %v", i, p.Argv)
		}
	}
	// interactive still injects store/env and targets the cli service + bin
	joined := reflect.DeepEqual(p.Argv[len(p.Argv)-2:], []string{"cli", "bash"})
	if !joined {
		t.Errorf("interactive plan tail = %v, want [... cli bash]", p.Argv)
	}
}

func TestPlan_PassesArgsAfterDoubleDashVerbatim(t *testing.T) {
	// `lab exec -- codecept run -c codeception.api.yml -g Foo` — flags after the
	// binary must reach the binary untouched, not be parsed by lab.
	p := Plan(Options{
		Project: "lab", OutDir: ".lab",
		Bin: "codecept", Args: []string{"run", "-c", "codeception.api.yml", "-g", "Foo"},
		Env: "docker.dev", Store: "DE",
	})
	tail := p.Argv[len(p.Argv)-6:]
	want := []string{"cli", "codecept", "run", "-c", "codeception.api.yml", "-g", "Foo"}
	if !reflect.DeepEqual(p.Argv[len(p.Argv)-7:], want) {
		t.Errorf("verbatim args tail = %v, want %v (full=%v)", tail, want, p.Argv)
	}
}

// --- Amendment 7: per-exec Xdebug ---

func TestPlan_XDebug_InjectsDefaultHost(t *testing.T) {
	p := Plan(Options{
		Project: "lab", OutDir: ".lab",
		Bin: "console", Args: []string{"cache:empty-all"},
		Env: "docker.dev", Store: "DE", XDebug: true,
	})
	want := []string{
		"docker", "compose", "-p", "lab", "-f", ".lab/compose.yml", "exec",
		"-T",
		"-e", "APPLICATION_ENV=docker.dev",
		"-e", "APPLICATION_STORE=DE",
		"-e", "XDEBUG_MODE=debug",
		"-e", "XDEBUG_TRIGGER=1",
		"-e", "XDEBUG_CLIENT_HOST=host.docker.internal",
		"--workdir", "/data",
		"cli",
		"console", "cache:empty-all",
	}
	if !reflect.DeepEqual(p.Argv, want) {
		t.Errorf("Argv mismatch\n got: %v\nwant: %v", p.Argv, want)
	}
}

func TestPlan_XDebug_CustomHostOverride(t *testing.T) {
	p := Plan(Options{
		Project: "lab", OutDir: ".lab",
		Bin: "console", Env: "docker.dev", Store: "DE",
		XDebug: true, XDebugHost: "172.17.0.1",
	})
	joined := strings.Join(p.Argv, " ")
	if !strings.Contains(joined, "XDEBUG_CLIENT_HOST=172.17.0.1") {
		t.Fatalf("custom XDebugHost not injected: %v", p.Argv)
	}
	if strings.Contains(joined, "host.docker.internal") {
		t.Fatalf("default host used despite override: %v", p.Argv)
	}
}

func TestPlan_NoXDebug_NoEnvVarsLeaked(t *testing.T) {
	p := Plan(Options{Project: "lab", OutDir: ".lab", Bin: "console", Env: "docker.dev", Store: "DE"})
	for _, a := range p.Argv {
		if strings.HasPrefix(a, "XDEBUG_") {
			t.Fatalf("XDebug env leaked without XDebug flag: %v", p.Argv)
		}
	}
}
