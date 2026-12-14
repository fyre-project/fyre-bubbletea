//go:build !fyre_devtools

package fyrebubbletea

import (
	"errors"
	"testing"

	"github.com/fyre-project/fyre-bubbletea/pkg/fyrebridge"
)

func TestDevToolsStrippedInDefaultReleaseBuild(t *testing.T) {
	_, eng := newParityEngine(t)

	_, err := eng.StartDevTools(fyrebridge.DevToolsOptions{
		Enabled:   true,
		Host:      "127.0.0.1",
		Port:      0,
		EnableMCP: true,
	})
	if !errors.Is(err, ErrDevToolsDisabled) {
		t.Fatalf("expected ErrDevToolsDisabled in default Release build, got %v", err)
	}
	if eng.DevTools.Running() {
		t.Fatalf("expected DevTools.Running() == false in Release build")
	}
	if eng.DevTools.Token() != "" {
		t.Fatalf("expected empty DevTools token in Release build")
	}
}
