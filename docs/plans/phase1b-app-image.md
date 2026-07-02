# Spryker Lab — Phase 1b: `lab-app` FrankenPHP Application Image Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Build a lean **Alpine** FrankenPHP application image (`lab-app`) that serves any of Spryker's front controllers (`public/<App>/index.php`) via Caddy's `php_server`, carrying the authoritative PHP extension set, a **real container healthcheck** (an HTTP probe of a served static endpoint, replacing the baked `:2019` check that reaps the container in ~6s), and a runtime **Xdebug on/off toggle** (`LAB_XDEBUG=on|off`, debug host auto-detected). Independently testable: the image builds; it serves the Yves front controller far enough to reach Spryker's application bootstrap (a Spryker/Symfony exception at session init, as Spike B proved); the healthcheck reports `healthy`; and Xdebug reports enabled/disabled per the env toggle.

**Architecture:** A single Dockerfile (`images/app/Dockerfile.alpine`) building `dunglas/frankenphp:1-php8.4-alpine` with the authoritative extension set baked in (Spike A set: `pdo_pgsql pgsql pdo_mysql mysqli intl gd bcmath gmp redis amqp opcache sockets pcntl zip mbstring readline yaml uuid sodium curl ftp grpc` + `xdebug opentelemetry`). Spryker's code is **not** baked in — it is bind-mounted read-only at `/app` at run time (the code mount, exactly as Spike B ran it). The image ships:

- a **templated Caddyfile** at `/etc/frankenphp/Caddyfile` (this image's baked `CMD` loads that exact path — mounting elsewhere is silently ignored) whose `root` is driven by the `LAB_ENTRYPOINT` env, so **one image serves all entry-points**: one FrankenPHP *process* (= one container) per entry-point, each with `LAB_ENTRYPOINT=<App>` pointing at `public/<App>`;
- a small **entrypoint script** that (a) toggles Xdebug on/off from `LAB_XDEBUG` before exec'ing FrankenPHP, and (b) renders the Caddyfile root from `LAB_ENTRYPOINT`;
- a **health endpoint** (`/lab-health` served by a baked static file) that returns 200 without touching any datastore, so the healthcheck reflects "FrankenPHP is serving" independent of whether the seeded stack is up.

The container is run with the baked healthcheck **replaced** by a real `HEALTHCHECK` defined in the image, and Xdebug's debug host auto-detected to `host.docker.internal`. Datastores are **not** required for this slice's tests — the success signal for "app executed" is a Spryker-specific session-bootstrap exception (Redis/`SessionRedis` stack trace), asserted specifically, never a broad grep.

**Tech Stack:** Docker (BuildKit), `dunglas/frankenphp:1-php8.4-alpine`, `mlocati/install-php-extensions` (ships in the FrankenPHP image), Caddy (bundled in FrankenPHP) `php_server`, POSIX `sh` entrypoint. No Go changes in this slice (the 1a generator emits the env contract this image consumes; wiring the generator to emit an `app` compose service is Phase 1c).

**Design spec:** `docs/design.md`
**Phase-0 decisions:** `docs/phase0-decision.md`
**Spike evidence:** `FINDINGS.md` (Spike A ext set + healthcheck/TLS gotchas; Spike B front-controller proof + `/etc/frankenphp/Caddyfile` gotcha)
**Predecessor plan (format + interfaces consumed):** `docs/plans/phase1a-generator-core.md`
**Real topology (read-only reference):** `~/www/suite/deploy.dev.yml` (`groups.EU.applications.*.application` / `.endpoints.*.entry-point` → `public/<App>/index.php`)

## Post-review amendments (2026-07-02) — binding; override conflicting text below

1. **Canonical image ref is `spryker-lab/app:local`** (the plans/README contract),
   not `lab-app:alpine`. Build and tag as `spryker-lab/app:local`; wherever this
   plan's commands say `lab-app:alpine`, substitute the canonical ref. The 1c
   `generate.AppImage` const is the single definition; 1e must not redeclare it.
2. **No Node/Yarn in this image — by decision, not omission.** Frontend assets
   are built by a separate one-shot `node:24` builder service (`lab assets`,
   plan 1f). Do not add node here "while we're at it"; lean stays lean.
3. **opcache dev defaults are explicit.** Add to the image's PHP ini (Task 1
   layer or a `rootfs/` ini file): `opcache.validate_timestamps=1` and
   `opcache.revalidate_freq=0`. The code mount is bind-mounted and actively
   edited (incl. regenerated `src/Generated`); serving stale generated code from
   an invisible cache is a known wrong-root-cause generator on the DockerSDK
   stack. The 1e codegen-freshness feature *depends* on this setting.
4. **Xdebug toggle is `XDEBUG_MODE`-based.** The entrypoint maps `LAB_XDEBUG=on`
   → `XDEBUG_MODE=debug` (+ `XDEBUG_TRIGGER` support and
   `xdebug.client_host=<auto-detected>`), `off` → `XDEBUG_MODE=off`. Document in
   the Task-6 interface README that CLI invocations get per-exec Xdebug via
   `lab exec --xdebug` (1e) using the same env, independent of the web toggle.
5. **Acceptance steps must be falsifiable.** Task 1 Steps 4–5 are amended inline
   below: the opcache check has one authoritative fallback assertion (hard fail
   otherwise), and the xdebug default-state check FAILS when a mode was
   auto-enabled instead of shrugging it off to Task 2.
6. **Task 6 interface README must state** the entry-point→`public/<Dir>` mapping
   as *provisional pending the 1c suite grep* (plans/README open item), not as
   fact.

## Global Constraints

