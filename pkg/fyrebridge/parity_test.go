package fyrebridge

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
)

func TestDialectManifestWireAndCraneMockCGO(t *testing.T) {
	host := NewLocalVMLMockHost()
	defer host.Close()

	manifest := DialectManifest{
		Dialect:      "bubbletea",
		ContentType:  VMLMediaType,
		VSSMediaType: VSSMediaType,
		Elements: []ElementDefinitionSpec{
			{
				TagName:                  "Button",
				ObservedAttributes:       []string{"id", "variant", "disabled"},
				FormAssociated:           false,
				ControlStateSchema:       ControlStateSchemaNone,
				DefaultARIARole:          "button",
				TemplateSlots:            []string{"default"},
				ContextSpecificModifiers: false,
				JSProperties:             []string{"disabled"},
				JSMethods:                []string{"click", "focus"},
				DispatchedEvents:         []string{"activate"},
			},
			{
				// PascalCase "Link" MUST be accepted (crane-mock 1179c88 exact lowercase envelope check).
				TagName:            "Link",
				ObservedAttributes: []string{"href"},
				ControlStateSchema: ControlStateSchemaNone,
				DefaultARIARole:    "link",
				DispatchedEvents:   []string{"activate"},
			},
			{
				TagName:            "Slider",
				ObservedAttributes: []string{"value", "min", "max", "step"},
				FormAssociated:     true,
				ControlStateSchema: ControlStateSchemaNumeric,
				DefaultARIARole:    "slider",
				DispatchedEvents:   []string{"input", "change"},
			},
		},
		Modifiers:       []string{"Bold", "Foreground", "Padding", "Border"},
		NativeFunctions: []string{"scrollToTop", "copySelection"},
		CapabilityIDs:   []string{"clipboard", "haptics", "notifications", "filepicker"},
	}

	// Verify wire round-trip framing (magic 0x46595201).
	rawWire := EncodeDialectManifest(manifest)
	if len(rawWire) < 4 {
		t.Fatalf("encoded DialectManifest too short: %d", len(rawWire))
	}
	decoded, err := DecodeDialectManifest(rawWire)
	if err != nil {
		t.Fatalf("DecodeDialectManifest failed: %v", err)
	}
	if decoded.Dialect != "bubbletea" || len(decoded.Elements) != 3 || decoded.Elements[1].TagName != "Link" {
		t.Fatalf("decoded DialectManifest mismatch: %+v", decoded)
	}

	// Register on crane-mock via cgo and query back via CRANE_QUERY_DIALECT_MANIFEST (14).
	if err := host.RegisterDialectManifest(manifest); err != nil {
		t.Fatalf("RegisterDialectManifest failed: %v", err)
	}
	queried, err := host.QueryDialectManifest()
	if err != nil {
		t.Fatalf("QueryDialectManifest failed: %v", err)
	}
	if queried.Dialect != "bubbletea" || len(queried.Elements) != 3 || len(queried.CapabilityIDs) != 4 {
		t.Fatalf("queried DialectManifest mismatch: %+v", queried)
	}

	// Verify WireToJSON(CRANE_WIRE_KIND_DIALECT_MANIFEST = 6).
	manifestJSON, err := host.QueryDialectManifestJSON()
	if err != nil {
		t.Fatalf("QueryDialectManifestJSON failed: %v", err)
	}
	if !strings.Contains(manifestJSON, `"bubbletea"`) || !strings.Contains(manifestJSON, `"Link"`) {
		t.Fatalf("unexpected manifest JSON: %s", manifestJSON)
	}

	// Verify reserved lowercase envelope tag ("link") is rejected by crane-mock!
	badManifest := manifest
	badManifest.Elements = []ElementDefinitionSpec{{TagName: "link"}}
	if err := host.RegisterDialectManifest(badManifest); err == nil {
		t.Fatalf("expected crane-mock to reject reserved lowercase envelope tag \"link\"")
	}
}

