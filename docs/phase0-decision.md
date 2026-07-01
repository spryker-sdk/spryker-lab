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
Decision: **LavinMQ for the MVP**, RabbitMQ-with-management as fallback. Rationale:
Spike C — LavinMQ 2.0.0 passed BOTH AMQP 0-9-1 round-trip AND Spryker's management HTTP
API (`GET /api/queues/%2F/lab.spike.q` → HTTP 200 with RabbitMQ-compatible JSON that
Spryker's `Manager` parses). Carried caveats: (1) `cloudamqp/lavinmq:2.0.0` ignores
`LAVINMQ_DEFAULT_USER/PASSWORD` (boots `guest`) → set creds via config file / mgmt API
to match Spryker's `spryker`/`secret`; (2) validate LavinMQ's `/api/queues` under real
Spryker publish/queue traffic in Phase 1. RabbitMQ-management baseline was
environment-blocked locally (`.erlang.cookie: eacces` under host load avg ~14) — re-run
on a clean/CI host to complete the head-to-head before finalizing.

## Snapshot restore mechanism
Decision: **APFS `cp -c` clonefile on host; baked image-layer restore in CI.** Rationale:
Spike D — on APFS all three physical data dirs (MariaDB, Valkey, OpenSearch) cloned via
`cp -c` in 0.41 s (`COW=apfs-clonefile`), the cloned stack returned all seeded data
(OpenSearch recovered cleanly from a cold copy), and a 200-round-trip perf probe showed
no CoW degradation. CI cannot rely on host reflink (ext4 on ubuntu-latest has none →
`cow-copy.sh` reports `COW=NONE-full-copy`), so the CI fast lane uses a baked
image-layer restore instead. Top carried Phase-1 risk: the real multi-GB
`install + publish` snapshot round-trip (only toy data proven so far).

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
3. LavinMQ under real Spryker publish/queue traffic, and its non-env credential setup.
4. FrankenPHP: real healthcheck + HTTP→HTTPS/TLS-termination decision; worker-mode safety
   (classic mode is the MVP default).
5. CI baked image-layer restore mechanism (since ext4 has no reflink); macOS
   named-volume-vs-bind-mount (virtiofs) perf.
