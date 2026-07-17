package generate

import (
	"fmt"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"

	"spryker-lab/internal/deploy"
)

func TestAppServices_SingleAppPlusCliWorker(t *testing.T) {
	c, err := deploy.Parse("../deploy/testdata/deploy.dev.yml")
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	svcs := AppServices(c)
	// Phase 2 consolidation: ONE app service for all endpoints + cli + worker.
	if len(svcs) != 3 {
		t.Fatalf("got %d app/cli/worker services, want 3: %v", len(svcs), keys(svcs))
	}
	cli, ok := svcs["cli"]
	if !ok {
		t.Fatal("cli service missing")
	}
	if len(cli.Command) == 0 || cli.Command[len(cli.Command)-1] != "infinity" {
		t.Errorf("cli command = %v, want sleep infinity", cli.Command)
	}
	if cli.WorkingDir != "/data" {
		t.Errorf("cli working_dir = %q, want /data", cli.WorkingDir)
	}
	joinedCliVolumes := strings.Join(cli.Volumes, "\n")
	if !strings.Contains(joinedCliVolumes, ":/data") {
		t.Errorf("cli missing suite mount at /data: %v", cli.Volumes)
	}
	if strings.Contains(joinedCliVolumes, ".:/data") {
		t.Errorf("cli must never mount .:/data: %v", cli.Volumes)
	}
	if len(cli.Networks) != 1 {
		t.Errorf("cli networks = %v, want [default]", cli.Networks)
	} else if _, ok := cli.Networks["default"]; !ok {
		t.Errorf("cli networks = %v, want [default]", cli.Networks)
	}
	// The cli service has nothing listening on :80 to probe, so it must not
	// inherit AppImage's baked web healthcheck (smoke finding, Task 8) — but
	// it also must not DISABLE the check (test: [NONE]), which the runner's
	// Compose reports as "no healthcheck configured" and fails `up --wait` on.
	// A trivial always-pass check overrides the baked probe and goes healthy
	// at once, satisfying --wait on every Compose version.
	if cli.Healthcheck == nil || strings.Join(cli.Healthcheck.Test, " ") != "CMD-SHELL true" {
		t.Errorf("cli healthcheck = %+v, want always-pass (test: [CMD-SHELL true])", cli.Healthcheck)
	}
	// `docker compose exec` inherits only the container env, not a login
	// shell — without a PATH override, none of the suite's vendor/bin
	// binaries (console, codecept, spryker-ci, ...) resolve (smoke finding,
	// Task 8).
	wantCliPath := "/data/vendor/bin:/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin"
	if cli.Environment["PATH"] != wantCliPath {
		t.Errorf("cli PATH = %q, want %q", cli.Environment["PATH"], wantCliPath)
	}
	// The 1b image's entrypoint defaults PHP's memory_limit to 512M, too small
	// for console codegen like transfer:generate; the cli service lifts it to
	// unlimited via LAB_PHP_MEMORY_LIMIT (smoke finding, Task 8).
	if cli.Environment["LAB_PHP_MEMORY_LIMIT"] != "-1" {
		t.Errorf("cli LAB_PHP_MEMORY_LIMIT = %q, want -1", cli.Environment["LAB_PHP_MEMORY_LIMIT"])
	}
	worker, ok := svcs["worker"]
	if !ok {
		t.Fatal("worker service missing")
	}
	if worker.Image != AppImage {
		t.Errorf("worker image = %q, want %q", worker.Image, AppImage)
	}
	if len(worker.Command) != 1 || worker.Command[0] != "lab-worker" {
		t.Errorf("worker command = %v, want [lab-worker]", worker.Command)
	}
	joinedWorkerVolumes := strings.Join(worker.Volumes, "\n")
	if !strings.Contains(joinedWorkerVolumes, ":/data") {
		t.Errorf("worker missing suite mount at /data: %v", worker.Volumes)
	}
	// The generated crontab (Task 3) must be mounted read-only at the exact
	// path lab-worker's supervisor probes before starting supercronic.
	if !strings.Contains(joinedWorkerVolumes, "./crontab:/etc/lab/crontab:ro") {
		t.Errorf("worker missing generated crontab mount at /etc/lab/crontab: %v", worker.Volumes)
	}
	// Full shared SprykerEnv, same as the app/cli services — the worker's
	// queue:worker:start loop needs the same SPRYKER_* contract to reach the
	// sidecars.
	if worker.Environment["SPRYKER_DB_HOST"] != "database" {
		t.Errorf("worker missing shared SPRYKER_DB_HOST: %v", worker.Environment)
	}
	// Unlike cli, the worker is not a codegen/one-shot console invocation:
	// it keeps the image's 512M memory_limit default and never needs the
	// vendor/bin PATH prepend (lab-worker calls console by full path).
	if _, ok := worker.Environment["LAB_PHP_MEMORY_LIMIT"]; ok {
		t.Errorf("worker must not set LAB_PHP_MEMORY_LIMIT (keeps the image's 512M default): %v", worker.Environment)
	}
	if len(worker.DependsOn) == 0 {
		t.Errorf("worker must depend_on the sidecars")
	}
	if len(worker.Networks) != 1 {
		t.Errorf("worker networks = %v, want [default]", worker.Networks)
	} else if _, ok := worker.Networks["default"]; !ok {
		t.Errorf("worker networks = %v, want [default]", worker.Networks)
	}
	if worker.Restart != "unless-stopped" {
		t.Errorf("worker restart = %q, want unless-stopped", worker.Restart)
	}
	// Same inherited-healthcheck wedge as cli (Task 8 smoke finding): the
	// worker has nothing on :80 to probe, so it must not inherit AppImage's
	// baked web healthcheck — and must not disable it (test: [NONE]) either,
	// which fails `up --wait` on the runner's Compose. A trivial always-pass
	// check overrides the baked probe and goes healthy at once.
	if worker.Healthcheck == nil || strings.Join(worker.Healthcheck.Test, " ") != "CMD-SHELL true" {
		t.Errorf("worker healthcheck = %+v, want always-pass (test: [CMD-SHELL true])", worker.Healthcheck)
	}

	app, ok := svcs["app"]
	if !ok {
		t.Fatalf("app service missing: %v", keys(svcs))
	}
	if app.Image != AppImage {
		t.Errorf("app image = %q, want %q", app.Image, AppImage)
	}
	// The per-endpoint env vars of the retired one-container-per-app topology
	// are gone: APPLICATION comes from each front controller's own define(),
	// LAB_ENTRYPOINT/SPRYKER_SERVED_HOST had no consumer (Spike G).
	for _, k := range []string{"APPLICATION", "LAB_ENTRYPOINT", "SPRYKER_SERVED_HOST"} {
		if v, ok := app.Environment[k]; ok {
			t.Errorf("app must not set %s (got %q) — routing selects the entry-point", k, v)
		}
	}
	if app.Environment["SPRYKER_CODE_BUCKET"] != "EU" {
		t.Errorf("app SPRYKER_CODE_BUCKET = %q, want EU", app.Environment["SPRYKER_CODE_BUCKET"])
	}
	// Shared SPRYKER_* env is present on the app service too.
	if app.Environment["SPRYKER_DB_HOST"] != "database" {
		t.Errorf("app missing shared SPRYKER_DB_HOST: %v", app.Environment)
	}
	// The single multi-endpoint Caddyfile is mounted at the baked FrankenPHP path.
	joined := strings.Join(app.Volumes, "\n")
	if !strings.Contains(joined, "./caddy/app.Caddyfile:/etc/frankenphp/Caddyfile:ro") {
		t.Errorf("app missing caddy/app.Caddyfile mount at /etc/frankenphp/Caddyfile: %v", app.Volumes)
	}
	// The app service joins both the default network and the external
	// lab-shared network the front-proxy routes over (amendment 2), and on
	// default it claims every retired per-endpoint slug as an alias so
	// SprykerEnv's inter-app hosts (SPRYKER_ZED_HOST=app-backend-gateway-eu,
	// ...) keep resolving.
	if len(app.Networks) != 2 {
		t.Fatalf("app networks = %v, want default+lab-shared", app.Networks)
	}
	def, ok := app.Networks["default"]
	if !ok || def == nil {
		t.Fatalf("app default network attachment missing or aliasless: %v", app.Networks)
	}
	if _, ok := app.Networks["lab-shared"]; !ok {
		t.Errorf("app must join lab-shared: %v", app.Networks)
	}
	if len(def.Aliases) != 9 {
		t.Errorf("app default aliases = %v, want 9 endpoint slugs", def.Aliases)
	}
	for _, want := range []string{"app-yves-eu", "app-backend-gateway-eu", "app-backoffice-eu", "app-glue-backend-eu", "app-glue-storefront-eu"} {
		found := false
		for _, a := range def.Aliases {
			if a == want {
				found = true
			}
		}
		if !found {
			t.Errorf("app default aliases missing %q: %v", want, def.Aliases)
		}
	}
	for i, a := range def.Aliases {
		if i > 0 && def.Aliases[i-1] >= a {
			t.Errorf("aliases not sorted: %v", def.Aliases)
		}
	}
	// Healthcheck override: never inherit the image's baked check
	// (amendment 1).
	if app.Healthcheck == nil || strings.Join(app.Healthcheck.Test, " ") != "CMD curl -fsS http://localhost:80/lab-health" {
		t.Errorf("app healthcheck = %+v, want explicit lab-health probe", app.Healthcheck)
	}
	if len(app.DependsOn) == 0 {
		t.Errorf("app must depend_on the sidecars")
	}
}

