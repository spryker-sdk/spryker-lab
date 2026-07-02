# Spryker Lab — Phase 0 (De-risk) Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Prove — with runnable artifacts — the load-bearing assumptions behind Spryker Lab before committing to the MVP build, and end at a decision gate that fixes the MVP's topology and CLI language.

**Architecture:** A new standalone repo `~/www/spryker-lab` holding independent spike directories. Each spike is a self-contained, runnable proof (Dockerfile + compose + a tiny verification script) that answers one open question from the design spec. No production code is written in Phase 0 — only validated evidence and a written findings log.

**Risk-ordered — the spikes are sequenced by how likely each is to sink the project, not by convenience:**
- **Spike A** — the base image + the *authoritative* extension set builds on alpine + debian.
- **Spike B** — FrankenPHP actually serves a **real Spryker front controller** (no upstream precedent; highest architectural risk).
- **Spike C** — the broker answers both **AMQP** *and* Spryker's **management HTTP API** (`/api/queues`).
- **Spike D** — golden physical snapshot + CoW that **provably shares blocks** and yields a **performant** restored stack.
- **Spike E** — Caddy host-routing + exportable local CA.
- **Spike F** — a lean generator can parse `deploy.dev.yml` and emit compose + env (gives the CLI-language gate real evidence).

**Tech Stack:** Docker + Docker Compose, FrankenPHP (`dunglas/frankenphp`, alpine + debian variants), Caddy (bundled in FrankenPHP) local CA, **MariaDB 11.8 (default; Postgres 17 as matrix variant)**, Valkey 8, OpenSearch 1.3.x, LavinMQ + RabbitMQ-with-management (baseline), Mailpit, `php-amqp`/`php-redis` extensions, APFS clonefile (`cp -c`, macOS) / reflink (`cp --reflink`, Linux — **not supported on ext4**), `mikefarah/yq` for config parsing.

**Design spec:** `docs/design.md`

**Reference topology (read before the MVP, not FrankenPHP but the right entry-point/hostname/store map):** `~/www/suite/deploy.dev.yml` and `~/www/suite/deploy.acp-dev.franken.mb1.yml` (override suite path with `SUITE_DIR`).

## Global Constraints

- Open-source components only — no proprietary services.
- Same service contracts as Spryker's runtime: relational DB (**MariaDB default**, Postgres variant), Valkey/Redis protocol (session and KV are **two separate instances**), AMQP 0-9-1 **plus the RabbitMQ management HTTP API** (`/api/queues`, :15672), OpenSearch API. Do not substitute a different data model.
- Every spike must run **both** on the host (macOS/darwin, APFS) and on Linux (GitHub Actions `ubuntu-latest`, ext4). Where a step is platform-specific, provide both variants **and** record the platform-specific result — do not let a Linux run report success while silently doing the slow thing (ext4 has no reflink).
- **Never write into `~/www/suite`.** Where a spike mounts the real suite it mounts it **read-only** (`:ro`); a Spryker-level "cannot write cache" error under a read-only mount is an acceptable signal that the app executed.
- No Jira keys or ticket numbers in source or comments (belongs in commits/PRs).
- Cite full/clickable paths in any human-facing output; never reference internal memory files in shared artifacts.
- **Do not hand-maintain an extension list.** The authoritative check is `composer check-platform-reqs` run *inside the candidate image against the real suite* (Spike A). The suite root `composer.json` already requires `gmp`, `pgsql`, `curl`, `readline`, `openssl`, `libxml` beyond the obvious `pdo_*`/`intl`/`gd`/`bcmath`/`redis`/`amqp`; module requirements add more.
- **Pin datastore images by digest** in anything that produces a snapshot — physical data dirs are format-locked to the exact engine build (major version + glibc↔musl collation + Lucene version). Use the same pinned image on macOS and CI.
- Each spike ends by appending a PASS/FAIL finding with notes to `~/www/spryker-lab/FINDINGS.md`.
- Scratch data lives under the repo's git-ignored `.data/`; teardown removes only spike-scoped compose projects (`-p <spike>`), never the running suite stack.

---

### Task 1: Scaffold the `spryker-lab` repo

**Files:**
- Create: `~/www/spryker-lab/README.md`
- Create: `~/www/spryker-lab/FINDINGS.md`
- Create: `~/www/spryker-lab/.gitignore`
- Create: `~/www/spryker-lab/spikes/.gitkeep`

**Interfaces:**
- Consumes: nothing.
- Produces: the repo root `~/www/spryker-lab` (a git repo on branch `main`) and `FINDINGS.md` with a table header that every later task appends a row to.

- [ ] **Step 1: Create the repo and directory structure**

```bash
mkdir -p ~/www/spryker-lab/spikes
cd ~/www/spryker-lab
git init -q
touch spikes/.gitkeep
```

- [ ] **Step 2: Write README.md**

```markdown
# Spryker Lab

Lean, fast, open-source local + GitHub Actions dev environment for the Spryker
suite. Replaces DockerSDK for local development only; DockerSDK keeps production.

Design spec lives in the second-brain hub:
`docs/superpowers/specs/2026-07-01-spryker-lab-design.md`.

## Phase 0

De-risking spikes under `spikes/`, risk-ordered (A→F). Each proves one design
assumption. Results are logged in `FINDINGS.md`. No production code yet.
```

- [ ] **Step 3: Write .gitignore**

```gitignore
# snapshot / volume scratch
*.tar
*.snap
snapshots/
.data/
# local certs
*.pem
*.crt
*.key
```

- [ ] **Step 4: Write FINDINGS.md header**

```markdown
# Phase 0 Findings

| Spike | Question | Result | Notes |
|-------|----------|--------|-------|
```

- [ ] **Step 5: Verify structure**

