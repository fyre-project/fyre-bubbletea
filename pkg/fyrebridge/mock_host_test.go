package fyrebridge

import (
	"errors"
	"reflect"
	"sync"
	"testing"
)

func TestLifecycleTemplateStoreFourTierCascadeAndDiskPersistence(t *testing.T) {
	cacheDir := t.TempDir()
	origin := "https://app.fyre.dev:443/dashboard"

	store := NewLifecycleTemplateStore(cacheDir)

	// Tier 4: Built-in default.
	t4 := store.Resolve(LifecycleDisconnected, origin)
	if t4 == nil || t4.Tier != LifecycleTierBuiltIn {
		t.Fatalf("expected Tier 4 Built-In default, got %+v", t4)
	}

	// Tier 3: App-Bundled overrides Built-in.
	err := store.RegisterBundledVML(`<vml><head><template name="disconnected" presentation="overlay"><Box id="bundled"><Text>Bundled Offline</Text></Box></template></head></vml>`)
	if err != nil {
		t.Fatalf("RegisterBundledVML failed: %v", err)
	}
	t3 := store.Resolve(LifecycleDisconnected, origin)
	if t3 == nil || t3.Tier != LifecycleTierBundled || t3.Subtree.TextContent() != "Bundled Offline" {
		t.Fatalf("expected Tier 3 Bundled, got %+v", t3)
	}

	// Tier 1 + Tier 2: Ingest live <head> (writes both Live and Persisted disk cache).
	doc, err := ParseVML(`<vml><head><template name="disconnected" presentation="replace"><Box id="live"><Text>Live Offline</Text></Box></template></head><body/></vml>`)
	if err != nil {
		t.Fatalf("ParseVML failed: %v", err)
	}
	store.IngestHead(origin, doc.Head)

	// Ingesting a subsequent page with NO templates must NEVER wipe cached origin templates!
	docEmpty, _ := ParseVML(`<vml><head><title>Page 2</title></head><body/></vml>`)
	store.IngestHead(origin, docEmpty.Head)

	t1 := store.Resolve(LifecycleDisconnected, "https://app.fyre.dev/settings")
	if t1 == nil || t1.Tier != LifecycleTierLive || t1.Subtree.TextContent() != "Live Offline" || t1.Presentation != LifecyclePresentationReplace {
		t.Fatalf("expected Tier 1 Live, got %+v", t1)
	}

	// Simulate cold-start app restart: new store pointing at same cacheDir (no Live templates in memory).
	coldStore := NewLifecycleTemplateStore(cacheDir)
	_ = coldStore.RegisterBundledVML(`<vml><head><template name="disconnected"><Box><Text>Bundled</Text></Box></template></head></vml>`)
	t2 := coldStore.Resolve(LifecycleDisconnected, "https://app.fyre.dev/other")
	if t2 == nil || t2.Tier != LifecycleTierPersisted || t2.Subtree.TextContent() != "Live Offline" {
		t.Fatalf("expected Tier 2 Persisted from disk cache after restart, got %+v", t2)
	}

	// Clearing Persisted falls back to Tier 3 Bundled.
	coldStore.ClearPersisted(origin)
	t3Again := coldStore.Resolve(LifecycleDisconnected, origin)
	if t3Again == nil || t3Again.Tier != LifecycleTierBundled {
		t.Fatalf("expected fallback to Tier 3 Bundled, got %+v", t3Again)
	}
}

