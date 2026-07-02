#!/usr/bin/env bash
set -euo pipefail
rm -rf .data && mkdir -p .data
chmod +x cow-copy.sh
seed=lab-seed; clone=lab-clone

# Linux/CI: OpenSearch needs a high mmap count. Guard sudo so it fails loudly
# rather than hanging on a password prompt, and don't swallow a real failure.
if [ "$(uname)" = "Linux" ]; then
  sudo -n sysctl -w vm.max_map_count=262144 || {
    echo "WARN: could not raise vm.max_map_count (need passwordless sudo); OpenSearch may fail to start" >&2
  }
fi

# Bounded wait helper for an HTTP endpoint (avoids unbounded 'until' loops that
# hang forever if a service never comes up).
wait_http() { # url tries
  for i in $(seq 1 "$2"); do curl -fsS "$1" >/dev/null 2>&1 && return 0; sleep 1; done
  echo "endpoint $1 never became ready after $2s" >&2; return 1
}

# --- CoW block-sharing PROOF (macOS/APFS) ------------------------------------
# `cp -c` silently falls back to a FULL byte copy if clonefile can't be honoured,
# and still exits 0 — so a green from cow-copy.sh alone does NOT prove shared
# blocks. Here we clone a 512MB file and measure free-space consumed: a true
# clonefile consumes ~0; a full copy consumes ~512MB. This gates the apfs claim.
cow_proof() {
  local d=.data/cowproof; mkdir -p "$d"
  dd if=/dev/zero of="$d/orig" bs=1m count=512 >/dev/null 2>&1
  local before after delta
  before=$(df -k . | awk 'END{print $4}')
  cp -c "$d/orig" "$d/clone"
  after=$(df -k . | awk 'END{print $4}')
  delta=$(( (before - after) / 1024 ))   # MB of disk the clone actually consumed
  echo "COW_PROOF: cloning a 512MB file consumed ${delta}MB of disk"
  rm -rf "$d"
  if [ "$delta" -lt 128 ]; then
    echo "COW_PROOF_OK: shared blocks (${delta}MB << 512MB) => true APFS clonefile"
  else
    echo "COW_PROOF_FAIL: ~full copy (${delta}MB) => cp -c did NOT clone on this fs" >&2
    return 1
  fi
}
[ "$(uname)" = "Darwin" ] && cow_proof

docker compose -p "$seed" -f docker-compose.seed.yml up -d
for i in $(seq 1 90); do
  docker compose -p "$seed" -f docker-compose.seed.yml exec -T mariadb \
    mariadb-admin ping -uroot -psecret >/dev/null 2>&1 && break; sleep 1
done
wait_http http://localhost:49200/_cluster/health 120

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
wait_http http://localhost:49242/_cluster/health 120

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
