#!/usr/bin/env bash
set -euo pipefail

# Synchronizes prebuilt libcrane_mock.a static libraries and crane_mock.h
# from crane-mock v0.3.0 dist/ into this repository after verifying SHA256SUMS.
#
# Usage:
#   ./scripts/sync-crane-mock.sh [path/to/crane-mock/dist]

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
REPO_ROOT="$(cd "$SCRIPT_DIR/.." && pwd)"

if [[ -n "${1:-}" ]]; then
  SRC_DIST="$1"
else
  SRC_DIST=""
  for candidate in \
    "$REPO_ROOT/../../crane-mock/dist" \
    "$REPO_ROOT/../../../crane-mock/dist" \
    "$REPO_ROOT/../crane-mock/dist"; do
    if [[ -d "$candidate" && -f "$candidate/include/crane_mock.h" ]]; then
      SRC_DIST="$(cd "$candidate" && pwd)"
      break
    fi
  done
  if [[ -z "$SRC_DIST" ]]; then
    echo "error: crane-mock dist directory not found (checked ../../crane-mock/dist, ../../../crane-mock/dist, ../crane-mock/dist)" >&2
    echo "Run 'zig build dist' in crane-mock or pass the dist path explicitly." >&2
    exit 1
  fi
fi

if [[ ! -f "$SRC_DIST/include/crane_mock.h" ]]; then
  echo "error: $SRC_DIST/include/crane_mock.h not found" >&2
  exit 1
fi

if [[ ! -f "$SRC_DIST/SHA256SUMS" ]]; then
  echo "error: $SRC_DIST/SHA256SUMS not found — refusing unverified sync" >&2
  exit 1
fi

echo "==> Verifying SHA256SUMS in $SRC_DIST"
if command -v shasum >/dev/null 2>&1; then
  (cd "$SRC_DIST" && shasum -a 256 -c SHA256SUMS)
elif command -v sha256sum >/dev/null 2>&1; then
  (cd "$SRC_DIST" && sha256sum -c SHA256SUMS)
else
  echo "error: neither shasum nor sha256sum is available to verify SHA256SUMS" >&2
  exit 1
fi

echo "==> Syncing crane_mock.h from $SRC_DIST"
mkdir -p "$REPO_ROOT/include" "$REPO_ROOT/native"
cp "$SRC_DIST/include/crane_mock.h" "$REPO_ROOT/include/crane_mock.h"
cp "$SRC_DIST/SHA256SUMS" "$REPO_ROOT/native/SHA256SUMS"

PLATFORMS=(
  "macos-arm64"
  "macos-x86_64"
  "linux-x86_64"
  "linux-aarch64"
  "windows-x86_64"
  "windows-aarch64"
)

for plat in "${PLATFORMS[@]}"; do
  src_lib="$SRC_DIST/native/$plat/libcrane_mock.a"
  dst_dir="$REPO_ROOT/native/$plat"
  if [[ ! -f "$src_lib" ]]; then
    echo "error: required native library missing: $src_lib" >&2
    exit 1
  fi
  mkdir -p "$dst_dir"
  cp "$src_lib" "$dst_dir/libcrane_mock.a"
  echo "    copied native/$plat/libcrane_mock.a ($(wc -c < "$src_lib" | tr -d ' ') bytes)"
done

echo "==> Sync complete (crane-mock v0.3.0 verified)."
