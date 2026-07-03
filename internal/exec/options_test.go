package exec

import (
	"testing"

	"spryker-lab/internal/deploy"
)

func cfgWithStore(store string) *deploy.Config {
	return &deploy.Config{Regions: map[string]deploy.Region{
		"EU": {Stores: map[string]deploy.Store{store: {}}},
	}}
}

func TestResolve_FillsDefaults(t *testing.T) {
	got := Resolve(Options{Bin: "console", Args: []string{"cache:empty-all"}}, cfgWithStore("DE"))
	if got.Project != "lab" {
		t.Errorf("Project = %q, want lab", got.Project)
	}
	if got.OutDir != ".lab" {
		t.Errorf("OutDir = %q, want .lab", got.OutDir)
	}
	if got.Env != "docker.dev" {
		t.Errorf("Env = %q, want docker.dev", got.Env)
	}
	if got.Store != "DE" {
		t.Errorf("Store = %q, want DE (deploy default)", got.Store)
	}
}

func TestResolve_ExplicitStoreAndProjectWin(t *testing.T) {
	got := Resolve(Options{Project: "lab-cc", OutDir: "custom", Store: "AT", Bin: "console"}, cfgWithStore("DE"))
	if got.Project != "lab-cc" || got.OutDir != "custom" || got.Store != "AT" {
		t.Errorf("explicit values not preserved: %+v", got)
	}
}

func TestResolve_TestingSwitchesEnv(t *testing.T) {
	got := Resolve(Options{Testing: true, Bin: "codecept"}, cfgWithStore("DE"))
	if got.Env != "docker.test" {
		t.Errorf("testing Env = %q, want docker.test", got.Env)
	}
}

func TestResolve_ExplicitEnvBeatsTesting(t *testing.T) {
	got := Resolve(Options{Testing: true, Env: "docker.dev", Bin: "codecept"}, cfgWithStore("DE"))
	if got.Env != "docker.dev" {
		t.Errorf("explicit env should win over testing default, got %q", got.Env)
	}
}

// TestResolve_NilConfig covers the defensive path: Resolve must not panic
// when called without a deploy config (e.g. a future caller resolving
// non-store-dependent options); Store is simply left unset.
func TestResolve_NilConfig(t *testing.T) {
	got := Resolve(Options{Bin: "console"}, nil)
	if got.Store != "" {
		t.Errorf("Store = %q, want empty with nil cfg", got.Store)
	}
	if got.Project != "lab" || got.OutDir != ".lab" || got.Env != "docker.dev" {
		t.Errorf("defaults not filled with nil cfg: %+v", got)
	}
}
