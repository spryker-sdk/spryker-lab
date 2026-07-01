#!/usr/bin/env bash
set -euo pipefail
variant="${1:?usage: verify.sh <debian|alpine>}"
img="lab-frankenphp:${variant}"
name="lab-fp-${variant}"

docker build -t "$img" -f "Dockerfile.${variant}" .
docker rm -f "$name" >/dev/null 2>&1 || true
docker run -d --name "$name" -p 8080:80 -p 8443:443 "$img" >/dev/null

# wait for the server
for i in $(seq 1 30); do
  if curl -fsS http://localhost:8080/probe.php >/dev/null 2>&1; then break; fi
  sleep 1
done

echo "== HTTP probe =="
http_json="$(curl -fsS http://localhost:8080/probe.php)"
echo "$http_json"

echo "== HTTPS probe (Caddy local CA, -k to skip host trust in spike) =="
https_json="$(curl -fsSk https://localhost:8443/probe.php)"
echo "$https_json"

docker rm -f "$name" >/dev/null
echo "$http_json" | grep -q '"extensions_ok":true'
echo "$https_json" | grep -q '"extensions_ok":true'
echo "VERIFY_OK ${variant}"
