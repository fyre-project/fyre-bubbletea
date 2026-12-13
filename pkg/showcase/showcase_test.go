package showcase

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"dev.fyre.bubbletea/pkg/fyrebridge"
	"dev.fyre.bubbletea/pkg/fyrebubbletea"
)

func newTestController(t *testing.T, route string) *ShowcaseController {
	t.Helper()
	p := fyrebridge.DefaultClientProfile()
	p.Cols = 120
	p.Rows = 36
	ctrl, err := NewShowcaseController(p, route)
	if err != nil {
		t.Fatalf("NewShowcaseController(%s) error: %v", route, err)
	}
	t.Cleanup(ctrl.Close)
	return ctrl
}

func activateByDOMID(t *testing.T, ctrl *ShowcaseController, domID string) {
	t.Helper()
	n := ctrl.Session.Store.FindByAttrID(domID)
	if n == nil {
		t.Fatalf("DOM element id=%q not found on route %q", domID, ctrl.Session.CurrentURL())
	}
	if err := ctrl.Engine.ActivateNode(ctrl.Session.ID, n.ID); err != nil {
		t.Fatalf("ActivateNode(%q) failed: %v", domID, err)
	}
}

func TestAll14RoutesRenderWithZeroDiagnostics(t *testing.T) {
	routes := Routes()
	if len(routes) != 14 {
		t.Fatalf("expected exactly 14 showcase routes, got %d", len(routes))
	}

	ctrl := newTestController(t, "/counter")
	for _, r := range routes {
		t.Run(r.Path, func(t *testing.T) {
			if err := ctrl.Navigate(r.Path); err != nil {
				t.Fatalf("Navigate(%s) failed: %v", r.Path, err)
			}
			res := fyrebubbletea.RenderSession(ctrl.Engine, ctrl.Session, 90, 30, 0)
			if len(res.Diagnostics) != 0 || ctrl.Session.Store.DiagnosticCount() != 0 {
				t.Fatalf("route %s produced non-zero diagnostics: render=%+v store=%+v",
					r.Path, res.Diagnostics, ctrl.Session.Store.Diagnostics())
			}
			plain := ansi.Strip(res.Content)
			if strings.TrimSpace(plain) == "" {
				t.Fatalf("route %s rendered empty content", r.Path)
			}
			// Also verify full AppModel headless render cleanly fits 120x36.
			model := NewAppModel(ctrl, r.Path, 120, 36)
			frame := model.RenderHeadless(120, 36, true)
			if !strings.Contains(frame, r.Path) || !strings.Contains(frame, "Diags:0") {
				t.Errorf("headless frame for %s missing path or Diags:0", r.Path)
			}
		})
	}
}

func TestCounterInteractiveAtomicDiffs(t *testing.T) {
	ctrl := newTestController(t, "/counter")

	activateByDOMID(t, ctrl, "btn-inc-1")
	activateByDOMID(t, ctrl, "btn-inc-10")
	activateByDOMID(t, ctrl, "btn-dec-1")

	if got := ctrl.StateSnapshot().Counter; got != 10 {
		t.Fatalf("Counter = %d, want 10", got)
	}
	valNode := ctrl.Session.Store.FindByAttrID("counter-value")
	if valNode == nil || strings.TrimSpace(valNode.TextContent()) != "10" {
		t.Fatalf("DOM #counter-value = %q, want 10", valNode.TextContent())
	}

	activateByDOMID(t, ctrl, "btn-reset")
	if got := ctrl.StateSnapshot().Counter; got != 0 {
		t.Fatalf("Counter after reset = %d, want 0", got)
	}
}

