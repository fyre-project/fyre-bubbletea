#!/usr/bin/env bash
set -euo pipefail

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$ROOT_DIR"

echo "==> Running go vet ./..."
go vet ./...

echo "==> Running go test -race ./..."
go test -race ./...

echo "==> Running GOEXPERIMENT=cgocheck2 go test ./..."
GOEXPERIMENT=cgocheck2 go test ./...

echo "==> Running Go benchmarks with latency budgets"
BENCH_OUT="$(go test -run='^$' -bench=. -benchmem -benchtime=300ms ./pkg/fyrebridge/... ./pkg/fyrebubbletea/...)"
echo "$BENCH_OUT"

check_budget() {
  local name="$1"
  local max_ns="$2"
  local line
  line="$(echo "$BENCH_OUT" | grep -E "^${name}(-[0-9]+)?[[:space:]]" || true)"
  if [[ -z "$line" ]]; then
    echo "ERROR: benchmark ${name} not found in output" >&2
    exit 1
  fi
  local ns
  ns="$(echo "$line" | awk '{for (i=1; i<=NF; i++) if ($i == "ns/op") {print $(i-1); exit}}')"
  if [[ -z "$ns" ]]; then
    echo "ERROR: could not parse ns/op for ${name} from: $line" >&2
    exit 1
  fi
  awk -v got="$ns" -v lim="$max_ns" -v name="$name" 'BEGIN {
    if (got + 0 > lim + 0) {
      printf("BUDGET EXCEEDED: %s took %.1f ns/op (budget: %d ns/op)\n", name, got, lim) > "/dev/stderr";
      exit 1;
    }
    printf("PASS budget: %-42s %10.1f ns/op <= %d ns/op\n", name, got, lim);
  }'
}

echo "==> Verifying latency budgets"
check_budget "BenchmarkStoreApplyCommit200Ops" 500000
check_budget "BenchmarkStyleCacheHit" 50000
check_budget "BenchmarkWireEncodeDecodeDialectManifest" 250000
check_budget "BenchmarkGeometrySnapshotFrameAndHitTest" 500000
check_budget "BenchmarkCanvasBrailleRender" 5000000
check_budget "BenchmarkRenderSessionFullScreen" 8000000

echo "==> All checks and benchmark budgets passed."