func TestCraneMockCapabilityAndNativeFunctionHooks(t *testing.T) {
	host := NewLocalVMLMockHost()
	defer host.Close()

	// Capability ID registry
	if err := host.RegisterCapabilityID("clipboard"); err != nil {
		t.Fatalf("RegisterCapabilityID: %v", err)
	}
	if err := host.RegisterCapabilityID("haptics"); err != nil {
		t.Fatalf("RegisterCapabilityID: %v", err)
	}
	ids, err := host.QueryCapabilityIDs()
	if err != nil {
		t.Fatalf("QueryCapabilityIDs: %v", err)
	}
	if len(ids) < 2 {
		t.Fatalf("expected >= 2 capability IDs, got %v", ids)
	}
	if err := host.UnregisterCapabilityID("haptics"); err != nil {
		t.Fatalf("UnregisterCapabilityID: %v", err)
	}

	// Capability invoke hook (via cgo.Handle trampoline)
	host.SetCapabilityHook(func(capID, method, payloadJSON string) string {
		if capID == "fail" {
			return `{"error":"capability rejected"}`
		}
		return fmt.Sprintf(`{"cap":%q,"method":%q,"payload":%s}`, capID, method, payloadJSON)
	})

	res, err := host.InvokeCapability("clipboard", "write", `{"text":"hello"}`)
	if err != nil {
		t.Fatalf("InvokeCapability failed: %v", err)
	}
	if !strings.Contains(res, `"clipboard"`) || !strings.Contains(res, `"hello"`) {
		t.Fatalf("unexpected capability result: %s", res)
	}
	// Unregistered capability ID is rejected by crane-mock directly.
	if _, err := host.InvokeCapability("unregistered", "boom", `{}`); err == nil {
		t.Fatalf("expected error for unregistered capability ID")
	}
	// Registered capability ID returns structured error JSON from hook.
	if err := host.RegisterCapabilityID("fail"); err != nil {
		t.Fatalf("RegisterCapabilityID(fail): %v", err)
	}
	failRes, err := host.InvokeCapability("fail", "boom", `{}`)
	if err != nil || !strings.Contains(failRes, `"error"`) {
		t.Fatalf("expected structured error JSON from capability hook, got %q (err=%v)", failRes, err)
	}

	// Replace hook (verifies previous cgo.Handle destroyed safely) and clear.
	host.SetCapabilityHook(func(capID, method, _ string) string {
		return `{"replaced":true}`
	})
	res2, err := host.InvokeCapability("clipboard", "read", `{}`)
	if err != nil || res2 != `{"replaced":true}` {
		t.Fatalf("replaced capability result = %q, err = %v", res2, err)
	}

	// Native function invoke hook (via cgo.Handle trampoline)
	tabID, err := host.CreateTab("")
	if err != nil {
		t.Fatalf("CreateTab: %v", err)
	}
	host.SetNativeFunctionHook(func(tid TabID, nid NodeID, fnName, argJSON string) string {
		if fnName == "badFn" {
			return `{"error":"unknown native fn"}`
		}
		return fmt.Sprintf(`{"tab":%d,"node":%d,"fn":%q,"arg":%s}`, tid, nid, fnName, argJSON)
	})

	fnRes, err := host.InvokeNativeFunction(tabID, 42, "measure", `{"unit":"cells"}`)
	if err != nil {
		t.Fatalf("InvokeNativeFunction failed: %v", err)
	}
	if !strings.Contains(fnRes, `"node":42`) || !strings.Contains(fnRes, `"measure"`) {
		t.Fatalf("unexpected native function result: %s", fnRes)
	}
	badFnRes, err := host.InvokeNativeFunction(tabID, 42, "badFn", `{}`)
	if err != nil || !strings.Contains(badFnRes, `"error"`) {
		t.Fatalf("expected structured error JSON from native function hook, got %q (err=%v)", badFnRes, err)
	}

	// Clear hooks cleanly before Close.
	host.SetCapabilityHook(nil)
	host.SetNativeFunctionHook(nil)
}

