#!/usr/bin/env bash
# CoW-clone a golden set into the stack's data dirs BEFORE boot. Host (APFS) path
# only — CI restores from a baked image layer (budget-gated full copy), NOT from here.
set -euo pipefail

GOLDEN_DIR="${GOLDEN_DIR:?set GOLDEN_DIR (a versioned golden set)}"
DATA_DIR="${DATA_DIR:?set DATA_DIR (where the stack binds its data volumes)}"
COW="$(cd "$(dirname "$0")" && pwd)/cow-copy.sh"

if [ "$(uname)" != "Darwin" ]; then
  echo "seed-restore.sh: non-macOS host — host reflink is unreliable (ext4 has none)." >&2
  echo "Use the baked golden image-layer restore for CI, not this host clone." >&2
  exit 3
fi

for store in db session key_value_store os; do
  src="$GOLDEN_DIR/$store"
  dst="$DATA_DIR/$store"
  [ -d "$src" ] || { echo "FAIL: golden store missing: $src" >&2; exit 1; }
  rm -rf "$dst"
  verdict=$("$COW" "$src" "$dst")
  echo "  restored $store ($verdict)"
  case "$verdict" in
    COW=apfs-clonefile*|apfs-clonefile*|COW=reflink*|reflink*) : ;;
    *) echo "FAIL: $store restore was a full copy, not CoW ($verdict) — refusing a silent slow restore" >&2; exit 1 ;;
  esac
done
echo "SEED_RESTORE_OK"
