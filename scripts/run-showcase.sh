#!/usr/bin/env bash
set -euo pipefail

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$ROOT_DIR"

BIN_PATH="$ROOT_DIR/bin/fyre-bubbletea"

usage() {
  cat <<EOF
Usage: $(basename "$0") <command> [args...]

Commands:
  test                         Run go vet and full go test -race ./...
  build                        Build ./cmd/fyre-bubbletea to ./bin/fyre-bubbletea
  run [--route /path] [...]    Launch the interactive 16-screen Bubble Tea v2 showcase
  dump [--route /path] [...]   Render a deterministic headless frame to stdout
                               (supports --cols, --rows, --ansi, --target desktop|narrow|ssh|mono|light)
EOF
}

cmd="${1:-run}"
if [[ $# -gt 0 ]]; then
  shift
fi

case "$cmd" in
  test)
    go vet ./...
    go test -race -v ./...
    ;;
  build)
    mkdir -p "$(dirname "$BIN_PATH")"
    go build -o "$BIN_PATH" ./cmd/fyre-bubbletea
    echo "Built $BIN_PATH"
    ;;
  run)
    exec go run ./cmd/fyre-bubbletea "$@"
    ;;
  dump)
    exec go run ./cmd/fyre-bubbletea --dump "$@"
    ;;
  -h|--help|help)
    usage
    ;;
  *)
    echo "Unknown command: $cmd" >&2
    usage >&2
    exit 1
    ;;
esac