func TestCraneMockDevToolsAndHostLifecycleAPIs(t *testing.T) {
	host := NewLocalVMLMockHost()
	defer host.Close()

	// DevTools start / query / stop via crane-mock v0.2.0
	info, err := host.StartDevTools(DevToolsOptions{
		Enabled:   true,
		Host:      "127.0.0.1",
		Port:      9222,
		EnableMCP: true,
		MCPPort:   9223,
	})
	if err != nil {
		t.Fatalf("StartDevTools: %v", err)
	}
	if !info.Active || info.Port != 9222 || info.InspectorURL == "" {
		t.Fatalf("unexpected DevToolsInfo: %+v", info)
	}
	queriedInfo, err := host.QueryDevToolsInfo()
	if err != nil {
		t.Fatalf("QueryDevToolsInfo: %v", err)
	}
	if !queriedInfo.Active || queriedInfo.Port != 9222 {
		t.Fatalf("queried DevToolsInfo mismatch: %+v", queriedInfo)
	}
	host.StopDevTools()
	stoppedInfo, err := host.QueryDevToolsInfo()
	if err != nil {
		t.Fatalf("QueryDevToolsInfo after stop: %v", err)
	}
	if stoppedInfo.Active {
		t.Fatalf("expected DevTools inactive after StopDevTools, got %+v", stoppedInfo)
	}

	// Empty tab starts in ConnectionLaunch!
	tabID, err := host.CreateTab("")
	if err != nil {
		t.Fatalf("CreateTab: %v", err)
	}
	if st, ok := host.ConnectionStateFor(tabID); !ok || st.Kind != ConnectionLaunch {
		t.Fatalf("expected ConnectionLaunch for empty tab, got %+v (ok=%v)", st, ok)
	}

	// GoHistory(delta), RequestResync, SetPreferences, NotifyMemoryPressure, FlushStorage,
	// SetNetworkReachability, SetViewport, SetVisibility, SameDocumentReplace, LoadVMLWithHint
	for _, path := range []string{"/a", "/b", "/c"} {
		p := path
		host.RegisterRoute(p, func(_ ClientProfile) string {
			return fmt.Sprintf(`<!doctype bubbletea+vml><vml><head><title>%s</title></head><body><Text id="lbl">%s</Text></body></vml>`, p, p)
		})
	}
	_ = host.Navigate(tabID, "/a")
	_ = host.Navigate(tabID, "/b")
	_ = host.Navigate(tabID, "/c")

	if err := host.GoHistory(tabID, -2); err != nil {
		t.Fatalf("GoHistory(-2): %v", err)
	}
	if got := host.CurrentURL(tabID); got != "/a" {
		t.Fatalf("CurrentURL after GoHistory(-2) = %q, want /a", got)
	}
	if err := host.GoHistory(tabID, +2); err != nil {
		t.Fatalf("GoHistory(+2): %v", err)
	}
	if got := host.CurrentURL(tabID); got != "/c" {
		t.Fatalf("CurrentURL after GoHistory(+2) = %q, want /c", got)
	}

	// SameDocumentReplace
	var navEvents []NavigationEvent
	unsubNav := host.OnNavigation(func(ev NavigationEvent) {
		navEvents = append(navEvents, ev)
	})
	defer unsubNav()
	if err := host.SameDocumentReplace(tabID, "/c?filter=1", "Filtered C"); err != nil {
		t.Fatalf("SameDocumentReplace: %v", err)
	}
	if host.CurrentURL(tabID) != "/c?filter=1" {
		t.Fatalf("CurrentURL after SameDocumentReplace = %q", host.CurrentURL(tabID))
	}
	if len(navEvents) == 0 || navEvents[len(navEvents)-1].Kind != NavigationSameDocumentReplace {
		t.Fatalf("expected NavigationSameDocumentReplace event, got %+v", navEvents)
	}

	// Distinct PresentationSheet & PresentationFullScreenCover
	if err := host.LoadVMLWithHint(tabID, "/sheet", `<!doctype bubbletea+vml><vml><body><Text>Sheet</Text></body></vml>`, PresentationSheet); err != nil {
		t.Fatalf("LoadVMLWithHint(Sheet): %v", err)
	}
	if navEvents[len(navEvents)-1].PresentationHint != PresentationSheet {
		t.Fatalf("expected PresentationSheet, got %v", navEvents[len(navEvents)-1].PresentationHint)
	}
	if err := host.LoadVMLWithHint(tabID, "/cover", `<!doctype bubbletea+vml><vml><body><Text>Cover</Text></body></vml>`, PresentationFullScreenCover); err != nil {
		t.Fatalf("LoadVMLWithHint(FullScreenCover): %v", err)
	}
	if navEvents[len(navEvents)-1].PresentationHint != PresentationFullScreenCover {
		t.Fatalf("expected PresentationFullScreenCover, got %v", navEvents[len(navEvents)-1].PresentationHint)
	}

	// RequestResync, SetPreferences, NotifyMemoryPressure, FlushStorage, Reachability, Viewport, Visibility
	var commits []RenderCommit
	unsubCommit := host.OnCommit(func(c RenderCommit) {
		commits = append(commits, c)
	})
	defer unsubCommit()

	if err := host.RequestResync(tabID); err != nil {
		t.Fatalf("RequestResync: %v", err)
	}
	if len(commits) == 0 {
		t.Fatalf("expected RenderCommit from RequestResync")
	}

	if err := host.SetPreferences(UserPreferences{ColorScheme: ColorSchemeLight, ReducedMotion: true, HighContrast: true}); err != nil {
		t.Fatalf("SetPreferences: %v", err)
	}
	if err := host.SetNetworkReachability(ReachabilityState{IsConnected: true, IsConstrained: false, InterfaceKind: "wifi"}); err != nil {
		t.Fatalf("SetNetworkReachability: %v", err)
	}
	if err := host.SetViewport(tabID, ViewportMetrics{Width: 120, Height: 40, ScaleFactor: 1.0, RefreshRateHz: 60}); err != nil {
		t.Fatalf("SetViewport: %v", err)
	}
	if err := host.SetVisibility(tabID, true); err != nil {
		t.Fatalf("SetVisibility: %v", err)
	}
	if err := host.NotifyMemoryPressure(MemoryPressureWarning); err != nil {
		t.Fatalf("NotifyMemoryPressure: %v", err)
	}
	if err := host.FlushStorage(); err != nil {
		t.Fatalf("FlushStorage: %v", err)
	}

	summary, err := host.QuerySummary()
	if err != nil {
		t.Fatalf("QuerySummary: %v", err)
	}
	if summary.FlushStorageCount < 1 || summary.ResyncRequestCount < 1 || summary.RecordedMemory < 1 || summary.RecordedPrefs < 1 || summary.RecordedReach < 1 {
		t.Fatalf("unexpected QuerySummary telemetry: %+v", summary)
	}

	// Console event -> OnConsole callback
	var consoleEvents []ConsoleEvent
	unsubCon := host.OnConsole(func(ev ConsoleEvent) {
		consoleEvents = append(consoleEvents, ev)
	})
	defer unsubCon()
	host.EmitConsole(ConsoleWarning, "deprecating legacy style")
	if len(consoleEvents) != 1 || consoleEvents[0].Level != ConsoleWarning || consoleEvents[0].Message != "deprecating legacy style" {
		t.Fatalf("unexpected consoleEvents: %+v", consoleEvents)
	}

	// ScrollToOp & ScrollIntoViewOp round-trip through EmitOps
	commits = nil
	if _, err := host.EmitOps(tabID, []RenderOp{
		ScrollToOp{NodeID: 7, X: 0, Y: 12, Animated: true},
		ScrollIntoViewOp{NodeID: 9, Anchor: ScrollAnchorCenter, Animated: false},
	}); err != nil {
		t.Fatalf("EmitOps(ScrollTo/ScrollIntoView): %v", err)
	}
	foundScrollTo, foundIntoView := false, false
	for _, c := range commits {
		for _, op := range c.Ops {
			if st, ok := op.(ScrollToOp); ok && st.NodeID == 7 && st.Y == 12 {
				foundScrollTo = true
			}
			if sv, ok := op.(ScrollIntoViewOp); ok && sv.NodeID == 9 && sv.Anchor == ScrollAnchorCenter {
				foundIntoView = true
			}
		}
	}
	if !foundScrollTo || !foundIntoView {
		t.Fatalf("expected ScrollToOp (%v) and ScrollIntoViewOp (%v) in commits", foundScrollTo, foundIntoView)
	}

	// Unidirectional IMEEvent, EditControlEvent (with EditRevision), and CustomEvent round-trip
	var gotIME, gotEdit, gotCustom bool
	unsubIn := host.OnInput(func(_ TabID, ev InputEvent) {
		switch e := ev.(type) {
		case IMEEvent:
			if e.NodeID == 10 && e.Phase == IMEPhaseEnd && e.Text == "pasted" {
				gotIME = true
			}
		case EditControlEvent:
			if e.NodeID == 10 && e.State.Kind == ControlStateText && e.State.Text == "next" && e.EditRevision == 42 {
				gotEdit = true
			}
		case CustomEvent:
			if e.NodeID == 10 && e.Name == "dismiss" && e.Detail == `{"reason":"escape"}` {
				gotCustom = true
			}
		}
	})
	defer unsubIn()

	_ = host.DispatchInput(tabID, IMEEvent{NodeID: 10, Phase: IMEPhaseEnd, Text: "pasted"})
	_ = host.DispatchInput(tabID, EditControlEvent{NodeID: 10, State: TextControlState("next"), EditRevision: 42})
	_ = host.DispatchInput(tabID, CustomEvent{NodeID: 10, Name: "dismiss", Detail: `{"reason":"escape"}`})
	if !gotIME || !gotEdit || !gotCustom {
		t.Fatalf("expected IMEEvent (%v), EditControlEvent (%v), and CustomEvent (%v)", gotIME, gotEdit, gotCustom)
	}

	// Verify legacy tag 7 is rejected on wire decode
	if _, err := DecodeInputEventWire([]byte{7, 1, 0, 0, 0, 0, 0, 0, 0}); !errors.Is(err, ErrWireInvalidTag) {
		t.Fatalf("expected ErrWireInvalidTag for tag 7, got %v", err)
	}

	// Verify CRANE_EVENT_FONT_FACE (kind=7) with non-UTF-8 raw binary FontBytes
	var gotFont FontFacePayload
	unsubFont := host.OnFontFace(func(ff FontFacePayload) { gotFont = ff })
	defer unsubFont()
	srcURL := "https://cdn.fyre.dev/inter.ttf"
	rawBytes := []byte{0x00, 0x01, 0x00, 0x00, 0xff, 0xfe, 0x80, 0xc0}
	host.EmitFontFace(FontFacePayload{
		NodeID:    77,
		Family:    "Inter",
		Weight:    600,
		Style:     FontStyleNormal,
		Display:   FontDisplaySwap,
		SrcURL:    &srcURL,
		FontBytes: rawBytes,
	})
	if gotFont.NodeID != 77 || gotFont.Family != "Inter" || len(gotFont.FontBytes) != len(rawBytes) {
		t.Fatalf("unexpected FontFacePayload: %+v", gotFont)
	}

	// Verify SetCSSEnv physical TRBL wire round-trip
	env := CSSEnv{SafeAreaTop: 47, SafeAreaRight: 12, SafeAreaBottom: 34, SafeAreaLeft: 16, KeyboardHeight: 291.5}
	if err := host.SetCSSEnv(tabID, env); err != nil {
		t.Fatalf("SetCSSEnv: %v", err)
	}
	decodedEnv, err := DecodeCSSEnvWire(EncodeCSSEnvWire(env))
	if err != nil || decodedEnv != env {
		t.Fatalf("CSSEnv round-trip mismatch: got %+v err=%v", decodedEnv, err)
	}
}

