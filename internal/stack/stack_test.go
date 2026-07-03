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
	down := strings.Join(DownArgs("lab-suite", "/tmp/o"), " ")
	if !strings.Contains(down, "-p lab-suite") || !strings.Contains(down, "down") {
		t.Errorf("DownArgs = %q", down)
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

func TestNetworkCreateArgs(t *testing.T) {
	a := strings.Join(NetworkCreateArgs(), " ")
	if a != "network create "+SharedNetwork {
		t.Errorf("NetworkCreateArgs = %q, want %q", a, "network create "+SharedNetwork)
	}
}
