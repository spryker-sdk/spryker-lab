#!/usr/bin/env bash
# CI golden restore from a baked image layer. HONESTY NOTE (amendment 1): this is
# a full copy out of a local layer — not CoW (ext4 has no reflink, and running
# datastores directly off the layer risks file-granular overlayfs copy-up on
# multi-GB ibd files). The control is the time budget, not a CoW claim.
set -euo pipefail
IMAGE_REF="${IMAGE_REF:?set IMAGE_REF}"
DATA_DIR="${DATA_DIR:?set DATA_DIR}"
LAB_RESTORE_BUDGET_SECONDS="${LAB_RESTORE_BUDGET_SECONDS:-120}"

if [ "$(uname)" = "Linux" ]; then
  sudo -n sysctl -w vm.max_map_count=262144 || echo "WARN: could not raise vm.max_map_count" >&2
fi

# Pull only when the ref isn't already in the local daemon: the suite's
# golden-build workflow restores from the JUST-BAKED local image to validate
# it BEFORE pushing — an unvalidated golden must never reach the registry.
# (The pull sits outside the t0..t1 restore budget either way.)
if ! docker image inspect "$IMAGE_REF" >/dev/null 2>&1; then
  docker pull "$IMAGE_REF"
fi
cid="$(docker create "$IMAGE_REF")"
trap 'docker rm -f "$cid" >/dev/null 2>&1 || true' EXIT
mkdir -p "$DATA_DIR"
t0=$(date +%s)
for s in db session key_value_store os; do
  rm -rf "${DATA_DIR:?}/$s"
  docker cp "$cid:/golden/$s" "$DATA_DIR/$s"
  [ -d "$DATA_DIR/$s" ] || { echo "FAIL: restore missing $s" >&2; exit 1; }
done
docker cp "$cid:/golden/manifest.json" "$DATA_DIR/manifest.json"
t1=$(date +%s)
RESTORE_SECONDS=$((t1 - t0))
echo "RESTORE_SECONDS=$RESTORE_SECONDS" > "$DATA_DIR/restore-metrics.env"
if [ "$RESTORE_SECONDS" -gt "$LAB_RESTORE_BUDGET_SECONDS" ]; then
  echo "FAIL: restore took ${RESTORE_SECONDS}s > budget ${LAB_RESTORE_BUDGET_SECONDS}s" >&2
  exit 1
fi
echo "CI_RESTORE_OK ${RESTORE_SECONDS}s"