func TestGeometrySnapshotAll14CGOFunctions(t *testing.T) {
	g := NewGeometrySnapshot()
	defer g.Close()

	// UpdateViewport / Viewport
	g.UpdateViewport(ViewportMetrics{Width: 120, Height: 36, ScaleFactor: 1.0, RefreshRateHz: 60})
	vp := g.Viewport()
	if vp.Width != 120 || vp.Height != 36 || vp.RefreshRateHz != 60 {
		t.Fatalf("unexpected viewport: %+v", vp)
	}

	// UpdateNode, UpdateScroll, LayoutBox, IsRendered, Scroll, RenderedText, TrackedCount
	bgText := "Background Container"
	bgScroll := ScrollMetrics{
		OffsetX: 0, OffsetY: 4,
		ContentWidth: 40, ContentHeight: 80,
		ViewportWidth: 40, ViewportHeight: 10,
	}
	g.UpdateNode(10, Rect{X: 2, Y: 2, Width: 40, Height: 10}, true, 0, &bgScroll, &bgText)

	btnText := "Top Button"
	g.UpdateNode(20, Rect{X: 10, Y: 4, Width: 12, Height: 3}, true, 5, nil, &btnText)

	if count := g.TrackedCount(); count != 2 {
		t.Fatalf("TrackedCount() = %d, want 2", count)
	}
	if !g.IsRendered(10) || !g.IsRendered(20) {
		t.Fatalf("expected nodes 10 and 20 IsRendered == true")
	}

	r10, ok := g.LayoutBox(10)
	if !ok || r10.Width != 40 || r10.Height != 10 {
		t.Fatalf("LayoutBox(10) = %+v, ok=%v", r10, ok)
	}
	sm10, ok := g.Scroll(10)
	if !ok || sm10.OffsetY != 4 || sm10.ContentHeight != 80 {
		t.Fatalf("Scroll(10) = %+v, ok=%v", sm10, ok)
	}

	// UpdateScroll independently
	g.UpdateScroll(10, ScrollMetrics{
		OffsetX: 0, OffsetY: 12,
		ContentWidth: 40, ContentHeight: 80,
		ViewportWidth: 40, ViewportHeight: 10,
	})
	if smUpdated, ok := g.Scroll(10); !ok || smUpdated.OffsetY != 12 {
		t.Fatalf("Scroll(10) after UpdateScroll = %+v, ok=%v", smUpdated, ok)
	}

	txt20, ok := g.RenderedText(20)
	if !ok || txt20 != "Top Button" {
		t.Fatalf("RenderedText(20) = %q, ok=%v", txt20, ok)
	}

	// HitTest (higher z-order node 20 wins over node 10 at (12, 5))
	hitID, hitOK := g.HitTest(12, 5)
	if !hitOK || hitID != 20 {
		t.Fatalf("HitTest(12, 5) = (%d, %v), want (20, true)", hitID, hitOK)
	}
	hitBG, hitBGOK := g.HitTest(3, 3)
	if !hitBGOK || hitBG != 10 {
		t.Fatalf("HitTest(3, 3) = (%d, %v), want (10, true)", hitBG, hitBGOK)
	}

	// RemoveNode
	g.RemoveNode(20)
	if g.TrackedCount() != 1 {
		t.Fatalf("TrackedCount after RemoveNode(20) = %d, want 1", g.TrackedCount())
	}

	// Reset + idempotent Close
	g.Reset()
	if g.TrackedCount() != 0 {
		t.Fatalf("expected TrackedCount == 0 after Reset, got %d", g.TrackedCount())
	}
	if _, ok := g.LayoutBox(10); ok {
		t.Fatalf("expected LayoutBox(10) absent after Reset")
	}
	g.Close()
	g.Close() // must not panic or double-free
}

