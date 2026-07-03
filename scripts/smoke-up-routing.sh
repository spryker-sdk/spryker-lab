#!/usr/bin/env bash
# Bounded integration smoke for lab up/down + multi-endpoint routing.
# CONTROLLER-RUN. Requires: lab binary built, spryker-lab/app:local present, ~/www/suite.
set -euo pipefail
cd "$(dirname "$0")/.."

OUT="/tmp/lab-smoke-out"
export SUITE_DIR="${SUITE_DIR:-$HOME/www/suite}"
# On hosts where the DockerSDK dev stack is running, its gateway already
# publishes 0.0.0.0:80/443, so the lab front-proxy's defaults are unavailable
# ("port is already allocated"). Publish on alternate host ports instead —
# the smoke must not fight the DockerSDK stack.
export LAB_PROXY_HTTP_PORT="${LAB_PROXY_HTTP_PORT:-8880}"
export LAB_PROXY_HTTPS_PORT="${LAB_PROXY_HTTPS_PORT:-8443}"

echo "== build lab =="
go build -o /tmp/lab ./cmd/lab

echo "== generate + up (bounded) =="
# 'up' generates then boots; --wait blocks on healthchecks. Cap the whole boot.
timeout 480 /tmp/lab up --deploy "$SUITE_DIR/deploy.dev.yml" --out "$OUT"

cleanup() {
  echo "== down =="
  /tmp/lab down --out "$OUT" || true
  # Stop the shared proxy too for a clean smoke (normally left running).
  docker compose -p lab-front-proxy -f "$OUT/proxy.compose.yml" down || true
}
trap cleanup EXIT

echo "== endpoints reachable over http AND https =="
CA="$OUT/caddy-local-ca.crt"
/tmp/lab trust --out "$OUT" >/dev/null 2>&1 || true  # export CA (no install)

fail=0
for host in $(awk '/reverse_proxy/{next} /^[^ \t{}][^ \t]*[ \t]+\{$/{sub(/[ \t]+\{$/,""); if ($1 ~ /\./) print $1}' "$OUT/Caddyfile"); do
  # http WITHOUT -L: assert the proxy's 308-to-https contract explicitly (amendment 8).
  # --connect-to (not --resolve): the front-proxy's host-published ports may
  # differ from the container-internal 80/443 the URLs still address.
  hc=$(timeout 20 curl -s -o /dev/null -w '%{http_code}' --connect-to "$host:80:127.0.0.1:$LAB_PROXY_HTTP_PORT" "http://$host/" || echo 000)
  # Cold Spryker bootstrap over the virtiofs code mount can exceed 20s while
  # earlier apps' post-response terminate work (broker flushes against the
  # not-yet-provisioned 1f broker) still holds threads — 60s absorbs the
  # heaviest cold app without weakening the verdict gate (000/404/502/503 still fail).
  sc=000
  for attempt in 1 2 3; do
    sc=$(timeout 60 curl -s -o /dev/null -w '%{http_code}' --cacert "$CA" --connect-to "$host:443:127.0.0.1:$LAB_PROXY_HTTPS_PORT" "https://$host/" || echo 000)
    case "$sc" in 000|502|503) ;; *) break ;; esac
    [ $attempt -lt 3 ] && sleep 3
  done
  echo "  $host  http=$hc  https=$sc"
  # http must 308 to https; https must traverse to the app: 200/30x/401/500 acceptable
  # pre-seed (the app answered). 000 (no route/conn refused) and 404 (the proxy
  # itself — routing broke) fail; 502/503 mean the upstream was unreachable —
  # neither proves traversal to the app, so a persistent one fails too.
  [ "$hc" = "308" ] || { echo "    FAIL: $host http=$hc, want 308 redirect to https"; fail=1; }
  case "$sc" in
    000) echo "    FAIL: $host unreachable over https"; fail=1 ;;
    404) echo "    FAIL: $host https=404 — proxy matched no route"; fail=1 ;;
    502|503) echo "    FAIL: $host https=$sc — proxy could not reach the app upstream (no traversal proven)"; fail=1 ;;
  esac
done

if [ "$fail" != "0" ]; then
  echo "SMOKE_FAIL: at least one endpoint unreachable" >&2
  docker ps --format '{{.Names}} {{.Status}}' | sed 's/^/    /' || true
  exit 1
fi
echo "SMOKE_OK: all endpoints reachable over http+https"