func TestVSSTogglesAndMediaReactivity(t *testing.T) {
	ctrl := newTestController(t, "/vss")

	// Initial VSS load must resolve external + @import + inline with 0 diagnostics.
	res := fyrebubbletea.RenderSession(ctrl.Engine, ctrl.Session, 92, 30, 0)
	if len(res.Diagnostics) != 0 {
		t.Fatalf("initial /vss diagnostics = %+v", res.Diagnostics)
	}

	activateByDOMID(t, ctrl, "vss-toggle-compact")
	activateByDOMID(t, ctrl, "vss-toggle-highlight")

	card := ctrl.Session.Store.FindByAttrID("vss-preview-card")
	if card == nil {
		t.Fatalf("#vss-preview-card missing")
	}
	joined := strings.Join(card.ResolvedStyles, ";")
	if !strings.Contains(joined, `Border("double")`) {
		t.Fatalf("expected Highlight toggle to apply Border(\"double\"), got styles: %v", card.ResolvedStyles)
	}

	// Toggle reset; utility class -> ASCII border!
	activateByDOMID(t, ctrl, "vss-toggle-reset")
	card = ctrl.Session.Store.FindByAttrID("vss-preview-card")
	joined = strings.Join(card.ResolvedStyles, ";")
	if !strings.Contains(joined, `Border("ascii")`) {
		t.Fatalf("expected reset; toggle to resolve Border(\"ascii\"), got styles: %v", card.ResolvedStyles)
	}

	// Toggle dark -> light color scheme!
	activateByDOMID(t, ctrl, "vss-toggle-theme")
	if got := ctrl.Engine.Profile().ColorScheme; got != fyrebridge.ColorSchemeLight {
		t.Fatalf("ColorScheme = %q, want light", got)
	}
	resAfter := fyrebubbletea.RenderSession(ctrl.Engine, ctrl.Session, 92, 30, 0)
	if len(resAfter.Diagnostics) != 0 {
		t.Fatalf("post-toggle /vss diagnostics = %+v", resAfter.Diagnostics)
	}
}

func TestFormsTwoWayEditingAndReset(t *testing.T) {
	ctrl := newTestController(t, "/forms")

	// Focus #form-name and type characters via Engine.EditFocusedText!
	nameNode := ctrl.Session.Store.FindByAttrID("form-name")
	if nameNode == nil {
		t.Fatalf("#form-name missing")
	}
	ctrl.Engine.SetFocus(ctrl.Session.ID, nameNode.ID)
	if !ctrl.Engine.IsFocusedTextInput(ctrl.Session.ID) {
		t.Fatalf("expected IsFocusedTextInput == true")
	}
	_, _ = ctrl.Engine.EditFocusedText(ctrl.Session.ID, "clear", "")
	_, _ = ctrl.Engine.EditFocusedText(ctrl.Session.ID, "insert", "Grace Hopper")

	if got := ctrl.StateSnapshot().FormName; got != "Grace Hopper" {
		t.Fatalf("FormName = %q, want Grace Hopper", got)
	}
	echo := ctrl.Session.Store.FindByAttrID("echo-name")
	if echo == nil || !strings.Contains(echo.TextContent(), "Grace Hopper") {
		t.Fatalf("expected live echo to contain Grace Hopper, got %q", echo.TextContent())
	}

	// Toggle checkbox and increment workers stepper.
	activateByDOMID(t, ctrl, "form-subscribe")
	if ctrl.StateSnapshot().FormSubscribe {
		t.Fatalf("expected FormSubscribe toggled to false")
	}
	workersNode := ctrl.Session.Store.FindByAttrID("form-workers")
	ctrl.Engine.SetFocus(ctrl.Session.ID, workersNode.ID)
	_ = ctrl.Engine.AdjustFocusedRange(ctrl.Session.ID, +2)
	if got := ctrl.StateSnapshot().FormWorkers; got != 6 {
		t.Fatalf("FormWorkers = %g, want 6", got)
	}

	// Reset restores defaults.
	activateByDOMID(t, ctrl, "form-reset")
	if got := ctrl.StateSnapshot().FormName; got != "Ada Lovelace" {
		t.Fatalf("FormName after reset = %q, want Ada Lovelace", got)
	}
}

