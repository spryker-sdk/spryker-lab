package generate

import (
	"fmt"
	"os"
	"sort"
	"strconv"
	"strings"

	"spryker-lab/internal/deploy"
)

// AppImage is the Phase-1b FrankenPHP image serving all entry-points. Pin by
// digest once the image is published.
const AppImage = "spryker-lab/app:local" // canonical (plans/README); amended 2026-07-02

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
const AssetsCommand = "npm ci && npm run yves && npm run zed && npm run mp:build"

// AssetsService is the disposable, one-shot frontend-assets builder (Task
// 4): gated behind the "build" compose profile so a bare `docker compose
// up`/`up --wait` never starts it — only an explicit
// `docker compose --profile build run --rm assets` (lab assets' own CLI, and
// lab up's first-boot trigger when the built-asset marker is missing) does.
// The suite is mounted read-write at /app (unlike the app services' code
// mount, npm here writes node_modules and the built asset output back into
// the suite tree) with working_dir /app so AssetsCommand's relative npm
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
		Image:      NodeImage,
		Command:    []string{"sh", "-c", AssetsCommand},
		Volumes:    []string{"${SUITE_DIR:-../suite}:/app"},
		WorkingDir: "/app",
		Networks:   []string{"default"},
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

// AppServices builds one FrankenPHP app service per endpoint plus one
// long-lived cli service, to be merged into the 1a sidecar compose map
// (Generate(), Task 5). Design: the APPLICATION env is process-global, so
// each entry-point gets its own process (its own service), all from the one
// AppImage, sharing the suite code mount. There is deliberately no service
// named "app" — callers address the per-endpoint services by their slugs
// (AppServiceNames) or the "cli" service.
func AppServices(c *deploy.Config) map[string]composeService {
	shared := sharedEnvMap(c)

	out := map[string]composeService{}
	for _, ep := range c.Endpoints() {
		env := map[string]string{}
		for k, v := range shared {
			env[k] = v
		}
		env["APPLICATION"] = ep.EntryPoint
		// LAB_ENTRYPOINT is the Phase-1b image's own contract var: its baked
		// entrypoint script renders /etc/frankenphp/Caddyfile's document
		// root from it. Set alongside the pre-generated per-app Caddyfile
		// mount (below) as a belt-and-suspenders fallback in case that
		// mount's content and the script's own render ever diverge.
		env["LAB_ENTRYPOINT"] = ep.EntryPoint
		env["SPRYKER_CODE_BUCKET"] = ep.Region
		env["SPRYKER_SERVED_HOST"] = ep.Host
		name := serviceSlug(ep.Host)
		out[name] = composeService{
			Image: AppImage,
			Volumes: []string{
				"${SUITE_DIR:-../suite}:/app",
				"./caddy/" + name + ".Caddyfile:/etc/frankenphp/Caddyfile:ro",
			},
			Environment: env,
			// The generated app secrets (EnsureAppSecrets — customer
			// remember-me, etc.) live only in env/spryker.env, never inlined
			// here; without this every app container's SPRYKER_*_SECRET is
			// empty and Symfony's SignatureHasher 500s ("A non-empty secret
			// is required").
			EnvFile:   []string{"./env/spryker.env"},
			DependsOn: sidecarNames,
			// default + the external lab-shared network the front-proxy
			// routes over (amendment 2); `lab up` creates lab-shared
			// (Task 6). No host ports: the shared proxy reaches every app
			// service on the compose network.
			Networks: []string{"default", "lab-shared"},
			// Explicit healthcheck: every app service must probe the
			// lab-specific endpoint itself rather than inherit the image's
			// baked check (amendment 1).
			Healthcheck: &composeHealth{
				Test:     []string{"CMD", "curl", "-fsS", "http://localhost:80/lab-health"},
				Interval: "5s", Timeout: "3s", Retries: 12,
			},
			Restart: "unless-stopped",
		}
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
	cliEnv["PATH"] = "/app/vendor/bin:/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin"
	// Console codegen like transfer:generate needs unbounded memory; web
	// services keep the image's 512M default (smoke finding, Task 8).
	cliEnv["LAB_PHP_MEMORY_LIMIT"] = "-1"
	out["cli"] = composeService{
		Image:       AppImage,
		Command:     []string{"sleep", "infinity"},
		Volumes:     []string{"${SUITE_DIR:-../suite}:/app"},
		WorkingDir:  "/app",
		Environment: cliEnv,
		// Same generated-secrets contract as the app services: console
		// commands run via `lab exec`/`lab console` need the same
		// SPRYKER_*_SECRET values the containers serving HTTP traffic get.
		EnvFile:   []string{"./env/spryker.env"},
		DependsOn: sidecarNames,
		// The cli service is a console/composer worker, not a routed
		// entry-point: it never joins lab-shared (amendment 4).
		Networks: []string{"default"},
		Restart:  "unless-stopped",
		// cli just sleeps forever — there is no web server inside it for
		// anything to probe. Without this, it inherits AppImage's baked
		// HEALTHCHECK (curl against :80/lab-health), which can never pass
		// here and wedges `docker compose up --wait` forever (smoke
		// finding, Task 8). `test: ["NONE"]` is compose-spec's documented
		// equivalent of `healthcheck: {disable: true}`.
		Healthcheck: &composeHealth{Test: []string{"NONE"}},
	}

	workerEnv := map[string]string{}
	for k, v := range shared {
		workerEnv[k] = v
	}
	out["worker"] = composeService{
		Image:   AppImage,
		Command: []string{"lab-worker"},
		// The generated crontab (Task 3, Crontab()/Generate()) is mounted
		// read-only at the exact path lab-worker's supervisor probes
		// (/etc/lab/crontab) before starting supercronic in the background.
		Volumes: []string{"${SUITE_DIR:-../suite}:/app", "./crontab:/etc/lab/crontab:ro"},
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
		Networks: []string{"default"},
		Restart:  "unless-stopped",
		// Same wedge as cli (Task 8 smoke finding): worker has nothing on :80
		// to probe, so it must not inherit AppImage's baked web healthcheck —
		// that would never go healthy and hang `docker compose up --wait`
		// forever. The worker's liveness is the supervisor loop itself
		// (lab-worker restarts queue:worker:start on exit); there is no HTTP
		// surface or SIGUSR1 reload path to check (see AppServiceNames).
		Healthcheck: &composeHealth{Test: []string{"NONE"}},
	}
	return out
}

// AppServiceNames returns the sorted list of "app-*" compose service names
// AppServices produces, excluding "cli" and "worker". Task 6 uses this to
// address every app container (e.g. to wait for health) without a service
// literally named "app" (amendment 5). Filtering by the "app-" prefix
// (rather than blacklisting non-app names one by one) means any future
// non-HTTP service AppServices grows — like "worker" — is excluded by
// construction: worker has no HTTP endpoint to health-wait on and no
// SIGUSR1 reload path, so it deliberately has no service-slug (per-endpoint
// host-derived) name here; codegen freshness still reaches it because
// lab-worker's supervisor loop restarts the child process against the
// current bind-mounted code on every iteration.
func AppServiceNames(c *deploy.Config) []string {
	svcs := AppServices(c)
	names := make([]string, 0, len(svcs))
	for name := range svcs {
		if !strings.HasPrefix(name, "app-") {
			continue
		}
		names = append(names, name)
	}
	sort.Strings(names)
	return names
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
