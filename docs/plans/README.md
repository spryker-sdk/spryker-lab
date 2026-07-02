# Phase 1 (MVP) implementation plans

Phase 0 (de-risk) is complete — see [`../phase0-decision.md`](../phase0-decision.md) and [`../../FINDINGS.md`](../../FINDINGS.md).
Phase 1 builds the MVP in five slices, each an independently testable spec→plan→build cycle.

## Sequence & dependencies

```
1a generator core ──► 1b app image ──► 1c up + routing ──┬─► 1d snapshot seeding
                                                          └─► 1e cli execution
```

| Plan | Deliverable | Depends on |
|------|-------------|------------|
| [`phase1a-generator-core.md`](phase1a-generator-core.md) | `lab generate`: deploy.dev.yml → compose + env + Caddyfile (Go) | — |
| [`phase1b-app-image.md`](phase1b-app-image.md) | Alpine FrankenPHP `lab-app` image serving Spryker entry-points + real healthcheck + Xdebug toggle | 1a (context) |
| [`phase1c-up-routing.md`](phase1c-up-routing.md) | `lab up`/`down`, per-endpoint services + Caddy routes, front-proxy, `lab trust`, LAB_*→SPRYKER_* env | 1a, 1b |
| [`phase1d-snapshot-seeding.md`](phase1d-snapshot-seeding.md) | `lab snapshot build` (real install+publish) + CoW/baked-layer seeded `lab up` | 1c |
| [`phase1e-cli-exec.md`](phase1e-cli-exec.md) | `cli` service + `lab exec`/`console`/`cli`/`testing` | 1c |

## Shared Go interface contract (so the slices compose)

The slices were planned in parallel; these are the canonical names they must agree on. Where a later
slice assumed a symbol, it isolated it to one overridable place — reconcile to these when building.

- **Module** `spryker-lab`. Packages: `internal/deploy`, `internal/generate`, `cmd/lab`.
- `cmd/lab`: testable entry `run(args []string, stdout, stderr io.Writer) int`. Subcommands: `generate` (1a); `up`/`down`/`trust` (1c); `snapshot build`/`list` + `up --seed` (1d); `exec`/`console`/`cli`/`testing` (1e).
- `deploy`: `Config`, `Parse` (1a); `Endpoints()` flatten of `groups.*.applications.*` (1c); `Store`/`Stores` on `Region` + `DefaultStore()` (added in whichever of 1c/1e lands first — single definition).
- `generate`: `Compose`/`Env`/`Caddyfile`/`Generate` (1a, extended by 1c); **`AppImage`** const = `spryker-lab/app:local` (image built by 1b; referenced by 1c compose + 1e cli service); **`AppServiceNames`** var (set by 1c per-endpoint; read by 1e for post-codegen reload).
- Defaults: output dir `.lab` (`--out`), compose project `lab` (`--project`), env file `.lab/env/app.env`.
- One FrankenPHP image serves all entry-points; `LAB_ENTRYPOINT=<App>` (1b) selects the Caddy root (`public/<App>`); 1c instantiates one app service per endpoint from that image.

## Open verification items (flagged by the planners — confirm during build, don't assume)

- **Entry-point → `public/<Dir>` names** and `APPLICATION_CODE_BUCKET` vs `SPRYKER_CODE_BUCKET` — grep the suite bootstrap before the 1c smoke.
- **`SPRYKER_BROKER_CONNECTIONS` JSON shape** (empty-inner-object per region) — confirm via the 1c smoke, not golden-only.
- **Cross-project proxy network reachability** (shared front-proxy ↔ per-worktree `lab-<name>_default`) — external-network vs proxy-joins-network, decided by the 1c smoke.
- **LavinMQ credentials via config file / mgmt API** (the `:2.0.0` image ignores `LAVINMQ_DEFAULT_USER/PASSWORD`) — 1c/1d.
- **Multi-GB golden-set** size / build-time / OpenSearch cold-recovery — measured explicitly in 1d Task 7, with a Y/N verdict on each Phase-0 carried sub-risk.
- **1b healthcheck** is a static `/lab-health` Caddy route (datastore-independent) so health ≠ Spryker-bootstrap state.

## Execution note

All Docker build/`up`/install+publish/snapshot steps are long enough to trip a background sub-agent's
600s stream watchdog (proven repeatedly in Phase 0). Run those steps **foreground from the controller**
(or backgrounded with an outer `timeout` + polling), never delegated to a sub-agent. Pure Go unit/golden
tests have no such constraint.