func TestNavigationHistoryStackAndModal(t *testing.T) {
	ctrl := newTestController(t, "/navigation")

	if depth := ctrl.Engine.HistoryDepth(ctrl.Session.ID); depth != 1 {
		t.Fatalf("initial history depth = %d, want 1", depth)
	}

	// Push Detail #1 -> Detail #2
	activateByDOMID(t, ctrl, "nav-push-1")
	if ctrl.Session.CurrentURL() != "/navigation/detail/1" {
		t.Fatalf("URL = %q, want /navigation/detail/1", ctrl.Session.CurrentURL())
	}
	activateByDOMID(t, ctrl, "nav-push-2")
	if ctrl.Session.CurrentURL() != "/navigation/detail/2" {
		t.Fatalf("URL = %q, want /navigation/detail/2", ctrl.Session.CurrentURL())
	}
	if depth := ctrl.Engine.HistoryDepth(ctrl.Session.ID); depth != 3 {
		t.Fatalf("history depth after Detail #2 = %d, want 3", depth)
	}

	// Go Back -> Detail #1
	activateByDOMID(t, ctrl, "nav-go-back")
	if ctrl.Session.CurrentURL() != "/navigation/detail/1" {
		t.Fatalf("URL after GoBack = %q, want /navigation/detail/1", ctrl.Session.CurrentURL())
	}

	// Pop to Root -> /navigation, depth == 1
	activateByDOMID(t, ctrl, "nav-pop-root")
	if ctrl.Session.CurrentURL() != "/navigation" || ctrl.Engine.HistoryDepth(ctrl.Session.ID) != 1 {
		t.Fatalf("after PopToRoot: url=%q depth=%d", ctrl.Session.CurrentURL(), ctrl.Engine.HistoryDepth(ctrl.Session.ID))
	}

	// Open & Close Modal overlay
	activateByDOMID(t, ctrl, "nav-open-modal")
	res := fyrebubbletea.RenderSession(ctrl.Engine, ctrl.Session, 90, 30, 0)
	if !res.HasModal || !strings.Contains(ansi.Strip(res.Content), "Native VML Modal Overlay") {
		t.Fatalf("expected Modal overlay rendered")
	}
	activateByDOMID(t, ctrl, "nav-close-modal")
	resClosed := fyrebubbletea.RenderSession(ctrl.Engine, ctrl.Session, 90, 30, 0)
	if resClosed.HasModal {
		t.Fatalf("expected Modal closed")
	}
}

func TestLifecycleCacheHitMissAnd503Retry(t *testing.T) {
	ctrl := newTestController(t, "/lifecycle")

	// 1. Offline Cache Hit -> serves /lifecycle/cached seamlessly!
	activateByDOMID(t, ctrl, "lc-cache-hit")
	if ctrl.Session.ConnectionState().Kind != fyrebridge.ConnectionConnected {
		t.Fatalf("expected ConnectionConnected on PWA cache hit, got %v", ctrl.Session.ConnectionState())
	}
	hitRes := fyrebubbletea.RenderSession(ctrl.Engine, ctrl.Session, 90, 30, 0)
	if !strings.Contains(ansi.Strip(hitRes.Content), "PWA CACHE HIT") {
		t.Fatalf("expected PWA CACHE HIT content:\n%s", ansi.Strip(hitRes.Content))
	}

	// 2. Offline Cache Miss -> triggers Tier 1 live `disconnected` template!
	activateByDOMID(t, ctrl, "lc-cache-miss")
	if ctrl.Session.ConnectionState().Kind != fyrebridge.ConnectionDisconnected {
		t.Fatalf("expected ConnectionDisconnected on cache miss, got %v", ctrl.Session.ConnectionState())
	}
	missRes := fyrebubbletea.RenderSession(ctrl.Engine, ctrl.Session, 90, 30, 0)
	if missRes.ActiveLifecycleTier != fyrebridge.LifecycleTierLive {
		t.Fatalf("expected Tier 1 live disconnected template, got %v", missRes.ActiveLifecycleTier)
	}
	if !strings.Contains(ansi.Strip(missRes.Content), "Offline — Route Not In PWA Cache") {
		t.Fatalf("expected disconnected template body:\n%s", ansi.Strip(missRes.Content))
	}

	// 3. Return online, then trigger HTTP 503 -> Tier 1 `error` template + Retry recovery!
	ctrl.Host.SetSimulatedOffline(false)
	if err := ctrl.Navigate("/lifecycle"); err != nil {
		t.Fatalf("Navigate(/lifecycle) failed: %v", err)
	}
	activateByDOMID(t, ctrl, "lc-http-503")
	if ctrl.Session.ConnectionState().StatusCode != 503 {
		t.Fatalf("expected StatusCode 503, got %+v", ctrl.Session.ConnectionState())
	}
	errRes := fyrebubbletea.RenderSession(ctrl.Engine, ctrl.Session, 90, 30, 0)
	if errRes.ActiveLifecycleTier != fyrebridge.LifecycleTierLive || !strings.Contains(ansi.Strip(errRes.Content), "503") {
		t.Fatalf("expected Tier 1 HTTP 503 error overlay:\n%s", ansi.Strip(errRes.Content))
	}

	// Activate focused Retry button on the lifecycle overlay -> recovers cleanly!
	if err := ctrl.Engine.ActivateFocused(ctrl.Session.ID); err != nil {
		t.Fatalf("ActivateFocused(retry) failed: %v", err)
	}
	recRes := fyrebubbletea.RenderSession(ctrl.Engine, ctrl.Session, 90, 30, 0)
	if ctrl.Session.ConnectionState().Kind != fyrebridge.ConnectionConnected || !strings.Contains(ansi.Strip(recRes.Content), "RECOVERED") {
		t.Fatalf("expected recovery after Retry, got state=%+v content:\n%s", ctrl.Session.ConnectionState(), ansi.Strip(recRes.Content))
	}
}