// TestAssetsService_NodeImageProfileBuildCommand pins Task 4's one-shot
// frontend builder: a stock node:24 (no custom image), gated behind the
// "build" compose profile so `docker compose up`/`up --wait` never starts it,
// the suite mounted read-write at /data (npm writes node_modules + the built
// asset output back into the tree), and the verified pure-npm entry point
// confirmed against the suite's actual package.json scripts.
func TestAssetsService_NodeImageProfileBuildCommand(t *testing.T) {
	svc := AssetsService()
	if svc.Image != NodeImage {
		t.Errorf("assets image = %q, want NodeImage %q", svc.Image, NodeImage)
	}
	if NodeImage != "node:24" {
		t.Errorf("NodeImage = %q, want node:24", NodeImage)
	}
	if len(svc.Profiles) != 1 || svc.Profiles[0] != "build" {
		t.Errorf("assets profiles = %v, want [build]", svc.Profiles)
	}
	if svc.WorkingDir != "/data" {
		t.Errorf("assets working_dir = %q, want /data", svc.WorkingDir)
	}
	joined := strings.Join(svc.Volumes, "\n")
	if !strings.Contains(joined, ":/data") {
		t.Errorf("assets missing suite mount at /data: %v", svc.Volumes)
	}
	if strings.Contains(joined, ":/data:ro") {
		t.Errorf("assets suite mount must be read-write (npm writes node_modules + built output), got %v", svc.Volumes)
	}
	if len(svc.Command) != 3 || svc.Command[0] != "sh" || svc.Command[1] != "-c" {
		t.Fatalf("assets command = %v, want [sh -c <verified entry point>]", svc.Command)
	}
	// The verified entry point (npm ci → yves → zed → mp:build), wrapped in
	// the package-lock checksum skip (Phase 2 perf pass): re-runs with an
	// unchanged lockfile must not pay the full reinstall.
	if !strings.Contains(svc.Command[2], "npm ci") ||
		!strings.Contains(svc.Command[2], "npm run yves && npm run zed && npm run mp:build") {
		t.Errorf("assets command missing install/build steps: %q", svc.Command[2])
	}
	if !strings.Contains(svc.Command[2], "node_modules/.lab-package-lock.sha256") {
		t.Errorf("assets command missing the npm-ci skip marker: %q", svc.Command[2])
	}
	// The npm download cache persists across one-shot builds in a named
	// volume — a lockfile bump reinstalls from warm tarballs, not the network.
	if !strings.Contains(joined, "lab-npm-cache:/root/.npm") {
		t.Errorf("assets missing the npm cache volume: %v", svc.Volumes)
	}
	if len(svc.Networks) != 1 {
		t.Errorf("assets networks = %v, want [default]", svc.Networks)
	} else if _, ok := svc.Networks["default"]; !ok {
		t.Errorf("assets networks = %v, want [default]", svc.Networks)
	}
	if svc.Restart != "" {
		t.Errorf("assets restart = %q, want empty (one-shot, never auto-restart)", svc.Restart)
	}
	if svc.Healthcheck != nil {
		t.Errorf("assets healthcheck = %+v, want nil (one-shot job has nothing to probe)", svc.Healthcheck)
	}
}