func TestDiagnosticSinkDedupeRingAndStderr(t *testing.T) {
	var buf bytes.Buffer
	sink := NewDiagnosticSinkWithCapacity(4, &buf, true)

	d1 := Diagnostic{Severity: DiagnosticWarning, Code: DiagTagCasing, Message: "use <Button>", NodeID: 1}
	if !sink.Emit(d1) {
		t.Fatalf("expected first record accepted")
	}
	if sink.Emit(d1) {
		t.Fatalf("expected duplicate record deduplicated")
	}
	if !strings.Contains(buf.String(), DiagTagCasing) {
		t.Fatalf("expected stderr sink output, got %q", buf.String())
	}

	// Fill capacity (4) and evict d1, then d1 can be recorded again!
	for i := 2; i <= 5; i++ {
		sink.Emit(Diagnostic{Severity: DiagnosticWarning, Code: DiagAttrSanitized, Message: fmt.Sprintf("m%d", i), NodeID: NodeID(i)})
	}
	if !sink.Emit(d1) {
		t.Fatalf("expected d1 accepted again after FIFO ring eviction")
	}
	if sink.Count() != 4 {
		t.Fatalf("sink.Count() = %d, want 4", sink.Count())
	}
}

func TestColorFGBGFallbackAndHighContrastProfile(t *testing.T) {
	t.Setenv("COLORFGBG", "0;15")
	t.Setenv("FYRE_COLOR_SCHEME", "")
	p := DetectClientProfile()
	if p.ColorScheme != ColorSchemeLight {
		t.Fatalf("COLORFGBG=0;15 -> ColorScheme=%q, want light", p.ColorScheme)
	}

	t.Setenv("COLORFGBG", "15;0")
	p2 := DetectClientProfile()
	if p2.ColorScheme != ColorSchemeDark {
		t.Fatalf("COLORFGBG=15;0 -> ColorScheme=%q, want dark", p2.ColorScheme)
	}

	p2.HighContrast = true
	p2.KeyboardEnhancements = 5
	hdr := p2.AcceptHeader()
	parsed, ok := ParseAcceptHeader(hdr)
	if !ok {
		t.Fatalf("ParseAcceptHeader(%q) returned false", hdr)
	}
	if !parsed.HighContrast || parsed.KeyboardEnhancements != 5 {
		t.Fatalf("parsed HighContrast=%v KeyboardEnhancements=%d", parsed.HighContrast, parsed.KeyboardEnhancements)
	}
}

