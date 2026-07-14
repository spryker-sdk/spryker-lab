#!/usr/bin/env bash
# Build a golden set from a REAL install + publish. LONG-RUNNING: run
# foreground from the controller (or backgrounded + polled), never from a
# short-watchdog sub-agent — this drives the full importer/publisher over a
# multi-GB dataset.
#
# Pipeline: lab up (data dirs bind-mounted under a host-reachable scratch
# dir) -> real install -> publish + drain + sync so the search index is
# COMPLETE, not partial -> assert catalog/search readiness -> quiesce
# (lab down --timeout, generous so a multi-GB OpenSearch index flushes its
# translog before SIGKILL) -> CoW-copy each physical data dir into the golden
# store -> write metrics.env (consumed by Task 6's Go manifest writer).
#
# Every assertion below is a hard die: a partially-installed, partially-
# published, or non-CoW-copied golden set must never be produced silently.
set -euo pipefail

VERSION="${VERSION:?set VERSION (e.g. 2026-07-02-mariadb)}"
SUITE_DIR="${SUITE_DIR:-$HOME/www/suite}"
OUT="${OUT:-$PWD/.lab}"
LAB_GOLDEN_ROOT="${LAB_GOLDEN_ROOT:-$HOME/.lab/golden}"
SCRATCH="${SCRATCH:-$HOME/.lab/scratch/$VERSION}"
STORE="${STORE:-DE}"
# install -r takes a RECIPE name (the deploy file's pipeline), NOT an env
# value. "docker" is deliberate, not "development": development.yml forces
# APPLICATION_ENV=development, for which the suite ships no config; docker.yml
# sets no APPLICATION_ENV so it inherits the runtime's docker.dev.
RECIPE="${RECIPE:-docker}"
# node-frontend and jenkins-scheduler are deliberately omitted: lab builds
# assets via its own node:24 service and replaces Jenkins with supercronic.
INSTALL_SECTIONS="${INSTALL_SECTIONS:-build build-development init-storages-per-store init-storages-per-region demodata acl}"
# Compose project name: `lab up`/`exec`/`down` all derive `lab-<basename of
# cwd>` themselves (stack.ProjectName) once this script cd's to the repo
# root below, so LAB_PROJECT only needs to match that derivation for the one
# probe below that talks to `docker compose` directly instead of through the
# `lab` binary.
LAB_PROJECT="${LAB_PROJECT:-}"
LAB="${LAB:-$(cd "$(dirname "$0")/../.." && pwd)/lab}"       # the built lab binary
COW="$(cd "$(dirname "$0")" && pwd)/cow-copy.sh"

log() { printf '== %s ==\n' "$*"; }
die() { echo "FAIL: $*" >&2; exit 1; }

# Run from the repo root: `lab up`/`exec`/`down` all derive their compose
# project name from the *current* working directory (stack.ProjectName), and
# this script's own PROJECT (below) must derive the identical name for its
# one raw `docker compose` probe — pinning cwd here is what keeps the two in
# sync regardless of where the caller invoked this script from.
cd "$(cd "$(dirname "$0")/../.." && pwd)"

GOLDEN="$LAB_GOLDEN_ROOT/$VERSION"
PROJECT="${LAB_PROJECT:-lab-$(basename "$PWD")}"

# The four data-dir sidecars a golden snapshot carries (generate.DataDirStoreKeys).
# In build-data-volume mode (LAB_DATA_VOLUMES=1, below) they back onto native
# Docker volumes named "<project>_<store>_data" — docker compose's default
# volume-name prefixing of the "<store>_data" declarations lab emits.
BUILD_DATA_STORES="db session key_value_store os"
cleanup_build_volumes() {
  for _s in $BUILD_DATA_STORES; do
    docker volume rm "${PROJECT}_${_s}_data" >/dev/null 2>&1 || true
  done
}

