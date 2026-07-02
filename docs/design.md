# Spryker Lab — lean local + CI dev environment

**Date:** 2026-07-01
**Status:** Design approved, pre-implementation
**Working name:** "Spryker Lab", CLI `lab` (placeholder — rename freely)

## Problem

Spryker's DockerSDK serves two masters — production deployment and local
development — and is optimized for neither at the local end. A cold
`docker/sdk up` takes ~6 minutes, builds 5+ images, stands up ~10–12 containers
(including a Jenkins scheduler, Swagger-UI, Redis-Commander and a Dashboard that
local dev rarely needs), wants 1–2+ GB RAM, and has weak worktree isolation
(manual `namespace`/`tag`, fixed gateway ports → collisions across parallel
worktrees).

We want a separate, lean, fast, open-source tool focused **only** on local
development and GitHub Actions. DockerSDK stays responsible for production.

## Goals

- Boot a **fully seeded, browser-reachable** Spryker stack in **seconds**.
- **Clean per-worktree isolation**: each git worktree gets its own full running
  stack with no shared app/data state.
- **Contract-compatible** with what Spryker's code expects — no rewrite of the
  data model.
- **HTTP + HTTPS**, browser-trusted, with clean port-free URLs.
- **Emails captured locally**, never leaving the box, fully traceable.
- **Local ↔ CI parity**: the same tool runs in GitHub Actions.
- **Open-source components only.**

## Non-goals

- Production deployment (DockerSDK keeps this).
- Swapping Spryker's fundamental persistence/search/queue *contracts*.
- Feature-parity with DockerSDK. Dev extras (Jenkins scheduler, Swagger-UI,
  Redis-Commander, Dashboard) are dropped from the default stack.

## Decisions (the forks that were settled)

1. **Engine strategy — same contracts, lean packaging.** Keep the exact
   protocols Spryker targets (MariaDB/Postgres, Valkey, AMQP broker + its
   management HTTP API, OpenSearch); collapse packaging and cut dev extras. No
   MongoDB/SQLite/other-model swaps — Spryker's app code is written against these
   contracts. **MariaDB is the default engine** (it is what `deploy.dev.yml`
   declares — `mariadb-11.8`); Postgres is a matrix variant, not the default.
2. **Topology — one FrankenPHP app image + stock service sidecars** (not a true
   all-in-one monolith; not nginx+FPM).
3. **Seeding — golden physical snapshot + copy-on-write clone.**
4. **Routing — thin shared, always-up Caddy front-proxy, hostname-routed.**
5. **Config source — reuse the existing `deploy.dev.yml` + a lean generator.**
6. **CI — same tool + `ci` profile, across a matrix, beside a retained DockerSDK
   safety lane.**

## Architecture

### Topology

One lean **FrankenPHP** app *image* serves *all* entry-points (Yves,
MerchantPortal, Backoffice, BackendGateway, Glue, GlueStorefront, GlueBackend,
Zed/BackendApi) — a single binary providing web + TLS + PHP. Classic mode is the
default; worker mode is opt-in.

**No upstream precedent — this is an unproven bet.** Spryker has never run under
FrankenPHP (the `deploy.acp-dev.franken.*.yml` files in suite are *not* FrankenPHP
— "franken" there is the ACP multi-app-store composite; they still run
`spryker/php:8.4` nginx+FPM). Two things must be proven, not assumed: (1) that
FrankenPHP's `php_server` satisfies Spryker's front-controller `$_SERVER`/CGI
contract (`SPRYKER_NGINX_CGI_HOST_*`, `SCRIPT_FILENAME`, per-app `APPLICATION`);
and (2) that "one image" does **not** mean "one process" — the `APPLICATION` env
is process-global while entry-points need different values, so a worktree runs
**one FrankenPHP process per app entry-point** (as FPM ran a pool per app), each
with its own env, sharing the code mount. That per-app fan-out drives the
container/port arithmetic in Phase 2 (≈8 app processes × N worktrees).

Backing services run as minimal stock sidecars in one generated compose file:

