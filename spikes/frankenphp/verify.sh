#!/usr/bin/env bash
set -euo pipefail
variant="${1:?usage: verify.sh <debian|alpine>}"
img="lab-frankenphp:${variant}"
name="lab-fp-${variant}"
suite="${SUITE_DIR:-$HOME/www/suite}"

docker build -t "$img" -f "Dockerfile.${variant}" .

# --- (a) FrankenPHP serves PHP over http + https ---
docker rm -f "$name" >/dev/null 2>&1 || true
# FrankenPHP's baked-in healthcheck reaps the container on this host within ~6s
# (the healthcheck target isn't reachable in this setup), so disable it to keep
# the container up for the probe window.
docker run -d --no-healthcheck --name "$name" -p 8080:80 -p 8443:443 "$img" >/dev/null
# FrankenPHP's default Caddyfile 308-redirects HTTP->HTTPS to a portless
# https://localhost/ (i.e. :443). OrbStack occupies the real host :443, so a
# plain :8080 curl following that redirect fails; remap the redirect target to
# our container's mapped 8443 via --connect-to.
for i in $(seq 1 30); do
  curl -fsSLk --connect-to localhost:443:localhost:8443 http://localhost:8080/probe.php >/dev/null 2>&1 && break; sleep 1
done
echo "== HTTP =="  && curl -fsSLk --connect-to localhost:443:localhost:8443 http://localhost:8080/probe.php  | tee /dev/stderr | grep -q '"served_by"'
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
