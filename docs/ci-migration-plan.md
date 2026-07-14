# CI migration plan: DockerSDK → `spryker-lab`

Status: **planning only** (investigation + this document; no code changed, no
`lab`/docker run). Author date: 2026-07-14.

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
- Tests then run via `docker/sdk testing codecept …` (with `--ext RunFailed` +
  one guarded `-g failed` rerun for flaky recovery; sharded for robot/cypress).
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
  `LAB_RESTORE_BUDGET_SECONDS` (default 120). Then `lab snapshot verify --manifest
  … --compose …` (format-lock) BEFORE boot, then boot the datastore containers
  bound to `$DATA_DIR`. This is exactly `.github/workflows/golden-smoke.yml`.
- **Host dev: `lab up --seed [--golden <v>] [--migrate]`** — `seedStack` (`seed.go`)
  resolves the newest engine-matching set, format-lock-verifies against the
  compose it will boot (`VerifyGoldenForStack`), refuses to seed a running
  stack, then CoW-clones via `seed-restore.sh`. **macOS/APFS only** — see §3.
- **Full app-tier boot in CI: does NOT exist yet** — see §5 gap #2.

### 2.2 CI-stage → lab-command mapping

| DockerSDK CI stage (today) | Lab equivalent (target) | Where |
|---|---|---|
| `_build-db` + `vendor/bin/install -r ci.build-db.stage1.yml` (build DB dump once) | `lab snapshot build` (`build-golden.sh`) — real install+publish → physical snapshot + manifest | one scheduled/dispatch "golden-build" job |
| `mariadb-dump > eu-docker.sql`; `upload-artifact spryker-app-db` | `bake-golden-image.sh` → `docker push ghcr.io/<org>/lab-golden:<version>` (CI) and/or `lab snapshot export` (dev) | golden-build job |
| `download-artifact spryker-app-db` | `docker pull` + `ci-restore.sh` (budget-gated full copy into `$DATA_DIR`) | each test job |
| `docker/sdk boot <deploy>` + `docker/sdk up -t` with `SPRYKER_PIPELINE=ci.restore-db.stage2` (restore + warmups + `sync:data` + drain) | `lab snapshot verify` (format-lock) → `lab up` bound to the restored `LAB_DATA_DIR` (**new `--profile ci`/no-seed path needed, §5**). Index arrives pre-built in the snapshot, so no per-job `sync:data`+drain. | each test job |
| `docker/sdk testing codecept run …` | `lab testing codecept run …` (`KindTesting`, `runExecLike`) | each test job |
| `docker/sdk export images` (frontend-assets job) | assets baked/cached, or lab's node:24 first-boot build (`--no-assets` to skip); §5 gap #7 | frontend job |
| `save-php-logs` per `spryker_ci_*_1` | lab container-log capture + `upload-artifact` (§5 gap #8) | each test job |
| static checks / PHPStan / npm (`standard-validation`, `js-validation`) | **unchanged** — PHP/npm only, no DB, no DockerSDK | keep as-is |

Static analysis and JS validation do not touch a stack and stay exactly as they
are. The migration is scoped to the DB-build and test-execution jobs.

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
  2. *Linux runner paying the full-copy budget once:* acceptable because the
     build is a one-time, scheduled job, not per-PR. `build-golden.sh` already
     uses `LAB_DATA_VOLUMES=1` + volume export so the *install* writes to native
     volumes; the CoW copy into the golden store is the only full-copy cost, paid
     once. It also `sudo sysctl -w vm.max_map_count=262144` on Linux for OpenSearch.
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

1. **App image not published + no `lab pull` helper (BLOCKER).** `ghcr.io/spryker-sdk/spryker-lab/app:latest`
   does not exist yet (handover). And even with it, `ResolveImageDigest` needs
   every sidecar tag pulled locally first — there is no single `lab pull` command
   to warm them. CI needs either that helper or an explicit pre-pull step.
2. **No full-stack CI boot path (the big one).** `golden-smoke.yml` is
   deliberately **datastores-only** — it boots `database/session/key_value_store/search`
   against the restored `$DATA_DIR` and never starts the app tier. There is no
   `lab up` mode that (a) binds a pre-populated `LAB_DATA_DIR` on Linux, (b)
   skips the macOS-only `--seed` CoW path, and (c) brings up the full FrankenPHP
   app stack for testing. The lifecycle doc calls this the "Phase-3 full-stack CI
   lane" and names a not-yet-existing `lab up --profile ci`. This must be built
   before `lab testing` can run against a golden in CI.
3. **Seeding on Linux is blocked by design.** `lab up --seed` → `seed-restore.sh`
   exits 3 on non-macOS. So the CI boot path in gap #2 must consume a `$DATA_DIR`
   already populated by `ci-restore.sh` (full copy) and bind it — a distinct code
   path from `--seed`. Needs `LAB_DATA_DIR` bind + "data already present, do not
   seed, do not wipe" semantics wired into `up`.
4. **No command-timeout / per-section control on `lab exec`/`console`.** The
   suite recipes pin per-command timeouts (`publish-and-sync: timeout: 2000`) and
   the build path references an implicit 600s install command timeout.
   `internal/exec` (`parse.go`, `options.go`) exposes `--store/--env/--project/
   --out/--xdebug/-i` but **no `--command-timeout`** and no per-section selection
   beyond `install -s` passthrough. CI needs a configurable command timeout to
   avoid killing long publish/drain steps.
5. **Test parallelism / sharding is a workflow concern with no lab support.**
   Today robot shards ×2, cypress generates N=5 shards at runtime
   (`generate-cypress-shards.py`) + SSP. `lab testing` just passes args to
   codecept in one container, so sharding must be re-implemented in the lab
   workflows (matrix + `-g`/`run:filtered`/`--include` passthrough). Confirm
   `run:filtered` and `-g failed` (RunFailed flaky rerun) work unchanged under
   `lab testing`.
6. **Container-log capture + artifact upload.** Current CI's `save-php-logs`
   keys off `spryker_ci_*_1` container names. Lab derives compose project
   `lab-<basename cwd>` (`stack.ProjectName`); there is no documented
   "collect app logs on failure" helper. Needs a lab equivalent or a
   `docker compose logs` step keyed off the lab project name.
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
9. **No automated golden-build/publish workflow.** Only `app-image.yml`
   (app image) and `golden-smoke.yml` (manual `workflow_dispatch` restore smoke)
   exist in lab's `.github/workflows/`. There is no workflow that runs
   `build-golden.sh` → `bake-golden-image.sh` → push on a schedule/dispatch. Must
   be authored (and it depends on suite `master` installing cleanly — see the
   handover blocker below).
10. **Suite `master` cannot currently complete a plain install** (handover
    blocker): `api:generate` fails with a missing
    `NestedObjectPropertyMetadataFactory` class that only exists on an unmerged
    branch. `lab snapshot build` runs a real install, so **the golden-build job
    cannot succeed until suite `master` installs on its own.** This is a suite-code
    issue, not a lab issue, but it gates Phase 1.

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
   at a pinned SHA, ensures `config/Shared/config_local.php` (OAuth) exists
   (handover gap — lab doesn't seed it yet), runs `build-golden.sh`
   (`LAB_DATA_VOLUMES=1`), then `bake-golden-image.sh` →
   `docker push ghcr.io/<org>/lab-golden:<date>-<engine>`.
3. Choose the build host per §3 (macOS self-hosted preferred; Linux one-time
   full-copy acceptable).

Validation gate: `golden-smoke.yml` (already in the repo) run against the new
image is green — `ci-restore.sh` under budget, `lab snapshot verify` format-lock
passes, OpenSearch `*page*` doc-count > 0, `spy_product` count > 0.

Risks: golden build wall-clock at multi-GB scale; drain/quiesce flakiness
(mitigated by the poll-to-zero + generous `--timeout 120`); digest drift between
build and restore (format-lock catches it loudly).

### Phase 2 — Test jobs seed from golden (shadow the existing CI)
Depends on: Phase 1 + **the full-stack boot path** (gap #2/#3 — new `lab up`
mode binding a pre-populated `LAB_DATA_DIR` on Linux, no `--seed`).
Steps:
1. Build the Linux full-stack boot path in lab (`lab up --profile ci` or
   equivalent): bind restored `$DATA_DIR`, skip CoW seed, bring up app tier.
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

**Top gaps lab must close:** (1) publish the missing GHCR app image + a `lab pull`
image-warmer; (2) a Linux full-stack CI boot path that binds a pre-populated
`LAB_DATA_DIR` without the macOS-only `--seed` CoW (today's `golden-smoke.yml` is
datastores-only); (3) `--command-timeout`/section control on `exec`/`console`;
(4) sharding + log-capture + artifact wiring in lab workflows. Plus the external
blocker: suite `master` must install cleanly again before any golden can be built.

**Phased rollout headline:** publish app image (P0) → golden-build+bake job,
gated by `golden-smoke.yml` (P1) → lab test jobs seeded from the golden, run in
shadow beside DockerSDK (P2) → shard/artifacts/required-checks (P3) → retire
DockerSDK CI (P4).