func TestMockHostOfflinePWACacheHitMissAndHTTP503And404(t *testing.T) {
	host := NewLocalVMLMockHost()
	host.RegisterStylesheet("/app.vss", VSSMediaType, `Box { Padding(1); }`)
	host.RegisterRoute("/home", func(p ClientProfile) string {
		return `<vml><head><title>Home</title><link rel="stylesheet" type="text/bubbletea+vss" href="/app.vss"/></head><body><Box id="home"><Text>Online Home</Text></Box></body></vml>`
	})
	host.RegisterRoute("/cached-explicit", func(p ClientProfile) string {
		return `<Box id="exp"><Text>Explicitly Pre-Cached</Text></Box>`
	})
	host.MarkCachedRoute("/cached-explicit")
	host.RegisterFailingRoute("/down", 503, "Service Unavailable")

	var navEvents []NavigationEvent
	var connStates []ConnectionState
	host.OnNavigation(func(ev NavigationEvent) { navEvents = append(navEvents, ev) })
	host.OnConnectionState(func(_ TabID, st ConnectionState) { connStates = append(connStates, st) })

	// 1. Online visit to /home automatically caches both route VML and /app.vss!
	tabID, err := host.CreateTab("https://demo.fyre.dev/home")
	if err != nil {
		t.Fatalf("CreateTab(/home) failed: %v", err)
	}
	if hdr := host.LastAcceptHeader(tabID); hdr == "" {
		t.Errorf("expected recorded AcceptHeader on route fetch")
	}

	// 2. HTTP 503 simulation.
	err = host.Navigate(tabID, "https://demo.fyre.dev/down")
	var navErr *HostNavigationError
	if !errors.As(err, &navErr) || navErr.StatusCode != 503 {
		t.Fatalf("expected HTTP 503 HostNavigationError, got %v", err)
	}
	st, _ := host.ConnectionStateFor(tabID)
	if st.Kind != ConnectionError || st.StatusCode != 503 {
		t.Fatalf("expected ConnectionError(503), got %+v", st)
	}
	if kind, ok := st.LifecycleTemplateKind(); !ok || kind != LifecycleError {
		t.Errorf("expected LifecycleError for 503, got (%q, %v)", kind, ok)
	}

	// 3. HTTP 404 simulation for unregistered route.
	err = host.Navigate(tabID, "https://demo.fyre.dev/missing")
	if !errors.As(err, &navErr) || navErr.StatusCode != 404 {
		t.Fatalf("expected HTTP 404 HostNavigationError, got %v", err)
	}
	st, _ = host.ConnectionStateFor(tabID)
	if kind, ok := st.LifecycleTemplateKind(); !ok || kind != LifecycleNotFound {
		t.Errorf("expected LifecycleNotFound for 404, got (%q, %v)", kind, ok)
	}

	// 4. Go offline: automatic cache-on-fetch hit for /home (with cached stylesheet!) + MarkCachedRoute hit + miss!
	host.SetSimulatedOffline(true)
	if err := host.Navigate(tabID, "https://demo.fyre.dev/home"); err != nil {
		t.Fatalf("offline PWA cache hit for /home failed: %v", err)
	}
	snap := host.NodeSnapshot(tabID)
	homeBox := snap.FindByAttrID("home")
	if homeBox == nil || !reflect.DeepEqual(homeBox.ResolvedStyles, []string{"Padding(1)"}) {
		t.Errorf("expected cached stylesheet applied offline on /home, got %+v", homeBox)
	}

	if err := host.Navigate(tabID, "https://demo.fyre.dev/cached-explicit"); err != nil {
		t.Fatalf("offline MarkCachedRoute hit failed: %v", err)
	}
	if host.NodeSnapshot(tabID).FindByAttrID("exp") == nil {
		t.Errorf("expected #exp from explicitly cached route")
	}

	// Offline cache miss.
	err = host.Navigate(tabID, "https://demo.fyre.dev/never-visited")
	if !errors.As(err, &navErr) || !navErr.IsOffline {
		t.Fatalf("expected offline HostNavigationError on cache miss, got %v", err)
	}
	st, _ = host.ConnectionStateFor(tabID)
	if st.Kind != ConnectionDisconnected || !st.IsOffline {
		t.Fatalf("expected ConnectionDisconnected(offline), got %+v", st)
	}
	if len(navEvents) == 0 || len(connStates) == 0 {
		t.Errorf("expected navigation and connection listeners to fire")
	}
}