| Role | Engine (default) | Notes |
|---|---|---|
| Relational DB | `mariadb:11.8` (`postgres:17-alpine` via matrix) | matches `deploy.dev.yml` default; Propel target |
| Session store | `valkey:8-alpine` (instance #1) | Spryker + DockerSDK keep session and KV as **separate** instances |
| Key-value store | `valkey:8-alpine` (instance #2) | distinct host from session — do not collapse to one instance |
| Broker (AMQP + mgmt API) | **LavinMQ** (to validate); RabbitMQ **with** management plugin as fallback | Spryker uses AMQP 0-9-1 **and** the mgmt HTTP API (`/api/queues`, :15672) — see below |
| Search | OpenSearch single-node `1.3.x`, heap ~256 MB, security off, 1 shard | pin the exact patch DockerSDK uses; physical snapshots are format-locked to it |
| Mail | Mailpit | SMTP sink + web UI + JSON API |
| WebDriver | ChromeDriver | opt-in `e2e` profile only |

**Broker is not just AMQP.** Spryker's `spryker/rabbit-mq` module talks to the
broker over **two** channels: AMQP 0-9-1 (via `ext-amqp`) *and* the RabbitMQ
**management HTTP API** — `RabbitMqConfig` builds `…/api/queues/<vhost>/<queue>`
against `RABBITMQ_API_HOST:RABBITMQ_API_PORT` (`:15672`, creds `spryker`/`secret`
in `deploy.dev.yml`). So (a) the RabbitMQ fallback must keep the **management
plugin**, not drop it; and (b) the real LavinMQ bet is whether its HTTP API is
`/api/queues`-compatible with Spryker's `Manager`, not merely whether it speaks
AMQP.

**Session vs KV are two instances.** DockerSDK and `deploy.dev.yml` run session
and key-value store as separate Valkey instances with distinct hosts. Collapsing
to one instance / two logical DBs risks changing session-locking/eviction
behaviour (a known source of sharding-only UI flakiness), so keep them split.

**Why not the true monolith:** an all-in-one (s6/supervisor running every
daemon in one image) gives a single `docker run`, but balloons the image to
~1 GB, forces a full rebuild on any single service version bump, prevents
independent OpenSearch memory capping/restart, and fights GitHub Actions'
`services:` health-gating. The real cold-start cost is never the daemons (they
boot in 2–3 s in parallel) — it is composer + codegen + asset build + DB seed,
which the snapshot strategy addresses independently of container count.

### Boot & seeding

**Golden physical snapshot + copy-on-write clone.**

Once — and whenever schema or demo data changes — run a real full
`install + publish`, then snapshot the *whole consistent result together*:
the Postgres data directory + OpenSearch indices + Valkey RDB, as one versioned
"golden set."

A worktree seeds by CoW-cloning that volume set and simply starting processes →
**seconds**, with a **complete** search index. This sidesteps the two known
build-once traps:

- The DB dump is built by unenumerable importer/publisher PHP, so it cannot be
  safely content-addressed (CC-39495). We snapshot the *output* of a real
  publish, not a logical dump — nothing to enumerate.
- The shared CI dump predates `publish:trigger-events`, so a plain restore gives
  a partial ES index. Our snapshot is taken *after* a real publish, so the index
  is complete.

Code, `vendor`, and `Generated` reach a worktree via the APFS clonefile approach
the existing `setup-worktree` skill already uses. The golden-set refresh *is* the
full `install + publish` path, so regeneration is a first-class, documented
operation, not an afterthought.

**Two hard constraints on physical snapshots:**

- **Format-locked to the exact engine build.** A physical Postgres/MariaDB data
  dir is not portable across engine major versions, nor across glibc↔musl
  collation; an OpenSearch data dir is tied to its Lucene/engine version. So the
  datastore images must be **pinned by digest** and identical everywhere
  (local *and* CI), and any engine bump invalidates every golden set — a real
  operational cost, called out here so it isn't a surprise.
- **CoW mechanism differs by platform, and CI has none by default.** APFS
  `clonefile` (`cp -c`) gives true CoW on the macOS host. But GitHub-hosted
  `ubuntu-latest` runners are **ext4, which has no reflink** — `cp --reflink=auto`
  there silently falls back to a *full* byte copy, so the "instant CoW restore"
  property does not hold in CI. For the CI fast lane, prefer restoring the golden
  set from a **baked image layer** (overlayfs gives CoW for free and the
  pull-and-run image-reuse path is already proven) rather than assuming host
  reflink. Never let a restore step report success without confirming CoW
  actually happened.

### Worktree isolation & routing

- Each worktree = its own compose project (`-p lab-<worktree>`), its own sidecars
  and its own CoW data clone → a full running stack per worktree, zero shared
  app/data state.
- One **thin, always-up Caddy front-proxy** on :80/:443 holds a wildcard
  `*.spryker.local` local-CA certificate and routes by `Host` header to the
  correct worktree's app container (on internal/dynamic ports). Worktrees
  self-register their hostnames via Caddy's admin API or a generated route
  fragment.
- URLs stay clean and port-free per worktree, over http and https:
  `yves.eu.cc39479.spryker.local`, `backoffice.eu.cc39421.spryker.local`, … all
  on 443.
- The shared proxy is **stateless routing only** — it does not reintroduce the
  shared-*app*-stack contention that the `spryker_ci_*` stack causes on suite
  `main`.

### Config & generation

Input is the existing **`deploy.dev.yml`** — the single source of truth. A small,
fast generator (replacing DockerSDK's heavy Twig pipeline) emits:

- the compose file,
- the per-app env files that satisfy Spryker's env contract
  (`SPRYKER_NGINX_CGI_HOST_*`, DB/broker/KV/search hosts, per-store session
  namespaces, mail host, store/region config),
- the Caddy route fragment for the front-proxy.

No parallel config format and no drift from what Spryker's runtime expects.

### HTTPS, mail, Xdebug

- **HTTPS:** Caddy local CA. A one-time `lab trust` installs the CA into the
  system trust store → browser-trusted certs for every hostname. HTTP is also
  served.
- **Mail:** all outbound SMTP is directed to Mailpit; nothing leaves the box; the
  UI + JSON API make every message traceable.
- **Xdebug:** compiled into the image, toggled per-run via env
  (`lab xdebug on/off`), debug host auto-detected.

### CLI & command execution

Spryker ships ~45 Composer binaries in `vendor/bin` (`console`, `glue`, `yves`,
`install`, `spryker-ci`, `codecept`, `phpstan`, `phpcs`, `phpunit`, `propel`,
`spryk-run`, `rector`, …). `console` is simply the most-used of them, not a
special case. Lab runs all of them inside a **dedicated `cli` service** — the
same FrankenPHP image, its command overridden to stay alive (`sleep infinity`),
sharing the code mount and both networks, carrying the full env contract so
commands reach the sidecars.

- **Core primitive:** `lab exec -- <cmd> [args…]` runs any command inside the
  `cli` service with `vendor/bin` on `PATH`, the DB/broker/KV/search host env,
  and store/env context. Every binary just works:
  `lab exec console transfer:generate`, `lab exec codecept run`,
  `lab exec spryker-ci spryker-ci --current`.
- **Convenience aliases:** `lab console …` = `lab exec console …` (the common
  one); `lab cli` = interactive shell in the `cli` service; `lab testing …` =
  exec in the testing-store context (fixtures / acceptance runs).
- **Store/env context:** defaults `APPLICATION_ENV=docker.dev` and
  `APPLICATION_STORE=<deploy-file default>`; `--store` overrides — Spryker
  console commands misbehave without a store set.
- **Codegen freshness:** commands that regenerate code
  (`console transfer:generate`, `console api:generate`, `spryk-run`) trigger an
  app reload + targeted cache clear (and a FrankenPHP worker restart in worker
  mode), so the serving stack never keeps stale generated code — addressing the
  known "dev stack serves stale generated code until caches cleared + containers
  restarted" trap.
- **No-TTY safe:** a TTY is allocated only when the invocation is interactive,
  sidestepping the `docker/sdk testing` stall-without-TTY gotcha.

The isolated `cli` service means long-running/interactive commands don't compete
with request serving, and can carry their own php.ini limits and Xdebug toggle
independent of the web process.

### GitHub Actions

- **Fast lane (default):** `lab up --profile ci` runs the identical compose minus
  front-proxy / Mailpit-UI / dev-GUIs, restores the golden snapshot instead of the
  slow `build-db` job, then runs tests via the CLI container. Hostnames resolve
  through the compose network. **Restore mechanism differs from local:** GH
  `ubuntu-latest` is ext4 (no reflink), so a host `cp --reflink` restore is a full
  copy, not CoW — the CI fast lane restores from a **baked golden image layer**
  (overlayfs CoW, proven pull-and-run reuse path), while the macOS host uses APFS
  `clonefile`. Same golden data, platform-appropriate restore.
- **Matrix:** base image `alpine`/`debian`, DB `postgres`/`mariadb`,
  `DMS on`/`off`, PHP version. Golden snapshots are produced per DB×DMS variant.
- **DockerSDK safety lane:** at least one CI lane still runs the *real* DockerSDK
  to guarantee the code stays production-compatible and we do not silently drift
  from what ships. Lab is the fast path *beside* a DockerSDK guard, not a full
  replacement in CI.

## Open validation items

**Phase 0 blockers (must be proven before the MVP build — see the de-risk plan):**

1. **FrankenPHP serves a real Spryker front controller.** No upstream precedent;
   prove `php_server` gets a real entry-point past SAPI/`$_SERVER` into app
   bootstrap. *Highest risk.*
2. **Extension set** — do not hand-maintain a list; prove it authoritatively with
   `composer check-platform-reqs` against the real suite inside the candidate
   image, on **both** alpine and debian (alpine is the real risk — the DockerSDK
   Universal base was Debian-only and could not build on Alpine `spryker/php:8.4`).
   The suite root `composer.json` already requires more than an obvious list
   (`gmp`, `pgsql`, `curl`, `readline`, `openssl`, `libxml`, … beyond
   `pdo_*`/`intl`/`gd`/`redis`/`amqp`); plus `xdebug` (compiled, off) and `otel`.
3. **Broker management API** — LavinMQ (or RabbitMQ-with-mgmt) must answer
   Spryker's `/api/queues` HTTP calls, not just AMQP round-trip.
4. **Golden snapshot + CoW** actually shares blocks (not a silent full copy) and
   the *restored stack performs* — not just restores correctly. On macOS the
   named-volume (fast I/O, not host-cloneable) vs bind-mount (host-cloneable, slow
   virtiofs I/O) tension must be resolved.

**Deferred (resolve during implementation, not Phase-0 blockers):**

5. **FrankenPHP** worker-mode safety against Spryker global state (classic mode is
   the safe MVP default).
6. **OpenSearch** heap floor that still indexes the full catalog (Phase 0 exercises
   256 MB on toy data only); `vm.max_map_count=262144` required on Linux/CI.
7. **Golden-snapshot** refresh cadence and storage/versioning (baked GHCR image
   vs artifact), and a real-data (full `install + publish`, multi-GB) snapshot
   round-trip — Phase 0 proves the mechanism on toy data; the real-data size /
   build-time / OpenSearch cold-recovery behaviour is the top Phase-1 risk.

## Phasing

- **Phase 1 (MVP):** single-region EU, all entry-points, **MariaDB** (the
  `deploy.dev.yml` default), FrankenPHP classic mode, one worktree, golden
  snapshot, http+https, Mailpit, Xdebug, and the `cli` service with `lab exec` /
  `lab console` / `lab cli` / `lab testing`.
- **Phase 2:** thin front-proxy + multi-worktree isolation + self-registration.
- **Phase 3:** CI fast lane + matrix + DockerSDK guard lane.
- **Phase 4 (opt-in):** worker mode, LavinMQ, e2e/ChromeDriver profile, dev GUIs
  behind compose profiles.

## Reference — what DockerSDK provides today (baseline being replaced for local)

- **Services:** DB (MariaDB/MySQL/Postgres), RabbitMQ, Valkey/Redis (session + KV,
  two instances), OpenSearch/Elasticsearch, Jenkins scheduler, Mailpit/Mailhog,
  Swagger-UI, Redis-Commander, Dashboard, ChromeDriver.
- **Routing:** nginx gateway → nginx frontend → up to 8 PHP-FPM app containers
  per region, vhost-routed on `*.spryker.local`, self-signed certs in
  `~/.spryker/certs`.
- **Cold start ≈ 6 min:** dominated by composer + transfer codegen + asset build +
  DB seed, not by the daemons.
- **`deploy.web.yml`** already proves consolidation is viable: 3 PHP-FPM
  containers instead of 8, no Jenkins, no dev GUIs.
- **`deploy.acp-dev.franken.*.yml`** are *not* FrankenPHP — despite the name they
  run `spryker/php:8.4` (nginx+FPM) and denote the ACP/AOP "Frankenstein"
  multi-app-store composite (mb1/mb2 message-broker apps + LocalStack). They are
  still a useful reference for the **entry-point / hostname / per-store session
  namespace topology** the generator must reproduce, but they carry no FrankenPHP
  precedent.