Run: `cd ~/www/spryker-lab && ls -1 && git status --porcelain | wc -l`
Expected: lists `FINDINGS.md README.md spikes`, and a non-zero count of untracked files.

- [ ] **Step 6: Commit**

```bash
cd ~/www/spryker-lab
git add -A
git commit -q -m "Scaffold spryker-lab repo for Phase 0 spikes"
```

---

### Task 2: Spike A — FrankenPHP base + the *authoritative* Spryker extension set on alpine + debian

The DockerSDK Universal base image was Debian-only and could not build on the Alpine `spryker/php:8.4` base. We must prove the required extension set compiles on **both** — and prove it against the *real* suite requirements, not a hand-typed list.

**Files:**
- Create: `~/www/spryker-lab/spikes/frankenphp/Dockerfile.debian`
- Create: `~/www/spryker-lab/spikes/frankenphp/Dockerfile.alpine`
- Create: `~/www/spryker-lab/spikes/frankenphp/public/probe.php`
- Create: `~/www/spryker-lab/spikes/frankenphp/verify.sh`

**Interfaces:**
- Consumes: the real suite manifests at `~/www/suite/composer.json` + `~/www/suite/composer.lock` (read-only), for the authoritative platform-reqs check.
- Produces: two buildable images tagged `lab-frankenphp:debian` and `lab-frankenphp:alpine`, each (a) serving `probe.php` over http + https (Caddy local CA) — proving FrankenPHP serves — and (b) passing `composer check-platform-reqs --no-dev --lock` against the real suite — proving the extension set is complete.

- [ ] **Step 1: Write the serving probe (proves FrankenPHP serves PHP; not the ext authority)**

`public/probe.php`:

```php
<?php
header('Content-Type: application/json');
echo json_encode(['served_by' => php_sapi_name(), 'php' => PHP_VERSION]);
```

- [ ] **Step 2: Write Dockerfile.debian**

```dockerfile
FROM dunglas/frankenphp:1-php8.4-bookworm

# Composer, for the authoritative platform-reqs check against the real suite.
COPY --from=composer:2 /usr/bin/composer /usr/bin/composer

# Core runtime set (mlocati install-php-extensions ships in the FrankenPHP image).
# Derived from suite root composer.json require + the DB drivers for both engines.
RUN install-php-extensions \
    pdo_pgsql pgsql pdo_mysql mysqli intl gd bcmath gmp redis amqp \
    opcache sockets pcntl zip mbstring readline yaml uuid sodium curl

# Compiled-but-off dev/observability extensions; allowed to be evaluated
# separately so a failure here is a recorded finding, not a hard build stop.
RUN install-php-extensions xdebug opentelemetry || \
    echo "WARN: xdebug/opentelemetry did not install on debian" >&2

COPY public /app/public
```

- [ ] **Step 3: Write Dockerfile.alpine (same, alpine base — the real risk)**

```dockerfile
FROM dunglas/frankenphp:1-php8.4-alpine

COPY --from=composer:2 /usr/bin/composer /usr/bin/composer

RUN install-php-extensions \
    pdo_pgsql pgsql pdo_mysql mysqli intl gd bcmath gmp redis amqp \
    opcache sockets pcntl zip mbstring readline yaml uuid sodium curl

RUN install-php-extensions xdebug opentelemetry || \
    echo "WARN: xdebug/opentelemetry did not install on alpine" >&2

COPY public /app/public
```

- [ ] **Step 4: Write verify.sh (serves + authoritative platform-reqs)**

```bash
#!/usr/bin/env bash
set -euo pipefail
variant="${1:?usage: verify.sh <debian|alpine>}"
img="lab-frankenphp:${variant}"
name="lab-fp-${variant}"
suite="${SUITE_DIR:-$HOME/www/suite}"

docker build -t "$img" -f "Dockerfile.${variant}" .

# --- (a) FrankenPHP serves PHP over http + https ---
docker rm -f "$name" >/dev/null 2>&1 || true
docker run -d --name "$name" -p 8080:80 -p 8443:443 "$img" >/dev/null
for i in $(seq 1 30); do
  curl -fsS http://localhost:8080/probe.php >/dev/null 2>&1 && break; sleep 1
done
echo "== HTTP =="  && curl -fsS  http://localhost:8080/probe.php  | tee /dev/stderr | grep -q '"served_by"'
echo "== HTTPS ==" && curl -fsSk https://localhost:8443/probe.php | tee /dev/stderr | grep -q '"served_by"'
docker rm -f "$name" >/dev/null

# --- (b) authoritative extension set vs the real suite ---
echo "== composer check-platform-reqs (suite=${suite}) =="
docker run --rm \
  -v "${suite}/composer.json:/app/composer.json:ro" \
  -v "${suite}/composer.lock:/app/composer.lock:ro" \
  -w /app "$img" \
  composer check-platform-reqs --no-dev --lock
# ^ exits non-zero if any *required* platform extension is missing.

echo "VERIFY_OK ${variant}"
```

- [ ] **Step 5: Run against debian and confirm it passes**

```bash
cd ~/www/spryker-lab/spikes/frankenphp && chmod +x verify.sh && ./verify.sh debian
```
Expected: `served_by` JSON over http and https, then a clean `check-platform-reqs`, final line `VERIFY_OK debian`.

- [ ] **Step 6: Run against alpine and confirm it passes (or record the exact failure)**

Run: `cd ~/www/spryker-lab/spikes/frankenphp && ./verify.sh alpine`
Expected: `VERIFY_OK alpine`.
If any extension fails to compile on alpine, or `check-platform-reqs` reports a missing required extension, capture the exact `install-php-extensions` / composer output — that becomes a finding that may force debian-only for the MVP base. Note separately whether `xdebug`/`opentelemetry` installed (the WARN line), since both are wanted for the MVP image.

- [ ] **Step 7: Append findings**