func TestMockHostHistoryStackPushBackForwardReloadAndPopToRoot(t *testing.T) {
	host := NewLocalVMLMockHost()
	hits := 0
	host.RegisterRoute("/a", func(ClientProfile) string { return `<Box id="a"/>` })
	host.RegisterRoute("/b", func(ClientProfile) string {
		hits++
		if hits == 1 {
			return `<Box id="b1"/>`
		}
		return `<Box id="b2"/>`
	})
	host.RegisterRoute("/c", func(ClientProfile) string { return `<Box id="c"/>` })

	tabID, err := host.CreateTab("/a")
	if err != nil {
		t.Fatalf("CreateTab failed: %v", err)
	}
	if err := host.Navigate(tabID, "/b"); err != nil {
		t.Fatalf("Navigate(/b) failed: %v", err)
	}
	if err := host.Navigate(tabID, "/c"); err != nil {
		t.Fatalf("Navigate(/c) failed: %v", err)
	}
	if !host.CanGoBack(tabID) || host.CanGoForward(tabID) || host.HistoryLength(tabID) != 3 {
		t.Fatalf("unexpected history state after 3 pushes: back=%v fwd=%v len=%d", host.CanGoBack(tabID), host.CanGoForward(tabID), host.HistoryLength(tabID))
	}

	if err := host.GoBack(tabID); err != nil {
		t.Fatalf("GoBack failed: %v", err)
	}
	if host.CurrentURL(tabID) != "/b" || !host.CanGoBack(tabID) || !host.CanGoForward(tabID) {
		t.Fatalf("unexpected state after GoBack: url=%q back=%v fwd=%v", host.CurrentURL(tabID), host.CanGoBack(tabID), host.CanGoForward(tabID))
	}

	// Reload updates /b in place without adding a history entry.
	if err := host.Reload(tabID); err != nil {
		t.Fatalf("Reload failed: %v", err)
	}
	if host.NodeSnapshot(tabID).FindByAttrID("b2") == nil || host.HistoryLength(tabID) != 3 {
		t.Fatalf("Reload did not refresh /b in place")
	}

	if err := host.GoForward(tabID); err != nil {
		t.Fatalf("GoForward failed: %v", err)
	}
	if host.CurrentURL(tabID) != "/c" {
		t.Fatalf("expected /c after GoForward, got %q", host.CurrentURL(tabID))
	}

	// PopToRoot returns to /a and truncates stack to length 1.
	if err := host.PopToRoot(tabID); err != nil {
		t.Fatalf("PopToRoot failed: %v", err)
	}
	if host.CurrentURL(tabID) != "/a" || host.CanGoBack(tabID) || host.CanGoForward(tabID) || host.HistoryLength(tabID) != 1 {
		t.Fatalf("unexpected state after PopToRoot: url=%q len=%d back=%v fwd=%v", host.CurrentURL(tabID), host.HistoryLength(tabID), host.CanGoBack(tabID), host.CanGoForward(tabID))
	}
}