# ---------------------------------------------------------------------------
# OAuth prereq — BEFORE any docker/lab invocation (cheap config check first;
# a build that's going to fail in setup:init-db anyway should never even
# bring up the stack). The suite defines the OAuth client/secret/key-paths/
# ENCRYPTION_KEY only in config/Shared/common/config_oauth.php, which only
# config_default-ci.php requires — a docker.dev install aborts in
# setup:init-db without it.
#
# AUTO-SEED (Phase 1 follow-up, now closed): when config_local.php is absent
# entirely, write the known-good dev-only file (gitignored). Every value in
# it mirrors config the suite already COMMITS for dev (config_oauth.php's
# dev-only client/secret/encryption key, the dev_only_*.key key pair,
# config_local.dist.php's dev-console flag) — no secret is invented here.
# A file that EXISTS but lacks OAUTH_CLIENT_IDENTIFIER is still a hard die:
# it is user-owned config this script must not overwrite or append to.
# ---------------------------------------------------------------------------
CONFIG_LOCAL="$SUITE_DIR/config/Shared/config_local.php"
if [ ! -e "$CONFIG_LOCAL" ]; then
  log "seeding $CONFIG_LOCAL (absent; dev-only OAuth values mirrored from config_oauth.php)"
  cat > "$CONFIG_LOCAL" <<'PHP'
<?php

declare(strict_types = 1);

use Pyz\Shared\Console\ConsoleConstants;
use Spryker\Shared\Http\HttpConstants;
use Spryker\Shared\Oauth\OauthConstants;
use Spryker\Shared\OauthCryptography\OauthCryptographyConstants;
use Spryker\Shared\SecuritySystemUser\SecuritySystemUserConstants;

// Seeded by spryker-lab's build-golden.sh: dev-only values mirroring the
// suite's own committed dev config (config_oauth.php, config_local.dist.php).
// Gitignored; safe to delete — it is re-seeded when absent.

$config[OauthConstants::PRIVATE_KEY_PATH] = 'file://' . APPLICATION_ROOT_DIR . '/config/Zed/dev_only_private.key';
$config[OauthConstants::PUBLIC_KEY_PATH] = 'file://' . APPLICATION_ROOT_DIR . '/config/Zed/dev_only_public.key';
$config[OauthCryptographyConstants::PUBLIC_KEY_PATH] = 'file://' . APPLICATION_ROOT_DIR . '/config/Zed/dev_only_public.key';
$config[OauthConstants::ENCRYPTION_KEY] = 'lxZFUEsBCJ2Yb14IF2ygAHI5N4+ZAUXXaSeeJm6+twsUmIen';
$config[OauthConstants::OAUTH_CLIENT_IDENTIFIER] = 'frontend';
$config[OauthConstants::OAUTH_CLIENT_SECRET] = 'abc123';

$config[SecuritySystemUserConstants::AUTH_DEFAULT_CREDENTIALS]['yves_system']['token'] = 'JDJ5JDEwJFE0cXBwYnVVTTV6YVZXSnVmM2l1UWVhRE94WkQ4UjBUeHBEWTNHZlFRTEd4U2F6QVBqejQ2';

$config[HttpConstants::URI_SIGNER_SECRET_KEY] = 'JDJ5JDEwJFE0cXBwYnVVTTV6YVZXSnVmM2l1UWVhRE94WkQ4UjBUeHBEWTNHZlFRTEd4U2F6QVBqejQ2';

// From config_local.dist.php: registers dev-only console commands (e.g.
// transfer:databuilder:generate) that the docker `build-development` install
// section requires. Under docker.dev this flag otherwise defaults to
// getenv('DEVELOPMENT_CONSOLE_COMMANDS') = false.
$config[ConsoleConstants::ENABLE_DEVELOPMENT_CONSOLE_COMMANDS] = true;
PHP
fi
if ! grep -q OAUTH_CLIENT_IDENTIFIER "$CONFIG_LOCAL" 2>/dev/null; then
  die "OAuth is not configured for this suite checkout: $CONFIG_LOCAL exists but lacks OAUTH_CLIENT_IDENTIFIER.
A docker.dev install aborts in setup:init-db without it, and this script never overwrites an existing user-owned file.
Fix: mirror the auth block of $SUITE_DIR/config/Shared/common/config_oauth.php into $CONFIG_LOCAL (gitignored),
or delete the file entirely and re-run — an absent file is auto-seeded with the known-good dev-only values."
fi

mkdir -p "$GOLDEN" "$SCRATCH"

[ -x "$LAB" ] || die "lab binary not found/executable at $LAB (build it first: go build -o lab ./cmd/lab)"
[ -x "$COW" ] || die "cow-copy.sh not found/executable at $COW"

# Linux/CI: OpenSearch needs a high mmap count before any large index recovers.
if [ "$(uname)" = "Linux" ]; then
  sudo -n sysctl -w vm.max_map_count=262144 || echo "WARN: could not raise vm.max_map_count" >&2