```markdown
| A-debian | FrankenPHP base builds/serves + suite platform-reqs satisfied (debian)? | PASS | http+https OK; check-platform-reqs clean; xdebug/otel: <yes/no> |
| A-alpine | ...on alpine? | PASS/FAIL | <any ext that failed to compile or reported missing> |
```

- [ ] **Step 8: Commit**

```bash
cd ~/www/spryker-lab
git add spikes/frankenphp FINDINGS.md
git commit -q -m "Spike A: FrankenPHP base + authoritative Spryker ext set (debian + alpine)"
```

---

### Task 3: Spike B — FrankenPHP serves a **real** Spryker front controller

The single biggest architectural bet: Spryker has never run under FrankenPHP. This proves `php_server` gets a real entry-point past the SAPI/`$_SERVER`/CGI contract into Spryker's application bootstrap. We do **not** need a working page (no datastores are up); we need proof the front controller *executed* under FrankenPHP rather than a SAPI fatal or an empty upstream.

**Files:**
- Create: `~/www/spryker-lab/spikes/front-controller/Caddyfile`
- Create: `~/www/spryker-lab/spikes/front-controller/docker-compose.yml`
- Create: `~/www/spryker-lab/spikes/front-controller/verify.sh`

**Interfaces:**
- Consumes: `lab-frankenphp:debian` from Spike A, and the real suite tree at `~/www/suite` mounted **read-only** (needs `vendor/` present — the live suite has it).
- Produces: evidence that the Yves front controller (`public/Yves/index.php`) runs under FrankenPHP far enough to emit a Spryker/Symfony-level response (exception page, config error, or read-only-cache write error) — not a Caddy 502 and not a PHP SAPI fatal.

- [ ] **Step 1: Write the Caddyfile (serve the real Yves entry-point)**

```
{
	auto_https off
	frankenphp
}

:80 {
	root * /app/public/Yves
	php_server
}
```

- [ ] **Step 2: Write docker-compose.yml (mount the real suite read-only)**

```yaml
# Suite mounted read-only so the container can never modify ~/www/suite.
# No datastores are started: the goal is to prove FrankenPHP executes the front
# controller, not to render a working page. A read-only-cache write error or a
# "cannot connect to <service>" exception both prove the app bootstrapped.
services:
  app:
    image: lab-frankenphp:debian
    ports: ["8081:80"]
    volumes:
      - ${SUITE_DIR:-${HOME}/www/suite}:/app:ro
      # NOTE: this FrankenPHP image's baked CMD loads --config /etc/frankenphp/Caddyfile;
      # mounting to /etc/caddy/Caddyfile is silently ignored (proven in Spike B).
      - ./Caddyfile:/etc/frankenphp/Caddyfile:ro
    environment:
      APPLICATION_ENV: docker.dev
      APPLICATION_STORE: DE
      APPLICATION_CODE_BUCKET: DE
```

- [ ] **Step 3: Write verify.sh**

```bash
#!/usr/bin/env bash
set -euo pipefail
proj=frontctl
docker compose -p "$proj" up -d
for i in $(seq 1 30); do
  curl -fsS -o /dev/null -w '%{http_code}' http://localhost:8081/ 2>/dev/null | grep -qE '.' && break
  sleep 1
done

body="$(curl -s http://localhost:8081/ || true)"
echo "----- response head -----"; printf '%s\n' "$body" | head -40; echo "-------------------------"

# PASS if the front controller executed: the body carries a Spryker/PHP app
# signature. FAIL if it is empty, a bare Caddy 502, or a raw SAPI fatal with no
# app frames. Record the exact signature seen.
if printf '%s' "$body" | grep -qiE 'spryker|symfony|whoops|Uncaught|Stack trace|APPLICATION_STORE|Runtime'; then
  echo "FRONTCTL_OK (app executed under FrankenPHP)"
else
  echo "FRONTCTL_INCONCLUSIVE — capture the body above as the finding" >&2
fi

docker compose -p "$proj" logs app | tail -40
docker compose -p "$proj" down
```

- [ ] **Step 4: Run and interpret**

```bash
cd ~/www/spryker-lab/spikes/front-controller && chmod +x verify.sh && ./verify.sh
```
Expected: a Spryker/Symfony-level error page or trace (→ `FRONTCTL_OK`), proving FrankenPHP's `php_server` satisfies Spryker's front-controller contract. A Caddy 502 / empty body / SAPI-only fatal is a **real Phase-0 finding** that must be understood before the MVP (e.g. `SCRIPT_FILENAME`/`$_SERVER` gaps, per-app `APPLICATION` handling). Record the exact response either way.

- [ ] **Step 5: Append finding**

```markdown
| B | FrankenPHP php_server executes a real Spryker front controller? | PASS/FAIL | <app signature seen, or the 502/SAPI gap> |
```

- [ ] **Step 6: Commit**

```bash
cd ~/www/spryker-lab
git add spikes/front-controller FINDINGS.md
git commit -q -m "Spike B: FrankenPHP serves a real Spryker front controller"
```

---

### Task 4: Spike C — Broker: AMQP round-trip **and** management HTTP API vs RabbitMQ baseline

Spryker's `spryker/rabbit-mq` module uses **both** AMQP 0-9-1 (`ext-amqp`) *and* the RabbitMQ **management HTTP API** — `RabbitMqConfig` builds `…/api/queues/<vhost>/<queue>` on `:15672`. So this spike proves both channels, with the **real** credentials (`spryker`/`secret`, not `guest`), against **both** brokers. The RabbitMQ baseline uses the **management** image (the mgmt plugin is not optional for Spryker).

**Files:**
- Create: `~/www/spryker-lab/spikes/broker/docker-compose.yml`
- Create: `~/www/spryker-lab/spikes/broker/roundtrip.php`
- Create: `~/www/spryker-lab/spikes/broker/verify.sh`

