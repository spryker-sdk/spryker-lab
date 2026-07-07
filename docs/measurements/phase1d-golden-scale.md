# Phase 1d — real golden-set build & seeded-boot measurements

Recorded 2026-07-07 on the primary dev machine (macOS/APFS, OrbStack Docker engine),
suite worktree `spryker-lab-1c-smoke`, golden set `2026-07-07-mariadb`
(`$HOME/.lab/golden/2026-07-07-mariadb`). Machine load during the runs oscillated
between ~8 and ~120 (endpoint-security scans), so wall-clock timings are worst-case-ish.

## Build metrics (from `lab snapshot build` / `manifest.json`)

| Metric | Value | Notes |
|---|---|---|
| install+publish wall-clock (virgin datadir) | **616 s** | run on a fresh, empty stack; load 40–90 |
| install+publish wall-clock (re-run, warm datadir) | 749 s | idempotent re-run under load 45–120; this run produced the shipped manifest |
| `db` physical size | 508,960,768 B (~509 MB) | MariaDB datadir |
| `session` physical size | 4,096 B | empty RDB — sessions legitimately empty at build |
| `key_value_store` physical size | 6,250,496 B | Valkey RDB after `sync:data` |
| `os` physical size | 21,286,912 B | OpenSearch indices |
| **total** | **536,502,272 B (~536 MB)** | suite demo dataset |
| snapshot (CoW copy) time | **1 s** | all four stores `COW=apfs-clonefile` |
| search doc count (page index) | 1,034 | asserted > 0 before snapshot |
| search cluster status | yellow (`SEARCH_GREEN=false`) | single node + replica shards; recorded honestly, see below |
| broker drain before quiesce | 0 messages (from 14,521 peak) | unacked-aware poll-to-zero gate |
| `spy_product` count | 328 | asserted > 0 before snapshot |

## Seeded-boot metrics (`lab up --seed --golden 2026-07-07-mariadb`, fresh `~/.lab/data`)

| Metric | Value | Budget / gate |
|---|---|---|
| `up --seed` to full healthy stack (18 containers, broker-init + `queue:setup` + migration check included) | **20–21 s** | `LAB_SEED_BOOT_BUDGET` 60 s → **PASS** |
| OpenSearch query-ready after boot | ≤ 21 s (immediately with the stack) | — |
| page-index doc parity vs manifest | **1,034 / 1,034** | no index loss across the physical copy → **PASS** |
| known SKU / catalog present | 3 real SKUs sampled, `spy_product`=328 | **PASS** |
| Yves storefront through the front-proxy | **HTTP 200**, real "Spryker Shop" page | **PASS** |
| restore verdicts | 4× `apfs-clonefile`, `SEED_RESTORE_OK` | full-copy hard-fails — none |
| post-restore perf probe (200 insert+select round-trips, PDO in `cli`) | **78 ms total, 0.39 ms avg** | virtiofs bind-mount penalty negligible at this scale |
| `propel:migration:check` on seeded boot | no pending migrations (clean warn path) | amendment-3 staleness check exercised |

## Verdicts on the Phase-0 carried sub-risks

- **(a) Real-data size manageable?** **YES** — 536 MB for the full suite demo dataset
  (the feared "multi-GB" applies to customer-scale catalogs; at demo scale APFS clonefile
  cost is ~1 s and disk overhead until divergence is ~0).
- **(b) Build time acceptable as a rebuild-on-change op?** **YES** — ~10–13 min
  install+publish is paid once per refresh; every subsequent boot costs ~20 s, so the
  snapshot amortizes ~30–35× per boot even before parallel worktrees multiply it.
- **(c) OpenSearch cold-recovers from a physical copy with full doc parity?** **YES** —
  1,034/1,034 page docs, query-ready within the 21 s boot window; no reindex needed.

## Notes & caveats

- **Cluster status is `yellow`, not `green`**, on both the build stack and the seeded
  stack: the suite creates indices with replica shards and lab runs a single OpenSearch
  node, so replicas are unassignable. All doc-level gates (page-index count, parity)
  pass; `SEARCH_GREEN=false` is recorded in the manifest rather than gated on. The CI
  smoke asserts `green|yellow` for the same reason.
- The manifest's `install_publish_seconds=749` is the warm re-run (the virgin 616 s run
  died post-quiesce on a bash-3.2 array incompatibility since fixed; data was rebuilt
  from scratch on the shipped run's stack lineage — both numbers are listed above).
- Contract fixes this measurement flushed out (each with its own commit on this branch):
  DockerSDK-compatible 3-byte-utf8 MariaDB config, `SPRYKER_REGION` env, `procps-ng` in
  the app image (BusyBox `ps -p` broke the queue worker's process manager), an
  unacked-aware drain gate, and `env_file` wiring so the generated app secrets actually
  reach the containers.

## Deferred Phase-1f acceptances (run against the seeded stack, 2026-07-07)

| 1f task | Result | Evidence |
|---|---|---|
| Task 2 — P&S drains via the worker service alone | **PASS** | `publish:trigger-events` → 11,112 messages → 0 in 40 s, no manual worker start |
| Task 3 — scheduler | **PASS** | `lab jobs run oms:check-condition` exit 0; supercronic fires both OMS jobs at exact 1-min cadence, `job succeeded` |
| Task 4 — assets | **PASS** | cleared `public/Yves/assets` → `lab assets` exit 0 → 14 MB built → `yves_default.critical.css` HTTP 200 via proxy → second `lab up` does NOT re-trigger |
| Task 5 — usability smoke | **PASS** (order-advance N/A) | product renamed in DB → `publish:trigger-events` → search hit in 5 s → storefront search page 200 renders the new name. The demo dataset seeds zero `spy_sales_order` rows, so there is no order for `oms:check-timeout` to advance; the job itself runs green every minute (worker log `job succeeded`). |
