package generate

import (
	"fmt"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"

	"spryker-lab/internal/deploy"
)

func TestAppServices_PerEndpointPlusCli(t *testing.T) {
	c, err := deploy.Parse("../deploy/testdata/deploy.dev.yml")
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	svcs := AppServices(c)
	// One app service per endpoint (9) + cli + worker = 11.
	if len(svcs) != 11 {
		t.Fatalf("got %d app/cli/worker services, want 11: %v", len(svcs), keys(svcs))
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
	// The cli service has nothing listening on :80 to probe, so it must not
	// inherit AppImage's baked web healthcheck (smoke finding, Task 8):
	// without this, `docker compose up --wait` hangs forever waiting for an
	// unprobeable check to go healthy.
	if cli.Healthcheck == nil || strings.Join(cli.Healthcheck.Test, " ") != "NONE" {
		t.Errorf("cli healthcheck = %+v, want disabled (test: [NONE])", cli.Healthcheck)
	}
	// `docker compose exec` inherits only the container env, not a login
	// shell — without a PATH override, none of the suite's vendor/bin
	// binaries (console, codecept, spryker-ci, ...) resolve (smoke finding,
	// Task 8).
	wantCliPath := "/app/vendor/bin:/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin"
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
	if !strings.Contains(joinedWorkerVolumes, ":/app") {
		t.Errorf("worker missing suite mount at /app: %v", worker.Volumes)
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
	if len(worker.Networks) != 1 || worker.Networks[0] != "default" {
		t.Errorf("worker networks = %v, want [default]", worker.Networks)
	}
	if worker.Restart != "unless-stopped" {
		t.Errorf("worker restart = %q, want unless-stopped", worker.Restart)
	}
	// Same inherited-healthcheck wedge as cli (Task 8 smoke finding): the
	// worker has nothing on :80 to probe, so it must not inherit AppImage's
	// baked web healthcheck.
	if worker.Healthcheck == nil || strings.Join(worker.Healthcheck.Test, " ") != "NONE" {
		t.Errorf("worker healthcheck = %+v, want disabled (test: [NONE])", worker.Healthcheck)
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

// TestAssetsService_NodeImageProfileBuildCommand pins Task 4's one-shot
// frontend builder: a stock node:24 (no custom image), gated behind the
// "build" compose profile so `docker compose up`/`up --wait` never starts it,
// the suite mounted read-write at /app (npm writes node_modules + the built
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
	if svc.WorkingDir != "/app" {
		t.Errorf("assets working_dir = %q, want /app", svc.WorkingDir)
	}
	joined := strings.Join(svc.Volumes, "\n")
	if !strings.Contains(joined, ":/app") {
		t.Errorf("assets missing suite mount at /app: %v", svc.Volumes)
	}
	if strings.Contains(joined, ":/app:ro") {
		t.Errorf("assets suite mount must be read-write (npm writes node_modules + built output), got %v", svc.Volumes)
	}
	if len(svc.Command) != 3 || svc.Command[0] != "sh" || svc.Command[1] != "-c" {
		t.Fatalf("assets command = %v, want [sh -c <verified entry point>]", svc.Command)
	}
	// The verified entry point: npm ci installs devDependencies (incl.
	// Angular CLI) and runs the suite's own "postinstall" script
	// (mp:update:paths) automatically; the three build scripts then run in
	// sequence. No PHP console command is involved (verified against the
	// suite's package.json).
	wantCmd := "npm ci && npm run yves && npm run zed && npm run mp:build"
	if svc.Command[2] != wantCmd {
		t.Errorf("assets command = %q, want %q", svc.Command[2], wantCmd)
	}
	if len(svc.Networks) != 1 || svc.Networks[0] != "default" {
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

	sidecars, err := sidecarServices(c, "/tmp/lab-data")
	if err != nil {
		t.Fatalf("sidecarServices: %v", err)
	}
	for name, svc := range sidecars {
		if len(svc.EnvFile) != 0 {
			t.Errorf("sidecar %q env_file = %v, want none", name, svc.EnvFile)
		}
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
	// worker (like cli) has no HTTP endpoint to health-wait on and no
	// SIGUSR1 reload path — it must never leak into the app-service list
	// Task 6 uses to wait for health.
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