**Interfaces:**
- Consumes: the `amqp` extension proven present in Spike A (reuses `lab-frankenphp:debian` as the PHP CLI).
- Produces: evidence that, for each broker, `roundtrip.php` publishes and consumes one message **and** the management API `GET /api/queues/<vhost>/<queue>` returns the declared queue with a message count.

- [ ] **Step 1: Write docker-compose.yml (both brokers, real creds, mgmt enabled)**

```yaml
# No host port publishing for AMQP — the PHP runner attaches to this compose
# network and addresses each broker by service name on internal ports (5672 AMQP,
# 15672 mgmt API). This avoids colliding with the running suite stack on :5672.
# Fixed project name => deterministic network name (broker_default).
#
# guest is loopback-only in RabbitMQ; Spryker uses spryker/secret and the mgmt
# API, so we set the real user and use the -management image.
services:
  lavinmq:
    image: cloudamqp/lavinmq:2.0   # pin, not :latest
    environment:
      LAVINMQ_DEFAULT_USER: spryker
      LAVINMQ_DEFAULT_PASSWORD: secret
  rabbitmq:
    image: rabbitmq:4.1-management-alpine
    environment:
      RABBITMQ_DEFAULT_USER: spryker
      RABBITMQ_DEFAULT_PASS: secret
```

> If `LAVINMQ_DEFAULT_USER`/`PASSWORD` are not honoured by that image tag, fall back to LavinMQ's default `guest`/`guest` (LavinMQ, unlike RabbitMQ, permits remote `guest`) and record that difference — it is itself a finding about deploy-config parity.

- [ ] **Step 2: Write roundtrip.php using ext-amqp (parameterised creds)**

```php
<?php
$host = getenv('AMQP_HOST') ?: 'localhost';
$port = (int) (getenv('AMQP_PORT') ?: 5672);
$user = getenv('AMQP_USER') ?: 'spryker';
$pass = getenv('AMQP_PASS') ?: 'secret';

$conn = new AMQPConnection(['host' => $host, 'port' => $port,
    'login' => $user, 'password' => $pass]);
$conn->connect();
$channel = new AMQPChannel($conn);

$exchange = new AMQPExchange($channel);
$exchange->setName('lab.spike');
$exchange->setType(AMQP_EX_TYPE_DIRECT);
$exchange->setFlags(AMQP_DURABLE);
$exchange->declareExchange();

$queue = new AMQPQueue($channel);
$queue->setName('lab.spike.q');
$queue->setFlags(AMQP_DURABLE);
$queue->declareQueue();
$queue->bind('lab.spike', 'k');

$payload = 'hello-' . getmypid();
$exchange->publish($payload, 'k');

$msg = null;
for ($i = 0; $i < 30 && $msg === null; $i++) {
    $msg = $queue->get(AMQP_AUTOACK);
    if ($msg === false) { $msg = null; usleep(200000); }
}

if ($msg === null || $msg->getBody() !== $payload) {
    fwrite(STDERR, "ROUNDTRIP_FAIL\n");
    exit(1);
}
echo "ROUNDTRIP_OK {$msg->getBody()}\n";
```

- [ ] **Step 3: Write verify.sh (AMQP round-trip + mgmt API, both brokers)**

```bash
#!/usr/bin/env bash
set -euo pipefail
proj=broker
net="${proj}_default"
docker compose -p "$proj" up -d

# poll each broker's AMQP port instead of a fixed sleep
wait_amqp() { # service
  for i in $(seq 1 60); do
    docker run --rm --network "$net" busybox sh -c "nc -z $1 5672" >/dev/null 2>&1 && return 0
    sleep 1
  done; echo "AMQP $1 never came up" >&2; return 1
}

amqp() { # service label
  docker run --rm --network "$net" \
    -e AMQP_HOST="$1" -e AMQP_PORT=5672 -e AMQP_USER=spryker -e AMQP_PASS=secret \
    -v "$PWD/roundtrip.php:/app/roundtrip.php" \
    lab-frankenphp:debian php /app/roundtrip.php && echo "AMQP_OK $2"
}

# Spryker's mgmt call: GET /api/queues/<vhost>/<queue>. Default vhost "/" => %2F.
mgmt() { # service label
  for i in $(seq 1 60); do
    out="$(docker run --rm --network "$net" curlimages/curl:8.8.0 -fsS \
      -u spryker:secret "http://$1:15672/api/queues/%2F/lab.spike.q" 2>/dev/null || true)"
    printf '%s' "$out" | grep -q '"name":"lab.spike.q"' && { echo "MGMT_OK $2: $out"; return 0; }
    sleep 1
  done
  echo "MGMT_FAIL $2 — /api/queues incompatible or absent" >&2; return 1
}

for b in lavinmq rabbitmq; do
  wait_amqp "$b"; amqp "$b" "$b"; mgmt "$b" "$b"
done

docker compose -p "$proj" down -v
echo "BROKER_OK"
```

- [ ] **Step 4: Run and confirm both channels on both brokers**

```bash
cd ~/www/spryker-lab/spikes/broker && chmod +x verify.sh && ./verify.sh
```
Expected: `ROUNDTRIP_OK …` + `AMQP_OK` and `MGMT_OK` for **both** `lavinmq` and `rabbitmq`, then `BROKER_OK`.
The decisive result is LavinMQ's `MGMT_OK`: if AMQP passes but LavinMQ's `/api/queues` shape differs from what Spryker's `Manager` expects, the finding is "LavinMQ AMQP-compatible but mgmt-API-incompatible → MVP uses RabbitMQ-with-management". Capture the exact JSON on any `MGMT_FAIL`.

- [ ] **Step 5: Append finding**

