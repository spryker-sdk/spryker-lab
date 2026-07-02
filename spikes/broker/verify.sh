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

# `timeout` guards against a broker that TCP-accepts but never completes the AMQP
# handshake (which would otherwise hang the docker run indefinitely).
amqp() { # service label user pass
  timeout 45 docker run --rm --network "$net" \
    -e AMQP_HOST="$1" -e AMQP_PORT=5672 -e AMQP_USER="$3" -e AMQP_PASS="$4" \
    -v "$PWD/roundtrip.php:/app/roundtrip.php" \
    lab-frankenphp:debian php /app/roundtrip.php && echo "AMQP_OK $2"
}

# Spryker's mgmt call: GET /api/queues/<vhost>/<queue>. Default vhost "/" => %2F.
mgmt() { # service label user pass
  for i in $(seq 1 60); do
    out="$(timeout 15 docker run --rm --network "$net" curlimages/curl:8.8.0 -fsS \
      -u "$3:$4" "http://$1:15672/api/queues/%2F/lab.spike.q" 2>/dev/null || true)"
    printf '%s' "$out" | grep -q '"name":"lab.spike.q"' && { echo "MGMT_OK $2: $out"; return 0; }
    sleep 1
  done
  echo "MGMT_FAIL $2 — /api/queues incompatible or absent" >&2; return 1
}

# LavinMQ 2.0.0 does not honour LAVINMQ_DEFAULT_USER/PASSWORD (see docker-compose.yml
# FINDING comment) — falls back to its default guest/guest, which LavinMQ (unlike
# RabbitMQ) permits over a remote/non-loopback connection.
#
# LavinMQ is the DECISIVE result — it MUST pass both channels (fatal on failure).
wait_amqp lavinmq
amqp lavinmq lavinmq guest guest
mgmt lavinmq lavinmq guest guest
echo "LAVINMQ_OK (AMQP round-trip + /api/queues mgmt API)"

# RabbitMQ-with-management is a KNOWN-GOOD product; here it is only a comparison /
# fallback baseline. It is NON-FATAL: if it can't boot in this env, record BLOCKED and
# continue, so a broker-env problem never hides the decisive LavinMQ result.
if wait_amqp rabbitmq && amqp rabbitmq rabbitmq spryker secret && mgmt rabbitmq rabbitmq spryker secret; then
  echo "RABBITMQ_OK (baseline: AMQP + mgmt)"
else
  echo "RABBITMQ_BASELINE_BLOCKED — RabbitMQ did not come up here; re-run the baseline on a clean host" >&2
fi

docker compose -p "$proj" down -v
echo "BROKER_OK (LavinMQ proven both channels; RabbitMQ baseline status printed above)"
