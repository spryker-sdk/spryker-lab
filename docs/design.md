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
- Feature-parity with DockerSDK. Dev *GUIs* (Swagger-UI, Redis-Commander,
  Dashboard) are dropped from the default stack. Jenkins is dropped as a
  *component* but its *function* is not: queue consumption and cron (OMS
  check-condition/timeout) are replaced by a lean worker + scheduler sidecar —
  see "Background processing" below. A stack without them boots but is not
  usable for real Spryker work.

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

**Spike G — RESOLVED (2026-07-10): the fan-out premise was false.** The suite's
front controllers define `APPLICATION` themselves
(`public/<App>/index.php: define('APPLICATION', 'YVES')`), and the suite has
**no consumer** of `SPRYKER_SERVED_HOST` or `getenv('APPLICATION')` — so per-app
process env was never load-bearing for web traffic; the routed document root
selects the application. One FrankenPHP process with host-matched handle blocks
serves every entry-point (live-verified: the merged container answers
byte-identically to the dedicated ones). The generator therefore emits **one
`app` service** whose Caddyfile matches each endpoint's public hostname *and*
its retired per-endpoint compose slug (kept resolvable as network aliases so
`SPRYKER_ZED_HOST` et al. are unchanged). Container count per worktree:
9 (app, cli, worker, 6 sidecars) instead of 18 — and one 2×CPU PHP thread pool
instead of ten. The Phase-2 arithmetic collapses to ~1 app container × N
worktrees.

Backing services run as minimal stock sidecars in one generated compose file:

| Role | Engine (default) | Notes |
|---|---|---|
| Relational DB | `mariadb:11.8` (`postgres:17-alpine` via matrix) | matches `deploy.dev.yml` default; Propel target |
| Session store | `valkey:8-alpine` (instance #1) | Spryker + DockerSDK keep session and KV as **separate** instances |
| Key-value store | `valkey:8-alpine` (instance #2) | distinct host from session — do not collapse to one instance |
| Broker (AMQP + mgmt API) | **LavinMQ** (to validate); RabbitMQ **with** management plugin as fallback | Spryker uses AMQP 0-9-1 **and** the mgmt HTTP API (`/api/queues`, :15672) — see below |
| Search | OpenSearch single-node `1.3.x`, heap ~256 MB, security off, 1 shard | pin the exact patch DockerSDK uses; physical snapshots are format-locked to it |
| Mail | Mailpit | SMTP sink + web UI + JSON API |
| Worker + scheduler | same app image + supercronic | **Phase 1, not optional** — see "Background processing" below |
| Assets builder | `node:24` (one-shot, `build` profile) | `lab assets` / first-boot build; Node stays **out** of the app image |
| WebDriver | ChromeDriver | opt-in `e2e` profile only |

All sidecar images are **pinned by digest by the generator** (resolved from the
local Docker daemon at generate time — digests are never hand-written), because
the golden-snapshot format-lock (below) depends on byte-identical engines
everywhere.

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

### Background processing (worker + scheduler) — Phase 1

Dropping Jenkins does not drop the *work* Jenkins did. Two Spryker mechanisms
are load-bearing for everyday local dev:

- **Publish & Sync:** without a running `queue:worker:start`, a Backoffice edit
  publishes events to the broker and *nothing consumes them* — storefront
  storage/search never update. This is the difference between "boots" and
  "usable".
- **OMS:** `oms:check-condition` / `oms:check-timeout` are cron-driven; without
  them orders never advance through state machines.

Lab therefore runs a **`worker` sidecar** (the same app image, command
overridden) containing:

- a supervised `queue:worker:start` loop (restart on exit), and
- **supercronic** executing a crontab derived from the suite's
  `config/Zed/cronjobs` definitions (OMS check-condition/timeout, cleanup jobs).
  Deriving the crontab is a generator task; jobs that only make sense on real
  infrastructure are skipped by an allowlist.

`lab jobs run [job]` triggers a single scheduler job on demand. The worker is
part of the default profile — CI included (tests that assert on P&S need it) —
and is specced in the Phase 1f plan.

### Frontend assets — Phase 1

Yves/Backoffice/MerchantPortal render broken without built `public/*/assets`;
`deploy.dev.yml` pins `node: 24` / `npm: 10`. Node stays **out** of the
FrankenPHP app image (lean stays lean). Instead:

- a one-shot **`assets` builder service** (official `node:24` image, code mount,
  compose `build` profile) runs the suite's frontend install + build;
- `lab assets` invokes it explicitly; `lab up` triggers it on first boot when
  built assets are missing;
- locally, the APFS clonefile set that already covers `vendor`/`src/Generated`
  is extended to `node_modules` + built assets, so a new worktree usually skips
  the build entirely.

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

**Broker state is *not* in the snapshot — seeded boot re-creates it.** The
golden set covers db/session/KV/search data dirs only; vhosts, users, queues and
exchanges live in the broker and are normally created by the install pipeline
that `--seed` skips. So `lab up` runs a **broker-init** step: create the vhost
(`SPRYKER_BROKER_NAMESPACE`, e.g. `eu-docker`) and the `spryker` user via the
management HTTP API (LavinMQ 2.0 ignores `LAVINMQ_DEFAULT_USER/PASSWORD`, so
env-based cred setup is not available), then `console queue:setup` to declare
queues/exchanges. Seconds of work, deterministic, and it keeps the
drain-to-empty-then-fresh-broker snapshot model honest.

**Staleness: restore is "base + delta", not "exact match".** A branch with new
Propel migrations or changed data importers must not silently boot on the stale
golden schema. After restore, `lab up --seed` runs `propel:migration:check` and
*warns* on pending migrations; `lab up --seed --migrate` applies them (plus
opt-in re-import of named importers). The manifest records the suite SHA the
golden set was built from and it is compared against the worktree's HEAD at
seed time. A full golden rebuild is the *refresh* path, never the only answer
to a one-migration branch — that would pay back exactly the cost the snapshot
amortizes.

**Two hard constraints on physical snapshots:**

- **Format-locked to the exact engine build.** A physical Postgres/MariaDB data
  dir is not portable across engine major versions, nor across glibc↔musl
  collation; an OpenSearch data dir is tied to its Lucene/engine version. So the
  datastore images must be **pinned by digest** and identical everywhere
  (local *and* CI), and any engine bump invalidates every golden set — a real
  operational cost, called out here so it isn't a surprise.
- **Restore mechanism differs by platform — and in CI it is honestly a fast
  full copy, not CoW.** Three legs:
  - **macOS host:** APFS `clonefile` (`cp -c`) gives true CoW — proven with a
    measured block-sharing check, never assumed (a silent full-copy fallback
    exits 0 too).
  - **Linux dev hosts:** btrfs/xfs have reflink → `cp --reflink` is true CoW
    (`cow-copy.sh` already detects and reports the verdict); **ext4 has none**
    and gets a full copy with an explicit `NONE-full-copy` verdict, never a
    false green.
  - **CI (`ubuntu-latest`, ext4):** the golden set ships as a **baked image
    layer** and is *copied out* of it into the runner's data dirs. That is a
    **full multi-GB copy and we say so** — but it is a local, sequential copy
    from an already-pulled layer (tens of seconds), still crushing the ~5-min
    `build-db`, and it is **budget-gated**: the restore step records
    `RESTORE_SECONDS` and fails if it exceeds the budget. We deliberately do
    *not* run the datastores directly off the baked layer: overlayfs copy-up is
    **file-granular**, so MariaDB's first write to a multi-GB `ibdata1`/`.ibd`
    would copy the whole file up — worse and less predictable than the explicit
    copy. (`innodb_file_per_table` or btrfs-backed runners are the future paths
    if the copy budget is ever blown.)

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

- the compose file (images pinned by digest, resolved at generate time),
- the per-app env files that satisfy Spryker's env contract,
- the Caddy route fragment for the front-proxy.

The env contract is wider than "DB/broker/search hosts" and the generator must
emit **all** of it (grounded in `config/Shared/config_default.php`, not
guessed):

- **datastore/broker/search/mail connections** incl. broker **AMQP** creds
  (`SPRYKER_BROKER_USERNAME/PASSWORD`) *and* mgmt-API creds, vhost namespace,
  and the `SPRYKER_BROKER_CONNECTIONS` JSON;
- **session split**: `SPRYKER_SESSION_FE_*` and `SPRYKER_SESSION_BE_*`
  (host/port/protocol/**namespace**) — FE/BE are distinct, namespaces are
  per-endpoint in the deploy file;
- **inter-app hosts**: `SPRYKER_ZED_HOST/PORT`, `SPRYKER_YVES_HOST_*`,
  `SPRYKER_GLUE_STOREFRONT_HOST/PORT`, `SPRYKER_GLUE_BACKEND_HOST/PORT`,
  `SPRYKER_BE_HOST`, … — Yves→Zed RPC dies without them;
- **store/region identity**: `APPLICATION_STORE` (a *store* key, one resolution
  shared by app services and CLI so web and console never disagree),
  `SPRYKER_CURRENT_REGION`, code bucket, and the DMS flag
  (`SPRYKER_DYNAMIC_STORE_MODE` is `true` in `deploy.dev.yml` — the generator
  must carry it, and the data model must not assume one hard-coded store);
- **app secrets** (`SPRYKER_ZED_REQUEST_TOKEN`, remember-me / URI-signer /
  configuration-encryption keys): generated once per worktree as dev-fixed
  values — boot fails without them.

(`SPRYKER_NGINX_CGI_HOST_*` is a DockerSDK-nginx artifact that does not exist in
the suite's runtime config; the FrankenPHP model drops it deliberately.)

No parallel config format and no drift from what Spryker's runtime expects.

### HTTPS, mail, Xdebug, opcache

- **HTTPS:** Caddy local CA. A one-time `lab trust` installs the CA into the
  system trust store → browser-trusted certs for every hostname. HTTP is also
  served.
- **Mail:** all outbound SMTP is directed to Mailpit; nothing leaves the box; the
  UI + JSON API make every message traceable.
- **Xdebug:** compiled into the image, off by default. Toggling is
  `XDEBUG_MODE`-based and works on **both** surfaces: web requests
  (`lab xdebug on/off` restarts the app services with `XDEBUG_MODE=debug` +
  trigger support) and CLI (`lab exec --xdebug -- console …` injects
  `XDEBUG_MODE`/`XDEBUG_TRIGGER`/client-host per invocation — the more common
  dev need). Debug client host auto-detected.
- **opcache:** enabled, but the dev image sets `opcache.validate_timestamps=1`
  (+ `opcache.revalidate_freq=0`) explicitly. The bind-mounted, actively-edited
  codebase and regenerated `src/Generated` must never be served stale from an
  invisible cache — this exact staleness class has produced wrong root-cause
  analyses on the DockerSDK stack before.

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
  front-proxy / Mailpit-UI / dev-GUIs (the **worker stays in** — P&S-dependent
  tests need it), restores the golden snapshot instead of the slow `build-db`
  job, then runs tests via the CLI container. Hostnames resolve through the
  compose network. **Restore mechanism differs from local:** GH `ubuntu-latest`
  is ext4 (no reflink), so the CI fast lane copies the golden set out of a
  **baked golden image layer** — an honest, budget-gated full copy from a local
  layer (see the restore-mechanism constraint above), while the macOS host uses
  APFS `clonefile`. Same golden data, platform-appropriate restore, and CI runs
  the same **format-lock verification** (manifest digest check) before seeding
  as the host path does.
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
   256 MB on toy data only — the real golden-set pipeline must set heap explicitly
   and measure); `vm.max_map_count=262144` required on Linux/CI.
7. **Golden-snapshot** refresh cadence, retention/GC of multi-GB sets under
   `~/.lab/golden` (`lab snapshot prune`), and a real-data (full
   `install + publish`, multi-GB) snapshot round-trip — Phase 0 proves the
   mechanism on toy data; the real-data size / build-time / OpenSearch
   cold-recovery behaviour is the top Phase-1 risk.
8. **Spike G** — per-site `env` on `php_server` to collapse the per-app process
   fan-out (see Topology); resolve before Phase 2.
9. **Scheduler crontab derivation** — how much of `config/Zed/cronjobs` maps
   cleanly onto supercronic; the allowlist of jobs that make sense locally.

## Phasing

- **Phase 1 (MVP):** single-region EU, all entry-points, **MariaDB** (the
  `deploy.dev.yml` default), FrankenPHP classic mode, one worktree, golden
  snapshot, http+https, Mailpit, Xdebug, the `cli` service with `lab exec` /
  `lab console` / `lab cli` / `lab testing`, **and** the pieces that make the
  stack usable rather than merely booted: **worker + scheduler**, **broker-init**,
  and the **assets builder** (plan slice 1f). These were originally deferred;
  the review concluded a dev hits all three in week one.
- **Phase 2:** thin front-proxy at scale + multi-worktree isolation +
  self-registration (Spike G decides the per-app process arithmetic first).
- **Phase 3:** CI fast lane + matrix + DockerSDK guard lane.
- **Phase 4 (opt-in):** FrankenPHP worker mode, LavinMQ-under-real-traffic
  validation, e2e/ChromeDriver profile, dev GUIs behind compose profiles.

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