```markdown
| C | Broker speaks Spryker's AMQP **and** /api/queues mgmt API (LavinMQ vs RabbitMQ-mgmt)? | PASS/FAIL | <which broker passed which channel; LavinMQ mgmt JSON if it differs> |
```

- [ ] **Step 6: Commit**

```bash
cd ~/www/spryker-lab
git add spikes/broker FINDINGS.md
git commit -q -m "Spike C: broker AMQP round-trip + management API (LavinMQ vs RabbitMQ-mgmt)"
```

---

### Task 5: Spike D — Golden physical snapshot + copy-on-write clone (MariaDB default)

Proves the core speed mechanism: snapshot the *physical* data dirs of **MariaDB** + Valkey + OpenSearch after seeding, then CoW-clone them into a second stack that boots with the data already present — and prove the clone **actually shares blocks** (not a silent full copy) and that the restored stack **performs**, on both APFS (host) and reflink (CI, where ext4 has none).

**Files:**
- Create: `~/www/spryker-lab/spikes/snapshot/docker-compose.seed.yml`
- Create: `~/www/spryker-lab/spikes/snapshot/docker-compose.clone.yml`
- Create: `~/www/spryker-lab/spikes/snapshot/cow-copy.sh`
- Create: `~/www/spryker-lab/spikes/snapshot/verify.sh`

**Interfaces:**
- Consumes: nothing (uses pinned stock images).
- Produces: a `cow-copy.sh <src> <dst>` helper (APFS `cp -c` on darwin, `cp --reflink` on Linux) that **reports whether CoW actually occurred**; evidence that a cloned stack returns the seeded row / key / document; a measured clone time and a measured post-restore query latency; and an explicit ext4/reflink verdict for the CI path.

- [ ] **Step 1: Write docker-compose.seed.yml (bind-mounted physical data dirs)**

```yaml
# High, non-conflicting host port for OpenSearch only (the running suite stack
# holds :9200). MariaDB is reached via `compose exec`, Valkey via a client
# container on this network — neither needs a host port. Pin exact tags; a real
# MVP pins by digest (physical dirs are format-locked to the engine build).
services:
  mariadb:
    image: mariadb:11.8
    environment:
      MARIADB_ROOT_PASSWORD: secret
      MARIADB_DATABASE: lab
    volumes: ["./.data/seed/db:/var/lib/mysql"]
  valkey:
    image: valkey/valkey:8-alpine
    command: ["valkey-server", "--save", "1", "1", "--dir", "/data"]
    volumes: ["./.data/seed/valkey:/data"]
  opensearch:
    image: opensearchproject/opensearch:1.3.20
    environment:
      discovery.type: single-node
      DISABLE_SECURITY_PLUGIN: "true"
      OPENSEARCH_JAVA_OPTS: "-Xms256m -Xmx256m"
    volumes: ["./.data/seed/os:/usr/share/opensearch/data"]
    ports: ["49200:9200"]
```

- [ ] **Step 2: Write docker-compose.clone.yml (same, cloned dirs, shifted OS port)**

```yaml
services:
  mariadb:
    image: mariadb:11.8
    environment:
      MARIADB_ROOT_PASSWORD: secret
      MARIADB_DATABASE: lab
    volumes: ["./.data/clone/db:/var/lib/mysql"]
  valkey:
    image: valkey/valkey:8-alpine
    command: ["valkey-server", "--dir", "/data"]
    volumes: ["./.data/clone/valkey:/data"]
  opensearch:
    image: opensearchproject/opensearch:1.3.20
    environment:
      discovery.type: single-node
      DISABLE_SECURITY_PLUGIN: "true"
      OPENSEARCH_JAVA_OPTS: "-Xms256m -Xmx256m"
    volumes: ["./.data/clone/os:/usr/share/opensearch/data"]
    ports: ["49242:9200"]
```

- [ ] **Step 3: Write cow-copy.sh (platform-aware CoW that *reports* whether CoW happened)**

```bash
#!/usr/bin/env bash
set -euo pipefail
src="${1:?src}"; dst="${2:?dst}"
mkdir -p "$(dirname "$dst")"
if [ "$(uname)" = "Darwin" ]; then
  cp -c -R "$src" "$dst"                 # APFS clonefile (true CoW)
  echo "COW=apfs-clonefile"
else
  # Probe real reflink support first: --reflink=always fails on ext4.
  probe="$(dirname "$dst")/.reflink-probe"
  if cp --reflink=always "$0" "$probe" 2>/dev/null; then
    rm -f "$probe"
    cp --reflink=always -R "$src" "$dst"
    echo "COW=reflink"
  else
    cp -R "$src" "$dst"                   # ext4: no reflink => FULL COPY
    echo "COW=NONE-full-copy (fs has no reflink, e.g. ext4 on ubuntu-latest)"
  fi
fi
```

- [ ] **Step 4: Write verify.sh (seed → snapshot → CoW clone → assert data + measure + CoW verdict)**

