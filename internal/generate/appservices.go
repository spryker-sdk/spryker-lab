package generate

import (
	"fmt"
	"os"
	"sort"
	"strconv"
	"strings"

	"spryker-lab/internal/deploy"
)

// AppImage is the default local tag of the Phase-1b FrankenPHP image serving
// all entry-points (the ~20-min `docker build` documented in images/app).
const AppImage = "spryker-lab/app:local" // canonical (plans/README); amended 2026-07-02

// PublishedAppImage is the CI-built multi-arch app image on GHCR
// (.github/workflows/app-image.yml). `lab up` pulls + retags it as AppImage
// when neither is present locally, so a fresh machine never pays the ~20-min
// extension-compile build — pulling ~280 MB replaces it.
const PublishedAppImage = "ghcr.io/spryker-sdk/spryker-lab/app:latest"

// SuiteMountPath is the in-container path the suite checkout is bind-mounted at
// (and the working dir for the app/cli/worker/assets services). It matches
// DockerSDK's `/data` so a developer migrating from DockerSDK keeps the same
// PhpStorm path mapping and CLI muscle memory. Single source of truth: the app
// image bakes the same path (WORKDIR + lab-worker's CONSOLE), and
// internal/exec references this constant for its exec working dir.
const SuiteMountPath = "/data"

// ResolvedAppImage is the app image every app/cli/worker service actually
// uses: the LAB_APP_IMAGE env override (e.g. a team registry tag, or a pinned
// PublishedAppImage digest) when set, else the local AppImage tag.
func ResolvedAppImage() string {
	if v := os.Getenv("LAB_APP_IMAGE"); v != "" {
		return v
	}
	return AppImage
}

// ProxyImage is the shared front-proxy's fixed image (Task 6): a stock,
// unmodified Caddy — all the routing logic lives in the generated Caddyfile
// it mounts, never in a custom image.
const ProxyImage = "caddy:2-alpine"

// NodeImage is the one-shot frontend-assets builder's fixed image (Task 4):
// a stock, unmodified node:24 — like ProxyImage, never a custom image — so
// it is digest-pinned the same way as every other registry-pulled image
// (amendment 6, pinImages in compose.go), with no special-casing needed
// since it is merged into the same services map pinImages walks.
const NodeImage = "node:24"

// AssetsCommand is the suite's verified frontend install+build entry point
// (Task 4). Verified against the suite's own package.json: its scripts are
// pure npm ("yves", "zed", "mp:build", plus a "postinstall" that runs
// automatically after install) — there is no PHP console command involved,
// so the one-shot builder never needs the FrankenPHP app image at all.
// `npm ci` installs devDependencies (including the Merchant Portal's Angular
// CLI) and triggers postinstall (mp:update:paths); the three build scripts
// then run in sequence: Yves' storefront CSS/JS, Zed's admin bundle, and the
// Merchant Portal's Angular build.
//
// Two cold-start cuts (Phase 2 perf pass):
//   - `npm ci` blows away node_modules and reinstalls everything even when
//     nothing changed; a package-lock.json checksum marker written INTO
//     node_modules (so wiping node_modules invalidates it by construction)
//     skips the reinstall on re-runs — rebuilding only assets after a code
//     change costs the webpack time, not webpack + full reinstall.
//   - the npm download cache persists in the lab-npm-cache named volume
//     (AssetsService below), so even a real reinstall after a lockfile bump
//     hits warm tarballs instead of the network.
const AssetsCommand = "if [ -f node_modules/.lab-package-lock.sha256 ] && " +
	"sha256sum -c node_modules/.lab-package-lock.sha256 >/dev/null 2>&1; then " +
	"echo 'lab assets: package-lock.json unchanged, skipping npm ci'; else " +
	"npm ci && sha256sum package-lock.json > node_modules/.lab-package-lock.sha256; fi" +
	" && npm run yves && npm run zed && npm run mp:build"