- Open-source components only.
- Base image is **Alpine** FrankenPHP, pinned: `dunglas/frankenphp:1-php8.4-alpine`. (Debian is a matrix variant, out of scope for this slice.)
- **Two Valkey instances** (session + key-value store) and a **LavinMQ** broker are the stack contract; this slice does not start them but the env vars the entrypoint documents must not collapse session and key-value hosts.
- No Jira keys or ticket numbers in source or comments.
- All paths in files are **repo-relative** or clearly host-absolute; never hard-code another engineer's home path in a committed file (test *commands* may use `$HOME`/`~`).
- **Pin images** by exact tag (the base above; the mariadb/valkey/opensearch/lavinmq/mailpit sidecars are Phase 1a/1c's concern, not baked here).
- Work only in `~/www/spryker-lab`. Never write into `~/www/suite`; the suite is **bind-mounted read-only** (`:ro`) into the container and read read-only from the host. Never modify it.
- The image's baked `CMD` reads its Caddyfile from **`/etc/frankenphp/Caddyfile`** — the plan COPYs the template there. Do NOT use `/etc/caddy/Caddyfile` (silently ignored on this image; caused the Spike B false-negative).
- The baked FrankenPHP healthcheck probes `:2019` and reaps the container in ~6s → this slice defines a **real** `HEALTHCHECK` in the image; run-side tests never rely on `--no-healthcheck` for the healthcheck assertion (that flag was only a spike harness workaround).
- The "app executed" success signal (no datastores up) is a **Spryker-specific** session-bootstrap exception (`RedisException` / `SessionRedis` / `PhpredisAdapterFactory` in the container log, or the "Spryker Yves" / "FAIL WHALE" error body). Never pass on a bare Caddy page, empty body, or generic PHP/Go SAPI fatal.

## Execution note for the implementer

**Docker `build` and long serve/verify steps can exceed a stream watchdog's window when delegated to a sub-agent (a >600s silent step gets killed).** So: run every `docker build`, `docker run`, and multi-second `curl`/health-wait loop **in the FOREGROUND from the controller session** (or explicitly backgrounded via the harness), NOT inside a spawned sub-agent. Keep each command bounded — the wait loops below cap their own iterations and `sleep`, and the image build is a single bounded layer set. If a build is slow on first run (extension compilation), it is expected to be a few minutes once; the cached rebuild is seconds.

---

### Task 1: `lab-app` image skeleton — Dockerfile + authoritative ext set, builds green

**Files:**
- Create: `~/www/spryker-lab/images/app/Dockerfile.alpine`
- Create: `~/www/spryker-lab/images/app/.dockerignore`

**Interfaces:**
- Consumes: nothing (Spike A's proven Alpine ext set).
- Produces: a buildable image tagged `lab-app:alpine`. No entrypoint/healthcheck/Caddyfile customization yet (added in Tasks 2–4) — this task only proves the base + authoritative extension set builds on Alpine, matching Spike A. This is the image name/tag later slices (1c compose service) consume.

- [ ] **Step 1: Create `.dockerignore`** — `~/www/spryker-lab/images/app/.dockerignore`

Nothing from the build context should ship into the image (the suite code is bind-mounted at run time, not COPYed). Keep the context empty except the files we explicitly COPY.

```
*
!Dockerfile.alpine
!rootfs/
```

(`rootfs/` is created in Tasks 2–4; declaring it now keeps the ignore file stable.)

- [ ] **Step 2: Write `images/app/Dockerfile.alpine`** (build-only stage first; entrypoint/health/Caddyfile land in later tasks)

```dockerfile
# Spryker Lab application image — lean Alpine FrankenPHP serving Spryker front
# controllers (public/<App>/index.php) via Caddy php_server.
#
# Spryker CODE IS NOT BAKED IN. The suite is bind-mounted read-only at /app at
# run time (see the compose/run wiring). This image carries only the runtime:
# the FrankenPHP/Caddy binary plus the authoritative PHP extension set.
FROM dunglas/frankenphp:1-php8.4-alpine

# Authoritative extension set, proven by `composer check-platform-reqs --no-dev
# --lock` against the real suite lock in Spike A. grpc + ftp are required beyond
# the obvious set; every extension below compiles on the musl/Alpine base.
RUN install-php-extensions \
    pdo_pgsql pgsql pdo_mysql mysqli intl gd bcmath gmp redis amqp \
    opcache sockets pcntl zip mbstring readline yaml uuid sodium curl \
    ftp grpc

# Dev/observability extensions compiled IN but left disabled by default. Xdebug
# is toggled at run time by the entrypoint (Task 2); opentelemetry is present
# for later use. Installed in a separate layer so their availability is explicit.
RUN install-php-extensions xdebug opentelemetry

# Front controllers live under /app/public/<App>; the code mount provides them.
WORKDIR /app
```

- [ ] **Step 3: Build the image (FOREGROUND — see Execution note)**

Run:
```bash
cd ~/www/spryker-lab/images/app
docker build -t lab-app:alpine -f Dockerfile.alpine .
```
Expected: build completes; final line `naming to docker.io/library/lab-app:alpine` (or `writing image … done`). First build compiles extensions (a few minutes); subsequent builds are cached.

- [ ] **Step 4: Assert the authoritative extension set is present**

Run:
```bash
docker run --rm lab-app:alpine php -m | tr 'A-Z' 'a-z' | sort > /tmp/lab-app-mods.txt
for e in pdo_pgsql pgsql pdo_mysql mysqli intl gd bcmath gmp redis amqp \
         opcache sockets pcntl zip mbstring readline yaml uuid sodium curl \
         ftp grpc xdebug opentelemetry; do
  grep -qx "$e" /tmp/lab-app-mods.txt && echo "ok $e" || { echo "MISSING $e"; exit 1; }
done
echo "EXT_SET_OK"
```
Expected: an `ok <ext>` line for each extension, then `EXT_SET_OK`. `php -m` lists Zend extensions (Xdebug, OPcache) too; `opcache` prints as `Zend OPcache` under a separate header, but also appears lowercased as `opcache` in the module list. **Amended (falsifiable):** if the `opcache` line reports MISSING, the one authoritative fallback is `docker run --rm lab-app:alpine php -r 'exit(extension_loaded("Zend OPcache") ? 0 : 1);'` — exit 0 satisfies the check, exit 1 means opcache is genuinely absent and this step **fails** (fix the Dockerfile; do not proceed).

- [ ] **Step 5: Assert Xdebug and OpenTelemetry are compiled in but OFF by default**

Run:
```bash
docker run --rm lab-app:alpine php -r 'echo function_exists("xdebug_info") ? "xdebug_loaded\n" : "xdebug_absent\n";'
docker run --rm lab-app:alpine php -r 'var_dump(ini_get("xdebug.mode"));'
```
Expected: `xdebug_absent` on the first (Xdebug is installed but `xdebug.mode` defaults to `off`, so the debug functions are not registered), and the second prints `string(3) "off"` or `string(0) ""`. **Amended (falsifiable):** any other result — e.g. `xdebug_loaded`, or a non-`off` mode because `install-php-extensions` auto-enabled one — **fails this step**. Fix it in the Dockerfile layer (set `xdebug.mode=off` in the ini it ships) rather than leaning on Task 2's entrypoint override: the toggle needs a known-off baseline to be testable.

- [ ] **Step 6: Commit**

```bash
cd ~/www/spryker-lab
git add images/app/Dockerfile.alpine images/app/.dockerignore
git commit -q -m "Phase 1b Task 1: lab-app Alpine FrankenPHP image with authoritative ext set"
```

---

### Task 2: entrypoint — Xdebug on/off toggle + debug host auto-detect

**Files:**
- Create: `~/www/spryker-lab/images/app/rootfs/usr/local/bin/lab-entrypoint.sh`
- Create: `~/www/spryker-lab/images/app/rootfs/usr/local/etc/php/conf.d/zz-lab-xdebug.ini`
- Modify: `~/www/spryker-lab/images/app/Dockerfile.alpine`

**Interfaces:**
- Consumes: env var `LAB_XDEBUG` (`on`|`off`, default `off`); optional `LAB_XDEBUG_CLIENT_HOST` (default auto-detect `host.docker.internal`); optional `LAB_XDEBUG_CLIENT_PORT` (default `9003`).
- Produces: a container entrypoint that, before exec'ing the container's command, writes the Xdebug enable/disable state into `/usr/local/etc/php/conf.d/zz-lab-xdebug.ini` (a mutable copy) and then `exec "$@"`. This is the env-var contract for the Xdebug toggle that 1c documents to users (`lab xdebug on/off` maps to `LAB_XDEBUG`).

- [ ] **Step 1: Write the base Xdebug ini** — `images/app/rootfs/usr/local/etc/php/conf.d/zz-lab-xdebug.ini`

Baked default is OFF (Global Constraint: Xdebug compiled-but-off). The entrypoint rewrites this file at start from `LAB_XDEBUG`. The `zz-` prefix makes it load last, so it wins over any mode `install-php-extensions` set.

```ini
; Managed by lab-entrypoint.sh from the LAB_XDEBUG env var. Default: off.
zend_extension=xdebug
xdebug.mode=off
```

- [ ] **Step 2: Write the entrypoint** — `images/app/rootfs/usr/local/bin/lab-entrypoint.sh`

```sh
#!/bin/sh
# Spryker Lab app-image entrypoint.
#   1. Toggles Xdebug from LAB_XDEBUG (on|off) into a php conf.d ini.
#   2. Auto-detects the debug client host (host.docker.internal on macOS/Win;
#      falls back to the default gateway on plain Linux) unless overridden.
#   3. Renders the Caddyfile document root from LAB_ENTRYPOINT (Task 3).
#   4. exec's the container command (FrankenPHP) as PID 1.
set -eu

XDEBUG_INI=/usr/local/etc/php/conf.d/zz-lab-xdebug.ini
LAB_XDEBUG="${LAB_XDEBUG:-off}"
LAB_XDEBUG_CLIENT_PORT="${LAB_XDEBUG_CLIENT_PORT:-9003}"

# Debug host: explicit override wins; else host.docker.internal (Docker Desktop /
# OrbStack resolve it); on plain Linux where it may be unresolved, fall back to
# the container's default gateway so a Linux dev/CI box still reaches the IDE.
if [ -n "${LAB_XDEBUG_CLIENT_HOST:-}" ]; then
    xdebug_host="$LAB_XDEBUG_CLIENT_HOST"
elif getent hosts host.docker.internal >/dev/null 2>&1; then
    xdebug_host="host.docker.internal"
else
    xdebug_host="$(ip route 2>/dev/null | awk '/^default/ {print $3; exit}')"
    [ -n "$xdebug_host" ] || xdebug_host="host.docker.internal"
fi

case "$LAB_XDEBUG" in
    on|On|ON|1|true)
        cat > "$XDEBUG_INI" <<EOF
; Managed by lab-entrypoint.sh (LAB_XDEBUG=on).
zend_extension=xdebug
xdebug.mode=debug,develop
xdebug.start_with_request=yes
xdebug.discover_client_host=false
xdebug.client_host=${xdebug_host}
xdebug.client_port=${LAB_XDEBUG_CLIENT_PORT}
EOF
        echo "lab-entrypoint: Xdebug ON -> ${xdebug_host}:${LAB_XDEBUG_CLIENT_PORT}" >&2
        ;;
    *)
        cat > "$XDEBUG_INI" <<EOF
