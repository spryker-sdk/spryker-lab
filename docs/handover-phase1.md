# Spryker Lab — Phase 1 build handover

> **STATUS UPDATE 2026-07-07 (supersedes §3/§4 below):** Phase 1 is CODE-COMPLETE.
> Slice 1d (snapshot seeding) is built, live-verified and up as draft PR #6
> (branch `phase-1d-snapshot-seeding`, stacked on #5); the deferred 1f
> acceptances (Tasks 2–5) all PASSED against the seeded stack. Measurements:
> `docs/measurements/phase1d-golden-scale.md` (536 MB golden set, 1 s clonefile
> snapshot, ~21 s seeded boot with full index parity, storefront 200). What
> remains is the §4.5 merge train (review #1→#6, retarget as each merges) and
> the §4.3 leftovers (CODE_BUCKET/SERVED_HOST naming, RabbitMQ clean-host
> baseline, Spike G) — see `docs/plans/README.md` open items.

Status date: 2026-07-06. Written mid-Phase-1f. This document lets another developer
resume the build without any other context. Read it top to bottom once; then work the
"What is left" section in order.

## 1. What this project is

Spryker Lab ("lab") is a lean, fast, open-source replacement for DockerSDK's **local
dev + GitHub Actions** use only (DockerSDK keeps production). One Go binary (`lab`)
generates and drives a Docker Compose stack for a Spryker suite checkout:

- One FrankenPHP **app image** (`spryker-lab/app:local`, Alpine) serves all Spryker
  entry-points; one container per entry-point, selected by `LAB_ENTRYPOINT`.
- Stock sidecars: MariaDB 11.8, two Valkey (session + key-value, never collapsed),
  RabbitMQ 4.1 (management, alpine), OpenSearch 1.3.20, Mailpit.
- A thin always-up Caddy front-proxy terminates TLS (`local_certs`) and Host-routes
  `*.spryker.local` to per-worktree stacks.
- `lab generate / up / down / trust / exec / console / cli / testing / jobs / assets`.

Authoritative documents, all in this repo:
- `docs/design.md` — the design spec.
- `docs/phase0-decision.md` + `FINDINGS.md` — Phase-0 spike evidence and decisions.
- `docs/plans/README.md` — **the cross-slice interface contract. Read this first.**
- `docs/plans/phase1{a,b,c,d,e,f}-*.md` — per-slice plans. Every plan has a binding
  "Post-review amendments" section at the top that **overrides** the plan body.

Repo: `~/www/spryker-lab`, remote `github.com/spryker-sdk/spryker-lab` (private).
Main is branch-protected; all work lands via stacked PRs.

## 2. What is DONE (built, reviewed, PR open)

Stacked draft-PR chain — **nothing merged yet**; each PR's base is the previous branch
and must be retargeted to `main` as its predecessor merges:

| Slice | Branch | PR | State |
|---|---|---|---|
| 1a generator core (Go) | `phase-1a-generator-core` | #1 | ready for review |
| 1b app image | `phase-1b-app-image` | #2 | draft; carries post-PR fix commits (render-guard ×3, memory ini, composer) |
| 1c up + routing | `phase-1c-up-routing` | #3 | draft; integration smoke 9/9 endpoints green |
| 1e cli exec | `phase-1e-cli-exec` | #4 | draft; smoke green incl. mandatory freshness gate |
| 1f worker/broker/assets | `phase-1f-worker-broker-assets` | — | **in progress, current branch** (see §3) |
| 1d snapshot seeding | — | — | **not started** |

Execution method used so far (worth keeping): subagent-driven development with a
fresh implementer + reviewer per task, controller-run Docker steps, and a durable
ledger at `.superpowers/sdd/progress.md` (gitignored — the full blow-by-blow history,
including every review verdict and live-smoke finding; consult it for anything this
handover compresses).

### Slice summaries

**1a — `lab generate` core.** `internal/deploy` parses `deploy.dev.yml`
(Config/Parse/Scalar/PrimaryRegion), `internal/generate` emits compose + `env/app.env`
(`LAB_*` reference) + Caddyfile, `cmd/lab` with testable `run()`. Golden-tested.

**1b — app image (`images/app/`).** `Dockerfile.alpine` on
`dunglas/frankenphp:1-php8.4-alpine`: authoritative PHP ext set (Spike A, incl.
grpc/ftp; xdebug+otel compiled in), opcache `validate_timestamps=1` + `revalidate_freq=0`
baked, xdebug loaded-but-mode-off via single `zz-lab-xdebug.ini`, supercronic v0.2.47
(sha256-pinned, TARGETARCH-mapped), composer 2 (`COPY --from=composer:2`), entrypoint
(`lab-entrypoint.sh`): LAB_XDEBUG toggle → ini rewrite, debug-host auto-detect,
memory ini from `LAB_PHP_MEMORY_LIMIT` (default 512M), Caddyfile render from
`LAB_ENTRYPOINT` with allowlist guard + **read-only-mount skip probe**, then
`exec docker-php-entrypoint "$@"` with the base CMD restated. Real HEALTHCHECK curls
`/lab-health`. `verify-frontcontroller.sh` = the e2e gate. Interface doc:
`images/app/README.md` (env table — keep it current).

**1c — `lab up`/`down`/`trust` + routing.** `deploy.Endpoints()` (hostname-sorted),
`EntryPointForApplication` (backoffice→`Backoffice`, backend-gateway→`BackendGateway` —
verified against suite `public/` + `deploy.web.yml`), `DefaultStore()`. `SprykerEnv`
emits the full runtime contract (FE/BE session split w/ per-endpoint namespaces,
inter-app hosts as **compose slugs** `serviceSlug(host)` e.g. `app-yves-eu`, broker
block incl. filled `SPRYKER_BROKER_CONNECTIONS` inner object, crypto/rand app secrets
generate-if-absent, 0600). `AppServices()` = one service per endpoint (healthcheck
override to `/lab-health`, networks `default`+`lab-shared` external) + canonical `cli`
service. Per-app Caddyfiles (with `/lab-health` handle) mounted `:ro` at
`/etc/frankenphp/Caddyfile`; proxy routes with `local_certs`. `Generate()` digest-pins
registry images via injectable `generate.ResolveImageDigest` (never-pushed local
images emit the plain tag — see gotcha G7). `lab up` = network create + front-proxy +
stack `up --wait` (host ports via `LAB_PROXY_HTTP_PORT`/`LAB_PROXY_HTTPS_PORT`,
defaults 80/443). `lab trust` exports the CA; installs only with explicit `--install`.
Smoke: `scripts/smoke-up-routing.sh` — all 9 endpoints http=308 + https=200.

**1e — exec layer (`internal/exec`).** `Options/Resolve` (Store default from
config-driven `DefaultStore()`, **fallback "DE"**, never the region code), `Plan()`
(deterministic argv: `docker compose -p <proj> -f <out>/compose.yml exec [-T]
-e APPLICATION_ENV=… -e APPLICATION_STORE=… [xdebug -e's] --workdir /app cli <bin>
<args>`), `Runner` (injectable isatty probe on stdin+stdout; interactive-without-TTY
downgrades to `-T` instead of dying; child exit code propagates), `ParseArgs` (4 kinds;
`-i` only exec/cli — console/testing error), codegen freshness (`RegeneratesCode` on
transfer:generate/api:generate/spryk-*; after exit-0: SIGUSR1 `compose kill` over every
`generate.AppServiceNames` entry + `cache:empty-all` + for api:generate the
API-Platform-correct `env GLUE_APPLICATION=GLUE_STOREFRONT glue cache:clear/warmup`;
warn-only). cmd/lab derives the exec project like `up` (`stack.ProjectName(wd)`).

**1f — Tasks 1–4 BUILT + task-reviewed (approved); acceptances partially run:**
- **Task 1 broker-init** (`internal/broker` + `cmd/lab/broker_init.go`): idempotent
  `PUT vhost eu-docker / user spryker (tags:"administrator") / permissions .*` via the
  RabbitMQ mgmt API (rendered as `docker compose exec -T cli sh -c 'curl…'` with a
  2xx|409-tolerant status check + `shQuote`), authenticating as the admin the broker
  provisions at boot via `RABBITMQ_DEFAULT_USER/PASS`, then `console queue:setup`;
  `--no-broker-init`. **Acceptance PASSED live on RabbitMQ: 200 + 176 queues, admin
  user, idempotent re-up.** (Broker switched LavinMQ→RabbitMQ during finalization —
  see §5.4.)
- **Task 2 worker**: `lab-worker` POSIX-sh supervisor (restart loop around
  `console queue:worker:start`; background supercronic if `/etc/lab/crontab` exists;
  TERM fan-out), `worker` compose service (512M default, healthcheck NONE, restart
  unless-stopped, NOT in AppServiceNames — positive `app-` prefix filter).
  **Acceptance (P&S drain) NOT yet run — blocked on the install (§3).**
- **Task 3 scheduler**: hand-maintained allowlist `DefaultCronJobs`
  (`oms:check-condition`, `oms:check-timeout`, `* * * * *`; jenkins.php is
  intentionally NOT parsed — PHP + env-conditional), deterministic `Crontab()`,
  `Generate()` emits `<out>/crontab`, worker mounts it `:ro`; `lab jobs run [job]`.
  **Acceptance (jobs run + observe ≥2 supercronic firings) NOT yet run.**
- **Task 4 assets**: `assets` compose service (node:24 digest-pinned, profile `build`,
  verified pure-npm command `npm ci && npm run yves && npm run zed && npm run mp:build`),
  `lab assets`, `lab up` first-boot trigger on empty `public/Yves/assets`
  (`--no-assets`). **Acceptance (build + CSS 200 via proxy) NOT yet run.**

## 3. Where we stand RIGHT NOW (exact machine state)

- Current branch: `phase-1f-worker-broker-assets` @ `5258a5f` (clean tree). All 1f
  commits are LOCAL-ONLY (branch never pushed; no PR #5 yet). 1b/1c/1e branches were
  pushed most recently at `8dd8f26`/`8013de5`/`cd54912`+`6c8a7e9` — **the composer
  commit `73ef56b` (1b) and merge commits `a782add` (1c) / `cd54912` (1e) are pushed;
  verify with `git log origin/<branch>` and push anything missing.**
- The lab stack IS RUNNING (project `lab-spryker-lab`, 18 containers incl. worker +
  front-proxy) against the isolated suite worktree
  `~/www/suite/.claude/worktrees/spryker-lab-1c-smoke` (branch `spryker-lab-1c-smoke`),
  generated output at `/tmp/lab-smoke-out`, proxy on host ports **8880/8443**
  (80/443 are owned by the DockerSDK `spryker_gateway_1` — do not touch that stack).
- **`spryker-lab/app:local` does NOT yet contain composer** — the rebuild after
  commit `73ef56b` kept getting killed. Everything else (supercronic, memory ini,
  render guard) is in. → First action in §4.
- The Spryker DB is EMPTY: the one install attempt aborted at composer-autoloader
  (`composer: not found`). No golden snapshot exists (1d 未 built).
- `/tmp/lab` is a recent build of the current branch (rebuild it anyway: `go build -o
  /tmp/lab ./cmd/lab`).
- Machine notes: ports 80/443 busy (DockerSDK); OrbStack is the Docker engine;
  Bitdefender periodically drives load >100 — expect docker builds/installs to crawl
  then recover; the suite main checkout `~/www/suite` serves other agents' stacks —
  **never mount it rw, always use the worktree**.

## 4. What is LEFT — ordered task list

Work these in order. Every [STACK] step is controller-run (foreground/bounded, never
a background subagent — 600 s stream watchdog kills silent steps).

### 4.1 Finish 1f (current slice)

1. **Rebuild the app image with composer** and verify:
   ```bash
   docker pull composer:2
   cd ~/www/spryker-lab/images/app && docker build -t spryker-lab/app:local -f Dockerfile.alpine .
   docker run --rm --entrypoint composer spryker-lab/app:local --version   # must print Composer 2.x
   ```
2. **Recreate the stack + run the full install** (also the 1d snapshot-build prep).
   ⚠️ **The original handover here was wrong** — `install -r development` does NOT work
   for lab, and there very much IS a `docker` recipe. Corrected, verified invocation:
   ```bash
   export SUITE_DIR=~/www/suite/.claude/worktrees/spryker-lab-1c-smoke \
          LAB_PROXY_HTTP_PORT=8880 LAB_PROXY_HTTPS_PORT=8443
   cd ~/www/spryker-lab && go build -o /tmp/lab ./cmd/lab
   /tmp/lab up --deploy "$SUITE_DIR/deploy.dev.yml" --out /tmp/lab-smoke-out
   # docker recipe (NOT development) — dev-relevant sections only, node-frontend &
   # jenkins-scheduler sections omitted (lab builds assets via the node:24 service,
   # replaces Jenkins with supercronic):
   /tmp/lab exec --out /tmp/lab-smoke-out --store DE -- \
     install -r docker -s build -s build-development \
       -s init-storages-per-store -s init-storages-per-region -s demodata -s acl < /dev/null
   echo "install_exit=$?"        # CHECK THE EXIT CODE DIRECTLY — never through `| tail`
   ```
   **Why `docker`, not `development`:** `development.yml`'s `env:` forces
   `APPLICATION_ENV=development`, for which the suite ships NO `config_default-development.php`
   — so only bare `config_default.php` loads and the whole docker.dev overlay is missing.
   `docker.yml` sets no APPLICATION_ENV, so it inherits lab exec's `docker.dev` (the same
   env the app containers run) → the right config chain loads.
   **Prereq — OAuth config seed (until lab automates it):** the suite defines
   `OAUTH_CLIENT_IDENTIFIER/_SECRET`, the OAuth key paths and `ENCRYPTION_KEY` only in
   `config/Shared/common/config_oauth.php`, which is `require`d **only** by
   `config_default-ci.php`. A docker.dev install therefore aborts in `setup:init-db`'s
   Oauth installer. Mirror that file's auth block into the worktree's gitignored
   `config/Shared/config_local.php` (loads last, every env) — this repo's build did exactly
   that. **Lab should generate/seed this itself (open follow-up).** This is *why* a fresh
   dev install isn't the normal Spryker path — dev restores a CI-built dump (Phase 1d).
   **Timeouts under load:** the docker recipe sets no `command-timeout` (framework default
   600 s). `open-telemetry:generate` in `build` runs ~long and tips over 600 s when machine
   load is high (Bitdefender, G1). Re-run once load settles (`uptime`); the command itself
   is fine. If it fails mid-section, re-run with the same `-s` set (idempotent).
3. **Task 2 acceptance — P&S drains without manual worker start** [STACK]:
   ```bash
   /tmp/lab exec --out /tmp/lab-smoke-out --store DE -- console publish:trigger-events < /dev/null
   # bounded wait ≤120s, then queue depths must be 0:
   docker exec lab-spryker-lab-cli-1 sh -c \
     'curl -fsS -u spryker:secret http://broker:15672/api/queues/eu-docker' \
     | php -r '$q=json_decode(stream_get_contents(STDIN),true);$s=0;foreach($q as $x)$s+=$x["messages"];echo "total_messages=$s\n";'
   ```
   PASS = `total_messages=0` with the worker container having consumed them (check
   `docker logs lab-spryker-lab-worker-1`). A stuck non-zero depth FAILS the task.
4. **Task 3 acceptance** [STACK]: `/tmp/lab jobs run oms:check-condition` exits 0;
   `docker logs lab-spryker-lab-worker-1 | grep supercronic` shows ≥2 scheduled
   firings at 1-min cadence.
5. **Task 4 acceptance** [STACK]: worktree has no built assets → `/tmp/lab assets`
   exits 0, `public/Yves/assets` non-empty in the worktree, then a Yves page's CSS/JS
   URL returns 200 through the proxy (curl `--connect-to yves.eu.spryker.local:443:127.0.0.1:8443`).
   A second `/tmp/lab up` must NOT re-trigger the build. (mp:build is Angular — allow
   10+ min on first run.)
6. **Task 5 usability smoke** [STACK] (the "boots vs usable" gate, plan
   `docs/plans/phase1f-worker-broker-assets.md` Task 5): product-name change +
   `publish:trigger-events` → new name appears in storefront/search within a bounded
   wait; `lab jobs run oms:check-timeout` advances a seeded order state. Record
   PASS/FAIL per step in the commit message.
7. **Whole-branch review + PR #5**: generate the review package
   (`git merge-base phase-1e-cli-exec HEAD`..HEAD), run an opus-level review (prompt
   template: `~/.claude/plugins/cache/claude-plugins-official/superpowers/6.1.0/skills/requesting-code-review/code-reviewer.md`),
   fix wave, then push + draft PR base `phase-1e-cli-exec`, title
   `Phase 1f: worker + scheduler, broker-init, frontend assets`.
   Parked minors to hand the reviewer (from task reviews): term_handler tiny race in
   lab-worker; worker lacks WorkingDir; entrypoint renders an unused Caddyfile for
   worker/cli; assets marker is Yves-only; `${SUITE_DIR:-../suite}:/app` literal
   duplicated 4×; report-labeling nits.

### 4.2 Build 1d (snapshot seeding) — the last slice

Plan: `docs/plans/phase1d-snapshot-seeding.md` (amendments at top are binding).
Branch `phase-1d-snapshot-seeding` off the 1f branch. Deliverables: `lab snapshot
build|list|prune` (real install+publish → drain-to-empty via mgmt API `messages==0`
→ physical snapshot of MariaDB datadir + OpenSearch indices + Valkey RDB), `lab up
--seed [--migrate]` (APFS `cp -c` clonefile on macOS; budget-gated full copy in CI),
manifest with digest format-lock (consumes 1c's pinned digests), staleness =
base+delta (SuiteSHA vs HEAD, propel-migration warning). Multi-GB round-trip +
post-restore 200-round-trip latency probe are explicit Task-7 measurements with Y/N
verdicts on the carried Phase-0 risks. The §4.1 install output doubles as the first
snapshot source. Note from the 1e review: freshness fan-out warns (harmlessly) if a
regenerating console command runs while app services are down — expected during
snapshot build.

### 4.3 Cross-cutting follow-ups (tracked, must land before/with 1d)

From `docs/plans/README.md` "Open verification items" (kept current):
- **`SPRYKER_YVES_HOST_EU`**: currently the compose slug per 1c amendment 3, but its
  only suite consumers (sitemap + availability-notification URL mappings,
  `config_default.php:899-906`) need a browser-reachable host → introduce a
  public-facing value in 1d before seeded flows exercise those features.
- **`SPRYKER_CODE_BUCKET` / `SPRYKER_SERVED_HOST`**: Lab-invented names with no suite
  consumer (real constant is `APPLICATION_CODE_BUCKET`) — reconcile naming.
- **RabbitMQ-mgmt fallback baseline** (Phase-0 carry): re-run on a clean host.
- Spike G (pre-Phase-2): FrankenPHP per-site `env` may collapse the 9-process fan-out.

### 4.4 Beyond Phase 1 — the designed roadmap (no plans written yet)

`docs/design.md` §Phasing defines three more phases. None has an implementation plan
yet — each gets one authored the same way as 1a–1f (spec → plan with binding
amendments → subagent-driven build) when its turn comes. Do NOT start these before
Phase 1 (incl. 1d) is merged; several 1c/1e decisions were explicitly shaped as
"MVP now, hardened in Phase 2".

- **Phase 2 — multi-worktree at scale.** Thin front-proxy + N parallel worktree
  stacks + self-registration. Committed design decisions waiting here:
  - the `<project>-<slug>` network-alias scheme on `lab-shared` so parallel
    worktrees never collide on service names (1c amendment 2 explicitly parked it);
  - proxy self-registration beyond the current single-fragment reload;
  - **Spike G first** (pre-work, ~30 min, listed in plans/README open items):
    FrankenPHP per-site `env` on `php_server` may collapse the 9-process-per-worktree
    fan-out into fewer processes — it decides the container/port arithmetic
    (≈8 app processes × N worktrees) before any Phase-2 plan is written;
  - Linux dev-host leg (btrfs/xfs reflink CoW for snapshots — the APFS `cp -c`
    equivalent; carried from the Phase-0 decision).
- **Phase 3 — CI.** The `ci` profile + matrix (alpine/debian base, postgres/mariadb,
  DMS on/off, PHP versions) + the golden-snapshot CI restore (budget-gated FULL COPY,
  `RESTORE_SECONDS ≤ 120` gate, baked image-layer transport — ext4 runners have no
  reflink) + at least one lane still running real DockerSDK as a prod-compat guard.
  The digest format-lock manifest (1c/1d) is the input contract here.
- **Phase 4 — opt-in extras.** FrankenPHP worker mode (needs the freshness story
  re-checked — worker mode holds code in memory), a possible LavinMQ revisit as a
  leaner broker *if* its mgmt-API `messages_ready` gap is worked around (dropped as the
  MVP broker during Phase-1 finalization — see §5.4; RabbitMQ 4.1-management is now the
  baseline), e2e/ChromeDriver profile, dev GUIs behind compose profiles
  (Swagger-UI, Redis-Commander, dashboard — the DockerSDK-parity gap list at the
  bottom of design.md).
- **Adoption/rollout (no phase number, decide with the team):** vendoring the `lab`
  binary/repo into suite the way docker-sdk is vendored; developer docs; migration
  guidance from docker-sdk workflows.

### 4.5 Housekeeping / decisions for René

- Merge train: review PR #1 → merge → retarget #2 → … (#2 carries the post-review 1b
  image fixes; re-review its delta). Flip drafts to ready as reviewed.
- Suite worktree `spryker-lab-1c-smoke`: keep until 1d lands (it now holds the
  installed DB the snapshot will be built from!). Cleanup is opt-in via the
  `setup-worktree` skill's cleanup verb.
- `lab trust --install` never executed on this machine (smokes use `--cacert`).
- Local tags to eventually clean: none critical (`lab-frankenphp:*` spike images,
  `lab-renderfix:test` already removed).

## 5. TechSpecs — contracts a new dev must not violate

### 5.1 Canonical names (from docs/plans/README.md — single source of truth)
- Go module `spryker-lab`; packages `internal/deploy`, `internal/generate`,
  `internal/stack`, `internal/exec`, `internal/broker`, `cmd/lab`.
- `generate.AppImage = "spryker-lab/app:local"` — defined ONCE (internal/generate).
- `serviceSlug(host)`: strip `.spryker.local`, lowercase, non-alnum→`-`, prefix
  `app-` → `app-yves-eu`. Identical across AppServices/ProxyRoutes/Generate/env.
- `generate.AppServiceNames` = sorted `app-*` slugs only (worker/cli/assets excluded
  by the positive prefix filter). There is NO service named `app`.
- `deploy.DefaultStore()` = first store key (sorted) if `regions.*.stores` exists,
  else `"DE"` (evidenced: real deploy.dev.yml has NO stores key; stores.php base
  store is DE; the region code is NOT a store).
- Compose project: `stack.ProjectName(wd)` → `lab-<dirname>`; exec-family derives the
  SAME way (explicit `--project` wins). Output dir default `.lab` (`--out`).
- Env files: `env/app.env` = LAB_* reference; `env/spryker.env` = reconciled runtime
  contract + generated secrets (0600, generate-if-absent — re-running Generate must
  never rotate secrets).

### 5.2 App image runtime contract (`images/app/README.md` is the living doc)
- Entrypoint chain: `lab-entrypoint.sh` → xdebug ini → memory ini
  (`LAB_PHP_MEMORY_LIMIT`, default 512M) → Caddyfile render (skipped when
  `/etc/frankenphp/Caddyfile` is a read-only mount — probe is `! ( : >> "$OUT" )
  2>/dev/null` in a SUBSHELL, see gotcha G4) → `exec docker-php-entrypoint "$@"`;
  CMD restated `["--config","/etc/frankenphp/Caddyfile","--adapter","caddyfile"]`.
- Env vars: `LAB_ENTRYPOINT` (allowlist `[A-Za-z0-9_]+`, default Yves),
  `LAB_HTTP_PORT` (numeric), `LAB_XDEBUG[_CLIENT_HOST|_CLIENT_PORT]`,
  `LAB_PHP_MEMORY_LIMIT`, plus `APPLICATION_ENV/STORE/CODE_BUCKET` and the
  `SPRYKER_*` contract at runtime.
- `/lab-health` static route must exist in ANY Caddyfile served (the compose
  healthchecks depend on it; pre-seed PHP answers 500).

### 5.3 Service matrix (generated compose)
| Service | Image | Command | Health | Networks | Notes |
|---|---|---|---|---|---|
| `app-<slug>` ×9 | AppImage | (FrankenPHP CMD) | curl /lab-health | default, lab-shared | per-endpoint env: APPLICATION, LAB_ENTRYPOINT, SPRYKER_CODE_BUCKET, served host; per-app Caddyfile `:ro` |
| `cli` | AppImage | sleep infinity | NONE | default | PATH prepends `/app/vendor/bin`; `LAB_PHP_MEMORY_LIMIT=-1` |
| `worker` | AppImage | lab-worker | NONE | default | crontab `:ro` at /etc/lab/crontab; restart unless-stopped; 512M |
| `assets` | node:24 | sh -c "npm ci && npm run yves && npm run zed && npm run mp:build" | — | default | profile `build`, one-shot |
| sidecars | pinned | stock | stock | default | mariadb:11.8, valkey ×2, rabbitmq:4.1-management-alpine, opensearch 1.3.20, mailpit |
| `lab-front-proxy` (own compose) | caddy:2-alpine | stock | — | lab-shared (external) | `/etc/caddy/Caddyfile`; host ports via LAB_PROXY_*_PORT |

### 5.4 Broker contract
- **Broker is RabbitMQ 4.1-management (alpine), NOT LavinMQ.** Phase-0 kept LavinMQ
  as the MVP gated on Phase-1 validation; validation failed it: LavinMQ's mgmt-API
  queue JSON omits `messages_ready` (it uses `ready`), so the stock install's
  `queue:queue:purge-all` (and the RabbitMq queue message-checker, via `QueueInfo`)
  throws `Undefined array key "messages_ready"`. RabbitMQ returns the field. Core AMQP
  publish/consume was unaffected either way; this was purely the mgmt-API Manager path.
- Vhost/namespace `eu-docker`, user `spryker`/`secret` **with `tags:"administrator"`**
  (empty tags = AMQP-only, the mgmt HTTP API 401s; `management` only unlocks *read* —
  the stock install's `queue:permission:set` does `PUT /api/permissions/…` as this user
  and 403s without `administrator`). RabbitMQ restricts its built-in `guest` to
  loopback, so broker-init can't bootstrap as guest over the compose network; the
  broker service instead boots with `RABBITMQ_DEFAULT_USER/PASS`=`spryker`/`secret`
  (creating that admin, remote-capable, on first boot — every `lab up`, no persistent
  volume) and broker-init authenticates as it. Needs a `rabbitmq-diagnostics
  check_port_connectivity` healthcheck (RabbitMQ ships no baked HEALTHCHECK; LavinMQ
  did). `SPRYKER_BROKER_CONNECTIONS` inner object must carry
  `RABBITMQ_{HOST,PORT,USERNAME,PASSWORD,VIRTUAL_HOST}` (bare RabbitMqEnv constant
  names; empty `{}` causes undefined-key warnings). Mgmt port 15672 is intentionally
  NOT host-published — reach it via `docker compose exec cli curl`.

### 5.5 Exec/TTY semantics
- Non-interactive kinds always pass `-T`; only `lab cli` / `lab exec -i` may allocate
  a TTY, and the Runner still downgrades to `-T` when stdin/stdout is not a real
  terminal. NEVER weaken this: it is the guard against the docker-exec no-TTY stall.
- Everything is argv arrays end-to-end; the only `sh -c` is inside containers with
  `shQuote`-escaped constants (broker curl, assets npm chain).

### 5.6 Verification gates (run before calling any slice done)
- Go: `go build ./... && go test ./... && go vet ./... && gofmt -l .` (silent) —
  zero real docker in tests (two injectable seams: `runCmd`/`runExecPlan`/`runCmdOutput`
  in cmd/lab, `generate.ResolveImageDigest`).
- 1c smoke: `SUITE_DIR=<worktree> ./scripts/smoke-up-routing.sh` → SMOKE_OK
  (308 + https 200/30x/401/500; 000/404/502/503 fail).
- 1b image: `images/app/verify-frontcontroller.sh` → FRONTCTL_OK.
- 1e freshness: transfer:generate exit 0 → SIGUSR1 in all 9 app logs +
  cache:empty-all + endpoint still 200.

## 6. Gotchas — hard-won, do not relearn (G-list)

- **G1 watchdog:** any silent >600 s step inside a subagent gets killed. All docker
  build/up/install/long-curl steps run from the controller, foreground/bounded or
  background-Bash. Killed `docker build` clients often leave buildkitd FINISHING the
  layer server-side — retry the build before assuming the work is lost.
- **G2 BuildKit cache:** `docker rmi` of a tag that anchors cached layers can drop
  the ext-compile cache (~20 min–3 h rebuild). Keep at least one tag on the big layers.
- **G3 ENTRYPOINT resets CMD** (Docker semantics). The base CMD must be restated, and
  the entrypoint must chain `exec docker-php-entrypoint "$@"`.
- **G4 busybox shell traps:** `test -w` lies for root on read-only mounts (checks
  permission bits, not EROFS); a redirection error on a POSIX special builtin (`:`)
  is fatal to the whole script even under `!`/`2>/dev/null` — isolate write-probes in
  a SUBSHELL: `! ( : >> "$OUT" ) 2>/dev/null`.
- **G5 curl `%{http_code}`** prints `000` on connection failure — `[0-9]{3}` matches
  it; wait loops must match `[1-5][0-9]{2}`. FrankenPHP's first PHP request per
  process can return a transient empty reply (proxy 502) — retry 502/503 with a 60 s
  per-attempt budget; persistent 502 = upstream unreachable = FAIL.
- **G6 healthcheck inheritance:** compose services on the app image inherit its
  HEALTHCHECK; anything not serving HTTP (`cli`, `worker`) must set
  `healthcheck: {test: [NONE]}` or `up --wait` wedges.
- **G7 local images can't be digest-pinned:** `image: name@sha256:<.Id>` force-pulls
  (daemon matches RepoDigests, not Id) and dies. Never-pushed images emit the plain
  tag + a warning.
- **G8 docker exec is no login shell:** PATH must be baked into the service env
  (`/app/vendor/bin` for cli), and PHP memory_limit must be image/env-managed
  (PHP default 128M breaks `transfer:generate`).
- **G9 mgmt-API tags** (see §5.4) and **curl -f vs 409**: `curl -fsS` fails on 409;
  idempotent PUT paths need the status-checked tolerant form.
- **G10 pipelines mask exit codes:** never judge success of `lab exec ... | tail`;
  check `$?` of the command itself (or `set -o pipefail`).
- **G11 host ports 80/443** belong to the DockerSDK gateway on this machine; the lab
  proxy publishes 8880/8443 via env. `lsof` may not show docker-held ports — ask
  `docker ps` instead.
- **G12 suite main checkout** (`~/www/suite`) is shared infrastructure (other agents,
  spryker_ci_*). Read-only from the generator; containers mount the ISOLATED worktree.
- **G13 the API-Platform Glue cache** is warmed by `GLUE_APPLICATION=… glue
  cache:warmup` — `console api:router:cache:warm-up` warms the WRONG router.
- **G14 zsh `status`** is a read-only variable — don't use it as a shell var name in
  smoke scripts run from zsh (scripts themselves use bash/sh).

## 7. Process artifacts

- Ledger (full history, verdicts, evidence): `.superpowers/sdd/progress.md`
  (gitignored; survives via this handover + git history if lost).
- Task briefs/reports (scratch, overwritten per slice): `.superpowers/sdd/task-N-*.md`.
- The per-slice review flow: task brief → implementer subagent (no docker) →
  controller runs docker verification → commit → review package
  (`scripts/review-package BASE HEAD` from the superpowers skill) → reviewer subagent
  → fix rounds → whole-branch opus review → PR.
