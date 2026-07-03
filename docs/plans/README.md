# Phase 1 (MVP) implementation plans

Phase 0 (de-risk) is complete — see [`../phase0-decision.md`](../phase0-decision.md) and [`../../FINDINGS.md`](../../FINDINGS.md).
Phase 1 builds the MVP in six slices, each an independently testable spec→plan→build cycle.

> **2026-07-02 plan review:** all six plans carry a binding **"Post-review
> amendments"** section at the top. Where an amendment contradicts older text in
> the plan body, **the amendment wins**. The review also added slice **1f**
> (worker + scheduler, broker-init, assets builder) — originally deferred, now
> Phase-1 scope because a dev hits all three in week one.

## Sequence & dependencies

```
1a generator core ──► 1b app image ──► 1c up + routing ──┬─► 1f worker/broker-init/assets ──► 1d snapshot seeding
                                                          └─► 1e cli execution
```

| Plan | Deliverable | Depends on |
|------|-------------|------------|
| [`phase1a-generator-core.md`](phase1a-generator-core.md) | `lab generate`: deploy.dev.yml → compose + env + Caddyfile (Go) | — |
| [`phase1b-app-image.md`](phase1b-app-image.md) | Alpine FrankenPHP app image serving Spryker entry-points + real healthcheck + Xdebug toggle | 1a (context) |
| [`phase1c-up-routing.md`](phase1c-up-routing.md) | `lab up`/`down`, per-endpoint services + Caddy routes, front-proxy, `lab trust`, LAB_*→SPRYKER_* env | 1a, 1b |
| [`phase1f-worker-broker-assets.md`](phase1f-worker-broker-assets.md) | worker (`queue:worker:start` loop) + supercronic scheduler, broker-init (vhost/user/`queue:setup`), `node:24` assets builder + `lab assets` | 1c, 1e (uses `lab exec`) |
| [`phase1d-snapshot-seeding.md`](phase1d-snapshot-seeding.md) | `lab snapshot build` (real install+publish) + CoW/baked-layer seeded `lab up` + migrate-on-top | 1c, 1f (broker-init + worker drain) |
| [`phase1e-cli-exec.md`](phase1e-cli-exec.md) | `cli` service + `lab exec`/`console`/`cli`/`testing` | 1c |

## Shared Go interface contract (so the slices compose)

The slices were planned in parallel; these are the canonical names they must agree on.
**This section is the single source of truth — plans that assumed other values are
overridden by their amendments sections.**

- **Module** `spryker-lab`. Packages: `internal/deploy`, `internal/generate`, `cmd/lab`.
- `cmd/lab`: testable entry `run(args []string, stdout, stderr io.Writer) int`. Subcommands: `generate` (1a); `up`/`down`/`trust` (1c); `snapshot build`/`list`/`prune` + `up --seed [--migrate]` (1d); `exec`/`console`/`cli`/`testing` (1e); `assets`/`jobs` (1f).
- `deploy`: `Config`, `Parse` (1a); `Endpoints()` flatten of `groups.*.applications.*` (1c); `Store`/`Stores` on `Region` + `DefaultStore()` — **defined once, in 1c**; 1e imports it. `DefaultStore()` returns a *store* key (e.g. `DE`); both the app services' `APPLICATION_STORE` (1c) and the cli injection (1e) use this same function so web and console never disagree.
- `generate`: `Compose`/`Env`/`Caddyfile`/`Generate` (1a, extended by 1c); **`AppImage`** const = **`spryker-lab/app:local`** — defined **once** in `internal/generate` (1c); 1b tags its build to this ref; 1e must NOT redeclare it. **`AppServiceNames`** var — **owned and populated by 1c** from `AppServices()` (all `app-*` slugs, e.g. `app-yves-eu` … `app-backend-api-eu`); 1e reads it for post-codegen reload and must fan out over all of it (there is **no** service named `app`).
- **`cli` service — canonical definition (1c's, adopted by 1e):** suite mounted at **`/app`** (`${SUITE_DIR:-../suite}:/app`), `working_dir: /app`, env = the reconciled **`SPRYKER_*`** contract (inline `SprykerEnv` map or `env_file: env/spryker.env` — *never* `app.env`, which stays the `LAB_*` reference file), networks `default`, `sleep infinity`.
- Defaults: output dir `.lab` (`--out`), compose project `lab` (`--project`). Env files: `.lab/env/app.env` (`LAB_*`, reference) and `.lab/env/spryker.env` (reconciled runtime contract).
- One FrankenPHP image serves all entry-points; `LAB_ENTRYPOINT=<App>` (1b) selects the Caddy root (`public/<App>`); 1c instantiates one app service per endpoint from that image **and overrides the healthcheck to `/lab-health`** (the baked `:2019` check reaps containers and would wedge `up --wait`).
- Sidecar + app images are **pinned by digest at generate time** (resolved from the local daemon — never hand-written); the 1d manifest format-lock depends on it.

## Open verification items (flagged by the planners — confirm during build, don't assume)

- **Entry-point → `public/<Dir>` names** and `APPLICATION_CODE_BUCKET` vs `SPRYKER_CODE_BUCKET` — grep the suite bootstrap before the 1c smoke.
- **`SPRYKER_BROKER_CONNECTIONS` JSON shape** (empty-inner-object per region) — confirm via the 1c smoke, not golden-only.
- **Cross-project proxy network reachability** — decided (see 1c amendments): worktree app services join an **external `lab-shared` network**; the proxy routes to the plain `<slug>:80` for the single-worktree MVP (`lab up` creates the network if absent); the `<project>-<slug>` alias scheme for parallel worktrees is the Phase-2 hardening. The 1c smoke verifies it.
- **LavinMQ credentials via config file / mgmt API** (the `:2.0.0` image ignores `LAVINMQ_DEFAULT_USER/PASSWORD`) — broker-init in 1f.
- **Multi-GB golden-set** size / build-time / OpenSearch cold-recovery — measured explicitly in 1d Task 7, with a Y/N verdict on each Phase-0 carried sub-risk, **including a post-restore query-latency probe** (Spike D's 200-round-trip probe, reinstated).
- **1b healthcheck** is a static `/lab-health` Caddy route (datastore-independent) so health ≠ Spryker-bootstrap state.
- **Scheduler crontab derivation** from `config/Zed/cronjobs` + local-jobs allowlist — 1f.
- **Spike G** (pre-Phase-2): FrankenPHP per-site `env` on `php_server` may collapse the per-app process fan-out.
- **`SPRYKER_YVES_HOST_EU`** currently reconciles to the compose-internal slug per the 1c amendment, but its only suite consumers (sitemap + availability-notification URL mappings in `config_default.php`) need a browser-reachable host — 1d must introduce/emit a public-facing value for it before seeded flows exercise those features.
- **`SPRYKER_CODE_BUCKET`** / **`SPRYKER_SERVED_HOST`** are Lab-invented names with no suite consumer (the real constant is `APPLICATION_CODE_BUCKET`, and code-bucket handling is currently inert) — reconcile the naming before 1e/1f consume them.

## Execution note

All Docker build/`up`/install+publish/snapshot steps are long enough to trip a background sub-agent's
600s stream watchdog (proven repeatedly in Phase 0). Run those steps **foreground from the controller**
(or backgrounded with an outer `timeout` + polling), never delegated to a sub-agent. Pure Go unit/golden
tests have no such constraint.