```bash
#!/usr/bin/env bash
set -euo pipefail
rm -rf .data && mkdir -p .data
chmod +x cow-copy.sh
seed=lab-seed; clone=lab-clone

# Linux/CI: OpenSearch needs a high mmap count; harmless if already set.
[ "$(uname)" = "Linux" ] && sudo sysctl -w vm.max_map_count=262144 || true

docker compose -p "$seed" -f docker-compose.seed.yml up -d
for i in $(seq 1 90); do
  docker compose -p "$seed" -f docker-compose.seed.yml exec -T mariadb \
    mariadb-admin ping -uroot -psecret >/dev/null 2>&1 && break; sleep 1
done
until curl -fsS http://localhost:49200/_cluster/health >/dev/null 2>&1; do sleep 1; done

# seed one row / key / document
docker compose -p "$seed" -f docker-compose.seed.yml exec -T mariadb \
  mariadb -uroot -psecret lab -e "create table t(v varchar(32)); insert into t values('seeded');"
docker run --rm --network "${seed}_default" valkey/valkey:8-alpine \
  valkey-cli -h valkey set lab:key seeded
curl -fsS -XPUT http://localhost:49200/lab/_doc/1 \
  -H 'Content-Type: application/json' -d '{"v":"seeded"}' >/dev/null
curl -fsS -XPOST http://localhost:49200/lab/_flush >/dev/null

# quiesce writers so physical files are consistent; generous timeout so a large
# OpenSearch index finishes flushing its translog before SIGKILL.
docker compose -p "$seed" -f docker-compose.seed.yml down --timeout 60

# CoW clone the physical dirs; capture the CoW verdict + timing
echo "== clone =="
time ( ./cow-copy.sh .data/seed/db     .data/clone/db
       ./cow-copy.sh .data/seed/valkey .data/clone/valkey
       ./cow-copy.sh .data/seed/os     .data/clone/os )

# boot the clone and assert data is present (opensearch on host :49242)
docker compose -p "$clone" -f docker-compose.clone.yml up -d
for i in $(seq 1 90); do
  docker compose -p "$clone" -f docker-compose.clone.yml exec -T mariadb \
    mariadb-admin ping -uroot -psecret >/dev/null 2>&1 && break; sleep 1
done
until curl -fsS http://localhost:49242/_cluster/health >/dev/null 2>&1; do sleep 1; done

docker compose -p "$clone" -f docker-compose.clone.yml exec -T mariadb \
  mariadb -uroot -psecret lab -N -B -e "select v from t;" | grep -qx seeded
docker run --rm --network "${clone}_default" valkey/valkey:8-alpine \
  valkey-cli -h valkey get lab:key | grep -qx seeded
curl -fsS http://localhost:49242/lab/_doc/1 | grep -q '"v":"seeded"'

# crude runtime-perf probe: 200 write+read round-trips against the cloned DB.
echo "== perf probe (200 rw round-trips on cloned MariaDB) =="
time docker compose -p "$clone" -f docker-compose.clone.yml exec -T mariadb \
  bash -lc 'for i in $(seq 1 200); do mariadb -uroot -psecret lab \
    -e "insert into t values(\"p$i\"); select v from t limit 1;" >/dev/null; done'

docker compose -p "$clone" -f docker-compose.clone.yml down -v
echo "CLONE_OK"
```

- [ ] **Step 5: Run and confirm clone carries all three datastores + record the CoW verdict**

```bash
cd ~/www/spryker-lab/spikes/snapshot && chmod +x verify.sh && ./verify.sh
```
Expected: final line `CLONE_OK`; the clone block prints `COW=apfs-clonefile` (host) or `COW=reflink` / `COW=NONE-full-copy` (Linux). **A `COW=NONE-full-copy` on `ubuntu-latest` is the expected, important finding** — it means the CI fast lane cannot rely on host reflink and must use a baked image-layer restore instead. Record: clone time, the CoW verdict per platform, the perf-probe time (proxy for bind-mount/virtiofs cost), and whether OpenSearch recovered cleanly after a cold physical copy.

- [ ] **Step 6: Append finding**

```markdown
| D | Physical snapshot + CoW clone restores db+valkey+os, shares blocks, performs? | PASS/FAIL | <CoW verdict per platform; clone time; perf-probe time; os recovery; note named-volume-vs-bind-mount for macOS> |
```

- [ ] **Step 7: Commit**

```bash
cd ~/www/spryker-lab
git add spikes/snapshot FINDINGS.md
git commit -q -m "Spike D: golden physical snapshot + CoW clone (MariaDB), with CoW + perf verdicts"
```

---

### Task 6: Spike E — Thin Caddy front-proxy: hostname routing + wildcard local CA + system trust

Proves the routing model: one always-up Caddy on :80/:443 routes by Host to two upstreams and can export its local CA root for a one-time `lab trust`.

**Files:**
- Create: `~/www/spryker-lab/spikes/proxy/Caddyfile`
- Create: `~/www/spryker-lab/spikes/proxy/docker-compose.yml`
- Create: `~/www/spryker-lab/spikes/proxy/verify.sh`

**Interfaces:**
- Consumes: nothing (uses `caddy:2-alpine` and two `hashicorp/http-echo` upstreams).
- Produces: evidence that `a.spryker.local` and `b.spryker.local` resolve to distinct upstreams over https, and that Caddy's local CA root can be exported for system trust.

- [ ] **Step 1: Write Caddyfile (two hostnames → two upstreams, internal CA)**

```
{
	local_certs
}

a.spryker.local {
	reverse_proxy echo-a:5678
}

b.spryker.local {
	reverse_proxy echo-b:5678
}
```

- [ ] **Step 2: Write docker-compose.yml**

```yaml
# High host ports (4480/44443) — the running suite gateway holds :80/:443.
# The spike proves Host-header routing + local CA; production Lab binds the
# real :80/:443 when no other stack owns them.
services:
  caddy:
    image: caddy:2-alpine
    ports: ["4480:80", "44443:443"]
    volumes:
      - ./Caddyfile:/etc/caddy/Caddyfile:ro
      - caddy_data:/data
  echo-a:
    image: hashicorp/http-echo
    command: ["-text=UPSTREAM-A", "-listen=:5678"]
  echo-b:
    image: hashicorp/http-echo
    command: ["-text=UPSTREAM-B", "-listen=:5678"]
volumes:
  caddy_data:
```

- [ ] **Step 3: Write verify.sh**

