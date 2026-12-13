#!/usr/bin/env bash
set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
REPO_ROOT="$(cd "$SCRIPT_DIR/.." && pwd)"
DIST_DIR="${CRANE_MOCK_DIST:-$REPO_ROOT/../crane-mock/dist}"

if [[ ! -d "$DIST_DIR" ]]; then
    echo "error: crane-mock dist directory not found at: $DIST_DIR" >&2
    echo "Set CRANE_MOCK_DIST=/path/to/crane-mock/dist or build ../crane-mock first." >&2
    exit 1
fi

copy_artifact() {
    local src="$1"
    local dst="$2"
    if [[ ! -f "$src" ]]; then
        echo "error: missing artifact: $src" >&2
        exit 1
    fi
    mkdir -p "$(dirname "$dst")"
    cp -f "$src" "$dst"
    echo "synced: ${dst#$REPO_ROOT/}"
}

copy_artifact "$DIST_DIR/include/crane_mock.h" \
              "$REPO_ROOT/third_party/crane-mock/include/crane_mock.h"

for platform in macos-arm64 macos-x86_64 linux-x86_64 linux-aarch64; do
    copy_artifact "$DIST_DIR/native/$platform/libcrane_mock.a" \
                  "$REPO_ROOT/third_party/crane-mock/lib/$platform/libcrane_mock.a"
done

echo "Done syncing crane-mock header and native static libraries from $DIST_DIR."