fi

export SUITE_DIR

# 1) Fresh stack. LAB_DATA_DIR tells `lab up` to bind-mount the four
# datastore sidecars' data dirs under SCRATCH (Task 0's contract) instead of
# anonymous volumes, so the physical dirs are host-reachable for the
# snapshot copy below. There is no --no-seed flag (seeding is opt-in --seed,
# landing in a later task) — a bare `up` is already unseeded.
log "lab up (fresh; data on native Docker volumes for a fast install, exported to $SCRATCH after quiesce)"
# Build-data-volume mode: the four data-dir sidecars back onto native Docker
# volumes instead of the macOS host bind under $SCRATCH, so install/publish
# write at VM-native speed instead of paying virtiofs's per-fsync cost (which
# on a slow host makes setup:init-db exceed the install's 600s command
# timeout). The volumes are exported onto the host ($SCRATCH) after quiesce,
# where the existing CoW copy into the golden store then runs unchanged. Drop
# any stale volumes from a prior failed/killed build first, so the install
# never runs on top of leftover data. LAB_DATA_DIR still names $SCRATCH — the
# export target + CoW-copy source below.
cleanup_build_volumes
LAB_DATA_DIR="$SCRATCH" LAB_DATA_VOLUMES=1 "$LAB" up --deploy "$SUITE_DIR/deploy.dev.yml" --out "$OUT" || die "lab up failed"

# 2) REAL install (TIMED) — the unenumerable importer/publisher. Exit code
# checked directly on the `lab exec` call itself (no pipe in between, so
# nothing can mask a non-zero exit). Sections are overridable via
# INSTALL_SECTIONS; word-splitting the list into -s flags is intentional.
log "install (real, timed): recipe=$RECIPE sections=[$INSTALL_SECTIONS]"
# shellcheck disable=SC2206 # intentional word-splitting of a space-separated section list
SECTION_LIST=($INSTALL_SECTIONS)
SECTION_FLAGS=()
for s in "${SECTION_LIST[@]}"; do
  SECTION_FLAGS+=(-s "$s")
done
t0=$(date +%s)
"$LAB" exec --out "$OUT" --store "$STORE" -- install -r "$RECIPE" "${SECTION_FLAGS[@]}" < /dev/null \
  || die "install failed"
log "install finished; publishing next"

# 3) Belt-and-braces publish so the search index is COMPLETE, not partial:
# republish events, drain the queue, sync into OpenSearch. A failed drain
# ABORTS the build — a partially-drained queue must never be snapshotted.
log "publish:trigger-events + drain queue + sync:data"
"$LAB" console --out "$OUT" --store "$STORE" publish:trigger-events \
  || die "publish:trigger-events failed"
"$LAB" console --out "$OUT" --store "$STORE" queue:worker:start --stop-when-empty \
  || die "queue drain failed"
"$LAB" console --out "$OUT" --store "$STORE" sync:data \
  || die "sync:data failed"
t2=$(date +%s)
INSTALL_PUBLISH_SECONDS=$((t2 - t0))
log "install+publish took ${INSTALL_PUBLISH_SECONDS}s"

