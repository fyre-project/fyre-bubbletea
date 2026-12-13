package fyrebridge

import (
	"errors"
	"strings"
	"testing"
)

func TestCraneMockCGOBridgeVersionCloseAndPWACacheClear(t *testing.T) {
	if ver := craneMockVersion(); strings.TrimSpace(ver) == "" {
		t.Fatalf("expected non-empty crane_mock_version()")
	}

	host := NewLocalVMLMockHost()
	host.RegisterStylesheet("/s.vss", VSSMediaType, `Box { Padding(2); }`)
	host.RegisterStaticRoute("/page", `<vml><head><link rel="stylesheet" type="text/bubbletea+vss" href="/s.vss"/></head><body><Box id="b"><Text>Hi</Text></Box></body></vml>`)

	tabID, err := host.CreateTab("https://app.fyre.dev/page")
	if err != nil {
		t.Fatalf("CreateTab failed: %v", err)
	}

	// Online visit caches route + stylesheet; ClearPWACache must evict both.
	host.SetSimulatedOffline(true)
	if err := host.Navigate(tabID, "https://app.fyre.dev/page"); err != nil {
		t.Fatalf("expected cached offline hit before ClearPWACache: %v", err)
	}

	host.ClearPWACache()
	err = host.Navigate(tabID, "https://app.fyre.dev/page")
	var navErr *HostNavigationError
	if !errors.As(err, &navErr) || !navErr.IsOffline {
		t.Fatalf("expected offline cache miss after ClearPWACache, got %v", err)
	}

	// Explicit Close must be idempotent and leave post-Close calls safe.
	host.Close()
	host.Close()

	if snap := host.NodeSnapshot(tabID); snap != nil {
		t.Errorf("expected nil NodeSnapshot after Close, got %+v", snap)
	}
	if _, err := host.CreateTab(""); !errors.Is(err, ErrTabNotFound) {
		t.Errorf("expected ErrTabNotFound from CreateTab after Close, got %v", err)
	}
}
