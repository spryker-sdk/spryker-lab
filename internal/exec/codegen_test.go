package exec

import (
	"strings"
	"testing"
)

func TestRegeneratesCode(t *testing.T) {
	cases := []struct {
		bin  string
		args []string
		want bool
	}{
		{"console", []string{"transfer:generate"}, true},
		{"console", []string{"api:generate"}, true},
		{"spryk-run", []string{"AddZedController"}, true},
		{"spryk-build", nil, true},
		{"console", []string{"cache:empty-all"}, false},
		{"codecept", []string{"run"}, false},
		{"phpstan", []string{"analyse"}, false},
	}
	for _, c := range cases {
		if got := RegeneratesCode(c.bin, c.args); got != c.want {
			t.Errorf("RegeneratesCode(%q,%v) = %v, want %v", c.bin, c.args, got, c.want)
		}
	}
}

func TestFreshnessPlans_ReloadsAppAndClearsCache(t *testing.T) {
	o := Resolve(Options{Bin: "console", Args: []string{"transfer:generate"}}, cfgWithStore("DE"))
	// Real per-endpoint services (amendment 3): the reload must fan out over ALL of them.
	apps := []string{"app-yves-eu", "app-backoffice-eu"}
	plans := FreshnessPlans(o, apps)
	if len(plans) < len(apps)+1 {
		t.Fatalf("want a reload per app service + a cache-clear plan, got %d", len(plans))
	}
	reloads := 0
	var sawCacheClear bool
	for _, p := range plans {
		joined := strings.Join(p.Argv, " ")
		if strings.Contains(joined, "kill -s SIGUSR1 app-") || strings.Contains(joined, "kill --signal SIGUSR1 app-") {
			reloads++
		}
		if strings.Contains(joined, "cache:empty-all") {
			sawCacheClear = true
		}
	}
	if reloads != len(apps) {
		t.Errorf("want %d app reload plans, got %d among %v", len(apps), reloads, plans)
	}
	if !sawCacheClear {
		t.Errorf("no cache-clear plan among %v", plans)
	}
}

func TestFreshnessPlans_ApiGenerateAlsoClearsGlue(t *testing.T) {
	o := Resolve(Options{Bin: "console", Args: []string{"api:generate"}}, cfgWithStore("DE"))
	plans := FreshnessPlans(o, []string{"app-glue-storefront-eu"})
	var sawGlue bool
	for _, p := range plans {
		if strings.Contains(strings.Join(p.Argv, " "), "GLUE_APPLICATION") {
			sawGlue = true
		}
	}
	if !sawGlue {
		t.Errorf("api:generate freshness must include a Glue cache clear/warmup, got %v", plans)
	}
}

func TestFreshnessPlans_DropsXDebugFromMaintenancePlans(t *testing.T) {
	// XDebug=true in the triggering command should NOT leak into freshness maintenance follow-ups.
	o := Resolve(Options{Bin: "console", Args: []string{"transfer:generate"}, XDebug: true, XDebugHost: "127.0.0.1"}, cfgWithStore("DE"))
	plans := FreshnessPlans(o, []string{"app-yves-eu"})
	for _, p := range plans {
		joined := strings.Join(p.Argv, " ")
		if strings.Contains(joined, "XDEBUG_") {
			t.Errorf("freshness maintenance plan must not carry XDEBUG_ env, got %v", p.Argv)
		}
	}
}