; Managed by lab-entrypoint.sh (LAB_XDEBUG=off).
zend_extension=xdebug
xdebug.mode=off
EOF
        echo "lab-entrypoint: Xdebug OFF" >&2
        ;;
esac

# Task 3 inserts Caddyfile root rendering here.

exec "$@"
```

- [ ] **Step 3: Wire the entrypoint into the Dockerfile** — append to `images/app/Dockerfile.alpine` (after the `WORKDIR /app` line)

```dockerfile
# Baked-in rootfs: entrypoint + default (off) Xdebug ini.
COPY rootfs/ /
RUN chmod +x /usr/local/bin/lab-entrypoint.sh

# Run through our entrypoint (toggles Xdebug, renders Caddyfile root), then hand
# off to the image's own default CMD (FrankenPHP with /etc/frankenphp/Caddyfile).
ENTRYPOINT ["/usr/local/bin/lab-entrypoint.sh"]
```

Note: we set only `ENTRYPOINT`, not `CMD`. The base FrankenPHP image already defines the `CMD` that launches FrankenPHP against `/etc/frankenphp/Caddyfile`; leaving `CMD` inherited means `exec "$@"` in the entrypoint runs that baked command. Verify the inherited CMD survives in Step 5.

- [ ] **Step 4: Rebuild (FOREGROUND)**

Run:
```bash
cd ~/www/spryker-lab/images/app
docker build -t lab-app:alpine -f Dockerfile.alpine .
```
Expected: build completes green (cached ext layers reused).

- [ ] **Step 5: Assert the toggle — Xdebug OFF (default) then ON**

Run:
```bash
echo "== default (no LAB_XDEBUG) =="
docker run --rm lab-app:alpine php -i | grep -E '^xdebug.mode' | head -1

