#!/usr/bin/env bash
set -euo pipefail
variant="${1:?usage: verify.sh <debian|alpine>}"
img="lab-frankenphp:${variant}"
name="lab-fp-${variant}"

docker build -t "$img" -f "Dockerfile.${variant}" .
docker rm -f "$name" >/dev/null 2>&1 || true
# FrankenPHP's baked-in healthcheck probes the Caddy admin API (:2019/metrics), which this
# image doesn't expose; the container then goes "unhealthy" and is reaped on this host within
# ~6s. Disable it so the container stays up for the probe window.
docker run -d --no-healthcheck --name "$name" -p 8080:80 -p 8443:443 "$img" >/dev/null

# FrankenPHP's default Caddyfile 308-redirects HTTP->HTTPS (to portless https://localhost/),
# so -L is needed to follow the redirect. The redirect drops the port -> :443, which the host
# maps elsewhere in this env, so --connect-to sends the followed hop to our container's :8443,
# and -k trusts Caddy's local self-signed CA (same reason the HTTPS leg below uses -k).
http_probe=(-fsSLk --connect-to localhost:443:localhost:8443)

# wait for the server
for i in $(seq 1 30); do
  if curl "${http_probe[@]}" http://localhost:8080/probe.php >/dev/null 2>&1; then break; fi
  sleep 1
done

echo "== HTTP probe =="
http_json="$(curl "${http_probe[@]}" http://localhost:8080/probe.php)"
echo "$http_json"

echo "== HTTPS probe (Caddy local CA, -k to skip host trust in spike) =="
https_json="$(curl -fsSk https://localhost:8443/probe.php)"
echo "$https_json"

docker rm -f "$name" >/dev/null
echo "$http_json" | grep -q '"extensions_ok":true'
echo "$https_json" | grep -q '"extensions_ok":true'
echo "VERIFY_OK ${variant}"