func TestResiliencyFaultIsolation(t *testing.T) {
	ctrl := newTestController(t, "/resiliency")

	// Clean baseline.
	baseRes := fyrebubbletea.RenderSession(ctrl.Engine, ctrl.Session, 90, 30, 0)
	if len(baseRes.Diagnostics) != 0 {
		t.Fatalf("expected 0 baseline diagnostics, got %+v", baseRes.Diagnostics)
	}

	// Inject all 3 faults live -> zero panics, structured diagnostics recorded.
	activateByDOMID(t, ctrl, "res-unknown-tag")
	activateByDOMID(t, ctrl, "res-casing-typo")
	activateByDOMID(t, ctrl, "res-bad-modifier")

	faultRes := fyrebubbletea.RenderSession(ctrl.Engine, ctrl.Session, 90, 30, 0)
	if len(faultRes.Diagnostics) < 3 {
		t.Fatalf("expected >= 3 diagnostics after injecting 3 faults, got %d: %+v", len(faultRes.Diagnostics), faultRes.Diagnostics)
	}
	plain := ansi.Strip(faultRes.Content)
	if !strings.Contains(plain, "Fault-Isolated <TurboWidget>") || !strings.Contains(plain, "Fault-Isolated <button>") {
		t.Fatalf("expected fault-isolated fallback cards in output:\n%s", plain)
	}

	// Clear faults -> returns to 0 diagnostics!
	activateByDOMID(t, ctrl, "res-clear")
	cleanRes := fyrebubbletea.RenderSession(ctrl.Engine, ctrl.Session, 90, 30, 0)
	if len(cleanRes.Diagnostics) != 0 || ctrl.Session.Store.DiagnosticCount() != 0 {
		t.Fatalf("expected 0 diagnostics after Clear Faults, got %+v", cleanRes.Diagnostics)
	}
}

func TestBenchmark200OpBurst(t *testing.T) {
	ctrl := newTestController(t, "/benchmark")

	activateByDOMID(t, ctrl, "bench-run")

	st := ctrl.StateSnapshot()
	if st.BenchLastRuns != 200 {
		t.Fatalf("BenchLastRuns = %d, want 200", st.BenchLastRuns)
	}
	if st.BenchTotalMs <= 0 || st.BenchOpsPerSec <= 0 {
		t.Fatalf("expected positive benchmark metrics, got %+v", st)
	}
	row19 := ctrl.Session.Store.FindByAttrID("bench-row-19")
	if row19 == nil || !strings.Contains(row19.TextContent(), "rev=200") {
		t.Fatalf("expected row 20 updated to rev=200, got %q", row19.TextContent())
	}
}