// TestAppServices_EnvFileConsumesGeneratedSecrets proves the fix for the
// Phase-1d seeded-boot finding: Generate() writes the generated app secrets
// (EnsureAppSecrets — SPRYKER_CUSTOMER_REMEMBER_ME_SECRET etc.) into
// env/spryker.env, but no service actually consumed that file — every
// app-*, cli, and worker service only got the shared SprykerEnv lines
// inlined via `environment:`, so the secrets were empty in every container
// and a seeded Yves page 500s ("A non-empty secret is required",
// SignatureHasher). Every app-*, cli, and worker service must carry
// `env_file: [./env/spryker.env]`; assets (a stock node:24 one-shot builder
// with no PHP/Spryker runtime) and the backing-service sidecars must not.
func TestAppServices_EnvFileConsumesGeneratedSecrets(t *testing.T) {
	c, err := deploy.Parse("../deploy/testdata/deploy.dev.yml")
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	wantEnvFile := []string{"./env/spryker.env"}

	svcs := AppServices(c)
	for name, svc := range svcs {
		if len(svc.EnvFile) != 1 || svc.EnvFile[0] != wantEnvFile[0] {
			t.Errorf("service %q env_file = %v, want %v", name, svc.EnvFile, wantEnvFile)
		}
	}

	assets := AssetsService()
	if len(assets.EnvFile) != 0 {
		t.Errorf("assets env_file = %v, want none (node:24 one-shot builder has no Spryker runtime)", assets.EnvFile)
	}

	sidecars, err := sidecarServices(c, "/tmp/lab-data", false)
	if err != nil {
		t.Fatalf("sidecarServices: %v", err)
	}
	for name, svc := range sidecars {
		if len(svc.EnvFile) != 0 {
			t.Errorf("sidecar %q env_file = %v, want none", name, svc.EnvFile)
		}
	}
}

