package generate

import (
	"os"
	"strings"
	"testing"

	"spryker-lab/internal/deploy"
)

func TestCaddyfile_Golden(t *testing.T) {
	c, err := deploy.Parse("../deploy/testdata/deploy.dev.yml")
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	got := Caddyfile(c)
	if !strings.Contains(got, "local_certs") {
		t.Errorf("Caddyfile missing local_certs:\n%s", got)
	}
	golden := "testdata/Caddyfile.golden"
	if *update {
		if err := os.WriteFile(golden, []byte(got), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(golden)
	if err != nil {
		t.Fatalf("read golden (run once with -update): %v", err)
	}
	if got != string(want) {
		t.Errorf("Caddyfile mismatch:\n--- got ---\n%s\n--- want ---\n%s", got, want)
	}
}

func TestProxyRoutes_Golden(t *testing.T) {
	c, err := deploy.Parse("../deploy/testdata/deploy.dev.yml")
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	got := ProxyRoutes(c)
	for _, want := range []string{
		"local_certs",
		"yves.eu.spryker.local {",
		"backoffice.eu.spryker.local {",
		"backend-api.eu.spryker.local {",
		// Phase 2 consolidation: every endpoint proxies to the ONE app
		// service; the app's own Caddyfile host-matches the preserved Host
		// header to the right front controller.
		"reverse_proxy app:80",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("ProxyRoutes missing %q\n%s", want, got)
		}
	}
	// 9 endpoints -> 9 site blocks, all targeting app:80.
	if n := strings.Count(got, "reverse_proxy app:80"); n != 9 {
		t.Errorf("got %d reverse_proxy app:80 blocks, want 9", n)
	}
	golden := "testdata/proxy.Caddyfile.golden"
	if *update {
		if err := os.WriteFile(golden, []byte(got), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(golden)
	if err != nil {
		t.Fatalf("read golden (run once with -update): %v", err)
	}
	if got != string(want) {
		t.Errorf("proxy mismatch:\n--- got ---\n%s\n--- want ---\n%s", got, want)
	}
}

func TestAppCaddyfile_Golden(t *testing.T) {
	c, err := deploy.Parse("../deploy/testdata/deploy.dev.yml")
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	got := AppCaddyfile(c)
	for _, want := range []string{
		"auto_https off",
		"frankenphp",
		":80 {",
		// The /lab-health static route MUST come first and MUST NOT depend on
		// PHP/datastores: the compose healthcheck curls this path, and the
		// front-controller handles below answer 500 before the stack is
		// seeded. Body is baked into the app image at /data-health/lab-health.
		"handle /lab-health {",
		"root * /app-health",
		"header Content-Type text/plain",
		// Each endpoint becomes a host-matched handle block. The matcher
		// carries BOTH the public host (front-proxy traffic preserves Host)
		// and the compose-internal slug alias (inter-app traffic:
		// SPRYKER_ZED_HOST etc. dial the alias, so Host is the alias).
		"@app-yves-eu host yves.eu.spryker.local app-yves-eu",
		"handle @app-yves-eu {",
		"root * /data/public/Yves",
		"@app-backend-gateway-eu host backend-gateway.eu.spryker.local app-backend-gateway-eu",
		"root * /data/public/BackendGateway",
		"root * /data/public/Backoffice",
		"php_server",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("AppCaddyfile missing %q\n%s", want, got)
		}
	}
	if strings.Index(got, "handle /lab-health") > strings.Index(got, "root * /data/public/Yves") {
		t.Errorf("lab-health handle must come before the front-controller handles:\n%s", got)
	}
	// 9 endpoints -> 9 php_server handles in ONE server block.
	if n := strings.Count(got, "php_server"); n != 9 {
		t.Errorf("got %d php_server handles, want 9:\n%s", n, got)
	}
	if n := strings.Count(got, ":80 {"); n != 1 {
		t.Errorf("got %d :80 server blocks, want exactly 1:\n%s", n, got)
	}
	golden := "testdata/app.Caddyfile.golden"
	if *update {
		if err := os.WriteFile(golden, []byte(got), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(golden)
	if err != nil {
		t.Fatalf("read golden (run once with -update): %v", err)
	}
	if got != string(want) {
		t.Errorf("app caddyfile mismatch:\n--- got ---\n%s\n--- want ---\n%s", got, want)
	}
}