func TestMockHostAtomicEmitOpsIncrementalVSSAndInputReactivity(t *testing.T) {
	host := NewLocalVMLMockHost()
	vml := `
		<vml>
			<head>
				<style type="text/bubbletea+vss">
					Box { Padding(1); }
					Box.active { Border("double"); }
					Button:focus { Bold(true); }
					Box:focus-within { BorderForeground("#00FF88"); }
					Checkbox:checked { Foreground("#00FF00"); }
				</style>
			</head>
			<body>
				<Box id="card">
					<Button id="btn">Go</Button>
					<Checkbox id="chk" checked="false"/>
				</Box>
			</body>
		</vml>
	`
	var commits []RenderCommit
	host.OnCommit(func(c RenderCommit) { commits = append(commits, c) })

	tabID, err := host.CreateTab("")
	if err != nil {
		t.Fatalf("CreateTab failed: %v", err)
	}
	if err := host.LoadVML(tabID, "https://app.fyre.dev/", vml); err != nil {
		t.Fatalf("LoadVML failed: %v", err)
	}

	snap := host.NodeSnapshot(tabID)
	card := snap.FindByAttrID("card")
	btn := snap.FindByAttrID("btn")
	chk := snap.FindByAttrID("chk")

	// 1. Atomic EmitOps toggling `class="active"` recomputes VSS & interns styles in the SAME RenderCommit!
	commit, err := host.EmitOps(tabID, []RenderOp{
		SetAttributeOp{NodeID: card.ID, Name: "class", Value: "active"},
	})
	if err != nil {
		t.Fatalf("EmitOps failed: %v", err)
	}
	if len(commit.StyleTable) == 0 {
		t.Fatalf("expected non-empty StyleTable in incremental RenderCommit")
	}
	foundCardStyleOp := false
	for _, op := range commit.Ops {
		if setOp, ok := op.(SetInternedStylesOp); ok && setOp.NodeID == card.ID {
			foundCardStyleOp = true
			var resolved []string
			for _, idx := range setOp.Indices {
				resolved = append(resolved, commit.StyleTable[idx])
			}
			want := []string{"Padding(1)", `Border("double")`}
			if !reflect.DeepEqual(resolved, want) {
				t.Errorf("card interned styles = %v, want %v", resolved, want)
			}
		}
	}
	if !foundCardStyleOp {
		t.Fatalf("expected SetInternedStylesOp for card in commit.Ops: %+v", commit.Ops)
	}

	// 2. CreateNodeOp + InsertChildOp + SetTextOp + RemoveNodeOp.
	newTextID := NodeID(9001)
	newBadgeID := NodeID(9000)
	_, err = host.EmitOps(tabID, []RenderOp{
		CreateNodeOp{Node: &SubtreeNode{
			ID:         newBadgeID,
			Kind:       NodeKindElement,
			Tag:        "Box",
			Attributes: map[string]string{"id": "badge", "class": "active"},
			Children:   []*SubtreeNode{{ID: newTextID, Kind: NodeKindText, Text: "Old"}},
		}},
		InsertChildOp{ParentID: card.ID, ChildID: newBadgeID, BeforeID: btn.ID},
		SetTextOp{NodeID: newTextID, Text: "New"},
	})
	if err != nil {
		t.Fatalf("EmitOps create+insert failed: %v", err)
	}
	snap2 := host.NodeSnapshot(tabID)
	badge := snap2.FindByAttrID("badge")
	if badge == nil || badge.TextContent() != "New" {
		t.Fatalf("expected inserted #badge with text 'New', got %+v", badge)
	}
	if snap2.FindByAttrID("card").Children[0].ID != newBadgeID {
		t.Errorf("expected #badge inserted before #btn at child index 0")
	}
	if !reflect.DeepEqual(badge.ResolvedStyles, []string{"Padding(1)", `Border("double")`}) {
		t.Errorf("inserted #badge did not receive resolved VSS styles: %v", badge.ResolvedStyles)
	}

	_, err = host.EmitOps(tabID, []RenderOp{RemoveNodeOp{NodeID: newBadgeID}})
	if err != nil {
		t.Fatalf("RemoveNodeOp failed: %v", err)
	}
	if host.NodeSnapshot(tabID).FindByAttrID("badge") != nil {
		t.Errorf("#badge should have been removed")
	}

	// 3. FocusChangedEvent & EditControlEvent trigger :focus, :focus-within, :checked reactivity.
	var receivedInputs []InputEvent
	host.OnInput(func(_ TabID, ev InputEvent) { receivedInputs = append(receivedInputs, ev) })

	if err := host.DispatchInput(tabID, FocusChangedEvent{NodeID: btn.ID}); err != nil {
		t.Fatalf("DispatchInput(FocusChangedEvent) failed: %v", err)
	}
	snap3 := host.NodeSnapshot(tabID)
	if !reflect.DeepEqual(snap3.FindByAttrID("btn").ResolvedStyles, []string{"Bold(true)"}) {
		t.Errorf("focused btn styles = %v, want [Bold(true)]", snap3.FindByAttrID("btn").ResolvedStyles)
	}
	if !reflect.DeepEqual(snap3.FindByAttrID("card").ResolvedStyles, []string{"Padding(1)", `Border("double")`, `BorderForeground("#00FF88")`}) {
		t.Errorf("focus-within card styles = %v", snap3.FindByAttrID("card").ResolvedStyles)
	}

	if err := host.DispatchInput(tabID, EditControlEvent{NodeID: chk.ID, State: BoolControlState(true)}); err != nil {
		t.Fatalf("DispatchInput(EditControlEvent) failed: %v", err)
	}
	if got := host.NodeSnapshot(tabID).FindByAttrID("chk").ResolvedStyles; !reflect.DeepEqual(got, []string{`Foreground("#00FF00")`}) {
		t.Errorf("checked checkbox styles = %v", got)
	}
	if len(receivedInputs) != 2 {
		t.Errorf("expected 2 OnInput callbacks, got %d", len(receivedInputs))
	}
}

