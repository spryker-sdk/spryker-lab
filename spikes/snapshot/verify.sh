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
