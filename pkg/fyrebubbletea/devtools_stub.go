//go:build !fyre_devtools

package fyrebubbletea

import (
	"errors"

	"github.com/fyre-project/fyre-bubbletea/pkg/fyrebridge"
)

// ErrDevToolsDisabled is returned in default Release builds compiled without `-tags fyre_devtools`.
var ErrDevToolsDisabled = errors.New("fyre_devtools: DevTools server is disabled in release builds (rebuild with -tags fyre_devtools)")

// RenderHighlightOverlay is a zero-overhead no-op in default Release builds.
func RenderHighlightOverlay(
	renderedFrame string,
	_ *fyrebridge.GeometrySnapshot,
	_ *Store,
	_ fyrebridge.NodeID,
	_, _ int,
	_ themePalette,
) string {
	return renderedFrame
}

// DevToolsServer is a compile-time stub in default Release builds; no HTTP
// listener, JSON-RPC handler, or inspector endpoints are linked into the binary.
type DevToolsServer struct{}

// NewDevToolsServer returns a disabled DevToolsServer stub.
func NewDevToolsServer(_ *Engine) *DevToolsServer {
	return &DevToolsServer{}
}

// Start always refuses to launch DevTools in Release builds.
func (*DevToolsServer) Start(_ fyrebridge.DevToolsOptions) (fyrebridge.DevToolsInfo, error) {
	return fyrebridge.DevToolsInfo{}, ErrDevToolsDisabled
}

// Stop is a no-op in Release builds.
func (*DevToolsServer) Stop() {}

func (*DevToolsServer) detach() {}

// Token returns an empty string in Release builds.
func (*DevToolsServer) Token() string { return "" }

// Info returns an inactive DevToolsInfo in Release builds.
func (*DevToolsServer) Info() fyrebridge.DevToolsInfo { return fyrebridge.DevToolsInfo{} }

// Running always returns false in Release builds.
func (*DevToolsServer) Running() bool { return false }