func TestMockHostSyncClientProfileMediaReactivityAndDialogs(t *testing.T) {
	host := NewLocalVMLMockHost()
	vml := `
		<vml>
			<head>
				<style type="text/bubbletea+vss">
					@media (min-cols: 100) {
						Box { Width(100); }
					}
					@media (max-cols: 60) {
						Box { Width(50); }
					}
					@media (color-scheme: light) {
						Box { Background("#FFFFFF"); }
					}
				</style>
			</head>
			<body><Box id="panel"/></body>
		</vml>
	`
	tabID, _ := host.CreateTab("")
	p := DefaultClientProfile()
	p.Cols = 120
	p.ColorScheme = ColorSchemeDark
	_ = host.SyncClientProfile(p)
	if err := host.LoadVML(tabID, "/", vml); err != nil {
		t.Fatalf("LoadVML failed: %v", err)
	}
	if got := host.NodeSnapshot(tabID).FindByAttrID("panel").ResolvedStyles; !reflect.DeepEqual(got, []string{"Width(100)"}) {
		t.Fatalf("initial media styles = %v, want [Width(100)]", got)
	}

	// Track live commit emitted on terminal resize + theme switch.
	var resizeCommits []RenderCommit
	unsub := host.OnCommit(func(c RenderCommit) { resizeCommits = append(resizeCommits, c) })
	defer unsub()

	p.Cols = 52
	p.ColorScheme = ColorSchemeLight
	if err := host.SyncClientProfile(p); err != nil {
		t.Fatalf("SyncClientProfile failed: %v", err)
	}
	if len(resizeCommits) != 1 {
		t.Fatalf("expected 1 reactive RenderCommit on profile change, got %d", len(resizeCommits))
	}
	if got := host.NodeSnapshot(tabID).FindByAttrID("panel").ResolvedStyles; !reflect.DeepEqual(got, []string{"Width(50)", `Background("#FFFFFF")`}) {
		t.Errorf("post-resize media styles = %v", got)
	}

	// Dialog bridge round-trip.
	var gotReq DialogRequest
	var gotRes DialogResponse
	host.OnDialogRequest(func(r DialogRequest) { gotReq = r })
	host.OnDialogResponse(func(r DialogResponse) { gotRes = r })

	reqID := host.RequestDialog(tabID, DialogRequest{
		Kind:         DialogPrompt,
		Title:        "Rename",
		Message:      "Enter new name:",
		DefaultValue: "main",
	})
	if reqID == 0 || gotReq.ID != reqID || gotReq.Kind != DialogPrompt {
		t.Fatalf("unexpected dialog request: id=%d req=%+v", reqID, gotReq)
	}
	if err := host.RespondDialog(DialogResponse{RequestID: reqID, Accepted: true, Value: "release"}); err != nil {
		t.Fatalf("RespondDialog failed: %v", err)
	}
	if !gotRes.Accepted || gotRes.Value != "release" {
		t.Errorf("unexpected dialog response: %+v", gotRes)
	}
	if err := host.RespondDialog(DialogResponse{RequestID: 999999}); !errors.Is(err, ErrDialogNotFound) {
		t.Errorf("expected ErrDialogNotFound for unknown dialog ID, got %v", err)
	}
}

func TestMockHostConcurrentRaceSafety(t *testing.T) {
	host := NewLocalVMLMockHost()
	host.RegisterRoute("/dash", func(p ClientProfile) string {
		return `<vml><head><style>Box { Padding(1); } Box.hot { Bold(true); } @media (max-cols: 70) { Box { Width(60); } }</style></head><body><Box id="m"/></body></vml>`
	})

	tabID, err := host.CreateTab("/dash")
	if err != nil {
		t.Fatalf("CreateTab failed: %v", err)
	}
	// Listener intentionally calls NodeSnapshot inside OnCommit to verify zero lock inversion / deadlock!
	host.OnCommit(func(c RenderCommit) {
		_ = host.NodeSnapshot(c.TabID)
	})

	var wg sync.WaitGroup
	for g := 0; g < 6; g++ {
		wg.Add(1)
		go func(worker int) {
			defer wg.Done()
			for i := 0; i < 20; i++ {
				snap := host.NodeSnapshot(tabID)
				if snap != nil {
					if m := snap.FindByAttrID("m"); m != nil {
						cls := ""
						if (worker+i)%2 == 0 {
							cls = "hot"
						}
						_, _ = host.EmitOps(tabID, []RenderOp{
							SetAttributeOp{NodeID: m.ID, Name: "class", Value: cls},
						})
					}
				}
				if i%5 == 0 {
					p := DefaultClientProfile()
					if (worker+i)%2 == 0 {
						p.Cols = 60
					} else {
						p.Cols = 120
					}
					_ = host.SyncClientProfile(p)
				}
			}
		}(g)
	}
	wg.Wait()
}

