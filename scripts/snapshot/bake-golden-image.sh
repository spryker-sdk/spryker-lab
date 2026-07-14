#!/usr/bin/env bash
# Bake a host-built golden set into an OCI image layer for the CI restore copy.
# LONG on multi-GB data — run foreground from the controller.
set -euo pipefail
GOLDEN_DIR="${GOLDEN_DIR:?set GOLDEN_DIR}"
IMAGE_REF="${IMAGE_REF:?set IMAGE_REF (e.g. ghcr.io/<org>/lab-golden:<version>-mariadb)}"

for s in db session key_value_store os; do
  [ -d "$GOLDEN_DIR/$s" ] || { echo "FAIL: missing $GOLDEN_DIR/$s" >&2; exit 1; }
done
[ -f "$GOLDEN_DIR/manifest.json" ] || { echo "FAIL: missing $GOLDEN_DIR/manifest.json" >&2; exit 1; }

build="$(mktemp -d)"
trap 'rm -rf "$build"' EXIT
# All COPY sources resolve against the build context ($GOLDEN_DIR); the manifest
# rides along so CI can format-lock-verify BEFORE restore.
cat > "$build/Dockerfile" <<'EOF'
FROM scratch
COPY db              /golden/db
COPY session         /golden/session
COPY key_value_store /golden/key_value_store
COPY os              /golden/os
COPY manifest.json   /golden/manifest.json
EOF

docker build -t "$IMAGE_REF" -f "$build/Dockerfile" "$GOLDEN_DIR"
# BAKE_PUSH=0 bakes the local tag only — the suite's golden-build workflow
# restore-validates the image FIRST and pushes it itself; an unvalidated
# golden must never reach the registry. Default (1) keeps push-on-bake for
# manual/host use.
if [ "${BAKE_PUSH:-1}" = 1 ]; then
  docker push "$IMAGE_REF"
fi
echo "BAKE_OK $IMAGE_REF"