// TestAppServices_XdebugPassthrough proves LAB_XDEBUG at generate time is
// threaded into the app service env (so the app image entrypoint flips xdebug
// to mode=debug), with optional client host/port overrides, and that
// worker/cli are deliberately left out of the web-debug path.
func TestAppServices_XdebugPassthrough(t *testing.T) {
	c, err := deploy.Parse("../deploy/testdata/deploy.dev.yml")
	if err != nil {
		t.Fatalf("parse: %v", err)
	}

	// Default (unset): no LAB_XDEBUG anywhere.
	t.Setenv("LAB_XDEBUG", "")
	if _, ok := AppServices(c)["app"].Environment["LAB_XDEBUG"]; ok {
		t.Errorf("app env has LAB_XDEBUG when unset")
	}

	// Enabled with overrides.
	t.Setenv("LAB_XDEBUG", "on")
	t.Setenv("LAB_XDEBUG_CLIENT_HOST", "192.168.1.5")
	t.Setenv("LAB_XDEBUG_CLIENT_PORT", "9009")
	svcs := AppServices(c)
	app := svcs["app"].Environment
	if app["LAB_XDEBUG"] != "on" {
		t.Errorf("app LAB_XDEBUG = %q, want on", app["LAB_XDEBUG"])
	}
	if app["LAB_XDEBUG_CLIENT_HOST"] != "192.168.1.5" || app["LAB_XDEBUG_CLIENT_PORT"] != "9009" {
		t.Errorf("app xdebug client host/port = %q/%q, want overrides", app["LAB_XDEBUG_CLIENT_HOST"], app["LAB_XDEBUG_CLIENT_PORT"])
	}
	if _, ok := svcs["worker"].Environment["LAB_XDEBUG"]; ok {
		t.Errorf("worker env unexpectedly has LAB_XDEBUG (web-debug path is app-only)")
	}
	if _, ok := svcs["cli"].Environment["LAB_XDEBUG"]; ok {
		t.Errorf("cli env unexpectedly has LAB_XDEBUG (console debug uses lab exec --xdebug)")
	}
}

func TestAppServiceNames_SingleAppService(t *testing.T) {
	c, err := deploy.Parse("../deploy/testdata/deploy.dev.yml")
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	names := AppServiceNames(c)
	if len(names) != 1 || names[0] != "app" {
		t.Fatalf("got %v, want [app] (Phase 2: one app service serves every endpoint)", names)
	}
	// worker/cli have no HTTP endpoint to health-wait on and no SIGUSR1
	// reload path — they must never leak into the freshness fan-out list.
	for _, n := range names {
		if n == "worker" || n == "cli" {
			t.Errorf("AppServiceNames must exclude %q", n)
		}
	}
}