func TestResponsiveWideVsNarrowAndSourceInspector(t *testing.T) {
	ctrl := newTestController(t, "/vss")
	model := NewAppModel(ctrl, "/vss", 120, 36)

	// Wide (120x36): sidebar visible, @media (min-cols: 90) active.
	wide := model.RenderHeadless(120, 36, true)
	if !strings.Contains(wide, "FYRE BUBBLETEA") || !strings.Contains(wide, "03 VSS 1.0 Core") {
		t.Fatalf("wide layout missing sidebar:\n%s", wide)
	}
	for i, line := range strings.Split(wide, "\n") {
		if w := lipgloss.Width(line); w > 120 {
			t.Errorf("wide line %d exceeds 120 cols (width=%d): %q", i+1, w, line)
		}
	}

	// Narrow (64x22): WindowSizeMsg updates profile -> sidebar collapses into compact top bar!
	updated, _ := model.Update(tea.WindowSizeMsg{Width: 64, Height: 22})
	model = updated.(*AppModel)
	_ = ctrl.Engine.Reload(ctrl.Session.ID)

	narrow := model.RenderHeadless(64, 22, true)
	if strings.Contains(narrow, "FYRE BUBBLETEA") {
		t.Fatalf("narrow 64x22 layout should collapse sidebar, but found sidebar header:\n%s", narrow)
	}
	if !strings.Contains(narrow, "[03/14] VSS 1.0 Core") {
		t.Fatalf("narrow layout missing compact top route bar:\n%s", narrow)
	}
	for i, line := range strings.Split(narrow, "\n") {
		if w := lipgloss.Width(line); w > 64 {
			t.Errorf("narrow line %d exceeds 64 cols (width=%d): %q", i+1, w, line)
		}
	}

	// Open Source Inspector with 'i', switch to tab 2 (bubbletea.vss) & tab 3 (tokens.vss), close with 'esc'.
	updated, _ = model.Update(tea.KeyPressMsg{Code: 'i', Text: "i"})
	model = updated.(*AppModel)
	inspVML := model.RenderHeadless(120, 36, true)
	if !strings.Contains(inspVML, "Source Inspector") || !strings.Contains(inspVML, "bubbletea+vml") {
		t.Fatalf("Source Inspector VML tab missing content:\n%s", inspVML)
	}

	updated, _ = model.Update(tea.KeyPressMsg{Code: '2', Text: "2"})
	model = updated.(*AppModel)
	inspVSS := model.RenderHeadless(120, 36, true)
	if !strings.Contains(inspVSS, "@layer base, components, utilities;") {
		t.Fatalf("Source Inspector bubbletea.vss tab missing content:\n%s", inspVSS)
	}

	updated, _ = model.Update(tea.KeyPressMsg{Code: '3', Text: "3"})
	model = updated.(*AppModel)
	inspTok := model.RenderHeadless(120, 36, true)
	if !strings.Contains(inspTok, "--accent:") {
		t.Fatalf("Source Inspector tokens.vss tab missing content:\n%s", inspTok)
	}

	updated, _ = model.Update(tea.KeyPressMsg{Code: tea.KeyEscape})
	model = updated.(*AppModel)
	if model.inspectorOpen {
		t.Fatalf("expected Esc to close Source Inspector")
	}
}

