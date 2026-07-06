# `spryker-lab/app` — Spryker Lab FrankenPHP application image

Lean Alpine FrankenPHP image serving Spryker front controllers via Caddy
`php_server`. Spryker code is **not** baked in — the suite is bind-mounted
read-only at `/app`.

## Image name / tag
- Build: `docker build -t spryker-lab/app:local -f Dockerfile.alpine .` (from `images/app/`)
- Base: `dunglas/frankenphp:1-php8.4-alpine` (pinned)

## Caddyfile layout (how an entry-point is added)
- The container renders `/etc/frankenphp/Caddyfile` at start from
  `rootfs/etc/frankenphp/Caddyfile.tmpl` (this image's baked CMD loads exactly
  `/etc/frankenphp/Caddyfile` — mounting elsewhere is silently ignored).
- The entrypoint (`/usr/local/bin/lab-entrypoint.sh`) chains to `docker-php-entrypoint`,
  which then executes the restated FrankenPHP CMD: `--config /etc/frankenphp/Caddyfile
  --adapter caddyfile`. This declaration is necessary because setting ENTRYPOINT resets
  the base CMD.
- The document root is `/app/public/<LAB_ENTRYPOINT>`; adding a new entry-point
  = running another container with a different `LAB_ENTRYPOINT`. No image rebuild.
  (Entry-point→`public/<Dir>` name mapping is provisional pending the Phase-1c
  suite bootstrap grep.)
- A `/lab-health` route serves a static 200 (no PHP, no datastore) for the
  healthcheck.

## Env vars the entrypoint expects
| Var | Default | Meaning |
|-----|---------|---------|
| `LAB_ENTRYPOINT` | `Yves` | `<App>` dir under `public/` — one of `Yves`, `Backoffice`, `MerchantPortal`, `Glue`, `GlueStorefront`, `GlueBackend`, `BackendApi`, `BackendGateway`. Value is allowlist-guarded (`[A-Za-z0-9_]+`); any other value fails container start. |
| `LAB_HTTP_PORT` | `80` | Internal HTTP port (numeric) the app process serves + the healthcheck probes. |
| `LAB_XDEBUG` | `off` | `on`/`off` — toggles Xdebug at start (no rebuild). Xdebug ships loaded-but-mode-off via `zz-lab-xdebug.ini`; `LAB_XDEBUG=on` writes `xdebug.mode=debug`. |
| `LAB_XDEBUG_CLIENT_HOST` | auto (`host.docker.internal`, else default gateway) | IDE debug host. |
| `LAB_XDEBUG_CLIENT_PORT` | `9003` | IDE debug port. |
| `LAB_PHP_MEMORY_LIMIT` | `512M` | PHP `memory_limit`, written to `zz-lab-memory.ini` at start (no rebuild). PHP's built-in 128M default is too small for Spryker; web containers keep the 512M default, the cli service sets `-1` (unlimited) for console codegen like `transfer:generate`. |
| `APPLICATION_ENV` | (required) | e.g. `docker.dev`. |
| `APPLICATION_STORE` | (required) | e.g. `DE`. |
| `APPLICATION_CODE_BUCKET` | (required) | e.g. `DE`. |
| `LAB_*` connection vars | (from 1a `env/app.env`) | DB/session/kv/broker/search/mail hosts+ports; consumed by Spryker once datastores run (Phase 1c). |

> **Note:** CLI invocations get per-exec Xdebug via `lab exec --xdebug` (Phase 1e), which injects `XDEBUG_MODE=debug` into that single exec — a separate mechanism, independent of this container-level web toggle.

## Multiple entry-points → one image
`deploy.dev.yml` `groups.EU.applications.*` maps to entry-points:
`yves_eu`→`Yves`, `backoffice_eu`→`Backoffice`, `merchant_portal_eu`→`MerchantPortal`,
`glue_eu`→`Glue`, `glue_storefront_eu`→`GlueStorefront`, `glue_backend_eu`→`GlueBackend`,
`backend_gateway_eu`→`BackendGateway`, `backend_api_eu` (`application: zed`,
`entry-point: BackendApi`)→`BackendApi`. Phase 1c generates one compose service
per entry-point off this single image, each with its own `LAB_ENTRYPOINT` and the
shared read-only code mount, health-gated on `/lab-health`. The entry-point→`public/<Dir>`
mapping is *provisional pending the Phase-1c suite bootstrap grep* (verification item in
plans/README) and may be refined once the actual deployment structure is validated.

## Real healthcheck
The image bakes `HEALTHCHECK … curl http://127.0.0.1:${LAB_HTTP_PORT}/lab-health`,
replacing the base image's `:2019` check (which reaps the container in ~6s). 1c
compose can rely on `depends_on: condition: service_healthy`.

## Runtime details (dev-optimized)
- **Opcache dev defaults:** `opcache.validate_timestamps=1`, `opcache.revalidate_freq=0`
  baked to never stale-cache bind-mounted code.
- **Composer 2 baked in:** the installer's `composer dumpautoload` step (and other
  composer-dependent workflows) require the binary; baked from the official
  `composer:2` image.
- **No frontend toolchain:** Node/Yarn not included in this image by design; frontend
  assets build in a separate one-shot `node:24` builder (`lab assets`, Phase 1f).
