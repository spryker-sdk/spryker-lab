# CI migration plan: DockerSDK → `spryker-lab`

Status: **lab-side gaps implemented** (branch `ci-migration-gaps`,
2026-07-14): gaps #1 (`lab pull`), #4 (`--command-timeout`), #6 (`lab logs`
workflow wiring), #9 (`golden-build.yml`), #11 (rename finalize), #12 (mount
path in the format-lock) are closed in code, plus the `config_local.php`
auto-seed and the gap-#2 validation lane. **Ownership decision (René,
2026-07-14): the suite consumes lab, never the reverse** — the golden-build
and full-stack-smoke workflows live in the SUITE repo (suite PR), checking
out lab at a pinned ref via one read `LAB_TOKEN` secret; the golden image
lives in the suite org's registry. Lab keeps only its own CI (`app-image.yml`,
`golden-smoke.yml`). Still open: the external gates — suite `master` install
blocker (PR #740), the GHCR app image publish (Phase 0 trigger), the
`LAB_TOKEN` secret in the suite repo, and the suite-repo shadow test jobs
(Phase 2+). Author date: 2026-07-14. Revised same day
after a fact-check against lab `8b6174f` (`/data` mount cutover, new
`logs`/`ps` commands) and suite `origin/master` (blocker re-verified, PR
pointer fixed).

Goal: migrate the suite's GitHub Actions CI from the DockerSDK "build DB once →
restore per job" model to a `spryker-lab` ("lab") golden-set model — build one
real install+publish snapshot, bake it into a GHCR image layer, and have every
test job restore it fast instead of paying an install per job.

Repos studied:
- Lab (Go): `/Users/reneklatt/www/spryker-lab`
- Suite: `/Users/reneklatt/www/suite`

---

## 1. Current-state CI (what we migrate FROM)

The suite's CI is GitHub Actions, driven by `.github/workflows/ci.yml`
(workflow name `SN-CI`). It triggers on `pull_request`, `merge_group` (the real
merge-queue gate), and `workflow_dispatch`. Post-merge compatibility coverage
lives separately in `.github/workflows/compatibility-ci.yml` (`SN-COMPATIBILITY-CI`).

### 1.1 Job graph (`ci.yml`)

| Job | Kind | Notes |
|---|---|---|
| `scan-credentials` | inline | TruffleHog |
| `js-validation` | inline | npm lint/test; gate for the build jobs |
| `frontend-change-detection` | inline | `dorny/paths-filter` |
| `standard-validation` | inline | static checks + PHPStan (5 shards) + touched-modules; PHP-only, **no DB** |
| `build-db` | reuses `_build-db.yml` | **build the DB dump ONCE** |
| `build-frontend` | reuses `_build-frontend.yml` | build assets once |
| `codeception` | reuses `_codeception.yml` | Acceptance & API + Functional |
| `robot-api` | reuses `_robot-api.yml` | sharded ×2, E2E tier |
| `robot-ui` | reuses `_robot-ui.yml` | E2E tier |
| `cypress` | reuses `_cypress.yml` | runtime-generated shards (N=5) + SSP |
| `frontend-assets` | inline | production asset image check via `docker/sdk export images` |

Draft PRs run a light tier (static + build + Codeception); E2E jobs carry
`if: github.event.pull_request.draft == false`. The **merge queue** re-runs the
full suite at merge time — a skipped required check counts as passing, so the
queue is the definitive "everything actually ran" gate. Required-check names are
enumerated in `.github/workflows/README.md` §5.

### 1.2 The "build DB once, restore per job" pattern (the crux)

This is exactly the pattern the golden set replaces.

**Build once — `_build-db.yml` + `config/install/ci.build-db.stage1.yml`:**
- Runs on `ubuntu-latest`. Brings up only MariaDB 11.8 + RabbitMQ via
  `.github/ci-build-db-job-services.docker-compose.yml` (no OpenSearch, no
  Redis — the job sets `SPRYKER_SYNCHRONIZATION_ENABLED: false`).
- `setup-php` (8.4) + `ramsey/composer-install`.
- `vendor/bin/install -r ci.build-db.stage1.yml -s build -s init-storages-per-region -s demodata`.
  `stage1` = transfer/propel/glue-api code generation → `queue:setup` /
  `propel:migrate` → `setup:init-db` + `data:import --config=.../full_EU.yml` +
  `queue:worker:start --stop-when-empty` (`timeout: 2000`).
- Dumps the DB to `eu-docker.sql` with `mariadb-dump` (schema then data, with
  three OAuth tables excluded), then `actions/upload-artifact` name
  `spryker-app-db`, **retention 1 day**.

**Restore per job — `config/install/ci.restore-db.stage2.yml`:** every test job
(`_codeception.yml`, `_robot-api.yml`, `_robot-ui.yml`, `_cypress.yml`) does:
- `actions/download-artifact` `spryker-app-db`, `restore-frontend-assets`.
- `./.github/actions/checkout-docker-sdk`, then
  `docker/sdk boot <deploy.ci.*.yml>` and `docker/sdk up -t` with
  `SPRYKER_PIPELINE: ci.restore-db.stage2` — which overrides the deploy file's
  pipeline so `up` restores instead of installing.
- `stage2` = cache/router/twig warmups + code generation → `queue:setup` +
  `search:setup:sources` → **`load-from-file`** (`mariadb … < eu-docker.sql`) →
  `setup:init-db` (fix auth) → `sync:data` → `queue:worker:start --stop-when-empty`
  (`timeout: 2000`) → glue controller/router cache warmup + api docs.
- Tests then run — codeception via `docker/sdk testing codecept …` (with
  `--ext RunFailed` + one guarded `-g failed` rerun for flaky recovery); the
  robot jobs via Robot Framework and cypress via `npx cypress`, both **outside**
  the app container against the stack's endpoints (sharded), each with their
  own failure-artifact names.
- On failure, `./.github/actions/save-php-logs` captures per-container logs
  (`spryker_ci_*_1`) and uploads `codeception-failed-artifacts`.

`use_build_once` (default `true`) is the one structural knob. `compatibility-ci.yml`
sets it `false` — each job runs a full `docker/sdk up` install because the
build-once restore is shaped for dynamic-store-ON and doesn't reproduce the
dynamic-store-OFF per-store publish/sync.

**DockerSDK surface CI depends on:** `checkout-docker-sdk` action, `docker/sdk boot`,
`docker/sdk up -t`, `docker/sdk testing …`, `docker/sdk export images`,
`SPRYKER_PIPELINE` override, and the `spryker_ci_*_1` container naming.

**Takeaway for the migration:** the DockerSDK model already separates a one-time
build from a fast per-job restore. Lab's golden set is the same shape — build
once (`lab snapshot build`), restore fast per job (`ci-restore.sh`) — but the
restore payload is a *physical datastore snapshot* (DB + Valkey ×2 + OpenSearch)
rather than a logical `.sql` dump, so it also carries a pre-built, complete
search index that stage2 currently has to rebuild with `sync:data` + a queue
drain on every job.

---

## 2. Target architecture on lab (golden-set model)

### 2.1 The three lifecycle phases

**Build the golden ONCE — `lab snapshot build` (`scripts/snapshot/build-golden.sh`).**
A real install+publish, not a logical dump. The script:
1. `lab up` with `LAB_DATA_DIR=$SCRATCH LAB_DATA_VOLUMES=1` — build-data-volume
   mode: the four datastore sidecars (`db`, `session`, `key_value_store`, `os`;
   `generate.DataDirStoreKeys`) back onto native Docker volumes
   (`<project>_<store>_data`) rather than host binds, so install writes at
   VM-native speed instead of paying virtiofs per-fsync cost.
2. Real `lab exec -- install -r docker -s build -s build-development -s
   init-storages-per-store -s init-storages-per-region -s demodata -s acl`
   (timed; exit checked directly).
3. Belt-and-braces publish: `publish:trigger-events` → `queue:worker:start
   --stop-when-empty` → `sync:data`, then **poll the broker to zero** within
   `DRAIN_BUDGET_SECONDS` (default 1200) — a partially-drained queue is never
   snapshotted.
4. Hard asserts: `spy_product` count > 0 (queried against the `database` service
   directly) and the OpenSearch `*page*` index doc-count > 0 (cluster
   green/yellow).
5. Quiesce: `lab down --timeout 120` so a multi-GB OS index flushes translog.
6. Export the build volumes onto the host (`$SCRATCH/<store>`), then **CoW-copy**
   each into the golden store (`cow-copy.sh`), writing `metrics.env`.
7. Go side (`internal/snapshot`) writes `manifest.json` — `version`, `engine`,
   `suite_sha`, digest-pinned `images` per store, and `metrics`
   (`Manifest`/`Metrics` in `manifest.go`).

**Publish the golden.** Two distribution paths (see `docs/golden-set-lifecycle.md`):
- **CI / cross-machine: bake into a GHCR OCI image** —
  `scripts/snapshot/bake-golden-image.sh` builds `FROM scratch` with the four
  store dirs + `manifest.json` COPY'd in, pushes to
  `ghcr.io/<org>/lab-golden:<version>`. Rationale: content-addressed layer dedup,
  `docker pull` resume/caching on runners, no artifact size cap.
- **Dev-to-dev: `lab snapshot export`** → `<version>.golden.tar.gz` (manifest-first
  gzip tar; ~536 MB for the demo set). `lab snapshot import` unpacks into
  `~/.lab/golden/` in ~1 min, refusing an already-present version and validating
  the manifest format-lock (`archive.go`).

**Restore fast per job.**
- **Datastores only (exists today): `scripts/snapshot/ci-restore.sh`** — `docker
  pull` the baked image, `docker create`, `docker cp /golden/<store>` into
  `$DATA_DIR` for each store + `manifest.json`. Timed and gated by
  `LAB_RESTORE_BUDGET_SECONDS` (default 120). The script does ONLY that
  pull + budgeted copy. The `lab snapshot verify --manifest … --compose …`
  format-lock check BEFORE boot, and the datastore boot bound to `$DATA_DIR`,
  are wired in `.github/workflows/golden-smoke.yml` — NOT in the script — so
  every new test-job workflow must wire them explicitly too.
- **Host dev: `lab up --seed [--golden <v>] [--migrate]`** — `seedStack` (`seed.go`)
  resolves the newest engine-matching set, format-lock-verifies against the
  compose it will boot (`VerifyGoldenForStack`), refuses to seed a running
  stack, then CoW-clones via `seed-restore.sh`. **macOS/APFS only** — see §3.
- **Full app-tier boot in CI: not yet proven** — the `LAB_DATA_DIR` bind
  itself already exists in plain `lab up`; what's missing is validation —
  see §5 gap #2.

### 2.2 CI-stage → lab-command mapping

| DockerSDK CI stage (today) | Lab equivalent (target) | Where |
|---|---|---|
| `_build-db` + `vendor/bin/install -r ci.build-db.stage1.yml` (build DB dump once) | `lab snapshot build` (`build-golden.sh`) — real install+publish → physical snapshot + manifest | one scheduled/dispatch "golden-build" job |
| `mariadb-dump > eu-docker.sql`; `upload-artifact spryker-app-db` | `bake-golden-image.sh` → `docker push ghcr.io/<org>/lab-golden:<version>` (CI) and/or `lab snapshot export` (dev) | golden-build job |
| `download-artifact spryker-app-db` | `docker pull` + `ci-restore.sh` (budget-gated full copy into `$DATA_DIR`) | each test job |
| `docker/sdk boot <deploy>` + `docker/sdk up -t` with `SPRYKER_PIPELINE=ci.restore-db.stage2` (restore + warmups + `sync:data` + drain) | `lab snapshot verify` (format-lock) → `lab up` bound to the restored `LAB_DATA_DIR` (**bind exists in plain `up`; needs validation, §5 gap #2**). Index arrives pre-built in the snapshot, so no per-job `sync:data`+drain. | each test job |
| `docker/sdk testing codecept run …` | `lab testing codecept run …` (`KindTesting`, `runExecLike`) | each test job |
| `docker/sdk export images` (frontend-assets job) | assets baked/cached, or lab's node:24 first-boot build (`--no-assets` to skip); §5 gap #7 | frontend job |
| `save-php-logs` per `spryker_ci_*_1` | `lab logs` (exists since `8b6174f`) + `upload-artifact` wiring (§5 gap #6) | each test job |
| static checks / PHPStan / npm (`standard-validation`, `js-validation`) | **unchanged** — PHP/npm only, no DB, no DockerSDK | keep as-is |

Static analysis and JS validation do not touch a stack and stay exactly as they
are. The migration is scoped to the DB-build and test-execution jobs.

Runner caveat on the `docker/sdk testing` row: only `_codeception.yml` runs
tests through `docker/sdk testing codecept` (RunFailed + `-g failed` rerun).
Robot runs Robot Framework and cypress runs `npx cypress`, both outside the app
container — their migration is mostly "stack up + endpoint/hostname wiring",
not `lab testing`.

---

## 3. The Linux / ext4 CoW caveat

`scripts/snapshot/cow-copy.sh` is explicit: on Darwin it does `cp -c` (APFS
clonefile, true CoW); on Linux it probes `cp --reflink=always` and, when the
filesystem has no reflink, **falls back to a full `cp -R`**, printing
`COW=NONE-full-copy (fs has no reflink, e.g. ext4 on ubuntu-latest)`.
GitHub-hosted `ubuntu-latest` runners are ext4 — **there is no CoW on them.**

Consequences and how the design already handles them:

- **`lab up --seed` is unusable on CI runners.** `seed-restore.sh` hard-refuses a
  non-macOS host (`exit 3`, "Use the baked golden image-layer restore for CI").
  `build-golden.sh` also `die`s on a `NONE-full-copy` verdict on the host build
  path. So the host CoW path is macOS-only by construction.
- **CI restore is an honest, budget-gated full copy.** `ci-restore.sh` does a
  `docker cp` out of a pulled layer — a real full copy — timed and failed if it
  exceeds `LAB_RESTORE_BUDGET_SECONDS` (default 120s). Its header calls this out
  ("HONESTY NOTE … not CoW … The control is the time budget"). The baked-image
  approach sidesteps *per-job re-download* cost via `docker pull` layer caching,
  but the copy-into-`$DATA_DIR` is still O(dataset) per job — the budget is what
  keeps that honest, not a CoW claim. Running datastores directly off the
  overlay layer is deliberately avoided (file-granular overlayfs copy-up on
  multi-GB `.ibd` files).
- **Where the golden gets BUILT:**
  1. *macOS self-hosted (recommended for the build):* APFS CoW makes the
     snapshot copy cheap; this is the fast, natural build host. Cost: needs a
     maintained self-hosted runner.
  2. *Linux runner:* **possible since the gap-#11 fix** — `build-golden.sh`
     probes CoW once; on a non-CoW filesystem (ext4 `ubuntu-latest`) it
     finalizes scratch→golden with a same-device `mv` (an O(1) rename, not a
     copy, so the "never silently full-copy" invariant holds; non-CoW AND
     cross-device still dies). The suite's `lab-golden-build.yml` places
     `SCRATCH` and `LAB_GOLDEN_ROOT` under the same `RUNNER_TEMP` mount for
     exactly this.
     `build-golden.sh` already uses `LAB_DATA_VOLUMES=1` + volume export so
     the *install* writes to native volumes, and it already
     `sudo sysctl -w vm.max_map_count=262144` on Linux for OpenSearch.
  3. *Container image build:* `bake-golden-image.sh` runs anywhere Docker runs;
     it consumes an already-built `$GOLDEN_DIR`, so the build host still has to
     produce that dir first (option 1 or 2).
- **Format-lock / digest matching.** A golden set is physically locked to the
  exact engine builds it was created on. `manifest.Validate()` requires every
  store image be digest-pinned (`@sha256:`); `VerifyGoldenForStack`
  (`restore.go`) refuses to seed/boot unless each store's `manifest.Images[...]`
  digest equals the digest the compose will actually run (resolved via
  `ResolveStoreDigests` → `docker image inspect`). Any pinned engine-image bump
  invalidates **every** existing golden set (a hard format-lock boundary, per the
  lifecycle doc). The manifest also carries `suite_sha`; `lab up --seed` runs
  `propel:migration:check` and warns (or `--migrate` applies) when the current
  suite HEAD has migrations the golden doesn't reflect (`checkMigrations` in
  `seed.go`). CI must therefore pin: (a) the suite SHA the golden was built at,
  and (b) the datastore image digests, and rebuild the golden whenever either the
  schema/demodata drifts broadly or a datastore digest bumps.
- **Known format-lock hole (post-plan finding): the app mount path is NOT
  locked.** The 2026-07 `/app` → `/data` cutover (lab commit `8b6174f`, caveat
  recorded in `7ac6863`) invalidated every previously built golden — Spryker
  bakes absolute paths into `data/cache/**` during install, so an `/app`-built
  golden 500s at runtime under `/data` (`filemtime(): stat failed for /app/…`)
  — and `lab snapshot verify` passed anyway, because the lock covers only
  datastore digests + `suite_sha`. See gap #12. Every golden used by this
  migration must be built at the post-cutover `/data` layout.

---

## 4. Registry & artifacts

- **App image — `ghcr.io/spryker-sdk/spryker-lab/app:latest`.**
  `.github/workflows/app-image.yml` builds the multi-arch (amd64+arm64)
  FrankenPHP image and pushes `:latest` + `:sha-<sha>` on pushes touching
  `images/app/**`. **BLOCKER (handover finding):** as of the handover
  (`docs/handover-suite-master-blocker.md`), this tag **does not exist on GHCR** —
  `docker login` then pull returns `manifest unknown`; it was worked around
  locally with `docker build … spryker-lab/app:local`. **Publishing this image is
  prerequisite #0** for any lab-based CI that boots the app tier.
- **Sidecar images must be pre-pulled by exact tag.** `internal/generate/images.go`
  `ResolveImageDigest` requires each sidecar image (`mariadb:11.8`,
  `valkey/valkey:8-alpine`, `opensearchproject/opensearch:1.3.20`,
  `rabbitmq:4.1-management-alpine`, `axllent/mailpit`, `caddy:2-alpine`, `node:24`)
  already present locally *by the tag it references* (`docker image inspect`),
  not merely by digest. On a clean runner this fails unless CI pre-pulls them
  (see §5 gap #1 — a `lab pull` helper).
- **Golden image — `ghcr.io/<org>/lab-golden:<version>`.** Produced by
  `bake-golden-image.sh`; `<version>` is `YYYY-MM-DD-<engine>` (e.g.
  `2026-07-14-mariadb`). Content-addressed layers dedup across versions; runners
  `docker pull` with resume/cache. The manifest rides inside the layer so
  `ci-restore.sh` can `lab snapshot verify` the format-lock *before* boot.
- **Dev sharing / versioning — `lab snapshot export`/`import`.** Manifest-first
  gzip tar; `import` refuses a colliding version and validates the format-lock.
  Retention on the host via `lab snapshot prune --keep <n>` (default 2, refuses
  `--keep 0`). Golden images on GHCR should carry their own retention policy
  (keep last N tags); goldens are large and multiply per engine.
- **Test-output artifacts** stay on GitHub Actions `upload-artifact` (logs,
  `_output`, flaky report), same as today.

---

## 5. Gaps in lab for a real CI (specific)

Ordered roughly by blocking severity.

1. **App image not published + no `lab pull` helper (BLOCKER).**
   *Helper half CLOSED (2026-07-14):* `lab pull` now warms every sidecar tag
   `ResolveImageDigest` inspects plus the app image (GHCR pull + retag via the
   same ensureAppImage path `up` uses); already-present tags are never
   re-pulled (a moved tag would format-lock-invalidate existing goldens).
   *Still open:* `ghcr.io/spryker-sdk/spryker-lab/app:latest` does not exist on
   GHCR — publishing it (run `app-image.yml`) is still prerequisite #0.
2. **Full-stack CI boot path is unproven (smaller than first assessed).**
   `golden-smoke.yml` is deliberately **datastores-only** — it boots
   `database/session/key_value_store/search` against the restored `$DATA_DIR`
   and never starts the app tier. But the binding mechanism already exists: a
   plain `lab up` host-binds `LAB_DATA_DIR` on any OS by default
   (`dataDirMount`, `internal/generate/compose.go`; dir resolved from the
   `LAB_DATA_DIR` env) — `--seed` only layers the macOS CoW clone + format-lock
   on top. What's actually missing: (a) confirmed "data already present — do
   not wipe, do not re-init" semantics for `up` over a pre-populated dir,
   (b) `lab snapshot verify` wired before boot in the test-job workflows
   (today only `golden-smoke.yml` does that), and (c) evidence the full
   FrankenPHP app tier boots and serves against restored data on Linux.
   Likely no new `lab up --profile ci` flag is needed — that name comes from
   `golden-smoke.yml`'s header comment; the lifecycle doc just calls this the
   Phase-3 deliverable. Validate & harden, not build-from-scratch.
   *Validation lane AUTHORED (2026-07-14, lives in the SUITE repo):*
   `lab-full-stack-smoke.yml` does exactly (a)+(b)+(c): ci-restore →
   `lab generate` → `lab snapshot verify` (digests + mount path) → plain
   `lab up` over the restored `LAB_DATA_DIR` → console/DB/search/storefront
   asserts. Needs a golden + the app image for its first run.
3. **Seeding on Linux is blocked by design (unchanged, but narrower).**
   `lab up --seed` → `seed-restore.sh` exits 3 on non-macOS. CI therefore
   consumes a `$DATA_DIR` already populated by `ci-restore.sh` and binds it via
   the plain `lab up` path (gap #2) — the bind exists; only the
   no-wipe/no-re-init guarantee needs validating.
4. **No command-timeout on `lab exec`/`console` — CLOSED (2026-07-14).**
   `--command-timeout <secs>` is now a shared flag on exec/console/cli/testing:
   it wraps the in-container command in `timeout <secs>` (busybox + GNU
   compatible) so the container-side process is actually killed — killing only
   the docker-compose-exec client would orphan it. Per-section selection beyond
   `install -s` passthrough remains out of scope (the recipes' own `timeout:`
   keys still apply inside `vendor/bin/install`).
5. **Test parallelism / sharding is a workflow concern with no lab support.**
   Today robot shards ×2, cypress generates N=5 shards at runtime
   (`generate-cypress-shards.py`) + SSP. `lab testing` just passes args to
   codecept in one container, so sharding must be re-implemented in the lab
   workflows (matrix + `-g`/`run:filtered`/`--include` passthrough). The
   RunFailed/`-g failed` rerun concern is **codeception-only**; robot and
   cypress run outside the app container and mostly need endpoint/hostname
   parity. Confirm `run:filtered` and `-g failed` work unchanged under
   `lab testing` for codeception.
6. **Container-log capture + artifact upload — CLOSED (2026-07-14).**
   `lab logs`/`ps`/`restart`/`stop` exist since `8b6174f`; the on-failure
   `lab logs --tail 2000` + `upload-artifact` wiring now ships in the suite's
   `lab-golden-build.yml` and `lab-full-stack-smoke.yml` (the template the
   suite-side test jobs copy), replacing `save-php-logs`/`spryker_ci_*_1`.
7. **Frontend assets story for CI.** `_build-frontend` builds assets once and
   test jobs restore from cache. Lab builds assets on first boot via its own
   node:24 service (`--no-assets` skips). Either bake assets into the golden /
   app image, or accept a first-boot asset build per job (slower). Needs a
   decision + mechanism.
8. **Exit-code contract is partial.** `lab snapshot verify` has a clean contract
   (2 usage / 1 fail / 0 ok, `runSnapshotVerify`) and `runExecLike` returns the
   child exit code. But `lab up`/`lab up --seed` failure exit codes are not
   documented as a contract CI can gate on; the flaky-rerun + "don't mask a
   crash" logic lives in the suite workflow shell, not lab.
9. **No automated golden-build/publish workflow — CLOSED (2026-07-14), lives
   in the SUITE repo** (ownership decision: the suite consumes lab, never the
   reverse — mirrors the suite CI's DockerSDK-checkout pattern).
   `lab-golden-build.yml` (weekly schedule + `workflow_dispatch`): suite
   checkout (own repo, free) + lab checkout at a pinned ref (`LAB_TOKEN`) →
   `lab pull` → `lab snapshot build` (rename finalize on ext4) →
   `bake-golden-image.sh` with `BAKE_PUSH=0` → **restore-validate the local
   image first** (ci-restore + format-lock verify + datastore boot + asserts)
   → only then push `ghcr.io/spryker/suite/lab-golden:<version>` (own-org
   registry, plain `GITHUB_TOKEN`). Still depends on suite `master` installing
   cleanly (gap #10).
10. **Suite `master` cannot currently complete a plain install** (handover
    blocker): `api:generate` fails with a missing
    `NestedObjectPropertyMetadataFactory` class that only exists on an unmerged
    branch. Re-verified 2026-07-14: the classes live on **PR #740**
    (`bugfix/cc-39249-api-platform-yaml-lacks-typed-nested-object`, still open)
    — NOT PR #818 as the handover says (#818 is a different, already-merged
    canonical-objects PR) — and `origin/master` still has zero references to
    the class. `lab snapshot build` runs a real install, so **the golden-build
    job cannot succeed until suite `master` installs on its own.** This is a
    suite-code issue, not a lab issue, but it gates Phase 1.
11. **`build-golden.sh` cannot run on a non-CoW filesystem — FIXED
    (2026-07-14): zero-copy rename finalize.** The finalize step now probes
    CoW once; on a CoW fs it `cow-copy.sh`'s per store as before, on a non-CoW
    fs with `$SCRATCH` and the golden dir on the same device it `mv`'s each
    store (an O(1) rename — not a copy, so the "never silently full-copy"
    invariant holds; the mode lands in `metrics.env` as `FINALIZE_MODE`), and
    non-CoW + cross-device still dies with placement guidance. `cow-copy.sh`
    and `seed-restore.sh` are untouched — a move fallback inside `cow-copy.sh`
    would let a seed-restore destroy the golden store. Dev-Mac behavior is
    unchanged (clonefile branch still wins).
12. **App mount path is not part of the format-lock — FIXED (2026-07-14).**
    `manifest.json` now carries `app_mount_path` (written from
    `generate.SuiteMountPath` at build time); `Validate()` requires it (an old
    manifest without it fails loudly with a rebuild instruction — those goldens
    predate the cutover and are invalid anyway) and `VerifyGoldenForStack`
    refuses a golden whose recorded mount differs from the stack's. The next
    layout change fails at verify time, not with runtime 500s.

---

## 6. Phased rollout (executable)

Each phase has explicit steps, a validation gate that must be green before the
next phase, and the main risks.

### Phase 0 — Publish the app image + image warming (prerequisite)
Steps:
1. Run `.github/workflows/app-image.yml` (push to `images/app/**` or
   `workflow_dispatch`) to publish `ghcr.io/spryker-sdk/spryker-lab/app:latest`
   and `:sha-<sha>`. Confirm the tag resolves on GHCR.
2. Add a `lab pull` helper (or a documented CI pre-pull step) that warms every
   sidecar tag `ResolveImageDigest` inspects. (Gap #1.)

Validation gate: on a clean `ubuntu-latest` runner, `docker pull` the app image
succeeds and `lab generate`/`lab up` resolve all image digests without a
`manifest unknown` or missing-local-tag error.

Risks: multi-arch build time (~20 min compile layers — mitigated by GHA layer
cache, already configured); GHCR auth/permissions (`packages: write`).

### Phase 1 — Golden-build job (build once, bake, publish)
Depends on: Phase 0, **and suite `master` installing cleanly** (gap #10 blocker).
Steps:
1. Resolve the suite-master install blocker (handover doc) so `install -r docker`
   completes `api:generate`.
2. Author a lab workflow (schedule + `workflow_dispatch`) that: checks out suite
   at a pinned SHA, runs `build-golden.sh` (which now auto-seeds an absent
   `config/Shared/config_local.php` with the suite's committed dev-only OAuth
   values), then `bake-golden-image.sh` →
   `docker push ghcr.io/spryker/suite/lab-golden:<date>-<engine>`.
   *DONE (2026-07-14):* the suite's `lab-golden-build.yml` (gap #9).
3. Choose the build host per §3 (macOS self-hosted works today; a Linux runner
   needs the gap #11 rename-finalize fix first).

Note: every golden must be built at the post-cutover `/data` mount (lab
`8b6174f`) — all pre-cutover goldens are invalid, and the format-lock does not
catch that (§3, gap #12).

Validation gate: `golden-smoke.yml` (already in the repo) run against the new
image is green — `ci-restore.sh` under budget, `lab snapshot verify` format-lock
passes, OpenSearch `*page*` doc-count > 0, `spy_product` count > 0.

Risks: golden build wall-clock at multi-GB scale; drain/quiesce flakiness
(mitigated by the poll-to-zero + generous `--timeout 120`); digest drift between
build and restore (format-lock catches it loudly).

### Phase 2 — Test jobs seed from golden (shadow the existing CI)
Depends on: Phase 1 + **the validated full-stack boot path** (gap #2/#3 —
plain `lab up` over a pre-populated `LAB_DATA_DIR`, no `--seed`).
Steps:
1. Validate & harden the Linux full-stack boot path (gap #2): plain `lab up`
   already binds a pre-populated `LAB_DATA_DIR`; confirm no-wipe/no-re-init
   semantics, wire `lab snapshot verify` before boot in the workflow, prove
   the app tier serves. Add a flag only if a real gap forces one.
2. Add lab-based `codeception`/`robot`/`cypress` jobs that: `ci-restore.sh` →
   `lab snapshot verify` → `lab up` (bound) → `lab testing codecept run …`.
   Add command-timeout + log-capture support (gaps #4, #6).
3. Run these **in parallel with** the existing DockerSDK jobs (shadow mode; not
   yet required checks).

Validation gate: lab jobs reproduce DockerSDK pass/fail on a representative set
of PRs (green-for-green, red-for-red) over an agreed soak window; per-job
wall-clock ≤ the DockerSDK restore path.

Risks: full-stack boot instability; asset build cost per job (gap #7);
behavioral gaps between the stage2-restored index and the snapshot-carried index
(should be *fewer* moving parts, but must be verified against real tests).

### Phase 3 — Parallelism, artifacts, required checks
Steps:
1. Re-implement robot ×2 / cypress N=5 + SSP sharding as lab-workflow matrices
   with `-g`/`run:filtered`/`--include` + `RunFailed` flaky-rerun passthrough
   (gap #5); wire `_output`/log `upload-artifact` (gap #6/#8).
2. Add the lab jobs to the `master` ruleset required checks and the merge queue;
   keep draft-tiering.
3. Author the automated golden-refresh cadence (schedule) + `prune`/GHCR
   retention (gap #9).

Validation gate: full lab pipeline green through the merge queue on a real
merge; required-check names updated in `.github/workflows/README.md` §5 and the
ruleset.

Risks: required-check name churn (a skipped required check counts as passing —
keep the merge-queue re-run gate); shard-count constant drift.

### Phase 4 — Retire DockerSDK CI
Steps:
1. Remove `use_build_once`/DockerSDK paths from `_codeception.yml`,
   `_robot-*.yml`, `_cypress.yml`; delete `_build-db.yml`, `ci.build-db.stage1.yml`,
   `ci.restore-db.stage2.yml`, the `checkout-docker-sdk` action, and
   `ci-build-db-job-services.docker-compose.yml`.
2. Migrate `compatibility-ci.yml` (postgres/dms-off) onto lab goldens **or** an
   explicit lab full-install path — note the build-once caveat there is about
   per-store publish/sync, which the golden carries by construction, so this may
   *simplify*.
3. Update required checks + `README.md`; remove the DockerSDK-specific
   `spryker_ci_*_1` log paths.

Validation gate: two consecutive weeks of green lab-only CI on `master` with no
DockerSDK fallback; compatibility CI covered.

Risks: losing the DockerSDK safety net — keep it disabled-but-present for one
release before deletion; ensure compatibility axis is fully covered first.

---

## Headline

**Current CI:** build the DB dump once (`_build-db.yml` + `ci.build-db.stage1.yml`
→ `eu-docker.sql` artifact), then every DockerSDK test job restores it via
`docker/sdk up` + `ci.restore-db.stage2.yml` (which re-runs cache warmups +
`sync:data` + a queue drain), sharded, behind draft-tiering + a merge queue.

**Target lab flow:** build one real install+publish physical snapshot
(`lab snapshot build`), bake it to `ghcr.io/<org>/lab-golden:<version>`, and have
each test job `ci-restore.sh` (budget-gated full copy) → `lab snapshot verify`
(format-lock) → `lab up` (bound to the restored data) → `lab testing`. The
snapshot carries a complete search index, so per-job `sync:data`+drain disappears.

**Implementation state (2026-07-14):** lab side (`ci-migration-gaps`, PR #7):
`lab pull`, `--command-timeout`, the rename finalize, the mount-path
format-lock, the `config_local.php` auto-seed, validate-before-push knobs in
`ci-restore.sh`/`bake-golden-image.sh`. Suite side (suite PR): the consumer
workflows `lab-golden-build.yml` and `lab-full-stack-smoke.yml` — the suite
consumes lab, never the reverse. **What remains:** (1) publish the GHCR app
image (run `app-image.yml` — Phase 0); (2) add the `LAB_TOKEN` secret to the
suite repo (read PAT for spryker-sdk/spryker-lab code + packages); (3) suite
`master` must install cleanly again (missing classes sit on still-open suite
PR #740) — then dispatch `lab-golden-build.yml` and `lab-full-stack-smoke.yml`
end to end; (4) the suite-repo shadow test jobs + sharding matrices (Phase
2/3) and the eventual DockerSDK retirement (Phase 4).

**Phased rollout headline:** publish app image (P0) → golden-build+bake job,
gated by `golden-smoke.yml` (P1) → lab test jobs seeded from the golden, run in
shadow beside DockerSDK (P2) → shard/artifacts/required-checks (P3) → retire
DockerSDK CI (P4).
