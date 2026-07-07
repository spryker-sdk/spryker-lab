package stack

import (
	"strings"
	"testing"
)

func TestProjectName(t *testing.T) {
	cases := map[string]string{
		"/Users/x/www/suite":                     "lab-suite",
		"/Users/x/.claude/worktrees/CC-1234-foo": "lab-cc-1234-foo",
		"my_WT":                                  "lab-my-wt",
		"/trailing/slash/":                       "lab-slash",
	}
	for in, want := range cases {
		if got := ProjectName(in); got != want {
			t.Errorf("ProjectName(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestUpDownArgs(t *testing.T) {
	up := strings.Join(UpArgs("lab-suite", "/tmp/o"), " ")
	if !strings.Contains(up, "-p lab-suite") || !strings.Contains(up, "-f /tmp/o/compose.yml") ||
		!strings.Contains(up, "up -d") || !strings.Contains(up, "--wait") {
		t.Errorf("UpArgs = %q", up)
	}
	down := strings.Join(DownArgs("lab-suite", "/tmp/o", 10), " ")
	if !strings.Contains(down, "-p lab-suite") || !strings.Contains(down, "down") {
		t.Errorf("DownArgs = %q", down)
	}
}

// TestDownArgs_Timeout proves the timeoutSeconds parameter threads through to
// docker compose's own `-t <n>` shutdown-grace-period flag (Phase 1d's
// golden-snapshot quiesce needs a generous timeout so a multi-GB OpenSearch
// index can flush its translog before SIGKILL — the docker default of 10s is
// too short for real data).
func TestDownArgs_Timeout(t *testing.T) {
	down := strings.Join(DownArgs("lab-suite", "/tmp/o", 120), " ")
	if !strings.Contains(down, "down -t 120") {
		t.Errorf("DownArgs with timeout=120 = %q, want a trailing \"down -t 120\"", down)
	}
	shortDown := strings.Join(DownArgs("lab-suite", "/tmp/o", 10), " ")
	if !strings.Contains(shortDown, "down -t 10") {
		t.Errorf("DownArgs with timeout=10 = %q, want \"down -t 10\"", shortDown)
	}
}

func TestFrontProxyUpArgs(t *testing.T) {
	a := strings.Join(FrontProxyUpArgs("/tmp/o/Caddyfile"), " ")
	if !strings.Contains(a, "lab-front-proxy") {
		t.Errorf("FrontProxyUpArgs = %q", a)
	}
	if !strings.Contains(a, "-f /tmp/o/proxy.compose.yml") {
		t.Errorf("FrontProxyUpArgs should reference proxy.compose.yml next to the Caddyfile, got %q", a)
	}
	if !strings.Contains(a, "up -d") {
		t.Errorf("FrontProxyUpArgs should be a compose up -d, got %q", a)
	}
}

func TestFrontProxyDownArgs(t *testing.T) {
	a := strings.Join(FrontProxyDownArgs("/tmp/o/Caddyfile"), " ")
	if !strings.Contains(a, "lab-front-proxy") || !strings.Contains(a, "down") {
		t.Errorf("FrontProxyDownArgs = %q", a)
	}
}

// TestAssetsRunArgs proves the Task 4 CLI/first-boot-trigger invocation:
// `docker compose -p <project> -f <compose> --profile build run --rm
// assets` — the profile-gated `run --rm`, never a plain `up`, since compose
// only starts a profile-gated service when explicitly named this way.
func TestAssetsRunArgs(t *testing.T) {
	a := strings.Join(AssetsRunArgs("lab-suite", "/tmp/o"), " ")
	want := "compose -p lab-suite -f /tmp/o/compose.yml --profile build run --rm assets"
	if a != want {
		t.Errorf("AssetsRunArgs = %q, want %q", a, want)
	}
}

// TestPsQArgs proves the running-stack check `lab up --seed` uses to refuse
// seeding a live stack: `docker compose -p <project> -f <compose> ps -q`.
func TestPsQArgs(t *testing.T) {
	a := strings.Join(PsQArgs("lab-suite", "/tmp/o"), " ")
	want := "compose -p lab-suite -f /tmp/o/compose.yml ps -q"
	if a != want {
		t.Errorf("PsQArgs = %q, want %q", a, want)
	}
}

func TestNetworkCreateArgs(t *testing.T) {
	a := strings.Join(NetworkCreateArgs(), " ")
	if a != "network create "+SharedNetwork {
		t.Errorf("NetworkCreateArgs = %q, want %q", a, "network create "+SharedNetwork)
	}
}