```bash
#!/usr/bin/env bash
set -euo pipefail
docker compose up -d
sleep 5

run() { # host expected
  out="$(curl -fsSk --resolve "$1:44443:127.0.0.1" "https://$1:44443/")"
  echo "$1 -> $out"
  echo "$out" | grep -q "$2"
}
run a.spryker.local UPSTREAM-A
run b.spryker.local UPSTREAM-B

# prove the local CA root is exportable for system trust
docker compose exec -T caddy cat \
  /data/caddy/pki/authorities/local/root.crt | head -1 | grep -q "BEGIN CERTIFICATE"

docker compose down -v
echo "PROXY_OK"
```

- [ ] **Step 4: Run and confirm host-based routing + exportable CA**

```bash
cd ~/www/spryker-lab/spikes/proxy && chmod +x verify.sh && ./verify.sh
```
Expected: `a.spryker.local -> UPSTREAM-A`, `b.spryker.local -> UPSTREAM-B`, and `PROXY_OK`. This confirms Host-header routing and that `root.crt` can be pulled for a future `lab trust` step (the actual keychain/system-trust install is an interactive/sudo step deferred to the MVP; CI uses `-k`/`NODE_EXTRA_CA_CERTS`).

- [ ] **Step 5: Append finding**

```markdown
| E | Caddy routes by Host + exports a local CA root for trust? | PASS/FAIL | <notes> |
```

- [ ] **Step 6: Commit**

```bash
cd ~/www/spryker-lab
git add spikes/proxy FINDINGS.md
git commit -q -m "Spike E: Caddy host-routing + local CA export"
```

---

### Task 7: Spike F — Lean generator can parse `deploy.dev.yml` → compose + env

Gives the CLI/generator-language decision **evidence** instead of a preference call: prove the real `deploy.dev.yml` can be read and mapped to (a) one valid compose service and (b) one env file carrying the keys Spryker's runtime expects. Kept language-neutral (yq via container) so the gate can judge whether bash+yq suffices or a real language (Go/PHP) is warranted.

**Files:**
- Create: `~/www/spryker-lab/spikes/generator/gen.sh`
- Create: `~/www/spryker-lab/spikes/generator/verify.sh`

