#!/usr/bin/env bash
set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
REPO_ROOT="$(cd "$SCRIPT_DIR/.." && pwd)"

if [[ -z "${FYRE_TCK_DIR:-}" ]]; then
  if [[ -d "$REPO_ROOT/../fyre-tck/fixtures" ]]; then
    FYRE_TCK_DIR="$(cd "$REPO_ROOT/../fyre-tck" && pwd)"
  else
    echo "error: FYRE_TCK_DIR is not set and ../fyre-tck was not found" >&2
    exit 1
  fi
fi

export FYRE_TCK_DIR
echo "==> Running fyre-bubbletea TCK conformance adapter against $FYRE_TCK_DIR"
cd "$REPO_ROOT"
go test -race -count=1 -v -run '^TestTCK' ./pkg/fyrebubbletea/...
