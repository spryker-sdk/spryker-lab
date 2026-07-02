# Spryker Lab — Phase 1f: Worker + Scheduler, Broker-Init, Frontend Assets Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking. **Execution note:** every step that touches a real Docker stack (marked **[STACK]**) can stall a subagent past the 600 s tool limit — run those foreground/bounded from the controller.

**Goal:** Close the three gaps between "boots" and "usable" that the 2026-07-02 plan
review identified as week-one blockers for any Spryker dev:

1. **Worker + scheduler** — without a running `queue:worker:start`, publish-and-sync
   never drains (a Backoffice edit never reaches storefront storage/search); without
   cron-driven `oms:check-condition`/`oms:check-timeout`, orders never advance.
   Jenkins is dropped as a component; its *function* lands here.
2. **Broker-init** — the golden snapshot (1d) intentionally excludes broker state, and
   LavinMQ 2.0 ignores `LAVINMQ_DEFAULT_USER/PASSWORD` (Phase-0 Spike C), so a seeded
   boot has no vhost, no `spryker` user, and no queues until something creates them.
3. **Frontend assets** — Node stays out of the app image (1b amendment 2); Yves /
   Backoffice / MerchantPortal render broken without built `public/*/assets`.

**Architecture:** Three additions to the 1c-generated stack, all emitted by the Go
generator so they stay deterministic and golden-testable: (a) a **`worker` compose
service** (the `AppImage`, command overridden to a small supervisor script that runs
`queue:worker:start` in a restart loop and **supercronic** on a generated crontab);
(b) a **broker-init step inside `lab up`** (Go code shelling to the broker mgmt API +
`lab exec console queue:setup`, idempotent); (c) a **one-shot `assets` compose
service** (`node:24`, compose profile `build`) plus `lab assets` and a first-boot
trigger in `lab up`. New CLI surface: `lab assets`, `lab jobs run [job]`.

**Tech Stack:** Go 1.22+ (same binary; no new Go deps), `gopkg.in/yaml.v3`,
[supercronic](https://github.com/aptible/supercronic) (single static binary, added to
the 1b image in a dedicated layer — it is only *executed* in the worker service),
`node:24` (official image, pinned by digest at generate time like every other image).

**Design spec:** `docs/design.md` ("Background processing", "Frontend assets", broker-init under "Boot & seeding")
**Phase-0 decisions:** `docs/phase0-decision.md` (carried items 6–8)
**Builds on:** 1c (`lab up`, `AppServices`, `SprykerEnv`, `composeService`), 1e (`lab exec` plumbing — reused for `queue:setup`, `jobs run`, and the assets fallback path).
**Real references (read-only):** `~/www/suite/config/Zed/cronjobs/`, `~/www/suite/package.json` + frontend build entry points, `~/www/suite/deploy.dev.yml` (`node: 24`, `npm: 10`, `assets: mode: development`).

## Global Constraints