func BenchmarkWireEncodeDecodeDialectManifest(b *testing.B) {
	manifest := DialectManifest{
		Dialect:         "bubbletea",
		ContentType:     VMLMediaType,
		VSSMediaType:    VSSMediaType,
		Modifiers:       []string{"Bold", "Italic", "Foreground", "Background", "Padding", "Border"},
		NativeFunctions: []string{"scrollToTop", "copy"},
		CapabilityIDs:   []string{"clipboard", "haptics", "notifications", "filepicker"},
	}
	for i := 0; i < 40; i++ {
		manifest.Elements = append(manifest.Elements, ElementDefinitionSpec{
			TagName:            fmt.Sprintf("Elem%d", i),
			ObservedAttributes: []string{"id", "class", "style", "value"},
			DefaultARIARole:    "generic",
		})
	}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		raw := EncodeDialectManifest(manifest)
		if _, err := DecodeDialectManifest(raw); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkGeometrySnapshotFrameAndHitTest(b *testing.B) {
	g := NewGeometrySnapshot()
	defer g.Close()
	g.UpdateViewport(ViewportMetrics{Width: 120, Height: 36, ScaleFactor: 1, RefreshRateHz: 60})

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		g.Reset()
		for n := NodeID(1); n <= 50; n++ {
			g.UpdateNode(n, Rect{X: float64((n % 10) * 10), Y: float64((n / 10) * 4), Width: 9, Height: 3}, true, int64(n), nil, nil)
		}
		_, _ = g.HitTest(25, 9)
	}
}

// Keep json import validated for future diagnostics assertions.
var _ = json.Valid