// npmCacheVolume is the named volume persisting npm's download cache across
// one-shot assets builds (declared as a top-level volume by Compose()).
const npmCacheVolume = "lab-npm-cache"

// AssetsService is the disposable, one-shot frontend-assets builder (Task
// 4): gated behind the "build" compose profile so a bare `docker compose
// up`/`up --wait` never starts it — only an explicit
// `docker compose --profile build run --rm assets` (lab assets' own CLI, and
// lab up's first-boot trigger when the built-asset marker is missing) does.
// The suite is mounted read-write at SuiteMountPath (unlike the app services'
// code mount, npm here writes node_modules and the built asset output back
// into the suite tree) with that same working_dir so AssetsCommand's relative npm
// scripts resolve against the suite's own package.json. It takes no deploy
// input (unlike AppServices): the builder's shape never varies per
// worktree, only which suite checkout gets mounted (the same
// ${SUITE_DIR:-../suite} indirection every other service's mount uses).
// Deliberately no depends_on the sidecars (the frontend build never touches
// broker/db/etc, unlike cli/worker/app-*), no restart (a one-shot job that
// exits 0 must stay exited, never be restarted into a crash loop), and no
// healthcheck (nothing on :80 to probe).
func AssetsService() composeService {
	return composeService{
		Image:   NodeImage,
		Command: []string{"sh", "-c", AssetsCommand},
		Volumes: []string{
			"${SUITE_DIR:-../suite}:" + SuiteMountPath,
			// Warm npm cache across builds (see AssetsCommand). The node:24
			// image runs as root, so npm's cache is /root/.npm.
			npmCacheVolume + ":/root/.npm",
		},
		WorkingDir: SuiteMountPath,
		Networks:   map[string]*serviceNetwork{"default": nil},
		Profiles:   []string{"build"},
	}
}

// sidecarNames is the fixed list of 1a sidecar service names every app/cli
// service depends_on. Kept in one place so AppServices' dependency list can't
// drift from compose.go's sidecar map.
var sidecarNames = []string{"database", "session", "key_value_store", "broker", "search", "mail"}

// sharedEnvMap parses SprykerEnv's KEY=VALUE lines (skipping comments/blanks)
// into a map, so each app/cli service can carry the shared env plus its own keys.
func sharedEnvMap(c *deploy.Config) map[string]string {
	m := map[string]string{}
	for _, line := range strings.Split(SprykerEnv(c), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		k, v, ok := strings.Cut(line, "=")
		if ok {
			m[k] = v
		}
	}
	return m
}