func TestMockHostLinkDialectMismatchAndDynamicStyleRecompile(t *testing.T) {
	host := NewLocalVMLMockHost()
	host.RegisterStylesheet("/bt.vss", LegacyVSSMediaType, `Box { FromLegacyBT(); }`)
	host.RegisterStylesheet("/generic.vss", GenericVSSMediaType, `Box { FromGeneric(); }`)
	host.RegisterStylesheet("/ios.vss", "text/swiftui+vss", `Box { FromSwiftUI(); }`)

	vml := `
		<vml>
			<head>
				<link rel="stylesheet" type="application/bubbletea+vss" href="/bt.vss"/>
				<link rel="stylesheet" type="text/vss" href="/generic.vss"/>
				<link rel="stylesheet" type="text/swiftui+vss" href="/ios.vss"/>
				<style id="dynStyle">Box { Initial(); }</style>
			</head>
			<body><Box id="box"/></body>
		</vml>
	`

	var lastCommit RenderCommit
	host.OnCommit(func(c RenderCommit) { lastCommit = c })

	tabID, _ := host.CreateTab("")
	if err := host.LoadVML(tabID, "https://app.fyre.dev/", vml); err != nil {
		t.Fatalf("LoadVML failed: %v", err)
	}

	snap := host.NodeSnapshot(tabID)
	want := []string{"FromLegacyBT()", "FromGeneric()", "Initial()"}
	if got := snap.FindByAttrID("box").ResolvedStyles; !reflect.DeepEqual(got, want) {
		t.Errorf("initial link+style resolved = %v, want %v", got, want)
	}

	foundMismatchInfo := false
	for _, d := range lastCommit.Diagnostics {
		if d.Severity == DiagnosticInfo && d.Code == "VSS_DIALECT_MISMATCH" {
			foundMismatchInfo = true
		}
	}
	if !foundMismatchInfo {
		t.Errorf("expected VSS_DIALECT_MISMATCH info diagnostic for text/swiftui+vss link, got %+v", lastCommit.Diagnostics)
	}

	// Mutating `<style>` text node via SetTextOp triggers dynamic VSS recompilation!
	styleNode := snap.FindByAttrID("dynStyle")
	if styleNode == nil || len(styleNode.Children) == 0 {
		t.Fatalf("expected text child under #dynStyle")
	}
	if _, err := host.EmitOps(tabID, []RenderOp{
		SetTextOp{NodeID: styleNode.Children[0].ID, Text: `Box { Updated(); }`},
	}); err != nil {
		t.Fatalf("SetTextOp on <style> failed: %v", err)
	}
	wantUpdated := []string{"FromLegacyBT()", "FromGeneric()", "Updated()"}
	if got := host.NodeSnapshot(tabID).FindByAttrID("box").ResolvedStyles; !reflect.DeepEqual(got, wantUpdated) {
		t.Errorf("dynamic <style> recompile styles = %v, want %v", got, wantUpdated)
	}
}

func TestMockHostHoverCapabilitiesReactivityAndCloseTab(t *testing.T) {
	host := NewLocalVMLMockHost()
	vml := `
		<vml>
			<head>
				<style>
					Button:hover { Underline(true); }
					@supports (Border()) {
						Button { HasBorder(); }
					}
				</style>
			</head>
			<body><Button id="b">Click</Button></body>
		</vml>
	`
	tabID, _ := host.CreateTab("")
	if err := host.LoadVML(tabID, "/", vml); err != nil {
		t.Fatalf("LoadVML failed: %v", err)
	}
	btn := host.NodeSnapshot(tabID).FindByAttrID("b")

	// Hover reactivity.
	if err := host.DispatchInput(tabID, HoverEvent{NodeID: btn.ID, Hovering: true}); err != nil {
		t.Fatalf("HoverEvent failed: %v", err)
	}
	if got := host.NodeSnapshot(tabID).FindByAttrID("b").ResolvedStyles; !reflect.DeepEqual(got, []string{"Underline(true)"}) {
		t.Errorf("hover styles = %v, want [Underline(true)]", got)
	}

	// SetDialectCapabilities triggers @supports re-evaluation reactively.
	// Note: `Button` (0,0,1) sorts before `Button:hover` (0,1,1) by specificity.
	caps := NewDialectCapabilities(Dialect, []string{"Button"}, []string{"Border"}, nil)
	if err := host.SetDialectCapabilities(caps); err != nil {
		t.Fatalf("SetDialectCapabilities failed: %v", err)
	}
	if got := host.NodeSnapshot(tabID).FindByAttrID("b").ResolvedStyles; !reflect.DeepEqual(got, []string{"HasBorder()", "Underline(true)"}) {
		t.Errorf("post-capabilities styles = %v, want [HasBorder() Underline(true)]", got)
	}

	// Closing tab invalidates further operations cleanly.
	if err := host.CloseTab(tabID); err != nil {
		t.Fatalf("CloseTab failed: %v", err)
	}
	if err := host.Navigate(tabID, "/"); !errors.Is(err, ErrTabNotFound) {
		t.Errorf("expected ErrTabNotFound after CloseTab, got %v", err)
	}
	if host.NodeSnapshot(tabID) != nil {
		t.Errorf("expected nil NodeSnapshot after CloseTab")
	}
}
