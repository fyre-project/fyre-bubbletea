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

func TestCgoExportCallbacksRecoverPanicsSafely(t *testing.T) {
	before := CgoRecoveredPanicCount()

	host := NewLocalVMLMockHost()
	defer host.Close()

	// 1. Panicking capability hook (`goCraneInvokeCapability`) must recover and return JSON error.
	if err := host.RegisterCapabilityID("panic-cap"); err != nil {
		t.Fatalf("RegisterCapabilityID: %v", err)
	}
	host.SetCapabilityHook(func(capID, method, payloadJSON string) string {
		panic("boom in capability hook")
	})
	capRes, err := host.InvokeCapability("panic-cap", "run", `{}`)
	if err != nil {
		t.Fatalf("expected recovered JSON error instead of transport failure, got err=%v", err)
	}
	if !strings.Contains(capRes, "FYRE-BRIDGE-PANIC") {
		t.Fatalf("expected FYRE-BRIDGE-PANIC JSON payload, got %q", capRes)
	}

	// 2. Panicking native function hook (`goCraneInvokeNativeFunction`) must recover and return JSON error.
	tabID, err := host.CreateTab("")
	if err != nil {
		t.Fatalf("CreateTab: %v", err)
	}
	host.SetNativeFunctionHook(func(tid TabID, nid NodeID, fnName, argJSON string) string {
		panic("boom in native function hook")
	})
	fnRes, err := host.InvokeNativeFunction(tabID, 1, "explode", `{}`)
	if err != nil {
		t.Fatalf("expected recovered JSON error for native fn, got err=%v", err)
	}
	if !strings.Contains(fnRes, "FYRE-BRIDGE-PANIC") {
		t.Fatalf("expected FYRE-BRIDGE-PANIC JSON payload from native fn, got %q", fnRes)
	}

	// 3. Panicking dynamic route callback (`goCraneDynamicRoute`) must recover cleanly.
	host.RegisterRoute("/panic-route", func(_ ClientProfile) string {
		panic("boom in dynamic route")
	})
	_ = host.Navigate(tabID, "/panic-route")

	// 4. Panicking @supports probe (`goCraneSupportsProbe`) must recover cleanly and return false.
	caps := NewDialectCapabilities(Dialect, []string{"Box"}, []string{"Border"}, func(stmt string) bool {
		panic("boom in supports probe")
	})
	if err := host.SetDialectCapabilities(caps); err != nil {
		t.Fatalf("SetDialectCapabilities: %v", err)
	}
	host.RegisterStaticRoute("/probe", `<!doctype bubbletea+vml><vml><head><style type="text/bubbletea+vss">@supports (Border("rounded")) { Box { Bold(true); } }</style></head><body><Box id="b"/></body></vml>`)
	if err := host.Navigate(tabID, "/probe"); err != nil {
		t.Fatalf("Navigate(/probe) failed after recovered probe panic: %v", err)
	}

	// 5. Directly verify remaining 4 //export callbacks (`goCraneOnEvent`, `goCraneOnInput`,
	// `goCraneOnDialog`, `goCraneDestroyHandle`) recover panics even on invalid handles.
	const invalidHandle = 0x7fffffff
	goCraneOnEvent(invalidHandle, 0, 0, nil, 0)
	goCraneOnInput(invalidHandle, 0, nil, 0)
	goCraneOnDialog(invalidHandle, 0, nil, 0)
	goCraneDestroyHandle(invalidHandle)

	after := CgoRecoveredPanicCount()
	if after < before+8 {
		t.Fatalf("expected >= 8 recovered cgo panics, got delta=%d (before=%d after=%d)", after-before, before, after)
	}

	// Clean up hooks before Close.
	host.SetCapabilityHook(nil)
	host.SetNativeFunctionHook(nil)
}

func TestCgoConcurrentCloseAndCallbackNoDeadlock(t *testing.T) {
	if ver := CraneMockVersion(); ver != "0.3.0" {
		t.Fatalf("expected crane-mock version 0.3.0, got %q", ver)
	}

	for iter := 0; iter < 15; iter++ {
		host := NewLocalVMLMockHost()
		host.RegisterRoute("/dyn", func(_ ClientProfile) string {
			return `<!doctype bubbletea+vml><vml><body><Text id="t">ok</Text></body></vml>`
		})
		tabID, err := host.CreateTab("/dyn")
		if err != nil {
			t.Fatalf("iter %d CreateTab: %v", iter, err)
		}
		_ = host.RegisterCapabilityID("fyre.clipboard")
		host.SetCapabilityHook(func(capID, method, payloadJSON string) string {
			// Re-entrant call into host while inside a Zig capability callback MUST NOT deadlock!
			_ = host.NodeSnapshot(tabID)
			return `{"text":"ok"}`
		})

		done := make(chan struct{})
		go func() {
			defer close(done)
			for i := 0; i < 10; i++ {
				_, _ = host.InvokeCapability("fyre.clipboard", "read", `{}`)
				_ = host.Navigate(tabID, "/dyn")
			}
		}()

		// Concurrently close while callbacks and navigations are active.
		host.Close()
		<-done
	}
}