func TestProxyCompose_ValidYAMLPinnedImage(t *testing.T) {
	got, err := ProxyCompose()
	if err != nil {
		t.Fatalf("ProxyCompose: %v", err)
	}
	var parsed struct {
		Services map[string]struct {
			Image     string   `yaml:"image"`
			Volumes   []string `yaml:"volumes"`
			Ports     []string `yaml:"ports"`
			Networks  []string `yaml:"networks"`
			Restart   string   `yaml:"restart"`
			Container string   `yaml:"container_name"`
		} `yaml:"services"`
		Networks map[string]struct {
			External bool `yaml:"external"`
		} `yaml:"networks"`
		Volumes map[string]any `yaml:"volumes"`
	}
	if err := yaml.Unmarshal([]byte(got), &parsed); err != nil {
		t.Fatalf("ProxyCompose is not valid YAML: %v\n%s", err, got)
	}
	fp, ok := parsed.Services["front-proxy"]
	if !ok {
		t.Fatalf("proxy compose missing front-proxy service:\n%s", got)
	}
	if !strings.Contains(fp.Image, "@sha256:") {
		t.Errorf("front-proxy image %q is not digest-pinned", fp.Image)
	}
	if fp.Container != "lab-front-proxy" {
		t.Errorf("front-proxy container_name = %q, want lab-front-proxy", fp.Container)
	}
	if joined := strings.Join(fp.Volumes, "\n"); !strings.Contains(joined, "/etc/caddy/Caddyfile") {
		t.Errorf("front-proxy must mount the generated Caddyfile at the stock /etc/caddy path: %v", fp.Volumes)
	}
	if joined := strings.Join(fp.Volumes, "\n"); strings.Contains(joined, "/etc/frankenphp") {
		t.Errorf("front-proxy must not use the app image's /etc/frankenphp path: %v", fp.Volumes)
	}
	if _, ok := parsed.Volumes["caddy_data"]; !ok {
		t.Errorf("proxy compose missing the persistent caddy_data volume:\n%s", got)
	}
	if net, ok := parsed.Networks["lab-shared"]; !ok || !net.External {
		t.Errorf("proxy compose lab-shared network must be external (owned by `lab up`'s pre-create, not compose), got %+v", parsed.Networks)
	}
	if len(fp.Networks) != 1 || fp.Networks[0] != "lab-shared" {
		t.Errorf("front-proxy must join only the external lab-shared network, got %v", fp.Networks)
	}
}

// TestProxyCompose_DigestResolveError proves the proxy image is never
// emitted unpinned even on a resolve failure (amendment 6, mirroring
// TestCompose_DigestResolveError for the main stack).
func TestProxyCompose_DigestResolveError(t *testing.T) {
	prev := ResolveImageDigest
	t.Cleanup(func() { ResolveImageDigest = prev })
	ResolveImageDigest = func(ref string) (string, error) {
		return "", fmt.Errorf("image %q not found in local docker daemon", ref)
	}
	if _, err := ProxyCompose(); err == nil {
		t.Fatal("expected error, got nil")
	} else if !strings.Contains(err.Error(), ProxyImage) {
		t.Errorf("error %q does not name the proxy image %q", err, ProxyImage)
	}
}

// TestProxyCompose_HostPortOverride proves LAB_PROXY_HTTP_PORT /
// LAB_PROXY_HTTPS_PORT remap the published host ports without touching the
// container-internal 80/443 the mounted Caddyfile expects — the escape
// hatch for hosts where the DockerSDK dev stack has already bound 0.0.0.0
// 80/443 on its own gateway.
func TestProxyCompose_HostPortOverride(t *testing.T) {
	t.Setenv("LAB_PROXY_HTTP_PORT", "8880")
	t.Setenv("LAB_PROXY_HTTPS_PORT", "8443")

	got, err := ProxyCompose()
	if err != nil {
		t.Fatalf("ProxyCompose: %v", err)
	}
	var parsed struct {
		Services map[string]struct {
			Ports []string `yaml:"ports"`
		} `yaml:"services"`
	}
	if err := yaml.Unmarshal([]byte(got), &parsed); err != nil {
		t.Fatalf("ProxyCompose is not valid YAML: %v\n%s", err, got)
	}
	fp, ok := parsed.Services["front-proxy"]
	if !ok {
		t.Fatalf("proxy compose missing front-proxy service:\n%s", got)
	}
	want := []string{"8880:80", "8443:443"}
	if len(fp.Ports) != len(want) || fp.Ports[0] != want[0] || fp.Ports[1] != want[1] {
		t.Errorf("front-proxy ports = %v, want %v", fp.Ports, want)
	}
}

// TestProxyCompose_HostPortInvalid proves a garbage override fails loudly
// rather than silently emitting a broken compose file.
func TestProxyCompose_HostPortInvalid(t *testing.T) {
	t.Setenv("LAB_PROXY_HTTP_PORT", "not-a-port")
	if _, err := ProxyCompose(); err == nil {
		t.Fatal("expected error for non-numeric LAB_PROXY_HTTP_PORT, got nil")
	}
}

func keys(m map[string]composeService) []string {
	var k []string
	for x := range m {
		k = append(k, x)
	}
	return k
}