echo "== LAB_XDEBUG=off =="
docker run --rm -e LAB_XDEBUG=off lab-app:alpine php -i | grep -E '^xdebug.mode' | head -1

echo "== LAB_XDEBUG=on =="
docker run --rm -e LAB_XDEBUG=on lab-app:alpine php -i | grep -E '^xdebug.mode|^xdebug.client_host' | head -2
```
Expected:
- default and `off` runs → `xdebug.mode => off => off`
- `on` run → `xdebug.mode => debug,develop => debug,develop` and `xdebug.client_host => host.docker.internal => host.docker.internal`.

This runs `php -i` **through the entrypoint** (the entrypoint's `exec "$@"` runs `php -i` because we pass it as the command), so the ini rewrite is exercised. Confirm the `on` case flips the mode and the `off`/default cases keep it `off`.

- [ ] **Step 6: Assert debug-host override is honored**

Run:
```bash
docker run --rm -e LAB_XDEBUG=on -e LAB_XDEBUG_CLIENT_HOST=10.1.2.3 -e LAB_XDEBUG_CLIENT_PORT=9010 \
  lab-app:alpine php -i | grep -E '^xdebug.client_host|^xdebug.client_port'
```
Expected: `xdebug.client_host => 10.1.2.3 => 10.1.2.3` and `xdebug.client_port => 9010 => 9010`.

- [ ] **Step 7: Commit**

```bash
cd ~/www/spryker-lab
git add images/app/Dockerfile.alpine images/app/rootfs/usr/local/bin/lab-entrypoint.sh images/app/rootfs/usr/local/etc/php/conf.d/zz-lab-xdebug.ini
git commit -q -m "Phase 1b Task 2: entrypoint Xdebug on/off toggle + debug-host auto-detect"
```

---

### Task 3: templated Caddyfile — one image, entry-point selected by `LAB_ENTRYPOINT`

**Files:**
- Create: `~/www/spryker-lab/images/app/rootfs/etc/frankenphp/Caddyfile.tmpl`
- Create: `~/www/spryker-lab/images/app/rootfs/usr/local/bin/lab-render-caddyfile.sh`
- Create: `~/www/spryker-lab/images/app/rootfs/app-health/lab-health` (static health body)
- Modify: `~/www/spryker-lab/images/app/rootfs/usr/local/bin/lab-entrypoint.sh`
- Modify: `~/www/spryker-lab/images/app/Dockerfile.alpine`

**Interfaces:**
- Consumes: env var `LAB_ENTRYPOINT` (an `<App>` directory name under `public/`, e.g. `Yves`, `Backoffice`, `Glue`, `GlueStorefront`, `GlueBackend`, `MerchantPortal`, `BackendApi`, `BackendGateway`; default `Yves`). Maps 1:1 to a `deploy.dev.yml` `application`/`entry-point` (e.g. group `yves_eu` → `Yves`; group `backend_api_eu` `application: zed` `entry-point: BackendApi` → `BackendApi`). Optional `LAB_HTTP_PORT` (default `80`).
- Produces: the rendered `/etc/frankenphp/Caddyfile` whose `root` is `/app/public/<LAB_ENTRYPOINT>`, plus a `/lab-health` route that returns HTTP 200 from a baked static file **without** hitting PHP or any datastore. This is how **multiple entry-points map to one image**: run N containers off `lab-app:alpine`, each with a distinct `LAB_ENTRYPOINT`, all sharing the read-only code mount. Documented here for the Phase 1c compose generator to consume.

- [ ] **Step 1: Write the Caddyfile template** — `images/app/rootfs/etc/frankenphp/Caddyfile.tmpl`

`__LAB_*__` tokens are substituted by the render script (POSIX-safe, no Caddy env-var edge cases). `auto_https off` keeps HTTP-only inside the container; TLS termination is the shared front-proxy's job (Phase 1c/Phase 2) — Spike A/B recorded FrankenPHP's default HTTP→:443 redirect, which we disable here so the app process serves plain HTTP on its internal port.

```
{
	auto_https off
	frankenphp
}

