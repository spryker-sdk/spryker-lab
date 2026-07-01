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

amqp() { # service label user pass
  docker run --rm --network "$net" \
    -e AMQP_HOST="$1" -e AMQP_PORT=5672 -e AMQP_USER="$3" -e AMQP_PASS="$4" \
    -v "$PWD/roundtrip.php:/app/roundtrip.php" \
    lab-frankenphp:debian php /app/roundtrip.php && echo "AMQP_OK $2"
}

# Spryker's mgmt call: GET /api/queues/<vhost>/<queue>. Default vhost "/" => %2F.
mgmt() { # service label user pass
  for i in $(seq 1 60); do
    out="$(docker run --rm --network "$net" curlimages/curl:8.8.0 -fsS \
      -u "$3:$4" "http://$1:15672/api/queues/%2F/lab.spike.q" 2>/dev/null || true)"
    printf '%s' "$out" | grep -q '"name":"lab.spike.q"' && { echo "MGMT_OK $2: $out"; return 0; }
    sleep 1
  done
  echo "MGMT_FAIL $2 — /api/queues incompatible or absent" >&2; return 1
}

# LavinMQ 2.0.0 does not honour LAVINMQ_DEFAULT_USER/PASSWORD (see docker-compose.yml
# FINDING comment) — falls back to its default guest/guest, which LavinMQ (unlike
# RabbitMQ) permits over a remote/non-loopback connection. RabbitMQ uses the real
# spryker/secret creds Spryker's RabbitMqConfig expects.
wait_amqp lavinmq;  amqp lavinmq  lavinmq  guest   guest;  mgmt lavinmq  lavinmq  guest   guest
wait_amqp rabbitmq; amqp rabbitmq rabbitmq spryker secret; mgmt rabbitmq rabbitmq spryker secret

docker compose -p "$proj" down -v
echo "BROKER_OK"
