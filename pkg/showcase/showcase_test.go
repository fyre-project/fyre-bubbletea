package showcase

import (
	"bytes"
	"errors"
	"image/color"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/colorprofile"
	"github.com/charmbracelet/x/ansi"

	"github.com/fyre-project/fyre-bubbletea/pkg/fyrebridge"
	"github.com/fyre-project/fyre-bubbletea/pkg/fyrebubbletea"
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

func TestAll16RoutesRenderWithZeroDiagnostics(t *testing.T) {
	routes := Routes()
	if len(routes) != 16 {
		t.Fatalf("expected exactly 16 showcase routes, got %d", len(routes))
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

func TestFormsReactiveEditingAndReset(t *testing.T) {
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
	if !strings.Contains(wide, "◆▲▴ fyre bubbletea") || !strings.Contains(wide, "03 VSS 1.0 Core") {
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
	if strings.Contains(narrow, "fyre bubbletea") {
		t.Fatalf("narrow 64x22 layout should collapse sidebar, but found sidebar header:\n%s", narrow)
	}
	if !strings.Contains(narrow, "[03/16] VSS 1.0 Core") {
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

// findTextCell locates the exact 0-based terminal (x, y) cell of the middle of
// needle inside a plain (ANSI-stripped) rendered terminal frame.
func findTextCell(t *testing.T, frame, needle string) (int, int) {
	t.Helper()
	for y, line := range strings.Split(frame, "\n") {
		if idx := strings.Index(line, needle); idx >= 0 {
			prefixW := lipgloss.Width(line[:idx])
			needleW := lipgloss.Width(needle)
			return prefixW + needleW/2, y
		}
	}
	t.Fatalf("text %q not found in rendered frame:\n%s", needle, frame)
	return -1, -1
}

func sendLeftClick(model *AppModel, x, y int) *AppModel {
	updated, _ := model.Update(tea.MouseClickMsg{
		X:      x,
		Y:      y,
		Button: tea.MouseLeft,
	})
	return updated.(*AppModel)
}

func sendWheel(model *AppModel, x, y int, btn tea.MouseButton) *AppModel {
	updated, _ := model.Update(tea.MouseWheelMsg{
		X:      x,
		Y:      y,
		Button: btn,
	})
	return updated.(*AppModel)
}

func TestMouseClickCounterFormsVSSControlsSidebarAndWheel(t *testing.T) {
	ctrl := newTestController(t, "/counter")
	model := NewAppModel(ctrl, "/counter", 120, 36)

	// 1. Verify View() enables Bubble Tea v2 MouseModeAllMotion for live hover tracking.
	v := model.View()
	if v.MouseMode != tea.MouseModeAllMotion {
		t.Fatalf("View().MouseMode = %v, want MouseModeAllMotion", v.MouseMode)
	}

	// 2. /counter: click "+1" button on screen -> increments Counter 0 -> 1 AND focuses btn-inc-1 + canvas pane!
	frame := model.RenderHeadless(120, 36, true)
	incX, incY := findTextCell(t, frame, "+1")
	model = sendLeftClick(model, incX, incY)

	if model.pane != paneCanvas {
		t.Fatalf("expected paneCanvas after clicking canvas button, got %v", model.pane)
	}
	if got := ctrl.StateSnapshot().Counter; got != 1 {
		t.Fatalf("Counter after clicking +1 = %d, want 1", got)
	}
	incNode := ctrl.Session.Store.FindByAttrID("btn-inc-1")
	if got := ctrl.Session.FocusedNodeID(); got != incNode.ID {
		t.Fatalf("FocusedNodeID after clicking +1 = %d, want %d", got, incNode.ID)
	}

	// 3. Click sidebar route row "03 VSS 1.0 Core" -> switches from /counter to /vss and focuses sidebar!
	frame = model.RenderHeadless(120, 36, true)
	vssRowX, vssRowY := findTextCell(t, frame, "03 VSS 1.0 Core")
	model = sendLeftClick(model, vssRowX, vssRowY)

	if ctrl.Session.CurrentURL() != "/vss" {
		t.Fatalf("CurrentURL after clicking sidebar VSS row = %q, want /vss", ctrl.Session.CurrentURL())
	}
	if model.pane != paneSidebar {
		t.Fatalf("expected paneSidebar after clicking sidebar route row, got %v", model.pane)
	}

	// 4. /vss: click "Compact: OFF" button -> toggles VSSCompact to true!
	frame = model.RenderHeadless(120, 36, true)
	compactX, compactY := findTextCell(t, frame, "Compact: OFF")
	model = sendLeftClick(model, compactX, compactY)

	if !ctrl.StateSnapshot().VSSCompact {
		t.Fatalf("expected VSSCompact == true after clicking Compact button")
	}
	if model.pane != paneCanvas {
		t.Fatalf("expected paneCanvas after clicking /vss Compact button")
	}

	// 5. Click sidebar row "06 Forms" -> switch to /forms.
	frame = model.RenderHeadless(120, 36, true)
	formsX, formsY := findTextCell(t, frame, "06 Forms")
	model = sendLeftClick(model, formsX, formsY)
	if ctrl.Session.CurrentURL() != "/forms" {
		t.Fatalf("CurrentURL = %q, want /forms", ctrl.Session.CurrentURL())
	}

	// Click TextInput ("Ada Lovelace") -> IsFocusedTextInput becomes true, and typing edits FormName!
	frame = model.RenderHeadless(120, 36, true)
	inputX, inputY := findTextCell(t, frame, "Ada Lovelace")
	model = sendLeftClick(model, inputX, inputY)
	if model.pane != paneCanvas || !ctrl.Engine.IsFocusedTextInput(ctrl.Session.ID) {
		t.Fatalf("expected canvas focused & IsFocusedTextInput == true after clicking TextInput")
	}
	updated, _ := model.Update(tea.KeyPressMsg{Code: '!', Text: "!"})
	model = updated.(*AppModel)
	if got := ctrl.StateSnapshot().FormName; got != "Ada Lovelace!" {
		t.Fatalf("FormName after clicking TextInput and typing '!' = %q, want Ada Lovelace!", got)
	}

	// Click Checkbox ("Receive release digests") -> toggles FormSubscribe from true to false!
	frame = model.RenderHeadless(120, 36, true)
	chkX, chkY := findTextCell(t, frame, "Receive release digests")
	model = sendLeftClick(model, chkX, chkY)
	if ctrl.StateSnapshot().FormSubscribe {
		t.Fatalf("expected FormSubscribe toggled to false after clicking Checkbox")
	}

	// Click Stepper `[ − ]` and `[ + ]` -> decrements/increments FormWorkers!
	frame = model.RenderHeadless(120, 36, true)
	minusX, minusY := findTextCell(t, frame, "[ − ]")
	model = sendLeftClick(model, minusX, minusY)
	if got := ctrl.StateSnapshot().FormWorkers; got != 3 {
		t.Fatalf("FormWorkers after clicking [ − ] = %g, want 3", got)
	}
	frame = model.RenderHeadless(120, 36, true)
	plusX, plusY := findTextCell(t, frame, "[ + ]")
	model = sendLeftClick(model, plusX, plusY)
	if got := ctrl.StateSnapshot().FormWorkers; got != 4 {
		t.Fatalf("FormWorkers after clicking [ + ] = %g, want 4", got)
	}

	// 6. Click sidebar row "05 Controls" -> click "Open Alert" -> dialog opens -> click "Enter · OK" -> dialog closes!
	frame = model.RenderHeadless(120, 36, true)
	ctrlRowX, ctrlRowY := findTextCell(t, frame, "05 Controls")
	model = sendLeftClick(model, ctrlRowX, ctrlRowY)
	if ctrl.Session.CurrentURL() != "/controls" {
		t.Fatalf("CurrentURL = %q, want /controls", ctrl.Session.CurrentURL())
	}

	frame = model.RenderHeadless(120, 36, true)
	alertX, alertY := findTextCell(t, frame, "Open Alert")
	model = sendLeftClick(model, alertX, alertY)
	if ctrl.Session.ActiveDialog() == nil {
		t.Fatalf("expected Alert dialog opened after clicking Open Alert")
	}

	frame = model.RenderHeadless(120, 36, true)
	okX, okY := findTextCell(t, frame, "Enter · OK")
	model = sendLeftClick(model, okX, okY)
	if ctrl.Session.ActiveDialog() != nil {
		t.Fatalf("expected Alert dialog closed after clicking OK button")
	}
	if !strings.Contains(ctrl.StateSnapshot().LastDialogResult, "Accepted") {
		t.Fatalf("LastDialogResult = %q, want Accepted", ctrl.StateSnapshot().LastDialogResult)
	}

	// Open Confirm dialog and click "Esc · Cancel" -> dialog closes with Cancelled!
	frame = model.RenderHeadless(120, 36, true)
	confX, confY := findTextCell(t, frame, "Open Confirm")
	model = sendLeftClick(model, confX, confY)
	if ctrl.Session.ActiveDialog() == nil {
		t.Fatalf("expected Confirm dialog opened")
	}
	frame = model.RenderHeadless(120, 36, true)
	cancelX, cancelY := findTextCell(t, frame, "Esc · Cancel")
	model = sendLeftClick(model, cancelX, cancelY)
	if ctrl.Session.ActiveDialog() != nil || !strings.Contains(ctrl.StateSnapshot().LastDialogResult, "Cancelled") {
		t.Fatalf("expected Confirm dialog cancelled, active=%v result=%q", ctrl.Session.ActiveDialog(), ctrl.StateSnapshot().LastDialogResult)
	}

	// 7. /collections: click "Specs" tab, click "Fyre SwiftUI" list item, click Table row "Compose"!
	frame = model.RenderHeadless(120, 36, true)
	collX, collY := findTextCell(t, frame, "08 Collections")
	model = sendLeftClick(model, collX, collY)

	frame = model.RenderHeadless(120, 36, true)
	tabX, tabY := findTextCell(t, frame, "Specs")
	model = sendLeftClick(model, tabX, tabY)
	if got := ctrl.StateSnapshot().ActiveTab; got != "specs" {
		t.Fatalf("ActiveTab after clicking Specs tab = %q, want specs", got)
	}

	frame = model.RenderHeadless(120, 36, true)
	liX, liY := findTextCell(t, frame, "Fyre SwiftUI")
	model = sendLeftClick(model, liX, liY)
	if got := ctrl.StateSnapshot().SelectedListItem; got != "swiftui" {
		t.Fatalf("SelectedListItem after clicking Fyre SwiftUI = %q, want swiftui", got)
	}

	frame = model.RenderHeadless(120, 36, true)
	tblX, tblY := findTextCell(t, frame, "text/compose+vml")
	model = sendLeftClick(model, tblX, tblY)
	tblNode := ctrl.Session.Store.FindByAttrID("coll-table")
	if ctrl.Session.FocusedNodeID() != tblNode.ID || ctrl.Session.SelectedRow(tblNode.ID) != 2 {
		t.Fatalf("after clicking table row 2: focused=%d (want %d), selectedRow=%d (want 2)",
			ctrl.Session.FocusedNodeID(), tblNode.ID, ctrl.Session.SelectedRow(tblNode.ID))
	}

	// 8. Header [i] opens Source Inspector, tab clicks switch tabs, wheel scrolls inspector, outside click closes!
	frame = model.RenderHeadless(120, 36, true)
	hdrInspX, hdrInspY := findTextCell(t, frame, "[i]")
	model = sendLeftClick(model, hdrInspX, hdrInspY)
	if !model.inspectorOpen {
		t.Fatalf("expected Source Inspector opened after clicking [i] in header")
	}

	frame = model.RenderHeadless(120, 36, true)
	tab2X, tab2Y := findTextCell(t, frame, "2: bubbletea.vss")
	model = sendLeftClick(model, tab2X, tab2Y)
	if model.inspectorTab != 1 {
		t.Fatalf("inspectorTab after clicking 2: bubbletea.vss = %d, want 1", model.inspectorTab)
	}

	model = sendWheel(model, model.inspectorRect.X+5, model.inspectorRect.Y+5, tea.MouseWheelDown)
	if model.inspectorOff != 3 {
		t.Fatalf("inspectorOff after MouseWheelDown = %d, want 3", model.inspectorOff)
	}

	// Click outside inspector -> closes cleanly!
	model = sendLeftClick(model, 0, 0)
	if model.inspectorOpen {
		t.Fatalf("expected clicking outside Source Inspector to close it")
	}

	// 9. Mouse wheel over Sidebar steps routes; wheel over Canvas scrolls viewport!
	beforeIdx := model.selectedIdx
	model = sendWheel(model, model.sidebarRect.X+4, model.sidebarRect.Y+5, tea.MouseWheelDown)
	if model.selectedIdx != (beforeIdx+1)%len(model.routes) {
		t.Fatalf("selectedIdx after sidebar MouseWheelDown = %d, want %d", model.selectedIdx, (beforeIdx+1)%len(model.routes))
	}
	model = sendWheel(model, model.sidebarRect.X+4, model.sidebarRect.Y+5, tea.MouseWheelUp)
	if model.selectedIdx != beforeIdx {
		t.Fatalf("selectedIdx after sidebar MouseWheelUp = %d, want %d", model.selectedIdx, beforeIdx)
	}

	// Navigate to /forms in a shorter 120x18 window so canvas overflows and scrolls on wheel!
	_ = ctrl.Navigate("/forms")
	model.width, model.height = 120, 18
	_ = model.RenderHeadless(120, 18, true)
	if model.lastRender.TotalLines <= model.canvasRect.H {
		t.Fatalf("expected /forms to overflow 18-row terminal (totalLines=%d, canvasH=%d)", model.lastRender.TotalLines, model.canvasRect.H)
	}
	model = sendWheel(model, model.canvasRect.X+5, model.canvasRect.Y+3, tea.MouseWheelDown)
	_ = model.RenderHeadless(120, 18, true)
	if got := ctrl.Session.ScrollOffset(); got != 3 {
		t.Fatalf("ScrollOffset after canvas MouseWheelDown = %d, want 3", got)
	}
	model = sendWheel(model, model.canvasRect.X+5, model.canvasRect.Y+3, tea.MouseWheelUp)
	_ = model.RenderHeadless(120, 18, true)
	if got := ctrl.Session.ScrollOffset(); got != 0 {
		t.Fatalf("ScrollOffset after canvas MouseWheelUp = %d, want 0", got)
	}

	// 10. Narrow mode (< 90 cols): clicking ▶ advances route, clicking ◀ returns to previous route!
	_ = ctrl.Navigate("/counter")
	narrowModel := NewAppModel(ctrl, "/counter", 64, 22)
	narrowFrame := narrowModel.RenderHeadless(64, 22, true)
	nextX, nextY := findTextCell(t, narrowFrame, "▶")
	narrowModel = sendLeftClick(narrowModel, nextX, nextY)
	if ctrl.Session.CurrentURL() != "/terminal-native" {
		t.Fatalf("narrow URL after clicking ▶ = %q, want /terminal-native", ctrl.Session.CurrentURL())
	}

	narrowFrame = narrowModel.RenderHeadless(64, 22, true)
	prevX, prevY := findTextCell(t, narrowFrame, "◀")
	narrowModel = sendLeftClick(narrowModel, prevX, prevY)
	if ctrl.Session.CurrentURL() != "/counter" {
		t.Fatalf("narrow URL after clicking ◀ = %q, want /counter", ctrl.Session.CurrentURL())
	}
}

func TestPhase5ShowcaseMediaIndicatorsCanvasInspectorCopyHoverPasteAndTermEnv(t *testing.T) {
	// 1. /charts renders Braille & HalfBlock <Canvas> cleanly.
	ctrl := newTestController(t, "/charts")
	chartRes := fyrebubbletea.RenderSession(ctrl.Engine, ctrl.Session, 92, 34, 2)
	if len(chartRes.Diagnostics) != 0 {
		t.Fatalf("/charts diagnostics = %+v", chartRes.Diagnostics)
	}
	chartPlain := ansi.Strip(chartRes.Content)
	if !strings.Contains(chartPlain, "Braille Canvas") || !strings.Contains(chartPlain, "HalfBlock Canvas") {
		t.Fatalf("/charts missing Braille/HalfBlock Canvas titles:\n%s", chartPlain)
	}

	// 2. /media renders AsyncImage halfblock -> ascii toggle and system icons.
	if err := ctrl.Navigate("/media"); err != nil {
		t.Fatalf("Navigate(/media): %v", err)
	}
	mediaRes := fyrebubbletea.RenderSession(ctrl.Engine, ctrl.Session, 92, 32, 0)
	if len(mediaRes.Diagnostics) != 0 {
		t.Fatalf("/media diagnostics = %+v", mediaRes.Diagnostics)
	}
	mediaPlain := ansi.Strip(mediaRes.Content)
	if !strings.Contains(mediaPlain, "AsyncImage Terminal Raster") || !strings.Contains(mediaPlain, "Fyre Gradient Asset") || !strings.Contains(mediaPlain, "Alt-Text Graceful Fallback") {
		t.Fatalf("/media missing expected AsyncImage/icon content:\n%s", mediaPlain)
	}
	activateByDOMID(t, ctrl, "media-toggle-mode")
	if got := ctrl.StateSnapshot().MediaMode; got != "ascii" {
		t.Fatalf("MediaMode after toggle = %q, want ascii", got)
	}

	// 3. /indicators renders LineGauge, Switch, Badges, Spinners & aria-live announcements.
	if err := ctrl.Navigate("/indicators"); err != nil {
		t.Fatalf("Navigate(/indicators): %v", err)
	}
	indRes := fyrebubbletea.RenderSession(ctrl.Engine, ctrl.Session, 92, 32, 3)
	if len(indRes.Diagnostics) != 0 {
		t.Fatalf("/indicators diagnostics = %+v", indRes.Diagnostics)
	}
	if len(indRes.LiveAnnouncements) == 0 || !strings.Contains(indRes.LiveAnnouncements[0].Text, "healthy") {
		t.Fatalf("expected aria-live announcement on /indicators, got %+v", indRes.LiveAnnouncements)
	}
	activateByDOMID(t, ctrl, "ind-pulse")
	if ctrl.StateSnapshot().IndicatorCPU != 94 {
		t.Fatalf("IndicatorCPU after pulse = %g, want 94", ctrl.StateSnapshot().IndicatorCPU)
	}
	activateByDOMID(t, ctrl, "ind-switch")
	if ctrl.StateSnapshot().IndicatorAlertSwitch {
		t.Fatalf("expected IndicatorAlertSwitch toggled to false")
	}

	// 4. Source Inspector syntax highlighting + clickable [Copy] OSC-52 capability!
	model := NewAppModel(ctrl, "/indicators", 120, 36)
	updated, _ := model.Update(tea.KeyPressMsg{Code: 'i', Text: "i"})
	model = updated.(*AppModel)

	rawANSI := model.RenderHeadless(120, 36, false)
	if !strings.Contains(rawANSI, "\x1b[") {
		t.Fatalf("expected ANSI syntax highlighting in Source Inspector")
	}
	plainInsp := ansi.Strip(rawANSI)
	if !strings.Contains(plainInsp, "[Copy]") {
		t.Fatalf("expected [Copy] button in Source Inspector:\n%s", plainInsp)
	}
	copyX, copyY := findTextCell(t, plainInsp, "[Copy]")
	model = sendLeftClick(model, copyX, copyY)

	if got := ctrl.Engine.Clipboard().ReadText(); !strings.Contains(got, "<!doctype bubbletea+vml>") {
		t.Fatalf("OSC-52 clipboard buffer missing VML source after [Copy]: %q", got)
	}
	if seq := ctrl.Engine.Clipboard().LastSequence(); !strings.HasPrefix(seq, "\x1b]52;c;") {
		t.Fatalf("expected OSC-52 escape sequence, got %q", seq)
	}
	copiedFrame := model.RenderHeadless(120, 36, true)
	if !strings.Contains(copiedFrame, "[Copied!]") {
		t.Fatalf("expected [Copied!] confirmation badge in Source Inspector")
	}
	// Close inspector
	updated, _ = model.Update(tea.KeyPressMsg{Code: tea.KeyEscape})
	model = updated.(*AppModel)

	// 5. Live Hover via MouseMotionMsg on /counter!
	if err := ctrl.Navigate("/counter"); err != nil {
		t.Fatalf("Navigate(/counter): %v", err)
	}
	var hoverEvents []fyrebridge.HoverEvent
	unsub := ctrl.Host.OnInput(func(_ fyrebridge.TabID, ev fyrebridge.InputEvent) {
		if h, ok := ev.(fyrebridge.HoverEvent); ok {
			hoverEvents = append(hoverEvents, h)
		}
	})
	defer unsub()

	frame := model.RenderHeadless(120, 36, true)
	incX, incY := findTextCell(t, frame, "+1")
	updated, _ = model.Update(tea.MouseMotionMsg{X: incX, Y: incY})
	model = updated.(*AppModel)
	if len(hoverEvents) == 0 || !hoverEvents[len(hoverEvents)-1].Hovering {
		t.Fatalf("expected HoverEvent{Hovering: true} on MouseMotionMsg over +1, got %+v", hoverEvents)
	}

	// 6. PasteMsg -> IMEEvent on /forms!
	if err := ctrl.Navigate("/forms"); err != nil {
		t.Fatalf("Navigate(/forms): %v", err)
	}
	model.pane = paneCanvas
	nameNode := ctrl.Session.Store.FindByAttrID("form-name")
	ctrl.Engine.SetFocus(ctrl.Session.ID, nameNode.ID)
	var imeEvents []fyrebridge.IMEEvent
	unsubIME := ctrl.Host.OnInput(func(_ fyrebridge.TabID, ev fyrebridge.InputEvent) {
		if im, ok := ev.(fyrebridge.IMEEvent); ok {
			imeEvents = append(imeEvents, im)
		}
	})
	defer unsubIME()

	updated, _ = model.Update(tea.PasteMsg{Content: " (Pasted)"})
	model = updated.(*AppModel)
	if len(imeEvents) == 0 || imeEvents[0].Text != " (Pasted)" {
		t.Fatalf("expected IMEEvent from PasteMsg, got %+v", imeEvents)
	}
	if !strings.HasSuffix(ctrl.StateSnapshot().FormName, " (Pasted)") {
		t.Fatalf("expected pasted text appended to FormName, got %q", ctrl.StateSnapshot().FormName)
	}

	// 7. Bubble Tea v2 live terminal query messages (OSC-11 light bg, color profile, kbd enhancements).
	updated, _ = model.Update(tea.BackgroundColorMsg{Color: color.RGBA{R: 250, G: 250, B: 250, A: 255}})
	model = updated.(*AppModel)
	if got := ctrl.Engine.Profile().ColorScheme; got != fyrebridge.ColorSchemeLight {
		t.Fatalf("ColorScheme after light BackgroundColorMsg = %q, want light", got)
	}
	updated, _ = model.Update(tea.ColorProfileMsg{Profile: colorprofile.ANSI256})
	model = updated.(*AppModel)
	if got := ctrl.Engine.Profile().ColorDepth; got != fyrebridge.ColorDepth256 {
		t.Fatalf("ColorDepth after ANSI256 ColorProfileMsg = %q, want 256", got)
	}
	updated, _ = model.Update(tea.KeyboardEnhancementsMsg{Flags: 3})
	model = updated.(*AppModel)
	if got := ctrl.Engine.Profile().KeyboardEnhancements; got != 3 {
		t.Fatalf("KeyboardEnhancements = %d, want 3", got)
	}
}

type failingWriter struct{}

func (failingWriter) Write([]byte) (int, error) {
	return 0, errors.New("clipboard tty write failed")
}

func TestAuditFixesControlsCopyHapticsFilePickerTextAreaShortModalIndicatorsAndNarrow(t *testing.T) {
	// 1. ALL 6 /controls Button Variants produce live visible feedback on click!
	ctrl := newTestController(t, "/controls")
	model := NewAppModel(ctrl, "/controls", 120, 36)

	// Verify View() requests KeyboardEnhancements so KeyboardEnhancementsMsg fires live!
	if !model.View().KeyboardEnhancements.ReportEventTypes {
		t.Fatalf("expected View().KeyboardEnhancements.ReportEventTypes == true")
	}

	variants := []struct {
		label string
		want  string
	}{
		{"Primary", "Activated PRIMARY button"},
		{"Secondary", "Activated SECONDARY button"},
		{"Tonal", "Activated TONAL button"},
		{"Outlined", "Activated OUTLINED button"},
		{"Danger", "Activated DANGER button"},
		{"Ghost", "Activated GHOST button"},
	}
	for i, tc := range variants {
		frame := model.RenderHeadless(120, 36, true)
		bx, by := findTextCell(t, frame, tc.label)
		model = sendLeftClick(model, bx, by)
		after := model.RenderHeadless(120, 36, true)
		if !strings.Contains(after, tc.want) {
			t.Fatalf("clicking %q did not update visible status (%q):\n%s", tc.label, tc.want, after)
		}
		if got := ctrl.StateSnapshot().ControlButtonClicks; got != i+1 {
			t.Fatalf("ControlButtonClicks after %q = %d, want %d", tc.label, got, i+1)
		}
	}

	// 2. Honest [Copy]: emits real tea.SetClipboard command + OSC-52 bytes, and NEVER lies on error!
	var clipBuf bytes.Buffer
	ctrl.Engine.Clipboard().SetWriter(&clipBuf)
	updated, _ := model.Update(tea.KeyPressMsg{Code: 'i', Text: "i"})
	model = updated.(*AppModel)
	inspFrame := model.RenderHeadless(120, 36, true)
	copyX, copyY := findTextCell(t, inspFrame, "[Copy]")
	updated, copyCmd := model.Update(tea.MouseClickMsg{X: copyX, Y: copyY, Button: tea.MouseLeft})
	model = updated.(*AppModel)
	if copyCmd == nil {
		t.Fatalf("expected non-nil tea.SetClipboard cmd when clicking [Copy]")
	}
	wantSrc := ctrl.CurrentVML()
	if gotMsg, wantMsg := copyCmd(), tea.SetClipboard(wantSrc)(); gotMsg != wantMsg {
		t.Fatalf("clipboard cmd produced %#v, want tea.SetClipboard(src)()=%#v", gotMsg, wantMsg)
	}
	if !strings.HasPrefix(clipBuf.String(), "\x1b]52;c;") {
		t.Fatalf("expected real OSC-52 bytes written to clipboard writer, got %q", clipBuf.String())
	}
	if !strings.Contains(model.RenderHeadless(120, 36, true), "[Copied!]") {
		t.Fatalf("expected [Copied!] after real clipboard write succeeded")
	}

	// Now attach a failing writer: [Copy] must return nil cmd and NOT flash [Copied!]!
	model.inspectorCopiedUntil = 0
	ctrl.Engine.Clipboard().SetWriter(failingWriter{})
	inspFrame = model.RenderHeadless(120, 36, true)
	copyX, copyY = findTextCell(t, inspFrame, "[Copy]")
	updated, failCmd := model.Update(tea.MouseClickMsg{X: copyX, Y: copyY, Button: tea.MouseLeft})
	model = updated.(*AppModel)
	if failCmd != nil {
		t.Fatalf("expected nil cmd when clipboard write fails, got %v", failCmd)
	}
	if strings.Contains(model.RenderHeadless(120, 36, true), "[Copied!]") {
		t.Fatalf("[Copy] falsely flashed [Copied!] despite clipboard write failure")
	}
	ctrl.Engine.Clipboard().SetWriter(nil)
	updated, _ = model.Update(tea.KeyPressMsg{Code: tea.KeyEscape})
	model = updated.(*AppModel)

	// 3. BellHaptics visual flash indicator + real BEL output, plus OSCNotifications output!
	if _, err := ctrl.Engine.InvokeCapability(fyrebubbletea.HapticsCapabilityID, "trigger", `{"style":"heavy"}`); err != nil {
		t.Fatalf("haptics invoke: %v", err)
	}
	if _, err := ctrl.Engine.InvokeCapability(fyrebubbletea.NotificationsCapabilityID, "post", `{"title":"Fyre","body":"Ready"}`); err != nil {
		t.Fatalf("notifications invoke: %v", err)
	}
	hapticFrame := model.RenderHeadless(120, 36, true)
	if !strings.Contains(hapticFrame, "HAPTIC") {
		t.Fatalf("expected visual HAPTIC flash badge in footer status bar:\n%s", hapticFrame)
	}
	_, drainCmd := model.Update(tickMsg(time.Now()))
	if drainCmd == nil {
		t.Fatalf("expected drained tea.Raw commands for BEL + OSC notification")
	}

	// 4. Short 50x14 terminal keeps Confirm/Prompt dialog OK/Cancel AND /navigation Modal Close visible,
	// AND Tab/Left/Right selects buttons on dialogs!
	shortModel := NewAppModel(ctrl, "/controls", 50, 14)
	activateByDOMID(t, ctrl, "dlg-open-confirm")
	shortConfirm := shortModel.RenderHeadless(50, 14, true)
	if lines := strings.Split(shortConfirm, "\n"); len(lines) > 14 {
		t.Fatalf("50x14 Confirm frame exceeded 14 rows (%d rows):\n%s", len(lines), shortConfirm)
	}
	if !strings.Contains(shortConfirm, "Enter · OK") || !strings.Contains(shortConfirm, "Esc · Cancel") {
		t.Fatalf("50x14 Confirm dialog clipped OK/Cancel buttons:\n%s", shortConfirm)
	}
	// Press Tab (select Cancel) -> Enter -> dialog responds Cancelled!
	updated, _ = shortModel.Update(tea.KeyPressMsg{Code: tea.KeyTab})
	shortModel = updated.(*AppModel)
	updated, _ = shortModel.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	shortModel = updated.(*AppModel)
	if ctrl.Session.ActiveDialog() != nil || !strings.Contains(ctrl.StateSnapshot().LastDialogResult, "Cancelled") {
		t.Fatalf("expected Tab+Enter on Confirm dialog to Cancel, active=%v res=%q",
			ctrl.Session.ActiveDialog(), ctrl.StateSnapshot().LastDialogResult)
	}

	// Re-open Confirm -> Right (Cancel) -> Left (OK) -> Enter -> Accepted!
	activateByDOMID(t, ctrl, "dlg-open-confirm")
	updated, _ = shortModel.Update(tea.KeyPressMsg{Code: tea.KeyRight})
	shortModel = updated.(*AppModel)
	updated, _ = shortModel.Update(tea.KeyPressMsg{Code: tea.KeyLeft})
	shortModel = updated.(*AppModel)
	updated, _ = shortModel.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	shortModel = updated.(*AppModel)
	if !strings.Contains(ctrl.StateSnapshot().LastDialogResult, "Accepted") {
		t.Fatalf("expected Right+Left+Enter to Accept Confirm dialog, got %q", ctrl.StateSnapshot().LastDialogResult)
	}

	// Prompt dialog at 50x14 keeps OK & Cancel visible and clickable!
	activateByDOMID(t, ctrl, "dlg-open-prompt")
	shortPrompt := shortModel.RenderHeadless(50, 14, true)
	if !strings.Contains(shortPrompt, "Enter · OK") || !strings.Contains(shortPrompt, "Esc · Cancel") {
		t.Fatalf("50x14 Prompt dialog clipped OK/Cancel buttons:\n%s", shortPrompt)
	}
	px, py := findTextCell(t, shortPrompt, "Esc · Cancel")
	shortModel = sendLeftClick(shortModel, px, py)
	if ctrl.Session.ActiveDialog() != nil {
		t.Fatalf("expected clicking Cancel on 50x14 Prompt dialog to dismiss it")
	}

	// /navigation Modal at 50x14 keeps Close Modal visible and clickable!
	_ = ctrl.Navigate("/navigation")
	activateByDOMID(t, ctrl, "nav-open-modal")
	shortModal := shortModel.RenderHeadless(50, 14, true)
	if !strings.Contains(shortModal, "Close Modal") {
		t.Fatalf("50x14 /navigation Modal clipped Close Modal button:\n%s", shortModal)
	}
	mx, my := findTextCell(t, shortModal, "Close Modal")
	shortModel = sendLeftClick(shortModel, mx, my)
	if ctrl.StateSnapshot().NavModalOpen {
		t.Fatalf("expected clicking Close Modal at 50x14 to close modal")
	}

	// 5. <TextArea> in AppModel: Enter inserts newline (NOT FocusNext!), Up/Down don't scroll canvas!
	ctrl.Host.RegisterStaticRoute("/textarea-test", `<!doctype bubbletea+vml><vml><body>
		<VStack spacing="0">
			<TextArea id="ta-box" label="Editor" rows="3" value="hello"/>
			<Button id="ta-next">Next Button</Button>
			<Text>Filler 1</Text><Text>Filler 2</Text><Text>Filler 3</Text>
			<Text>Filler 4</Text><Text>Filler 5</Text><Text>Filler 6</Text>
			<Text>Filler 7</Text><Text>Filler 8</Text><Text>Filler 9</Text>
			<Text>Filler 10</Text><Text>Filler 11</Text><Text>Filler 12</Text>
		</VStack>
	</body></vml>`)
	if err := ctrl.Navigate("/textarea-test"); err != nil {
		t.Fatalf("Navigate(/textarea-test): %v", err)
	}
	taModel := NewAppModel(ctrl, "/textarea-test", 80, 14)
	taModel.pane = paneCanvas
	taNode := ctrl.Session.Store.FindByAttrID("ta-box")
	ctrl.Engine.SetFocus(ctrl.Session.ID, taNode.ID)
	_ = taModel.RenderHeadless(80, 14, true)

	updated, _ = taModel.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	taModel = updated.(*AppModel)
	if ctrl.Session.FocusedNodeID() != taNode.ID {
		t.Fatalf("Enter inside <TextArea> moved focus away from TextArea!")
	}
	for _, r := range "world" {
		updated, _ = taModel.Update(tea.KeyPressMsg{Code: r, Text: string(r)})
		taModel = updated.(*AppModel)
	}
	if got := ctrl.Session.Store.Node(taNode.ID).ControlState.Text; got != "hello\nworld" {
		t.Fatalf("<TextArea> value after Enter + 'world' = %q, want \"hello\\nworld\"", got)
	}
	// Up/Down inside <TextArea> must move text cursor and NOT scroll canvas!
	ctrl.Session.SetScrollOffset(0)
	updated, _ = taModel.Update(tea.KeyPressMsg{Code: tea.KeyDown})
	taModel = updated.(*AppModel)
	if ctrl.Session.ScrollOffset() != 0 {
		t.Fatalf("Down arrow inside <TextArea> fell through to canvas scroll (offset=%d)", ctrl.Session.ScrollOffset())
	}
	updated, _ = taModel.Update(tea.KeyPressMsg{Code: tea.KeyUp})
	taModel = updated.(*AppModel)
	updated, _ = taModel.Update(tea.KeyPressMsg{Code: '!', Text: "!"})
	taModel = updated.(*AppModel)
	if got := ctrl.Session.Store.Node(taNode.ID).ControlState.Text; got != "hello!\nworld" {
		t.Fatalf("Up arrow inside <TextArea> did not move cursor to line 0, got %q", got)
	}

	// 6. /indicators Load Spike animates smoothly across ticks (does NOT reset transition tracker)!
	if err := ctrl.Navigate("/indicators"); err != nil {
		t.Fatalf("Navigate(/indicators): %v", err)
	}
	cpuPctRe := regexp.MustCompile(`CPU\s+\S+\s+(\d+)%`)
	extractCPU := func(frame string) int {
		m := cpuPctRe.FindStringSubmatch(frame)
		if len(m) < 2 {
			t.Fatalf("could not find CPU percentage in /indicators frame:\n%s", frame)
		}
		n, _ := strconv.Atoi(m[1])
		return n
	}
	ind0 := ansi.Strip(fyrebubbletea.RenderSession(ctrl.Engine, ctrl.Session, 90, 28, 0).Content)
	if got := extractCPU(ind0); got != 72 {
		t.Fatalf("initial /indicators CPU = %d%%, want 72%%", got)
	}
	activateByDOMID(t, ctrl, "ind-pulse")
	ind1 := ansi.Strip(fyrebubbletea.RenderSession(ctrl.Engine, ctrl.Session, 90, 28, 1).Content)
	midCPU := extractCPU(ind1)
	if midCPU <= 72 || midCPU >= 94 {
		t.Fatalf("expected smooth intermediate CPU transition at tick 1 (72 < cpu < 94), got %d%%", midCPU)
	}
	indFinal := ansi.Strip(fyrebubbletea.RenderSession(ctrl.Engine, ctrl.Session, 90, 28, 20).Content)
	if got := extractCPU(indFinal); got != 94 {
		t.Fatalf("expected CPU to settle at 94%% after 20 ticks, got %d%%", got)
	}

	// 7. /vss card title & /collections list card title update cleanly on toggle/click!
	if err := ctrl.Navigate("/vss"); err != nil {
		t.Fatalf("Navigate(/vss): %v", err)
	}
	activateByDOMID(t, ctrl, "vss-toggle-compact")
	vssTitleNode := ctrl.Session.Store.FindByAttrID("vss-card-title")
	if vssTitleNode == nil || !strings.Contains(vssTitleNode.TextContent(), "Compact (normal border)") {
		t.Fatalf("/vss card title DOM stayed stale after Compact toggle: %+v", vssTitleNode)
	}
	vssPlain := ansi.Strip(fyrebubbletea.RenderSession(ctrl.Engine, ctrl.Session, 92, 30, 0).Content)
	if strings.Contains(vssPlain, "(Default)") || !strings.Contains(vssPlain, "Compact") {
		t.Fatalf("/vss card title rendered stale after Compact toggle:\n%s", vssPlain)
	}
	activateByDOMID(t, ctrl, "vss-toggle-highlight")
	vssTitleNode = ctrl.Session.Store.FindByAttrID("vss-card-title")
	if vssTitleNode == nil || !strings.Contains(vssTitleNode.TextContent(), "Compact + Highlight") {
		t.Fatalf("/vss card title DOM stayed stale after Highlight toggle: %+v", vssTitleNode)
	}
	vssPlain = ansi.Strip(fyrebubbletea.RenderSession(ctrl.Engine, ctrl.Session, 120, 30, 0).Content)
	if !strings.Contains(vssPlain, "Compact + Highlight") {
		t.Fatalf("/vss card title stayed stale after Highlight toggle:\n%s", vssPlain)
	}

	if err := ctrl.Navigate("/collections"); err != nil {
		t.Fatalf("Navigate(/collections): %v", err)
	}
	collModel := NewAppModel(ctrl, "/collections", 120, 36)
	collFrame := collModel.RenderHeadless(120, 36, true)
	sx, sy := findTextCell(t, collFrame, "Fyre SwiftUI")
	collModel = sendLeftClick(collModel, sx, sy)
	collAfter := collModel.RenderHeadless(120, 36, true)
	if !strings.Contains(collAfter, "Selectable List (selected: swiftui)") {
		t.Fatalf("/collections list card title stayed stale after row click:\n%s", collAfter)
	}

	// 8. Narrow (36..58 cols) compact top bar [i] click + aligned Source Inspector compact tabs/[Cp]
	// + tiny (< 36x12) zero-overflow check!
	for _, w := range []int{36, 44, 52, 58} {
		nm := NewAppModel(ctrl, "/counter", w, 20)
		_ = ctrl.Navigate("/counter")
		f := nm.RenderHeadless(w, 20, true)
		ix, iy := findTextCell(t, f, "[i]")
		nm = sendLeftClick(nm, ix, iy)
		if !nm.inspectorOpen {
			t.Fatalf("width=%d: clicking [i] in compact top bar did not open Source Inspector", w)
		}
		inspF := nm.RenderHeadless(w, 20, true)
		for lnIdx, ln := range strings.Split(inspF, "\n") {
			if lw := lipgloss.Width(ln); lw > w {
				t.Errorf("width=%d inspector line %d overflowed (%d > %d): %q", w, lnIdx+1, lw, w, ln)
			}
		}
		t2x, t2y := findTextCell(t, inspF, "[2]VSS")
		nm = sendLeftClick(nm, t2x, t2y)
		if nm.inspectorTab != 1 {
			t.Fatalf("width=%d: clicking [2]VSS hit-rect drifted (inspectorTab=%d, want 1)", w, nm.inspectorTab)
		}
		inspF = nm.RenderHeadless(w, 20, true)
		cpx, cpy := findTextCell(t, inspF, "[Cp]")
		up2, cpCmd := nm.Update(tea.MouseClickMsg{X: cpx, Y: cpy, Button: tea.MouseLeft})
		nm = up2.(*AppModel)
		if cpCmd == nil {
			t.Fatalf("width=%d: clicking [Cp] hit-rect missed or did not emit clipboard cmd", w)
		}
		if !strings.Contains(nm.RenderHeadless(w, 20, true), "[Ok!]") {
			t.Fatalf("width=%d: expected [Ok!] confirmation after narrow [Cp] click", w)
		}
	}

	// Tiny terminals < 36x12 must render cleanly with ZERO horizontal or vertical overflow!
	for _, sz := range [][2]int{{30, 10}, {24, 8}} {
		tm := NewAppModel(ctrl, "/counter", sz[0], sz[1])
		out := tm.RenderHeadless(sz[0], sz[1], true)
		lines := strings.Split(out, "\n")
		if len(lines) > sz[1] {
			t.Fatalf("tiny %dx%d overflowed vertically: %d > %d", sz[0], sz[1], len(lines), sz[1])
		}
		for i, ln := range lines {
			if lw := lipgloss.Width(ln); lw > sz[0] {
				t.Errorf("tiny %dx%d line %d overflowed horizontally (%d > %d): %q", sz[0], sz[1], i+1, lw, sz[0], ln)
			}
		}
	}

	// 9. TUIFilePicker keyboard interaction inside AppModel!
	fpDir := t.TempDir()
	fpFile := filepath.Join(fpDir, "sample.vml")
	if err := os.WriteFile(fpFile, []byte("<vml/>"), 0o644); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	if err := ctrl.Engine.FilePicker().Open(fpDir); err != nil {
		t.Fatalf("FilePicker.Open: %v", err)
	}
	fpModel := NewAppModel(ctrl, "/counter", 90, 24)
	fpFrame := fpModel.RenderHeadless(90, 24, true)
	if !strings.Contains(fpFrame, "sample.vml") {
		t.Fatalf("expected TUIFilePicker modal rendered inside AppModel:\n%s", fpFrame)
	}
	updated, _ = fpModel.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	fpModel = updated.(*AppModel)
	if ctrl.Engine.FilePicker().IsOpen() || ctrl.Engine.FilePicker().SelectedPath() != fpFile {
		t.Fatalf("expected Enter in TUIFilePicker to select %q and close modal, got open=%v sel=%q",
			fpFile, ctrl.Engine.FilePicker().IsOpen(), ctrl.Engine.FilePicker().SelectedPath())
	}

	// 10. Tier 2 per-origin lifecycle disk cache enabled by default AND ShowcaseController.Close() closes Host!
	if gotDir := ctrl.Engine.LifecycleStore.CacheDir(); gotDir == "" {
		t.Fatalf("expected default ShowcaseController to enable Tier 2 disk lifecycle cache")
	}
	diskDir := t.TempDir()
	p := fyrebridge.DefaultClientProfile()
	p.Cols, p.Rows = 100, 30
	diskCtrl, err := NewShowcaseControllerWithCacheDir(p, "/lifecycle", diskDir)
	if err != nil {
		t.Fatalf("NewShowcaseControllerWithCacheDir: %v", err)
	}
	entries, err := os.ReadDir(diskDir)
	if err != nil || len(entries) == 0 {
		t.Fatalf("expected Tier 2 lifecycle template persisted to disk dir %q, got entries=%v err=%v", diskDir, entries, err)
	}
	diskHost := diskCtrl.Host
	diskCtrl.Close()
	if _, err := diskHost.CreateTab(""); !errors.Is(err, fyrebridge.ErrTabNotFound) {
		t.Fatalf("expected ShowcaseController.Close() to close Host, CreateTab err=%v", err)
	}
}


