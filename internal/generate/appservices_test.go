package generate

import (
	"strings"
	"testing"

	"spryker-lab/internal/deploy"
)

func TestAppServices_PerEndpointPlusCli(t *testing.T) {
	c, err := deploy.Parse("../deploy/testdata/deploy.dev.yml")
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	svcs := AppServices(c)
	// One app service per endpoint (9) + one cli service = 10.
	if len(svcs) != 10 {
		t.Fatalf("got %d app/cli services, want 10: %v", len(svcs), keys(svcs))
	}
	cli, ok := svcs["cli"]
	if !ok {
		t.Fatal("cli service missing")
	}
	if len(cli.Command) == 0 || cli.Command[len(cli.Command)-1] != "infinity" {
		t.Errorf("cli command = %v, want sleep infinity", cli.Command)
	}
	if cli.WorkingDir != "/app" {
		t.Errorf("cli working_dir = %q, want /app", cli.WorkingDir)
	}
	joinedCliVolumes := strings.Join(cli.Volumes, "\n")
	if !strings.Contains(joinedCliVolumes, ":/app") {
		t.Errorf("cli missing suite mount at /app: %v", cli.Volumes)
	}
	if strings.Contains(joinedCliVolumes, ".:/data") {
		t.Errorf("cli must never mount .:/data: %v", cli.Volumes)
	}
	if len(cli.Networks) != 1 || cli.Networks[0] != "default" {
		t.Errorf("cli networks = %v, want [default]", cli.Networks)
	}
	yves, ok := svcs["app-yves-eu"]
	if !ok {
		t.Fatalf("app-yves-eu missing: %v", keys(svcs))
	}
	if yves.Image != AppImage {
		t.Errorf("app image = %q, want %q", yves.Image, AppImage)
	}
	if yves.Environment["APPLICATION"] != "Yves" {
		t.Errorf("app-yves APPLICATION = %q, want Yves", yves.Environment["APPLICATION"])
	}
	// LAB_ENTRYPOINT is the Phase-1b image's own contract var for selecting
	// the served front-controller directory.
	if yves.Environment["LAB_ENTRYPOINT"] != "Yves" {
		t.Errorf("app-yves LAB_ENTRYPOINT = %q, want Yves", yves.Environment["LAB_ENTRYPOINT"])
	}
	// Shared SPRYKER_* env is present on the app service too.
	if yves.Environment["SPRYKER_DB_HOST"] != "database" {
		t.Errorf("app-yves missing shared SPRYKER_DB_HOST: %v", yves.Environment)
	}
	// The app Caddyfile fragment is mounted at the baked FrankenPHP path.
	joined := strings.Join(yves.Volumes, "\n")
	if !strings.Contains(joined, "/etc/frankenphp/Caddyfile") {
		t.Errorf("app-yves missing /etc/frankenphp/Caddyfile mount: %v", yves.Volumes)
	}
	// App services join both the default network and the external lab-shared
	// network the front-proxy routes over (amendment 2).
	wantNetworks := map[string]bool{"default": true, "lab-shared": true}
	if len(yves.Networks) != 2 || !wantNetworks[yves.Networks[0]] || !wantNetworks[yves.Networks[1]] {
		t.Errorf("app-yves networks = %v, want default+lab-shared", yves.Networks)
	}
	// Healthcheck override: never inherit the image's baked check
	// (amendment 1).
	if yves.Healthcheck == nil || strings.Join(yves.Healthcheck.Test, " ") != "CMD curl -fsS http://localhost:80/lab-health" {
		t.Errorf("app-yves healthcheck = %+v, want explicit lab-health probe", yves.Healthcheck)
	}
	if len(yves.DependsOn) == 0 {
		t.Errorf("app-yves must depend_on the sidecars")
	}
	// backend-api endpoint -> zed app -> APPLICATION=BackendApi.
	if svcs["app-backend-api-eu"].Environment["APPLICATION"] != "BackendApi" {
		t.Errorf("backend-api APPLICATION = %q, want BackendApi", svcs["app-backend-api-eu"].Environment["APPLICATION"])
	}
}

func TestAppServiceNames_SortedAppSlugsOnly(t *testing.T) {
	c, err := deploy.Parse("../deploy/testdata/deploy.dev.yml")
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	names := AppServiceNames(c)
	if len(names) != 9 {
		t.Fatalf("got %d app service names, want 9: %v", len(names), names)
	}
	for i, n := range names {
		if !strings.HasPrefix(n, "app-") {
			t.Errorf("name %q does not have app- prefix", n)
		}
		if n == "app" {
			t.Errorf("AppServiceNames must never return the bare slug %q", n)
		}
		if i > 0 && names[i-1] >= n {
			t.Errorf("names not sorted: %v", names)
		}
	}
}

func keys(m map[string]composeService) []string {
	var k []string
	for x := range m {
		k = append(k, x)
	}
	return k
}