:__LAB_HTTP_PORT__ {
	# Real healthcheck target: static 200, no PHP, no datastore. The container
	# HEALTHCHECK curls this, so health reflects "FrankenPHP is serving" and does
	# not depend on the seeded stack being up.
	handle /lab-health {
		root * /app-health
		rewrite * /lab-health
		file_server
		header Content-Type text/plain
	}

	# Spryker front controller for the selected entry-point.
	handle {
		root * /app/public/__LAB_ENTRYPOINT__
		php_server
	}
}
```

- [ ] **Step 2: Write the static health body** — `images/app/rootfs/app-health/lab-health`

```
lab-app healthy
```

- [ ] **Step 3: Write the render script** — `images/app/rootfs/usr/local/bin/lab-render-caddyfile.sh`

```sh
#!/bin/sh
# Renders /etc/frankenphp/Caddyfile from the template, selecting the front
# controller document root by LAB_ENTRYPOINT. Called by lab-entrypoint.sh.
set -eu

TMPL=/etc/frankenphp/Caddyfile.tmpl
OUT=/etc/frankenphp/Caddyfile
LAB_ENTRYPOINT="${LAB_ENTRYPOINT:-Yves}"
LAB_HTTP_PORT="${LAB_HTTP_PORT:-80}"

# Guard against a value that would escape the path (defense-in-depth; the
# generator only ever emits known <App> names).
case "$LAB_ENTRYPOINT" in
    */*|"") echo "lab-render-caddyfile: invalid LAB_ENTRYPOINT='$LAB_ENTRYPOINT'" >&2; exit 1 ;;
esac

sed -e "s|__LAB_ENTRYPOINT__|${LAB_ENTRYPOINT}|g" \
    -e "s|__LAB_HTTP_PORT__|${LAB_HTTP_PORT}|g" \
    "$TMPL" > "$OUT"

echo "lab-render-caddyfile: root=/app/public/${LAB_ENTRYPOINT} port=${LAB_HTTP_PORT}" >&2
```

- [ ] **Step 4: Call the render script from the entrypoint** — in `images/app/rootfs/usr/local/bin/lab-entrypoint.sh`, replace the placeholder line

Replace:
```sh
# Task 3 inserts Caddyfile root rendering here.
```
with:
```sh
/usr/local/bin/lab-render-caddyfile.sh
```

- [ ] **Step 5: Bake the new rootfs + make render script executable** — append to `images/app/Dockerfile.alpine`, immediately after the existing `RUN chmod +x /usr/local/bin/lab-entrypoint.sh` line

Change that `RUN` line to also chmod the render script:
```dockerfile
RUN chmod +x /usr/local/bin/lab-entrypoint.sh /usr/local/bin/lab-render-caddyfile.sh
```

(The `COPY rootfs/ /` from Task 2 already ships the template, the health file, and the render script — no new COPY needed. The default CMD still loads `/etc/frankenphp/Caddyfile`, which the entrypoint now writes before exec.)

- [ ] **Step 6: Rebuild (FOREGROUND)**

Run:
```bash
cd ~/www/spryker-lab/images/app
docker build -t lab-app:alpine -f Dockerfile.alpine .
```
Expected: green build.

- [ ] **Step 7: Assert the Caddyfile renders per `LAB_ENTRYPOINT`**

Run (overrides the command to just print the rendered file after the entrypoint writes it):
```bash
echo "== default Yves =="
docker run --rm --entrypoint /bin/sh lab-app:alpine -c '/usr/local/bin/lab-render-caddyfile.sh && cat /etc/frankenphp/Caddyfile'
echo "== Backoffice =="
docker run --rm -e LAB_ENTRYPOINT=Backoffice --entrypoint /bin/sh lab-app:alpine -c '/usr/local/bin/lab-render-caddyfile.sh && cat /etc/frankenphp/Caddyfile'
```
Expected: first shows `root * /app/public/Yves`; second shows `root * /app/public/Backoffice`; both contain the `handle /lab-health` block and `:80`.

- [ ] **Step 8: Commit**

```bash
cd ~/www/spryker-lab
git add images/app/Dockerfile.alpine images/app/rootfs/etc/frankenphp/Caddyfile.tmpl images/app/rootfs/usr/local/bin/lab-render-caddyfile.sh images/app/rootfs/app-health/lab-health images/app/rootfs/usr/local/bin/lab-entrypoint.sh
git commit -q -m "Phase 1b Task 3: templated Caddyfile, entry-point selected by LAB_ENTRYPOINT"
```

---

### Task 4: real container healthcheck (replaces the baked `:2019` reaper)

**Files:**
- Modify: `~/www/spryker-lab/images/app/Dockerfile.alpine`

**Interfaces:**
- Consumes: the `/lab-health` route from Task 3 and `LAB_HTTP_PORT` (default `80`).
- Produces: a baked `HEALTHCHECK` that curls `http://127.0.0.1:${LAB_HTTP_PORT}/lab-health` and reports `healthy` once FrankenPHP is serving — replacing the base image's `:2019` check that reaps the container in ~6s. This is the health contract 1c's compose file relies on (`depends_on: condition: service_healthy`).

- [ ] **Step 1: Add the HEALTHCHECK to the Dockerfile** — append to `images/app/Dockerfile.alpine` (after the `ENTRYPOINT` line)

`curl` ships in the base FrankenPHP image (and `ext-curl` is installed); the probe hits the static `/lab-health` route so health does not depend on any datastore. `start-period` gives FrankenPHP a moment to bind before failures count.

```dockerfile
# Real healthcheck: HTTP-probe the served static /lab-health route. Replaces the
# base image's :2019 admin-endpoint check, which reaps the container in ~6s on
# hosts where :2019 isn't reachable (Spike A/B finding). Uses LAB_HTTP_PORT so it
# tracks the port the Caddyfile is rendered on.
HEALTHCHECK --interval=10s --timeout=3s --start-period=15s --retries=6 \
    CMD curl -fsS "http://127.0.0.1:${LAB_HTTP_PORT:-80}/lab-health" >/dev/null || exit 1
```

- [ ] **Step 2: Rebuild (FOREGROUND)**

Run:
```bash
cd ~/www/spryker-lab/images/app
docker build -t lab-app:alpine -f Dockerfile.alpine .
```
Expected: green build.

- [ ] **Step 3: Confirm the baked healthcheck is ours, not the base `:2019` one**

Run:
```bash
docker image inspect lab-app:alpine --format '{{json .Config.Healthcheck.Test}}'
```
Expected: a JSON array containing `curl -fsS "http://127.0.0.1:${LAB_HTTP_PORT:-80}/lab-health"` — NOT a `:2019` probe.

- [ ] **Step 4: Run WITHOUT the code mount and confirm it goes `healthy`**

The health route is static and needs no code mount, so this isolates the healthcheck from Spryker. (No `--no-healthcheck` here — the whole point is the baked check now works.)

Run (FOREGROUND; bounded wait loop):
```bash
docker rm -f lab-health-probe >/dev/null 2>&1 || true
docker run -d --name lab-health-probe -p 8090:80 lab-app:alpine >/dev/null
for i in $(seq 1 20); do
  status="$(docker inspect --format '{{.State.Health.Status}}' lab-health-probe 2>/dev/null || echo none)"
  echo "t=${i} health=${status}"
  [ "$status" = "healthy" ] && break
  sleep 2
done
curl -fsS http://localhost:8090/lab-health; echo
docker rm -f lab-health-probe >/dev/null
[ "$status" = "healthy" ] && echo "HEALTHCHECK_OK" || { echo "HEALTHCHECK_FAIL"; exit 1; }
```
Expected: status transitions `starting` → `healthy` within ~15–30s; the curl prints `lab-app healthy`; final line `HEALTHCHECK_OK`.

- [ ] **Step 5: Commit**

```bash
cd ~/www/spryker-lab
git add images/app/Dockerfile.alpine
git commit -q -m "Phase 1b Task 4: real HTTP healthcheck replacing baked :2019 reaper"
```

---

### Task 5: end-to-end — serve the real Yves front controller to Spryker bootstrap

**Files:**
- Create: `~/www/spryker-lab/images/app/verify-frontcontroller.sh`

**Interfaces:**
- Consumes: `lab-app:alpine` (Tasks 1–4), the read-only suite code mount, and the env contract the entrypoint expects: `APPLICATION_ENV`, `APPLICATION_STORE`, `APPLICATION_CODE_BUCKET`, `LAB_ENTRYPOINT`, `LAB_XDEBUG`, plus the `LAB_*` connection vars 1a emits (unused here because no datastores run — their absence is exactly what produces the success signal).
- Produces: a repeatable verification that reproduces Spike B's proof against the finished image: FrankenPHP serves `public/Yves/index.php` far enough to reach Spryker's session bootstrap and fail on the intentionally-absent Redis. This is the "app executed" behavioral gate for the slice.

- [ ] **Step 1: Write the verification script** — `images/app/verify-frontcontroller.sh`

This mirrors the Spike B harness (`spikes/front-controller/verify.sh`) but runs the finished `lab-app:alpine` with `LAB_ENTRYPOINT=Yves` and the code bind-mounted `:ro`. It asserts a **Spryker-specific** signature (body "Spryker Yves"/"FAIL WHALE" OR log `RedisException`/`SessionRedis`/`PhpredisAdapterFactory`) and fails otherwise — never passing on a bare Caddy page, empty body, or generic fatal.

```sh
#!/bin/sh
# Prove lab-app:alpine serves the real Spryker Yves front controller to app
# bootstrap. No datastores: the success signal is a Spryker session-bootstrap
# exception (Redis absent), asserted Spryker-specifically. Read the suite mount
# READ-ONLY. Run from the controller session (FOREGROUND) — see the plan's
# Execution note.
set -eu
SUITE="${SUITE_DIR:-$HOME/www/suite}"
NAME=lab-frontctl
PORT=8091

docker rm -f "$NAME" >/dev/null 2>&1 || true
docker run -d --name "$NAME" -p "${PORT}:80" \
  -v "${SUITE}:/app:ro" \
  -e APPLICATION_ENV=docker.dev \
  -e APPLICATION_STORE=DE \
  -e APPLICATION_CODE_BUCKET=DE \
  -e LAB_ENTRYPOINT=Yves \
  -e LAB_XDEBUG=off \
  lab-app:alpine >/dev/null

# Bounded wait for the front controller to answer (any HTTP code = serving).
for i in $(seq 1 30); do
  curl -s -o /dev/null -w '%{http_code}' "http://localhost:${PORT}/" 2>/dev/null | grep -qE '^[0-9]{3}$' && break
  sleep 1
done

body="$(curl -s "http://localhost:${PORT}/" || true)"
logs="$(docker logs "$NAME" 2>&1 | tail -100)"
echo "----- response head -----"; printf '%s\n' "$body" | head -40; echo "-------------------------"
echo "----- app log tail -----";  printf '%s\n' "$logs" | tail -40; echo "-------------------------"

docker rm -f "$NAME" >/dev/null

# PASS only on a Spryker-SPECIFIC signature.
if printf '%s' "$body" | grep -qiE 'Spryker Yves|FAIL WHALE' \
   || printf '%s' "$logs" | grep -qE 'RedisException|SessionRedis|PhpredisAdapterFactory'; then
  echo "FRONTCTL_OK (Spryker Yves executed under lab-app:alpine)"
else
  echo "FRONTCTL_FAIL — no Spryker app signature (see dumps above)" >&2
  exit 1
fi
```

- [ ] **Step 2: Make it executable**

```bash
chmod +x ~/www/spryker-lab/images/app/verify-frontcontroller.sh
```

- [ ] **Step 3: Run the front-controller verification (FOREGROUND)**

Run:
```bash
cd ~/www/spryker-lab/images/app
./verify-frontcontroller.sh
```
Expected: the response-head dump shows Spryker's Yves error page ("Spryker Yves - Error" / FAIL WHALE) and/or the log tail shows the Monolog `YVES` CRITICAL stack trace `RedisException … PhpredisAdapterFactory … SessionRedis … session bootstrap`; final line `FRONTCTL_OK`. If it prints a bare Caddy welcome or a 404-only body, re-check that the Caddyfile rendered to `/etc/frankenphp/Caddyfile` with `root * /app/public/Yves` (Task 3) — a wrong path is the Spike B false-negative, not a Spryker incompatibility.

- [ ] **Step 4: Confirm the healthcheck is healthy on the SAME running container (health + app together)**

This proves the real healthcheck (Task 4) stays green while the app is actually serving (and failing on Redis, as expected without datastores). Run FOREGROUND:
```bash
SUITE="${SUITE_DIR:-$HOME/www/suite}"
docker rm -f lab-e2e >/dev/null 2>&1 || true
docker run -d --name lab-e2e -p 8092:80 -v "${SUITE}:/app:ro" \
  -e APPLICATION_ENV=docker.dev -e APPLICATION_STORE=DE -e APPLICATION_CODE_BUCKET=DE \
  -e LAB_ENTRYPOINT=Yves -e LAB_XDEBUG=off lab-app:alpine >/dev/null
for i in $(seq 1 20); do
  status="$(docker inspect --format '{{.State.Health.Status}}' lab-e2e 2>/dev/null || echo none)"
  echo "t=${i} health=${status}"; [ "$status" = "healthy" ] && break; sleep 2
done
docker rm -f lab-e2e >/dev/null
[ "$status" = "healthy" ] && echo "E2E_HEALTH_OK" || { echo "E2E_HEALTH_FAIL"; exit 1; }
```
Expected: `healthy` within ~30s, then `E2E_HEALTH_OK` — the health route stays 200 even though the app itself errors on the absent Redis (health is decoupled from datastore state, by design).

- [ ] **Step 5: Commit**

```bash
cd ~/www/spryker-lab
git add images/app/verify-frontcontroller.sh
git commit -q -m "Phase 1b Task 5: end-to-end Yves front-controller + healthcheck verification"
```

---

### Task 6: interface doc for Phase 1c (image name/tag, Caddyfile layout, env contract, multi-entry-point mapping)

**Files:**
- Create: `~/www/spryker-lab/images/app/README.md`

**Interfaces:**
- Consumes: everything produced in Tasks 1–5.
- Produces: the written contract Phase 1c's compose generator consumes — the image name/tag, how an entry-point is added, the env vars the entrypoint expects, and how multiple entry-points map to one image. This is documentation, not code; it exists so 1c does not re-derive the interface from the Dockerfile.

- [ ] **Step 1: Write `images/app/README.md`**

```markdown
# `lab-app` — Spryker Lab FrankenPHP application image

Lean Alpine FrankenPHP image serving Spryker front controllers via Caddy
`php_server`. Spryker code is **not** baked in — the suite is bind-mounted
read-only at `/app`.

## Image name / tag
- Build: `docker build -t lab-app:alpine -f Dockerfile.alpine .` (from `images/app/`)
- Base: `dunglas/frankenphp:1-php8.4-alpine` (pinned)

## Caddyfile layout (how an entry-point is added)
- The container renders `/etc/frankenphp/Caddyfile` at start from
  `rootfs/etc/frankenphp/Caddyfile.tmpl` (this image's baked CMD loads exactly
  `/etc/frankenphp/Caddyfile` — mounting elsewhere is silently ignored).
- The document root is `/app/public/<LAB_ENTRYPOINT>`; adding a new entry-point
  = running another container with a different `LAB_ENTRYPOINT`. No image rebuild.
- A `/lab-health` route serves a static 200 (no PHP, no datastore) for the
  healthcheck.

## Env vars the entrypoint expects
| Var | Default | Meaning |
|-----|---------|---------|
| `LAB_ENTRYPOINT` | `Yves` | `<App>` dir under `public/` — one of `Yves`, `Backoffice`, `MerchantPortal`, `Glue`, `GlueStorefront`, `GlueBackend`, `BackendApi`, `BackendGateway`. |
| `LAB_HTTP_PORT` | `80` | Internal HTTP port the app process serves + the healthcheck probes. |
| `LAB_XDEBUG` | `off` | `on`/`off` — toggles Xdebug at start (no rebuild). |
| `LAB_XDEBUG_CLIENT_HOST` | auto (`host.docker.internal`, else default gateway) | IDE debug host. |
| `LAB_XDEBUG_CLIENT_PORT` | `9003` | IDE debug port. |
| `APPLICATION_ENV` | (required) | e.g. `docker.dev`. |
| `APPLICATION_STORE` | (required) | e.g. `DE`. |
| `APPLICATION_CODE_BUCKET` | (required) | e.g. `DE`. |
| `LAB_*` connection vars | (from 1a `env/app.env`) | DB/session/kv/broker/search/mail hosts+ports; consumed by Spryker once datastores run (Phase 1c). |

## Multiple entry-points → one image
`deploy.dev.yml` `groups.EU.applications.*` maps to entry-points:
`yves_eu`→`Yves`, `backoffice_eu`→`Backoffice`, `merchant_portal_eu`→`MerchantPortal`,
`glue_eu`→`Glue`, `glue_storefront_eu`→`GlueStorefront`, `glue_backend_eu`→`GlueBackend`,
`backend_gateway_eu`→`BackendGateway`, `backend_api_eu` (`application: zed`,
`entry-point: BackendApi`)→`BackendApi`. Phase 1c generates one compose service
per entry-point off this single image, each with its own `LAB_ENTRYPOINT` and the
shared read-only code mount, health-gated on `/lab-health`.

## Real healthcheck
The image bakes `HEALTHCHECK … curl http://127.0.0.1:${LAB_HTTP_PORT}/lab-health`,
replacing the base image's `:2019` check (which reaps the container in ~6s). 1c
compose can rely on `depends_on: condition: service_healthy`.
```

- [ ] **Step 2: Commit**

```bash
cd ~/www/spryker-lab
git add images/app/README.md
git commit -q -m "Phase 1b Task 6: lab-app image interface doc for Phase 1c"
```

---

## Self-Review

**Spec / decision coverage (1b scope):**
- Lean **Alpine** FrankenPHP `lab-app` image with the authoritative Spike-A ext set (incl. `grpc`/`ftp`, xdebug+otel) → Task 1. ✓
- Serves Spryker front controllers via Caddy `php_server` rooted at `public/<App>` → Task 3 (templated Caddyfile at `/etc/frankenphp/Caddyfile`, the Spike-B-mandated path). ✓
- **Real container healthcheck** replacing the baked `:2019` reaper → Task 4 (static `/lab-health` HTTP probe, decoupled from datastores). ✓
- **Xdebug on/off toggle** via `LAB_XDEBUG`, debug host auto-detected (`host.docker.internal`, Linux gateway fallback) → Task 2. ✓
- Independently testable: image builds (Task 1), serves Yves to Spryker session bootstrap (Task 5, Spike-B signature), healthcheck healthy (Tasks 4 & 5 Step 4), Xdebug toggles (Task 2 Steps 5–6). ✓
- Interfaces for 1c: image name/tag, Caddyfile layout / how an entry-point is added, env vars (`APPLICATION_ENV`/`APPLICATION_STORE`/`APPLICATION_CODE_BUCKET`/`LAB_XDEBUG`/`LAB_ENTRYPOINT` + the 1a `LAB_*` connection vars), and multi-entry-point→one-image mapping → Task 6 (+ Task 3 interface block). ✓
- Phase-0 hard facts honored: Alpine base pinned; Caddyfile at `/etc/frankenphp/Caddyfile`; baked healthcheck replaced; Xdebug compiled-in & runtime-toggled; front controllers at `public/<App>/index.php`; success signal is a Spryker-specific session-bootstrap exception, asserted specifically. ✓

**Placeholder scan:** No "TBD/TODO/similar to". Every file has complete contents; every step has an exact command and expected output. The single in-code marker `# Task 3 inserts Caddyfile root rendering here.` (Task 2) is an explicit, later-resolved insertion point (resolved in Task 3 Step 4), not a vague placeholder. The `__LAB_*__` tokens are real template substitution markers consumed by the render script, not plan placeholders.

**Type / name consistency:** Image tag `lab-app:alpine` is identical across Tasks 1–6. `LAB_XDEBUG` / `LAB_XDEBUG_CLIENT_HOST` / `LAB_XDEBUG_CLIENT_PORT` (Task 2) reused verbatim in Tasks 5–6. `LAB_ENTRYPOINT` / `LAB_HTTP_PORT` (Task 3) reused in Tasks 4 (healthcheck port), 5, 6. The Caddyfile path `/etc/frankenphp/Caddyfile` and template `Caddyfile.tmpl` (Task 3) match the render script and the Global Constraint. The health route `/lab-health` and static file `rootfs/app-health/lab-health` (Task 3) match the `HEALTHCHECK` (Task 4) and the E2E assertion (Task 5). The entrypoint `/usr/local/bin/lab-entrypoint.sh` set as `ENTRYPOINT` (Task 2) calls `/usr/local/bin/lab-render-caddyfile.sh` (Task 3) then `exec "$@"` (inherited FrankenPHP CMD). The env contract in Task 6's README exactly matches the vars the entrypoint (Task 2) and verify script (Task 5) consume. Entry-point → `deploy.dev.yml` application mapping in Task 6 matches the real `groups.EU.applications` block. ✓

**Execution-safety scan:** Every `docker build`/`docker run`/health-wait step is flagged FOREGROUND (never delegated to a sub-agent) per the Execution note; every wait loop is bounded (`seq 1 20`/`seq 1 30`) with a capped `sleep`, so no single step can silently exceed the watchdog window. ✓
