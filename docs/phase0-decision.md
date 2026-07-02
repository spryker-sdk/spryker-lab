# Phase 0 Decision

All six de-risk spikes (A–F) passed. This fixes the MVP's load-bearing choices.
Evidence: `~/www/spryker-lab/FINDINGS.md`; spike dirs under `spikes/`.

## Database engine (fixed pre-Phase-0)
Decision: **MariaDB 11.8 default; Postgres 17 a matrix variant.** Rationale:
`~/www/suite/deploy.dev.yml` declares `engine: mysql / version: mariadb-11.8`, the
single source of truth the generator reads (confirmed in Spike F).

## Base image
Decision: **Alpine.** Rationale: Spike A — the authoritative extension set
(`composer check-platform-reqs --no-dev --lock` against the real suite lock, which
required `grpc` + `ftp` beyond the obvious set) builds AND serves on both bases, and
**xdebug + opentelemetry load on both**. Alpine (243 MB) is far leaner than debian
(644 MB) and disproves the old DockerSDK "Debian-only" Universal-image limitation.
Keep debian as a matrix variant.

## FrankenPHP web SAPI
Decision: **Go** (adopt FrankenPHP for the web SAPI), classic mode default. Rationale:
Spike B — FrankenPHP's `php_server` executed a real Spryker Yves front controller all
the way to session init (failed only on the intentionally-absent Redis), proving the
SAPI/`$_SERVER`/front-controller contract is satisfied. Phase-1 must resolve two
carried items: (1) a real container healthcheck (the baked `:2019` check reaps the
container in ~6s → use `--no-healthcheck` or define one); (2) the HTTP→HTTPS/TLS
behaviour (FrankenPHP 308-redirects HTTP→:443 by default). Also: mount custom Caddyfile
at `/etc/frankenphp/Caddyfile` (this image's baked CMD), not `/etc/caddy/Caddyfile`.

## Broker
Decision: **LavinMQ for the MVP** (gated on Phase-1 validation), RabbitMQ-with-management
as the confirmed fallback. Rationale: Spike C — on the hardened verify, BOTH brokers passed
BOTH channels: AMQP 0-9-1 round-trip and the management API `GET /api/queues/%2F/lab.spike.q`
→ HTTP 200 returning the queue by name. The head-to-head is complete (an earlier RabbitMQ
attempt hit a transient `.erlang.cookie: eacces` under host load, not reproduced with the
fixed script). **Scope/gating (per review):** the spike proved the *existence+name* shape
Spryker's `Manager` keys on, NOT its full purge/list/create behaviour — so the LavinMQ choice
is provisional until validated under real Spryker publish/queue traffic in Phase 1. Carried
caveat: `cloudamqp/lavinmq:2.0.0` ignores `LAVINMQ_DEFAULT_USER/PASSWORD` (boots `guest`) → set
LavinMQ creds via config file / mgmt API to match Spryker's `spryker`/`secret`. If LavinMQ's
`Manager` behaviour proves awkward, fall back to RabbitMQ-with-management (proven here).

## Snapshot restore mechanism
Decision: **APFS `cp -c` clonefile on host; baked image-layer restore in CI** — mechanism
proven, viability at real scale gated on Phase-1. Rationale: Spike D — on APFS all three
physical data dirs (MariaDB, Valkey, OpenSearch) cloned via `cp -c` in ~0.2–0.4 s, the cloned
stack returned all seeded data (OpenSearch recovered cleanly from a cold copy), and a
200-round-trip perf probe showed no CoW degradation. **Block-sharing is measured, not assumed:**
a `cow_proof` step clones a 512 MB file and confirms it consumed 0 MB of disk (shared extents),
so a silent `cp -c` full-copy fallback would be caught. CI cannot rely on host reflink (ext4 on
ubuntu-latest has none → `cow-copy.sh` reports `COW=NONE-full-copy`), so the CI fast lane uses a
baked image-layer restore instead. **Gating:** only toy data was exercised — the decision's
viability at multi-GB (`install + publish`) scale is the top carried Phase-1 risk and must be
validated before the MVP relies on it.

## CLI / generator language
Decision: **Go single static binary.** Rationale: Spike F — bash + `yq` mapped the flat
`database` block fine, but the real generator must walk nested `regions→stores→endpoints`,
per-store session namespaces, and emit the whole per-app env contract
(`SPRYKER_NGINX_CGI_HOST_*`, DB/broker/KV/search hosts). That nesting + templating argues
for a real language; Go gives a zero-host-dependency single binary and fast startup,
matching the "lean, fast, no host prereqs" goal. (PHP is the alternative if the team
prefers reusing DockerSDK's generator patterns — revisit at Phase-1 start.)

## Carried Phase-1 risks / open items (named, not dropped)
1. Real-data (multi-GB `install + publish`) golden-snapshot round-trip: size, build time,
   OpenSearch cold-recovery — the top risk.
2. RabbitMQ-management baseline still unproven locally (env cookie perms + host load) —
   re-run on a clean/CI host.
3. LavinMQ under real Spryker publish/queue traffic, and its non-env credential setup
   (broker-init creates vhost + `spryker` user via the mgmt API — plan slice 1f).
4. FrankenPHP: real healthcheck + HTTP→HTTPS/TLS-termination decision; worker-mode safety
   (classic mode is the MVP default).
5. CI baked image-layer restore: honestly a budget-gated **full copy** out of the layer
   (ext4 has no reflink; running datastores directly off the layer risks file-granular
   overlayfs copy-up on multi-GB ibd files); macOS named-volume-vs-bind-mount (virtiofs)
   perf — the seeded runtime runs off the bind mount, so post-restore query latency must
   be measured, not just boot time.

## Added by the 2026-07-02 plan review (same status: named, not dropped)
6. **Worker + scheduler are Phase-1 scope, not extras.** Without `queue:worker:start`
   publish-and-sync never drains (Backoffice edits never reach storefront/search); without
   cron-driven `oms:check-condition`/`oms:check-timeout` orders never advance. Jenkins's
   *function* is replaced by a worker sidecar + supercronic (plan slice 1f).
7. **Broker topology is not in the golden snapshot** — seeded boot must run broker-init
   (vhost + user via mgmt API, then `console queue:setup`) because the install pipeline
   that normally creates it is skipped on `--seed` (1f).
8. **Frontend assets**: Node stays out of the app image; a one-shot `node:24` builder
   service + `lab assets` + first-boot trigger are Phase-1 scope (1f). Unbuilt
   `public/*/assets` = broken storefront/backoffice and failing UI test suites.
9. **Snapshot staleness is "base + delta"**: post-restore `propel:migration:check` warning
   + `lab up --seed --migrate`; manifest suite-SHA compared to worktree HEAD. A full golden
   rebuild is the refresh path, never the answer to a one-migration branch (1d).
10. **Env-contract completeness**: broker AMQP creds + `SPRYKER_BROKER_CONNECTIONS`,
    FE/BE session split with per-endpoint namespaces, inter-app hosts
    (`SPRYKER_ZED_HOST`, `SPRYKER_YVES_HOST_*`, Glue hosts), app secrets, DMS store
    identity shared between app services and CLI (1c).
11. **Spike G** (cheap, pre-Phase-2): FrankenPHP per-site `env` on `php_server` may
    collapse the one-process-per-app fan-out.