// AppServices builds the single FrankenPHP app service serving every
// entry-point plus the long-lived cli and worker services, to be merged into
// the 1a sidecar compose map (Generate(), Task 5).
//
// Phase 2 consolidation: ONE app container, not one per endpoint. The suite's
// front controllers define APPLICATION themselves (public/<App>/index.php),
// so the "APPLICATION env is process-global" constraint that drove the
// per-endpoint fan-out never actually bound web traffic — routing selects the
// app. One FrankenPHP process with host-matched handle blocks (AppCaddyfile)
// replaces ~9 identical containers, each of which idled its own 2×CPU PHP
// thread pool. Live-verified (Spike G, 2026-07-10): merged container answers
// byte-identically to the dedicated ones for Yves/Backoffice/Glue.
//
// Inter-app traffic compatibility: SPRYKER_ZED_HOST et al. (SprykerEnv) still
// name the old per-endpoint slugs (app-backend-gateway-eu, ...). The app
// service claims every slug as a compose network alias, and AppCaddyfile
// host-matches the slug alongside the public hostname — so Yves→Zed RPC and
// the Glue hosts keep resolving with zero env churn.
func AppServices(c *deploy.Config) map[string]composeService {
	shared := sharedEnvMap(c)

	out := map[string]composeService{}
	appEnv := map[string]string{}
	for k, v := range shared {
		appEnv[k] = v
	}
	if eps := c.Endpoints(); len(eps) > 0 {
		// Single-region Phase 1/2: every endpoint carries the same region, so
		// the first endpoint's region is THE code bucket.
		appEnv["SPRYKER_CODE_BUCKET"] = eps[0].Region
	}
	// Web Xdebug: the app image entrypoint flips the bundled xdebug extension
	// from mode=off to mode=debug (start_with_request=yes) when the container
	// sees LAB_XDEBUG=on. Threaded only into the app service — in Phase 2 the
	// single app container serves every HTTP entry-point (yves/zed/glue/...),
	// so this covers all web debugging; console debugging stays on the
	// per-exec `lab exec --xdebug` trigger path (worker/cli untouched so cron
	// jobs don't each stall trying to reach an absent debugger).
	for k, v := range xdebugEnv() {
		appEnv[k] = v
	}
	aliases := make([]string, 0, len(c.Endpoints()))
	for _, ep := range c.Endpoints() {
		aliases = append(aliases, serviceSlug(ep.Host))
	}
	sort.Strings(aliases)
	out["app"] = composeService{
		Image: ResolvedAppImage(),
		Volumes: []string{
			"${SUITE_DIR:-../suite}:" + SuiteMountPath,
			"./caddy/app.Caddyfile:/etc/frankenphp/Caddyfile:ro",
		},
		Environment: appEnv,
		// The generated app secrets (EnsureAppSecrets — customer
		// remember-me, etc.) live only in env/spryker.env, never inlined
		// here; without this the app container's SPRYKER_*_SECRET is
		// empty and Symfony's SignatureHasher 500s ("A non-empty secret
		// is required").
		EnvFile:   []string{"./env/spryker.env"},
		DependsOn: sidecarNames,
		// default + the external lab-shared network the front-proxy
		// routes over (amendment 2); `lab up` creates lab-shared
		// (Task 6). No host ports: the shared proxy reaches the app
		// service on the compose network. The aliases keep the retired
		// per-endpoint service names resolvable for inter-app clients.
		Networks: map[string]*serviceNetwork{
			"default":    {Aliases: aliases},
			"lab-shared": nil,
		},
		// Explicit healthcheck: the app service must probe the
		// lab-specific endpoint itself rather than inherit the image's
		// baked check (amendment 1).
		Healthcheck: &composeHealth{
			Test:     []string{"CMD", "curl", "-fsS", "http://localhost:80/lab-health"},
			Interval: "5s", Timeout: "3s", Retries: 12,
		},
		Restart: "unless-stopped",
	}

	cliEnv := map[string]string{}
	for k, v := range shared {
		cliEnv[k] = v
	}
	// docker exec inherits the container env, not a login shell — without
	// this, none of the ~45 suite vendor/bin binaries (console, codecept,
	// spryker-ci, glue, ...) resolve on `lab exec` / `lab console` (smoke
	// finding, Task 8). Prepend vendor/bin to the AppImage's default PATH;
	// the tail mirrors the app image's default PATH.
	cliEnv["PATH"] = SuiteMountPath + "/vendor/bin:/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin"
	// Console codegen like transfer:generate needs unbounded memory; web
	// services keep the image's 512M default (smoke finding, Task 8).
	cliEnv["LAB_PHP_MEMORY_LIMIT"] = "-1"
	out["cli"] = composeService{
		Image:       ResolvedAppImage(),
		Command:     []string{"sleep", "infinity"},
		Volumes:     []string{"${SUITE_DIR:-../suite}:" + SuiteMountPath},
		WorkingDir:  SuiteMountPath,
		Environment: cliEnv,
		// Same generated-secrets contract as the app services: console
		// commands run via `lab exec`/`lab console` need the same
		// SPRYKER_*_SECRET values the containers serving HTTP traffic get.
		EnvFile:   []string{"./env/spryker.env"},
		DependsOn: sidecarNames,
		// The cli service is a console/composer worker, not a routed
		// entry-point: it never joins lab-shared (amendment 4).
		Networks: map[string]*serviceNetwork{"default": nil},
		Restart:  "unless-stopped",
		// cli just sleeps forever — there is no web server inside it for
		// anything to probe. It must not inherit AppImage's baked HEALTHCHECK
		// (curl against :80/lab-health), which can never pass here and wedges
		// `docker compose up --wait` forever (smoke finding, Task 8). But
		// DISABLING it with `test: ["NONE"]` trades that hang for a fast
		// failure: `up --wait` on the GitHub-runner's Compose reports such a
		// service as "no healthcheck configured" and exits 1 the moment the
		// real healthchecks settle. A trivial always-pass check overrides the
		// baked probe AND gives --wait a condition that goes healthy at once.
		Healthcheck: &composeHealth{
			Test:     []string{"CMD-SHELL", "true"},
			Interval: "5s", Timeout: "3s", Retries: 3,
		},
	}

	workerEnv := map[string]string{}
	for k, v := range shared {
		workerEnv[k] = v
	}
	out["worker"] = composeService{
		Image:   ResolvedAppImage(),
		Command: []string{"lab-worker"},
		// The generated crontab (Task 3, Crontab()/Generate()) is mounted
		// read-only at the exact path lab-worker's supervisor probes
		// (/etc/lab/crontab) before starting supercronic in the background.
		Volumes: []string{"${SUITE_DIR:-../suite}:" + SuiteMountPath, "./crontab:/etc/lab/crontab:ro"},
		// Same full SprykerEnv the cli service carries; unlike cli it does not
		// need the vendor/bin PATH prepend (lab-worker invokes
		// vendor/bin/console by its full path) or LAB_PHP_MEMORY_LIMIT=-1
		// (that override exists for one-shot codegen commands like
		// transfer:generate; the worker's queue:worker:start loop is a
		// long-lived, steady-state consumer that has no reason to need
		// unbounded memory, so it keeps the image's 512M default like the
		// app-* services).
		Environment: workerEnv,
		// Same generated-secrets contract as cli/app-*: queue consumers that
		// touch customer data (e.g. remember-me token handling) need the
		// same SPRYKER_*_SECRET values, not just the shared, non-secret
		// SprykerEnv lines.
		EnvFile:   []string{"./env/spryker.env"},
		DependsOn: sidecarNames,
		// A console/queue worker, not a routed entry-point: it never joins
		// lab-shared (mirrors the cli service, amendment 4).
		Networks: map[string]*serviceNetwork{"default": nil},
		Restart:  "unless-stopped",
		// Same wedge as cli (Task 8 smoke finding): worker has nothing on :80
		// to probe, so it must not inherit AppImage's baked web healthcheck —
		// that would never go healthy and hang `docker compose up --wait`
		// forever. The worker's liveness is the supervisor loop itself
		// (lab-worker restarts queue:worker:start on exit); there is no HTTP
		// surface or SIGUSR1 reload path to check (see AppServiceNames). A
		// trivial always-pass check overrides the baked probe without the
		// disabled-healthcheck ("NONE") variant that makes `up --wait` exit 1
		// on the GitHub-runner's Compose (see the cli service above).
		Healthcheck: &composeHealth{
			Test:     []string{"CMD-SHELL", "true"},
			Interval: "5s", Timeout: "3s", Retries: 3,
		},
	}
	return out
}