**Interfaces:**
- Consumes: `~/www/suite/deploy.dev.yml` (read-only) and `mikefarah/yq`.
- Produces: `out/compose.partial.yml` (one DB service derived from the deploy file's `database` block) and `out/app.env` (host/store keys), plus proof the compose fragment is valid and the env carries expected keys.

- [ ] **Step 1: Write gen.sh (map deploy.dev.yml → compose service + env)**

```bash
#!/usr/bin/env bash
set -euo pipefail
deploy="${1:?path to deploy.dev.yml}"
out="${2:-out}"; mkdir -p "$out"
yq() { docker run --rm -i -v "$PWD:/w" -w /w mikefarah/yq "$@"; }

engine="$(yq -r '.services.database.engine' "$deploy")"
version="$(yq -r '.services.database.version' "$deploy")"

# minimal engine->image map (extend in the real generator)
case "$engine" in
  mysql|mariadb) image="mariadb:11.8";;
  postgres)      image="postgres:17-alpine";;
  *) echo "unknown db engine: $engine" >&2; exit 1;;
esac

cat > "$out/compose.partial.yml" <<YAML
services:
  database:
    image: ${image}
    environment:
      MARIADB_ROOT_PASSWORD: secret
      MARIADB_DATABASE: lab
YAML

cat > "$out/app.env" <<ENV
SPRYKER_DB_ENGINE=${engine}
SPRYKER_DB_VERSION=${version}
SPRYKER_DB_HOST=database
APPLICATION_ENV=docker.dev
ENV

echo "GEN_OK engine=${engine} version=${version} image=${image}"
```

- [ ] **Step 2: Write verify.sh**

```bash
#!/usr/bin/env bash
set -euo pipefail
deploy="${SUITE_DIR:-$HOME/www/suite}/deploy.dev.yml"
chmod +x gen.sh
./gen.sh "$deploy" out

# the emitted compose fragment must be valid
docker compose -f out/compose.partial.yml config -q
# and must reflect the deploy file's default engine (MariaDB truth)
grep -q 'image: mariadb' out/compose.partial.yml
grep -q 'SPRYKER_DB_ENGINE=mysql' out/app.env   # deploy.dev.yml declares engine: mysql (mariadb)
echo "GENERATOR_OK"
```

- [ ] **Step 3: Run and confirm**

```bash
cd ~/www/spryker-lab/spikes/generator && chmod +x verify.sh && ./verify.sh
```
Expected: `GEN_OK engine=mysql version=mariadb-11.8 …`, a valid compose fragment, `GENERATOR_OK`. Record how much friction the mapping had (nested regions/stores/endpoints, per-store session namespaces) — that friction is the real signal for the language choice at the gate.

- [ ] **Step 4: Append finding**

```markdown
| F | A lean generator parses deploy.dev.yml → valid compose + env? | PASS/FAIL | <yq/bash sufficient, or nested region/store mapping argues for Go/PHP> |
```

- [ ] **Step 5: Commit**

```bash
cd ~/www/spryker-lab
git add spikes/generator FINDINGS.md
git commit -q -m "Spike F: generator parses deploy.dev.yml into compose + env"
```

---

### Task 8: Decision gate — consolidate findings and fix MVP topology + CLI language

Not a spike; a written decision informed by Tasks 2–7. This closes Phase 0 and unblocks the Phase 1 (MVP) plan.

**Files:**
- Create: `~/www/spryker-lab/docs/phase0-decision.md`

**Interfaces:**
- Consumes: `~/www/spryker-lab/FINDINGS.md` (all spike rows).
- Produces: `phase0-decision.md` fixing: (a) MVP base image; (b) FrankenPHP go/no-go for the web SAPI; (c) broker; (d) CoW/restore mechanism per platform; (e) CLI/generator language. DB default is **already fixed to MariaDB** (`deploy.dev.yml` truth) and is recorded, not re-litigated.

- [ ] **Step 1: Read the findings**

Run: `cat ~/www/spryker-lab/FINDINGS.md`
Expected: rows for A×2, B, C, D, E, F, each PASS/FAIL with notes.

- [ ] **Step 2: Write phase0-decision.md recording the decisions with rationale**

Template to fill from actual findings (no placeholders left in the committed file):

```markdown
# Phase 0 Decision

## Database engine (fixed pre-Phase-0)
Decision: MariaDB 11.8 default; Postgres 17 as a matrix variant. Rationale:
`~/www/suite/deploy.dev.yml` declares `engine: mysql / version: mariadb-11.8`,
the single source of truth the generator reads.

## Base image
Decision: <alpine|debian>. Rationale: Spike A result — did the ext set build on
alpine, did `composer check-platform-reqs` pass, did xdebug/otel install.

## FrankenPHP web SAPI
Decision: <go | go-with-caveats | no-go>. Rationale: Spike B — did php_server run
a real Spryker front controller; any `$_SERVER`/SCRIPT_FILENAME gap and its fix.

## Broker
Decision: <LavinMQ | RabbitMQ-with-management>. Rationale: Spike C — both AMQP
round-trip **and** /api/queues mgmt-API results (LavinMQ only wins if its mgmt API
is Spryker-compatible).

## Snapshot restore mechanism
Decision: APFS `cp -c` (host) + baked image-layer restore (CI). Rationale: Spike D
CoW verdict — ext4 on ubuntu-latest has no reflink, so CI must not rely on host
`cp --reflink`; plus the macOS bind-mount-vs-named-volume perf finding.

## CLI / generator language
Decision: <Go single static binary | PHP | bash+yq>. Rationale: Spike F — did
bash+yq map deploy.dev.yml cleanly, or did nested regions/stores/endpoints argue
for a real language. Go gives a zero-host-dependency single binary and fast start.
```

- [ ] **Step 3: Sanity-check the decision doc has no unresolved placeholders**

Run: `! grep -nE '<[a-z|-]+>|TBD|TODO' ~/www/spryker-lab/docs/phase0-decision.md`
Expected: exits 0 (no angle-bracket placeholders or TBD/TODO remain).

- [ ] **Step 4: Commit**

```bash
cd ~/www/spryker-lab
git add docs/phase0-decision.md
git commit -q -m "Phase 0 decision gate: fix MVP topology and CLI language"
```

- [ ] **Step 5: Hand off to the Phase 1 plan**

With the decisions fixed, write the Phase 1 (MVP) plan via the
`superpowers:writing-plans` skill: single-region EU, all entry-points, **MariaDB**,
the chosen base image + broker, FrankenPHP classic mode with **one process per app
entry-point** (Spike B outcome), one worktree, golden snapshot seeding
(image-layer restore in CI), separate session + KV Valkey instances, http+https,
Mailpit, Xdebug, and the `cli` service exposing `lab exec` / `lab console` /
`lab cli` / `lab testing` — reusing `deploy.dev.yml` through the lean generator in
the chosen language. Carry the top Phase-1 risk forward explicitly: the
**real-data** (full `install + publish`, multi-GB) golden-snapshot round-trip,
which Phase 0 proved only on toy data.

---

## Self-Review

**Spec coverage (Phase-0 blockers from the design's "Open validation items"):**
- Blocker 1 (FrankenPHP serves a real front controller) → Task 3 (Spike B). ✓ **new**
- Blocker 2 (authoritative ext set, alpine + debian) → Task 2 (Spike A) via `composer check-platform-reqs` against real suite; worker-mode safety deferred (classic mode is MVP default). ✓
- Blocker 3 (broker management API, not just AMQP) → Task 4 (Spike C) tests `/api/queues` on both brokers with real creds + mgmt image. ✓ **fixed**
- Blocker 4 (CoW shares blocks + restored stack performs) → Task 5 (Spike D) reports the CoW verdict per platform (surfaces ext4-no-reflink) and a perf probe. ✓ **fixed**
- Routing + local CA (design §4, §6) → Task 6 (Spike E). ✓
- Generator feasibility / CLI-language evidence → Task 7 (Spike F). ✓ **new**
- DB default = MariaDB → fixed pre-Phase-0 from `deploy.dev.yml`; snapshot spike uses MariaDB. ✓ **corrected**
- Repo location (standalone) → Task 1. ✓

**Deferred by design (named, not silently dropped):** worker-mode safety; OpenSearch full-catalog heap floor; real-data golden-snapshot size/build-time/OS-cold-recovery; snapshot refresh cadence + baked-image distribution; interactive `lab trust` keychain install.

**Corrections vs the prior draft:** default engine flipped Postgres→MariaDB (SoT); Spike C no longer uses loopback-restricted `guest` and now asserts the mgmt API Spryker actually depends on; Spike D asserts CoW really happened (ext4 false-green guard) + measures perf, on MariaDB; Spike A derives the ext set authoritatively instead of hand-listing (the hand list was missing `gmp`/`pgsql`/`curl`/`readline`/…); added Spike B (FrankenPHP front-controller boot — no upstream precedent) and Spike F (generator). The `deploy.acp-dev.franken.*` files are **not** FrankenPHP and carry no precedent.

**Placeholder scan:** the only `<...>` placeholders live in the Task 8 template the engineer fills from real findings; Step 3 asserts none survive in the committed file. ✓

**Type/name consistency:** image tags `lab-frankenphp:{debian,alpine}` defined in Task 2 are reused in Tasks 3–4; `cow-copy.sh (src,dst)` in Task 5 matches its callers; hostnames `a/b.spryker.local` consistent in Task 6; `out/compose.partial.yml` + `out/app.env` consistent across Task 7. ✓

**Scope:** Phase 0 only — validated evidence + a decision doc. Phases 1–4 are separate plans, gated on Task 8. ✓
