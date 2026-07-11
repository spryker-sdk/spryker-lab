# Phase 2 — consolidation & cold-start measurements

Recorded 2026-07-11 on the primary dev machine (macOS/APFS, OrbStack), suite
worktree `spryker-lab-1c-smoke`, existing seeded data dirs. The DockerSDK
stack was down during the runs (single-stack load, unlike the Phase-1d
worst-case numbers).

## Topology before → after

| | before (Phase 1) | after (Phase 2) |
|---|---|---|
| compose services | 18 (9 app + cli + worker + 6 sidecars + assets) | 10 (1 app + cli + worker + 6 sidecars + assets) |
| running containers (incl. shared proxy) | 18 | **10** |
| FrankenPHP processes / PHP thread pools | 10 × (2×CPU threads) | **1 × (2×CPU threads)** |
| broker idle | 4.5 GiB cgroup / ~58% CPU snapshots (Erlang-VM healthcheck every 10 s + 3 days churn) | **97 MiB**, nc TCP healthcheck |
| whole-stack memory (idle, seeded) | n/m (machine at load 28–120 with 2 stacks) | **~1.6 GiB** (989 MiB of it OpenSearch heap+lucene) |

## Timings (live-verified)

| Path | Value |
|---|---|
| `lab up` — warm images, existing data, incl. `--wait` on all healthchecks + broker-init (`queue:setup`) | **14.1 s** |
| Yves storefront via front-proxy | 200 (2.7 s first hit, opcache cold) |
| Yves `/search?q=shirt` (storage + OpenSearch reads) | 200 in 1.2 s |
| inter-app aliases (`app-backend-gateway-eu` → 404 RPC gateway, `app-glue-storefront-eu` → 406 Glue, `app-yves-eu/lab-health` → 200) | three distinct apps answer on one container — host-routing proven |

Pre-existing, unchanged by consolidation (byte-identical status on the old
per-app containers, verified before the switch): Backoffice/MerchantPortal
answer 500 (`StoreBusinessFactory::getCurrentStore(): null` — dynamic-store
resolution in this suite worktree's checked-out core), Glue answers 406 on a
bare `/` GET (content negotiation).

## Cold-start budget for a NEW machine (design targets after this phase)

| Step | before | after |
|---|---|---|
| app image | ~20 min local `docker build` (grpc + 20 exts compiled) | pull ~280 MB from GHCR (auto on `lab up`), ~1–2 min |
| golden data | 10–15 min local `snapshot build` | `lab snapshot import <archive>` ~1 min, build paid once per team |
| sidecar images | pull (unchanged) | pull (unchanged, parallel) |
| boot | ~20 s seeded | ~14–20 s seeded |
| frontend assets | full `npm ci` + 3 builds every fresh setup | npm-cache volume + lockfile-checksum skip; clonefiled worktrees skip entirely |

Net: first-ever setup goes from ~35–50 min to network-bound minutes; every
subsequent boot is seconds.