// xdebugEnv returns the LAB_XDEBUG* passthrough for the app service when web
// Xdebug is asked for via LAB_XDEBUG at generate time (any truthy value), or
// nil otherwise. The optional client host/port pass through only when set, so
// the app entrypoint's defaults (host.docker.internal:9003) otherwise stand.
func xdebugEnv() map[string]string {
	v := strings.ToLower(strings.TrimSpace(os.Getenv("LAB_XDEBUG")))
	if v == "" || v == "off" || v == "0" || v == "false" {
		return nil
	}
	m := map[string]string{"LAB_XDEBUG": "on"}
	if h := os.Getenv("LAB_XDEBUG_CLIENT_HOST"); h != "" {
		m["LAB_XDEBUG_CLIENT_HOST"] = h
	}
	if p := os.Getenv("LAB_XDEBUG_CLIENT_PORT"); p != "" {
		m["LAB_XDEBUG_CLIENT_PORT"] = p
	}
	return m
}

// AppServiceNames returns the compose service names serving HTTP entry-points
// — since the Phase 2 consolidation that is exactly one service, "app". The
// codegen-freshness fan-out (exec.FreshnessPlans) uses this to SIGUSR1 every
// serving process; cli/worker are excluded by construction (no HTTP surface,
// no SIGUSR1 reload path — lab-worker's supervisor loop restarts its child
// against the current bind-mounted code on every iteration anyway).
func AppServiceNames(c *deploy.Config) []string {
	return []string{"app"}
}

