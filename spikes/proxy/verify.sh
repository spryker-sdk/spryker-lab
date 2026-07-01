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