- Open-source components only. No Jenkins, no proprietary schedulers.
- Work only in `~/www/spryker-lab`; read the suite read-only from the plan/generator
  (the running containers write to the user's worktree — that is theirs).
- No Jira keys or ticket numbers in source or comments.
- **The worker is part of the default profile — local AND `ci`.** P&S-dependent
  tests need it; only the front-proxy/Mailpit-UI/dev-GUIs drop out in `ci`.
- **Broker-init is idempotent** and safe to run on every `lab up` (vhost/user
  create-if-absent via the mgmt API, then `queue:setup` which is itself idempotent).
- **Scheduler jobs run through an allowlist.** `config/Zed/cronjobs` contains jobs
  that only make sense on real infrastructure; the generator derives the crontab
  from the suite definitions but only emits allowlisted jobs (start:
  `oms:check-condition`, `oms:check-timeout`, `queue:worker:start` is NOT cron — it
  is the supervised loop). Extending the allowlist is a config change, not code.
- Generation stays deterministic (golden-file testable); images pinned by digest at
  generate time (1c amendment 6).

---

### Task 1: broker-init — vhost + user via mgmt API, then `queue:setup`

**Files:**
- Create: `~/www/spryker-lab/internal/broker/init.go`
- Test: `~/www/spryker-lab/internal/broker/init_test.go`
- Modify: `~/www/spryker-lab/cmd/lab/main.go` (`up` calls broker-init after sidecars are healthy, before app services are awaited)

**Interfaces:**
- `func InitPlan(cfg *deploy.Config) []HTTPCall` — pure: the ordered mgmt-API calls
  (`PUT /api/vhosts/<ns>`, `PUT /api/users/spryker`, `PUT /api/permissions/<ns>/spryker`)
  built from the deploy file's broker namespace + creds. Bootstrap auth uses the
  image's initial `guest` account (LavinMQ permits remote guest — Spike C), then the
  created `spryker` user for verification.
- `func Init(baseURL string, client *http.Client, plan []HTTPCall) error` — executes,
  treating 201/204 *and* "already exists" responses as success (idempotent).
- `lab up` then runs `lab exec -- console queue:setup` (via the 1e runner) to declare
  queues/exchanges.

- [ ] **Step 1: failing unit tests** — `InitPlan` golden (exact method/path/body list
  from the 1a fixture: vhost `eu-docker`, user `spryker`/`secret`, permissions `.*`);
  `Init` against `httptest.Server` asserting idempotency (second run with 409-style
  "exists" responses still returns nil) and hard failure on 401/5xx.
- [ ] **Step 2: implement; tests pass.**
- [ ] **Step 3: wire into `up`** — after `compose up --wait` on sidecars, before the
  app-service wait: broker-init, then `queue:setup`. `--no-broker-init` opt-out flag.
- [ ] **Step 4 [STACK]: acceptance** — on a fresh stack:
  `curl -fsS -u spryker:secret http://localhost:15672/api/queues/eu-docker` (via the
  cli service) returns HTTP 200 with a non-empty queue list, twice in a row
  (idempotency). Expected output recorded; a 401 or empty list FAILS.
- [ ] **Step 5: Commit.**

---

### Task 2: `worker` compose service — supervised queue worker

**Files:**
- Create: `~/www/spryker-lab/images/app/rootfs/usr/local/bin/lab-worker` (POSIX sh supervisor)
- Modify: `~/www/spryker-lab/images/app/Dockerfile.alpine` (COPY supercronic + lab-worker; a layer, no default-CMD change)
- Modify: `~/www/spryker-lab/internal/generate/appservices.go` (+ emit `worker`)
- Test: extend `~/www/spryker-lab/internal/generate/appservices_test.go`

**Interfaces:**
- `worker` service: `AppImage`, command `["lab-worker"]`, the same suite mount + full
  `SprykerEnv` as the cli service, `depends_on` sidecars healthy, `restart:
  unless-stopped`, networks `default`. Added to `generate.AppServiceNames`? **No** —
  it serves no HTTP and needs no SIGUSR1 reload; codegen freshness reaches it because
  `lab-worker` restarts its child loop.
- `lab-worker`: runs (a) `vendor/bin/console queue:worker:start` in a
  `while true; do …; sleep 1; done` restart loop (the command exits when idle-empty
  under some configs — the loop is the supervisor), and (b) `supercronic
  /etc/lab/crontab` in the background if the crontab exists. Signals: `TERM`
  forwarded to both children.

- [ ] **Step 1: failing generator test** — `AppServices` output contains `worker`
  with the exact command/mounts/env; golden updated.
- [ ] **Step 2: write `lab-worker` + Dockerfile layer; generator emits the service.**
- [ ] **Step 3 [STACK]: acceptance — P&S actually drains.** With a seeded (or
  installed) stack up: `lab exec -- console publish:trigger-events`, then within a
  bounded wait (≤120 s) the broker mgmt API reports `messages == 0` across queues
  **without** any manual `queue:worker:start` — the worker did it. A stuck non-zero
  depth FAILS.
- [ ] **Step 4: Commit.**

---

### Task 3: scheduler — supercronic crontab derived from the suite

**Files:**
- Create: `~/www/spryker-lab/internal/generate/crontab.go` + `crontab_test.go`
- Create: `~/www/spryker-lab/internal/generate/cron_allowlist.go` (the allowlist, one obvious place)
- Modify: `Generate()` to emit `<outDir>/crontab` (mounted at `/etc/lab/crontab` in the worker service)

**Interfaces:**
- `func Crontab(c *deploy.Config, jobs []CronJob) string` — deterministic crontab
  text; `CronJob{Name, Schedule, Command, Store string}`.
- `func SuiteCronJobs(suiteDir string) ([]CronJob, error)` — parses the suite's
  `config/Zed/cronjobs` definitions (**verify the real format against
  `~/www/suite/config/Zed/cronjobs/*` before implementing** — the DockerSDK/Jenkins
  format is PHP; if walking it from Go is disproportionate, fall back to a
  hand-maintained default set (`oms:check-condition` + `oms:check-timeout` every
  minute per store) and record that as the documented MVP scope), filtered through
  the allowlist.
- `lab jobs run [job]` — one-shot execution of a named crontab entry through the 1e
  runner (`lab exec` semantics), listing available jobs with no arg.

- [ ] **Step 1: failing tests** — allowlist filtering, deterministic output, golden
  crontab for the fixture.
- [ ] **Step 2: implement; `Generate()` emits the crontab; worker mounts it.**
- [ ] **Step 3 [STACK]: acceptance** — `lab jobs run oms:check-condition` exits 0
  against the running stack; `docker compose logs worker` shows supercronic firing
  the scheduled entries at their cadence (observe ≥2 firings, bounded wait).
- [ ] **Step 4: Commit.**

---

### Task 4: `assets` builder service + `lab assets` + first-boot trigger

**Files:**
- Modify: `~/www/spryker-lab/internal/generate/appservices.go` (+ emit `assets`, compose profile `build`)
- Modify: `~/www/spryker-lab/cmd/lab/main.go` (`assets` subcommand; `up` first-boot check)
- Test: extend generator tests + `cmd/lab` dispatch tests

**Interfaces:**
- `assets` service: image `node:24` (digest-pinned at generate time), profile
  `build`, suite mounted at `/app`, `working_dir /app`, command = the suite's
  frontend install+build entry point. **Verify against the suite before hard-coding**
  (`package.json` scripts / `console frontend:project:install-dependencies` +
  `frontend:project:build` — pick the path the suite actually supports and record it
  in the golden test). Runs to completion and exits (one-shot).
- `lab assets` = `docker compose --profile build run --rm assets`.
- `lab up` first-boot trigger: if the built-asset marker is missing (e.g. no
  `public/Yves/assets` content), print a loud notice and run `lab assets` before
  declaring the stack ready; `--no-assets` opts out. Worktrees seeded via the APFS
  clonefile path (which clones `node_modules` + built assets — design) skip this
  automatically because the marker exists.

- [ ] **Step 1: failing generator/dispatch tests; implement.**
- [ ] **Step 2 [STACK]: acceptance** — from a worktree with no built assets:
  `lab assets` exits 0 and `public/Yves/*/assets` (exact path per the verified build
  output) is non-empty; then a routed Yves page serves CSS/JS with HTTP 200 (not
  404) through the 1c proxy. A second `lab up` does NOT re-trigger the build.
- [ ] **Step 3: Commit.**

---

### Task 5: end-to-end usability smoke **[STACK]** — the review's "boots vs usable" gate

> Controller-only, bounded. Requires 1b–1e built, a golden set (1d) or a completed
> install, and Tasks 1–4 of this plan.

- [ ] **Step 1: fresh seeded boot** — `lab up --seed` on a clean worktree: broker-init
  ran (queue list non-empty), worker running, assets present (or built on first boot).
- [ ] **Step 2: the P&S round-trip that defines "usable"** — change a product's name
  via a Zed console command or direct DB update + `publish:trigger-events` for that
  entity; within a bounded wait the storefront search returns the NEW name
  (`curl` the search index / storefront endpoint). This is exactly what silently
  never happens without the worker.
- [ ] **Step 3: OMS advances** — place/seed an order in a state with a timeout
  condition, `lab jobs run oms:check-timeout`, assert the state transitioned.
- [ ] **Step 4: record PASS/FAIL per step in the commit message; any FAIL blocks
  calling Phase 1 done.**

---

## Self-Review

- Worker/scheduler/broker-init/assets were review findings 1, 4, 5 (2026-07-02) —
  each maps to a task with a [STACK] acceptance gate that asserts *behaviour*
  (queue depth 0, cron firing, new product name in search), never `--version`
  reachability. ✓
- Jenkins function replaced (queue loop + supercronic), component not resurrected. ✓
- Broker-init keeps the 1d drain-to-empty snapshot model honest (design). ✓
- Node stays out of the app image (1b amendment 2); assets are a one-shot `node:24`
  run + APFS-clone reuse. ✓
- Open items flagged, not guessed: suite cronjobs format, frontend build entry
  point, built-asset marker path — each carries an explicit verify-first step. ✓
