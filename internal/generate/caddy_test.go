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
		"reverse_proxy app-yves-eu:80",
		"backoffice.eu.spryker.local {",
		"reverse_proxy app-backoffice-eu:80",
		"backend-api.eu.spryker.local {",
		"reverse_proxy app-backend-api-eu:80",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("ProxyRoutes missing %q\n%s", want, got)
		}
	}
	// 9 endpoints -> 9 reverse_proxy directives.
	if n := strings.Count(got, "reverse_proxy "); n != 9 {
		t.Errorf("got %d reverse_proxy blocks, want 9", n)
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
	var yves deploy.Endpoint
	for _, e := range c.Endpoints() {
		if e.Host == "yves.eu.spryker.local" {
			yves = e
		}
	}
	got := AppCaddyfile(yves)
	for _, want := range []string{
		"auto_https off",
		"frankenphp",
		":80 {",
		// The /lab-health static route MUST come first and MUST NOT depend on
		// PHP/datastores: the Task 3 compose healthcheck curls this path, and
		// the front-controller handle below answers 500 before the stack is
		// seeded. Body is baked into the app image at /app-health/lab-health.
		"handle /lab-health {",
		"root * /app-health",
		"header Content-Type text/plain",
		"handle {",
		"root * /app/public/Yves",
		"php_server",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("AppCaddyfile missing %q\n%s", want, got)
		}
	}
	if strings.Index(got, "handle /lab-health") > strings.Index(got, "root * /app/public/Yves") {
		t.Errorf("lab-health handle must come before the front-controller handle:\n%s", got)
	}
	golden := "testdata/app-yves-eu.Caddyfile.golden"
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