// ProxyCompose is the thin, always-up shared front-proxy stack: a single
// stock Caddy that terminates TLS (local CA) and routes by Host to each
// worktree's app services over the external lab-shared network (amendment
// 2). Its Caddyfile is the generated ./Caddyfile (ProxyRoutes, caddy.go),
// mounted at the stock Caddy config path /etc/caddy/Caddyfile — NOT
// /etc/frankenphp, which is the per-app image's own config path. It takes no
// deploy input: the proxy's shape never varies per worktree, only the
// Caddyfile content it mounts does. Like every other emitted image
// (amendment 6), ProxyImage is resolved to a local digest pin rather than
// left as a driftable tag.
//
// The published host ports default to 80/443 but are overridable via the
// LAB_PROXY_HTTP_PORT / LAB_PROXY_HTTPS_PORT env vars (read at generate
// time): on hosts where the DockerSDK dev stack is already running, its
// gateway has already bound 0.0.0.0:80/443, so the lab front-proxy would
// otherwise fail to start ("port is already allocated") — the two tools must
// be able to coexist. Only the host-side publish changes; the container
// keeps listening on 80/443 internally exactly as the mounted Caddyfile
// expects, so the 308-to-https contract and TLS SNI routing keep working via
// curl --connect-to or a browser hosts-file entry.
func ProxyCompose() (string, error) {
	pinned, err := ResolveImageDigest(ProxyImage)
	if err != nil {
		return "", fmt.Errorf("resolve digest for image %q: %w", ProxyImage, err)
	}
	httpPort, err := proxyHostPort("LAB_PROXY_HTTP_PORT", "80")
	if err != nil {
		return "", err
	}
	httpsPort, err := proxyHostPort("LAB_PROXY_HTTPS_PORT", "443")
	if err != nil {
		return "", err
	}
	return fmt.Sprintf(`services:
  front-proxy:
    image: %s
    container_name: lab-front-proxy
    restart: unless-stopped
    ports: ["%s:80", "%s:443"]
    volumes:
      - ./Caddyfile:/etc/caddy/Caddyfile:ro
      - caddy_data:/data
    networks: [lab-shared]
networks:
  lab-shared:
    external: true
volumes:
  caddy_data:
`, pinned, httpPort, httpsPort), nil
}

// proxyHostPort reads the named env var as the host-side port ProxyCompose
// should publish, defaulting to def when unset. It fails loudly rather than
// emitting a broken compose file when the override is set but not a valid
// TCP port number.
func proxyHostPort(env, def string) (string, error) {
	v := os.Getenv(env)
	if v == "" {
		return def, nil
	}
	n, err := strconv.Atoi(v)
	if err != nil || n < 1 || n > 65535 {
		return "", fmt.Errorf("%s=%q is not a valid port number", env, v)
	}
	return v, nil
}