# Drain completeness asserted directly at the broker: 0 messages across every
# queue in the app's vhost (SPRYKER_BROKER_NAMESPACE — the same namespace
# SprykerEnv emits as RABBITMQ_VIRTUAL_HOST). The in-container probe writes
# curl's response to a file and only then parses it with `php -r` (no jq in
# the Alpine PHP image) under the remote shell's own `set -e`, so a curl
# failure (bad auth, broker down, non-2xx) aborts the probe loudly instead of
# a `curl | php` pipe silently handing php an empty/partial body that would
# parse to a false "0 messages, fully drained".
log "checking broker queue depth (must be fully drained before snapshot)"
# The publish chain keeps producing while it drains (event queues fan out into
# sync.* queues), so a single post-drain reading races against in-flight
# messages. Poll to zero within a hard budget instead: between polls, re-run
# one-shot workers to keep consuming. Zero progress across consecutive polls
# with a non-zero depth still hard-fails — a stuck queue must never be
# snapshotted (that is the amendment-5 gate, only made race-proof).
# RabbitMQ's `messages` counts ready PLUS unacknowledged: a consumer that
# prefetched a whole batch holds it in-flight (steady total, then one burst of
# acks), which must not read as "stuck". Stuck = total unchanged AND nothing
# in flight (unacked==0) across consecutive polls.
DRAIN_BUDGET_SECONDS="${DRAIN_BUDGET_SECONDS:-1200}"
drain_deadline=$(( $(date +%s) + DRAIN_BUDGET_SECONDS ))
QDEPTH=""
prev_depth=""
stalled=0
while :; do
  # prints "<total> <unacked>"
  DRAIN_STATE=$("$LAB" exec --out "$OUT" --store "$STORE" -- sh -lc '
    set -e
    curl -fsS -u "$SPRYKER_BROKER_API_USERNAME:$SPRYKER_BROKER_API_PASSWORD" \
      "http://$SPRYKER_BROKER_API_HOST:$SPRYKER_BROKER_API_PORT/api/queues/$SPRYKER_BROKER_NAMESPACE" \
      -o /tmp/lab-golden-queues.json
    php -r "\$q=json_decode(file_get_contents(\"/tmp/lab-golden-queues.json\"),true);\$s=0;\$u=0;foreach((array)\$q as \$x){\$s+=(int)\$x[\"messages\"];\$u+=(int)\$x[\"messages_unacknowledged\"];}echo \$s.\" \".\$u;"
  ') || die "broker queue-depth probe failed"
  QDEPTH="${DRAIN_STATE%% *}"
  UNACKED="${DRAIN_STATE##* }"
  [ "$QDEPTH" = "0" ] && break
  if [ "$QDEPTH" = "${prev_depth:-}" ] && [ "$UNACKED" = "0" ]; then
    stalled=$((stalled + 1))
  else
    stalled=0
  fi
  [ "$stalled" -ge 3 ] && die "broker not draining (stuck at messages=$QDEPTH, none in flight) — refusing to snapshot"
  [ "$(date +%s)" -ge "$drain_deadline" ] && die "broker not drained within ${DRAIN_BUDGET_SECONDS}s (messages=$QDEPTH) — refusing to snapshot"
  prev_depth="$QDEPTH"
  log "queue depth $QDEPTH (in flight: $UNACKED) — draining"
  # One-shot pass adds consumers alongside the worker service; if it returns
  # instantly the sleep still paces the polls.
  "$LAB" console --out "$OUT" --store "$STORE" queue:worker:start --stop-when-empty \
    || die "queue drain failed"
  sleep 15
done
log "broker fully drained (0 messages)"

# 4) Assert REAL data + COMPLETE index BEFORE snapshot (never trust exit 0
# alone). The DB is queried via the database service directly — never by
# wrapping a mysql client inside vendor/bin/console — using creds read from
# the generated env/spryker.env (grep, never `source`: it also carries
# generated secrets with shell-special characters).
log "assert catalog populated"
SPRYKER_ENV_FILE="$OUT/env/spryker.env"
[ -f "$SPRYKER_ENV_FILE" ] || die "generated env file missing: $SPRYKER_ENV_FILE (did lab up succeed?)"
DB_USER=$(grep '^SPRYKER_DB_USERNAME=' "$SPRYKER_ENV_FILE" | cut -d= -f2-)
DB_PASSWORD=$(grep '^SPRYKER_DB_PASSWORD=' "$SPRYKER_ENV_FILE" | cut -d= -f2-)
DB_NAME=$(grep '^SPRYKER_DB_DATABASE=' "$SPRYKER_ENV_FILE" | cut -d= -f2-)
[ -n "$DB_USER" ] && [ -n "$DB_NAME" ] || die "could not read SPRYKER_DB_USERNAME/SPRYKER_DB_DATABASE from $SPRYKER_ENV_FILE"
# The || die names the stage explicitly: under set -e/pipefail a docker or
# mariadb failure inside the substitution would otherwise abort the script
# with a raw error and no message saying WHICH stage died.
SKU_COUNT=$(docker compose -p "$PROJECT" -f "$OUT/compose.yml" exec -T database \
  mariadb -N -B -u"$DB_USER" -p"$DB_PASSWORD" "$DB_NAME" \
  -e "select count(*) from spy_product" | tr -dc '0-9') \
  || die "DB probe failed (docker compose exec database mariadb) — could not query spy_product"
[ "${SKU_COUNT:-0}" -gt 0 ] 2>/dev/null || die "no products in DB after install (SKU_COUNT=${SKU_COUNT:-?})"

# OpenSearch: cluster green + non-empty doc count on the PAGE index
# specifically — a global _count can be greened by a non-page leftover index.
# Same file+php-r pattern as the queue-depth probe, for the same reason (a
# curl failure must abort the probe, never be silently swallowed by a pipe).
log "assert search index populated"
SEARCH_GREEN=$("$LAB" exec --out "$OUT" --store "$STORE" -- sh -lc '
  set -e
  curl -fsS "http://$SPRYKER_SEARCH_HOST:9200/_cluster/health" -o /tmp/lab-golden-os-health.json
  php -r "\$h=json_decode(file_get_contents(\"/tmp/lab-golden-os-health.json\"),true);echo \$h[\"status\"];"
') || die "OpenSearch cluster-health probe failed"
SEARCH_DOC_COUNT=$("$LAB" exec --out "$OUT" --store "$STORE" -- sh -lc '
  set -e
  curl -fsS "http://$SPRYKER_SEARCH_HOST:9200/*page*/_count" -o /tmp/lab-golden-os-count.json
  php -r "\$c=json_decode(file_get_contents(\"/tmp/lab-golden-os-count.json\"),true);echo (int)\$c[\"count\"];"
') || die "OpenSearch page-index doc-count probe failed"
[ "${SEARCH_DOC_COUNT:-0}" -gt 0 ] 2>/dev/null || die "page index empty after publish (partial index) — doc_count=${SEARCH_DOC_COUNT:-?}"
log "catalog OK (spy_product=$SKU_COUNT); search status=$SEARCH_GREEN page_docs=$SEARCH_DOC_COUNT"

# 5) QUIESCE — generous timeout so a multi-GB OS index flushes translog
# before kill. This is what makes the physical files consistent enough to
# snapshot. The toy spike used 60s; real data needs more.
log "quiesce (lab down --timeout 120)"
"$LAB" down --out "$OUT" --timeout 120 || die "lab down failed"

# 5b) EXPORT the build data volumes onto the host ($SCRATCH). In
# build-data-volume mode the install/publish wrote to native Docker volumes
# (fast, no virtiofs per-fsync tax); the golden store lives on the host and
# seed-restore CoW-clones from it, so the physical data dirs must land on the
# host now. One bulk sequential copy per store via a throwaway helper — cheap
# next to the random-write install it replaced — run AFTER quiesce so each
# volume holds a cleanly shut-down, consistent data dir. `lab down` (compose
# down, no -v) deliberately leaves the volumes intact for exactly this.
log "export build data volumes -> $SCRATCH (host)"
for store in $BUILD_DATA_STORES; do
  vol="${PROJECT}_${store}_data"
  docker volume inspect "$vol" >/dev/null 2>&1 \
    || die "expected build data volume missing: $vol (did lab up run with LAB_DATA_VOLUMES=1?)"
  rm -rf "${SCRATCH:?}/$store"
  mkdir -p "$SCRATCH/$store"
  docker run --rm -v "$vol":/src:ro -v "$SCRATCH/$store":/dst alpine \
    sh -c 'cp -a /src/. /dst/' \
    || die "volume export failed for $store ($vol -> $SCRATCH/$store)"
done

# 6) Measure sizes + finalize each physical dir into the golden store (TIMED).
# Every store's source is $SCRATCH/<store> — plain interpolation, no
# associative array: macOS's default bash 3.2 has no `declare -A` and parses
# `[db]=…` as an arithmetic subscript (→ "db: unbound variable" under set -u).
#
# Finalize-mode probe (CI gap #11): scratch→golden is pure PLACEMENT — the
# volume export above already paid the one unavoidable copy onto the host.
# On a CoW filesystem (APFS clonefile, reflink) the placement is a cheap CoW
# copy and $SCRATCH stays intact. On a non-CoW filesystem (ext4 on
# ubuntu-latest) a copy would be a hidden multi-GB full copy — instead, when
# $SCRATCH and the golden store sit on the same device, each store is mv'd:
# an O(1) rename, not a copy, so the "never silently full-copy" invariant
# holds and a Linux CI runner can build goldens. Non-CoW AND cross-device
# still dies — that placement has no honest cheap path; put SCRATCH and
# LAB_GOLDEN_ROOT on the same filesystem. Darwin never probes: cp -c always
# works on APFS (cow-copy.sh), and macOS stat has no -c flag anyway.
FINALIZE=cow
if [ "$(uname)" != "Darwin" ]; then
  reflink_probe="$GOLDEN/.reflink-probe"
  if cp --reflink=always "$COW" "$reflink_probe" 2>/dev/null; then
    rm -f "$reflink_probe"
  elif [ "$(stat -c %d "$SCRATCH")" = "$(stat -c %d "$GOLDEN")" ]; then
    FINALIZE=move
  else
    die "golden store filesystem has no reflink and \$SCRATCH ($SCRATCH) is on a different device than \$GOLDEN ($GOLDEN) — placing the stores would be a hidden full copy. Put SCRATCH and LAB_GOLDEN_ROOT on the same filesystem (CI), or build on a reflink-capable fs."
  fi
fi
log "snapshot physical dirs -> $GOLDEN (finalize=$FINALIZE)"
s0=$(date +%s)
: > "$GOLDEN/metrics.env"
TOTAL=0

# Data dirs must exist before any probe touches them, so a broken
# LAB_DATA_DIR binding surfaces as this clear message, never as a raw
# find/du error from a probe below.
for store in db session key_value_store os; do
  [ -d "$SCRATCH/$store" ] || die "expected data dir missing: $SCRATCH/$store (check lab up's LAB_DATA_DIR binding)"
done

# Valkey persistence asserted, not hoped: after quiesce the KV store must
# hold a non-trivial RDB (sync:data wrote keys); session's RDB must exist.
# `|| true` on the find|head pipeline: with pipefail, head -1 closing the
# pipe early can SIGPIPE find on multiple matches and would abort the build
# right after a successful quiesce — the [ -n ] check below stays the gate.
KV_RDB=$(find "$SCRATCH/key_value_store" -name '*.rdb' -size +1k 2>/dev/null | head -1 || true)
[ -n "$KV_RDB" ] || die "key_value_store RDB missing/empty after quiesce — nothing was persisted"
# Same pipeline hazard as above (grep -q exits on first match → SIGPIPE →
# pipefail would false-fail the check on a PRESENT RDB), so same shape.
SESSION_RDB=$(find "$SCRATCH/session" -name '*.rdb' 2>/dev/null | head -1 || true)
[ -n "$SESSION_RDB" ] || die "session RDB file missing after quiesce"

for store in db session key_value_store os; do
  src="$SCRATCH/$store"
  sz=$(du -sk "$src" | awk '{print $1*1024}')
  TOTAL=$((TOTAL + sz))
  echo "SIZE_${store}_BYTES=$sz" >> "$GOLDEN/metrics.env"
  if [ "$FINALIZE" = move ]; then
    # Same-device rename (probed above): zero-copy, consumes $SCRATCH/<store>
    # — single-use on CI, and dev Macs never reach this branch (APFS CoW wins).
    mv "$src" "$GOLDEN/$store"
    verdict="FINALIZE=moved-same-device (zero-copy rename)"
  else
    verdict=$("$COW" "$src" "$GOLDEN/$store")
    # Host build hard-fails a silent full copy, same as seed-restore.sh —
    # unreachable after the probe above chose the mode, kept as belt-and-braces.
    case "$verdict" in *NONE-full-copy*) die "non-CoW copy for $store ($verdict) on the host build path";; esac
  fi
  echo "  $store: ${sz} bytes ($verdict)"
done
echo "FINALIZE_MODE=$FINALIZE" >> "$GOLDEN/metrics.env"
s1=$(date +%s)

# Build volumes have served their purpose — the physical data is now in $GOLDEN
# via the CoW copy above. Drop them so they don't accumulate across builds
# (done after the snapshot-timing window so `docker volume rm` never inflates
# SNAPSHOT_SECONDS).
cleanup_build_volumes

# 7) Write metrics.env. Keys are exactly what Task 6's Go manifest writer
# consumes — do not rename without updating that reader.
{
  echo "INSTALL_PUBLISH_SECONDS=$INSTALL_PUBLISH_SECONDS"
  echo "SNAPSHOT_SECONDS=$((s1 - s0))"
  echo "TOTAL_SIZE_BYTES=$TOTAL"
  echo "SEARCH_DOC_COUNT=${SEARCH_DOC_COUNT:-0}"
  echo "SEARCH_GREEN=$([ "$SEARCH_GREEN" = green ] && echo true || echo false)"
} >> "$GOLDEN/metrics.env"

log "golden set built at $GOLDEN"
cat "$GOLDEN/metrics.env"
echo "GOLDEN_BUILD_OK"