func TestControlsDialogsTerminalPresetsCollectionsChartsAndAnimations(t *testing.T) {
	// 1. /controls Prompt dialog via Bubble Tea KeyPressMsg
	ctrl := newTestController(t, "/controls")
	model := NewAppModel(ctrl, "/controls", 120, 36)
	activateByDOMID(t, ctrl, "dlg-open-prompt")
	if ctrl.Session.ActiveDialog() == nil {
		t.Fatalf("expected active Prompt dialog")
	}
	// Type "-v2" and press Enter.
	for _, r := range "-v2" {
		m, _ := model.Update(tea.KeyPressMsg{Code: r, Text: string(r)})
		model = m.(*AppModel)
	}
	m, _ := model.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	model = m.(*AppModel)
	if ctrl.Session.ActiveDialog() != nil {
		t.Fatalf("expected dialog dismissed after Enter")
	}
	if !strings.Contains(ctrl.StateSnapshot().LastDialogResult, "fyre-prod-01-v2") {
		t.Fatalf("LastDialogResult = %q, want fyre-prod-01-v2", ctrl.StateSnapshot().LastDialogResult)
	}

	// 2. /terminal-native presets
	if err := ctrl.Navigate("/terminal-native"); err != nil {
		t.Fatalf("Navigate(/terminal-native): %v", err)
	}
	for _, preset := range []string{"narrow", "ssh", "mono", "light", "desktop"} {
		if err := ctrl.ApplyTargetPreset(preset); err != nil {
			t.Fatalf("ApplyTargetPreset(%s) failed: %v", preset, err)
		}
		hdr := ctrl.Engine.Profile().AcceptHeader()
		if !strings.HasPrefix(hdr, "text/bubbletea+vml;") {
			t.Fatalf("invalid Accept header for %s: %q", preset, hdr)
		}
	}

	// 3. /collections Tabs & List selection
	if err := ctrl.Navigate("/collections"); err != nil {
		t.Fatalf("Navigate(/collections): %v", err)
	}
	activateByDOMID(t, ctrl, "tab-specs")
	if got := ctrl.StateSnapshot().ActiveTab; got != "specs" {
		t.Fatalf("ActiveTab = %q, want specs", got)
	}
	tabRes := fyrebubbletea.RenderSession(ctrl.Engine, ctrl.Session, 90, 30, 0)
	tabPlain := ansi.Strip(tabRes.Content)
	if !strings.Contains(tabPlain, "Active panel: Specs") || !strings.Contains(tabPlain, "VSS 1.0 Core") {
		t.Fatalf("expected Specs tab panel rendered:\n%s", tabPlain)
	}

	// 4. /charts step & randomize
	if err := ctrl.Navigate("/charts"); err != nil {
		t.Fatalf("Navigate(/charts): %v", err)
	}
	beforeProg := ctrl.StateSnapshot().ChartProgress
	activateByDOMID(t, ctrl, "chart-step")
	if ctrl.StateSnapshot().ChartProgress != beforeProg+10 {
		t.Fatalf("ChartProgress did not increment by 10")
	}
	activateByDOMID(t, ctrl, "chart-random")
	activateByDOMID(t, ctrl, "chart-reset")

	// 5. /animations reduced motion toggle & narrow check across all 14 routes
	if err := ctrl.Navigate("/animations"); err != nil {
		t.Fatalf("Navigate(/animations): %v", err)
	}
	activateByDOMID(t, ctrl, "anim-toggle-reduced")
	if !ctrl.Engine.Profile().ReducedMotion {
		t.Fatalf("expected ReducedMotion toggled on")
	}

	// Verify all 14 routes never overflow 64 columns in narrow mode.
	if err := ctrl.ApplyTargetPreset("narrow"); err != nil {
		t.Fatalf("ApplyTargetPreset(narrow): %v", err)
	}
	for _, r := range Routes() {
		if err := ctrl.Navigate(r.Path); err != nil {
			t.Fatalf("Navigate(%s): %v", r.Path, err)
		}
		narrowModel := NewAppModel(ctrl, r.Path, 64, 22)
		frame := narrowModel.RenderHeadless(64, 22, true)
		for idx, line := range strings.Split(frame, "\n") {
			if w := lipgloss.Width(line); w > 64 {
				t.Errorf("narrow %s line %d overflowed 64 cols (width=%d): %q", r.Path, idx+1, w, line)
			}
		}
	}
}

