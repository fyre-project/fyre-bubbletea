package fyrebubbletea

import (
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/fyre-project/fyre-bubbletea/pkg/fyrebridge"
)

func TestStoreAppliesAllRenderOps(t *testing.T) {
	store := NewStore()

	// 1. ReplaceRootOp + SetInternedStylesOp
	root := &fyrebridge.SubtreeNode{
		ID:   1,
		Kind: fyrebridge.NodeKindElement,
		Tag:  "VStack",
		Children: []*fyrebridge.SubtreeNode{
			{
				ID:         2,
				Kind:       fyrebridge.NodeKindElement,
				Tag:        "Text",
				Attributes: map[string]string{"id": "greeting"},
				Children: []*fyrebridge.SubtreeNode{
					{ID: 3, Kind: fyrebridge.NodeKindText, Text: "Hello"},
				},
			},
			{
				ID:         4,
				Kind:       fyrebridge.NodeKindElement,
				Tag:        "Button",
				Attributes: map[string]string{"id": "act"},
				Children: []*fyrebridge.SubtreeNode{
					{ID: 5, Kind: fyrebridge.NodeKindText, Text: "Go"},
				},
			},
		},
	}

	store.ApplyCommit(fyrebridge.RenderCommit{
		Revision:   1,
		StyleTable: []string{"Bold(true)", `Foreground("#38BDF8")`},
		Ops: []fyrebridge.RenderOp{
			fyrebridge.ReplaceRootOp{Root: root},
			fyrebridge.SetInternedStylesOp{NodeID: 2, Indices: []int{0, 1}},
		},
	})

	if store.NodeCount() != 5 {
		t.Fatalf("NodeCount = %d, want 5", store.NodeCount())
	}
	if store.Revision() != 1 {
		t.Fatalf("Revision = %d, want 1", store.Revision())
	}
	if got := store.Node(2).ResolvedStyles; len(got) != 2 || got[0] != "Bold(true)" || got[1] != `Foreground("#38BDF8")` {
		t.Fatalf("ResolvedStyles = %v", got)
	}

	// 2. CreateNodeOp + InsertChildOp (BeforeID & AfterID & Index) + SetTextOp + SetAttributeOp + RemoveAttributeOp
	staged := &fyrebridge.SubtreeNode{
		ID:   10,
		Kind: fyrebridge.NodeKindElement,
		Tag:  "Badge",
		Children: []*fyrebridge.SubtreeNode{
			{ID: 11, Kind: fyrebridge.NodeKindText, Text: "NEW"},
		},
	}
	store.ApplyCommit(fyrebridge.RenderCommit{
		Revision: 2,
		Ops: []fyrebridge.RenderOp{
			fyrebridge.CreateNodeOp{Node: staged},
			fyrebridge.InsertChildOp{ParentID: 1, ChildID: 10, BeforeID: 4},
			fyrebridge.SetTextOp{NodeID: 3, Text: "Hello Bubble Tea"},
			fyrebridge.SetAttributeOp{NodeID: 4, Name: "disabled", Value: "true"},
			fyrebridge.SetControlStateOp{NodeID: 4, State: fyrebridge.BoolControlState(true)},
			fyrebridge.SetFocusOp{NodeID: 4},
		},
	})

	if store.NodeCount() != 7 {
		t.Fatalf("NodeCount after insert = %d, want 7", store.NodeCount())
	}
	if got := store.Node(3).Text; got != "Hello Bubble Tea" {
		t.Fatalf("SetTextOp text = %q, want Hello Bubble Tea", got)
	}
	if got := store.Root().Children[1].ID; got != 10 {
		t.Fatalf("InsertChildOp BeforeID order: child[1].ID = %d, want 10", got)
	}
	btn := store.Node(4)
	if !btn.InteractionStates.Has(fyrebridge.InteractionDisabled) {
		t.Fatalf("expected disabled InteractionState after SetAttributeOp")
	}
	if !btn.InteractionStates.Has(fyrebridge.InteractionFocus) || store.FocusedNodeID() != 4 {
		t.Fatalf("expected node 4 focused after SetFocusOp")
	}
	if btn.ControlState == nil || !btn.ControlState.Bool {
		t.Fatalf("expected BoolControlState(true) on node 4")
	}

	// 3. RemoveAttributeOp + SetInteractionStatesOp + ClearStylesOp + RemoveNodeOp
	store.ApplyCommit(fyrebridge.RenderCommit{
		Revision: 3,
		Ops: []fyrebridge.RenderOp{
			fyrebridge.RemoveAttributeOp{NodeID: 4, Name: "disabled"},
			fyrebridge.SetInteractionStatesOp{NodeID: 4, States: fyrebridge.InteractionHover},
			fyrebridge.ClearStylesOp{NodeID: 2},
			fyrebridge.RemoveNodeOp{NodeID: 10},
		},
	})

	if store.NodeCount() != 5 {
		t.Fatalf("NodeCount after RemoveNodeOp = %d, want 5", store.NodeCount())
	}
	if store.Node(10) != nil || store.Node(11) != nil {
		t.Fatalf("expected node 10 and descendant 11 removed from O(1) index")
	}
	if len(store.Node(2).ResolvedStyles) != 0 {
		t.Fatalf("expected ClearStylesOp to clear ResolvedStyles")
	}
	if store.FocusedNodeID() != 0 {
		t.Fatalf("expected focus cleared when SetInteractionStatesOp omitted InteractionFocus")
	}
}

func TestStoreConcurrentSafety(t *testing.T) {
	store := NewStore()
	store.ApplyCommit(fyrebridge.RenderCommit{
		Revision: 1,
		Ops: []fyrebridge.RenderOp{
			fyrebridge.ReplaceRootOp{Root: &fyrebridge.SubtreeNode{
				ID:   1,
				Kind: fyrebridge.NodeKindElement,
				Tag:  "Text",
				Children: []*fyrebridge.SubtreeNode{
					{ID: 2, Kind: fyrebridge.NodeKindText, Text: "init"},
				},
			}},
		},
	})

	var seq atomic.Uint64
	seq.Store(1)
	var wg sync.WaitGroup
	for i := 0; i < 4; i++ {
		wg.Add(2)
		go func(id int) {
			defer wg.Done()
			for j := 0; j < 50; j++ {
				store.ApplyCommit(fyrebridge.RenderCommit{
					Revision: seq.Add(1),
					Ops: []fyrebridge.RenderOp{
						fyrebridge.SetTextOp{NodeID: 2, Text: "updated"},
					},
				})
			}
		}(i)
		go func() {
			defer wg.Done()
			for j := 0; j < 50; j++ {
				_ = store.BodySnapshot()
				_ = store.NodeCount()
				_ = store.Diagnostics()
			}
		}()
	}
	wg.Wait()
}

func TestLipGlossStyleParserValidAndInvalid(t *testing.T) {
	// Dot chaining + semicolon mixed parsing.
	stmts := ParseStyleStatements(`.Bold(true).Foreground("#38BDF8").Padding(1, 2); Border("rounded"); BorderForeground("cyan")`)
	want := []string{
		`Bold(true)`,
		`Foreground("#38BDF8")`,
		`Padding(1, 2)`,
		`Border("rounded")`,
		`BorderForeground("cyan")`,
	}
	if len(stmts) != len(want) {
		t.Fatalf("ParseStyleStatements len=%d (%v), want %d (%v)", len(stmts), stmts, len(want), want)
	}
	for i := range want {
		if stmts[i] != want[i] {
			t.Errorf("stmt[%d] = %q, want %q", i, stmts[i], want[i])
		}
	}

	// Valid modifiers apply cleanly with zero diagnostics.
	style, hints := ApplyModifiers(lipgloss.NewStyle(), []string{
		`Foreground("#38BDF8")`,
		`Background("#181A24")`,
		`Bold(true)`,
		`Italic(true)`,
		`Underline(true)`,
		`Faint(false)`,
		`Reverse(false)`,
		`Strikethrough(false)`,
		`Border("double")`,
		`BorderForeground("emerald")`,
		`BorderBackground("#000000")`,
		`Padding(1, 2, 1, 2)`,
		`Margin(1, 2)`,
		`Width(40)`,
		`MaxWidth(60)`,
		`Height(10)`,
		`Align("center")`,
		`AlignVertical("middle")`,
		`FocusBorder("#FBBF24")`,
		`FocusForeground("#FFFFFF")`,
		`FocusBackground("#4F46E5")`,
	})
	if len(hints.Diagnostics) != 0 {
		t.Fatalf("expected 0 diagnostics for valid modifiers, got %+v", hints.Diagnostics)
	}
	if !style.GetBold() || !style.GetItalic() || !style.GetUnderline() {
		t.Errorf("expected bold/italic/underline enabled")
	}
	if !hints.HasBorder || hints.BorderKind != "double" {
		t.Errorf("expected double border hint, got %+v", hints)
	}
	if hints.Width != 40 || hints.MaxWidth != 60 || hints.Height != 10 {
		t.Errorf("unexpected dimension hints: %+v", hints)
	}
	if hints.Align != "center" || hints.AlignVertical != "center" {
		t.Errorf("unexpected alignment hints: %+v", hints)
	}

	// `reset;` clears prior styles and keeps subsequent modifiers.
	resetStyle, resetHints := ApplyModifiers(lipgloss.NewStyle(), []string{
		`Bold(true)`,
		`Border("double")`,
		`reset;`,
		`Border("ascii")`,
		`Italic(true)`,
	})
	if !resetHints.WasReset {
		t.Errorf("expected WasReset=true")
	}
	if resetStyle.GetBold() {
		t.Errorf("expected Bold cleared by reset;")
	}
	if !resetStyle.GetItalic() || resetHints.BorderKind != "ascii" {
		t.Errorf("expected post-reset modifiers applied: italic=%v border=%q", resetStyle.GetItalic(), resetHints.BorderKind)
	}

	// Invalid modifiers & invalid arguments emit non-fatal warnings and never panic.
	_, badHints := ApplyModifiers(lipgloss.NewStyle(), []string{
		`UnknownGlow(99)`,
		`Foreground("not-a-color")`,
		`Padding(-5)`,
		`Border("sparkles")`,
		`broken syntax`,
	})
	if len(badHints.Diagnostics) != 5 {
		t.Fatalf("expected 5 diagnostics for 5 invalid statements, got %d: %+v", len(badHints.Diagnostics), badHints.Diagnostics)
	}

	// Non-Unicode downgrades rounded borders to ASCII; Mono suppresses colors.
	monoStyle, monoHints := ApplyModifiersWithOptions(
		lipgloss.NewStyle(),
		[]string{`Foreground("#FF0000")`, `Border("rounded")`},
		StyleApplyOptions{ColorDepth: fyrebridge.ColorDepthMono, Unicode: false},
	)
	if len(monoHints.Diagnostics) != 0 {
		t.Fatalf("unexpected diagnostics in mono/ascii mode: %+v", monoHints.Diagnostics)
	}
	if monoStyle.GetBorderStyle() != lipgloss.ASCIIBorder() {
		t.Errorf("expected ASCII border fallback when Unicode=false")
	}
	if _, ok := monoStyle.GetForeground().(lipgloss.NoColor); !ok && monoStyle.GetForeground() != nil {
		t.Errorf("expected no foreground color in mono mode, got %T", monoStyle.GetForeground())
	}
}

func TestDialectCapabilitiesAndSupports(t *testing.T) {
	caps := DialectCapabilities()
	if caps.Dialect != fyrebridge.Dialect {
		t.Fatalf("Dialect = %q, want %q", caps.Dialect, fyrebridge.Dialect)
	}
	if !caps.SupportedElements["Table"] || !caps.SupportedElements["Sparkline"] {
		t.Fatalf("expected Table and Sparkline in SupportedElements")
	}
	if !caps.SupportedModifiers["Border"] || !caps.SupportedModifiers["FocusBorder"] {
		t.Fatalf("expected Border and FocusBorder in SupportedModifiers")
	}
	if !caps.SupportsModifierSignature(`Border("rounded")`) {
		t.Errorf(`expected SupportsModifierSignature(Border("rounded")) == true`)
	}
	if caps.SupportsModifierSignature(`FakeModifier(123)`) {
		t.Errorf(`expected SupportsModifierSignature(FakeModifier(123)) == false`)
	}
}

func TestRenderLifecycleOverlayAndDialog(t *testing.T) {
	host := fyrebridge.NewLocalVMLMockHost()
	host.RegisterStaticRoute("/home", `<!doctype bubbletea+vml>
<vml>
  <head>
    <title>Home</title>
    <template name="error" presentation="replace">
      <VStack spacing="1">
        <Text>Custom Live Error (HTTP <Span context="statusCode"/>)</Text>
        <Text context="errorMessage">fallback</Text>
        <Button id="retry-btn" action="retry">Retry Now</Button>
      </VStack>
    </template>
  </head>
  <body><Text>Home Loaded</Text></body>
</vml>`)
	host.RegisterFailingRoute("/boom", 503, "Database maintenance")

	eng := NewEngine(host, fyrebridge.DefaultClientProfile())
	defer eng.Close()

	sess, err := eng.CreateTab("/home")
	if err != nil {
		t.Fatalf("CreateTab(/home) failed: %v", err)
	}

	// Trigger HTTP 503 failure -> Tier 1 live <head> template renders with context interpolation!
	if err := eng.Navigate(sess.ID, "/boom"); err == nil {
		t.Fatalf("expected /boom navigation error")
	}
	res := RenderSession(eng, sess, 80, 24, 0)
	plain := ansi.Strip(res.Content)
	if res.ActiveLifecycleTier != fyrebridge.LifecycleTierLive {
		t.Fatalf("ActiveLifecycleTier = %v, want Tier 1 (live)", res.ActiveLifecycleTier)
	}
	if !strings.Contains(plain, "503") || !strings.Contains(plain, "Database maintenance") || !strings.Contains(plain, "Retry Now") {
		t.Fatalf("lifecycle overlay missing expected context interpolation:\n%s", plain)
	}

	// Now fix /boom and activate the focused Retry button via Engine.ActivateFocused!
	host.RegisterStaticRoute("/boom", `<!doctype bubbletea+vml><vml><body><Text>Recovered OK</Text></body></vml>`)
	if err := eng.ActivateFocused(sess.ID); err != nil {
		t.Fatalf("ActivateFocused(retry) failed: %v", err)
	}
	resAfter := RenderSession(eng, sess, 80, 24, 0)
	if !strings.Contains(ansi.Strip(resAfter.Content), "Recovered OK") {
		t.Fatalf("expected Recovered OK after activating retry button, got:\n%s", ansi.Strip(resAfter.Content))
	}

	// Request a Prompt dialog and verify overlay renders & responds cleanly.
	reqID := host.RequestDialog(sess.ID, fyrebridge.DialogRequest{
		Kind:         fyrebridge.DialogPrompt,
		Title:        "Tag Release",
		Message:      "Provide release tag:",
		DefaultValue: "v2.0.0",
	})
	dlgRes := RenderSession(eng, sess, 80, 24, 0)
	if !dlgRes.HasDialog || !strings.Contains(ansi.Strip(dlgRes.Content), "Tag Release") || !strings.Contains(ansi.Strip(dlgRes.Content), "v2.0.0") {
		t.Fatalf("dialog overlay did not render expected prompt:\n%s", ansi.Strip(dlgRes.Content))
	}
	if err := eng.RespondDialog(sess.ID, true, "v2.1.0"); err != nil {
		t.Fatalf("RespondDialog failed: %v", err)
	}
	if resp, ok := host.DialogResponseFor(reqID); !ok || !resp.Accepted || resp.Value != "v2.1.0" {
		t.Fatalf("unexpected dialog response recorded: %+v (ok=%v)", resp, ok)
	}
}

func TestRendererFormattersMarkdownWidgetsAndFocusCycle(t *testing.T) {
	host := fyrebridge.NewLocalVMLMockHost()
	host.RegisterStaticRoute("/widgets", `<!doctype bubbletea+vml>
<vml>
  <head><title>Widgets</title></head>
  <body>
    <VStack spacing="1">
      <Text id="cur-usd" format="currency" currency="USD" value="1234.5"/>
      <Text id="cur-eur" format="currency" currency="EUR" value="987.25"/>
      <Text id="pct" format="percent" value="0.875"/>
      <Text id="num" format="number" value="42000"/>
      <Markdown>
# Heading
**Strong** and `+"`code`"+`
- Bullet one
      </Markdown>
      <Sparkline label="Load" values="10,30,60,90,45"/>
      <BarChart data="API:80,DB:55"/>
      <Spinner id="spin" kind="minidot" label="Working"/>
      <Button id="b1">One</Button>
      <Button id="b2">Two</Button>
    </VStack>
  </body>
</vml>`)

	eng := NewEngine(host, fyrebridge.DefaultClientProfile())
	defer eng.Close()

	sess, err := eng.CreateTab("/widgets")
	if err != nil {
		t.Fatalf("CreateTab failed: %v", err)
	}

	r0 := RenderSession(eng, sess, 80, 30, 0)
	if len(r0.Diagnostics) != 0 {
		t.Fatalf("unexpected diagnostics: %+v", r0.Diagnostics)
	}
	plain0 := ansi.Strip(r0.Content)
	for _, want := range []string{"$1,234.50", "€987.25", "87.5%", "42,000", "Heading", "Strong", "Bullet one", "Load:", "API", "DB", "Working"} {
		if !strings.Contains(plain0, want) {
			t.Errorf("rendered output missing %q:\n%s", want, plain0)
		}
	}

	// Spinner advances across ticks when ReducedMotion is false.
	r3 := RenderSession(eng, sess, 80, 30, 3)
	if ansi.Strip(r3.Content) == plain0 {
		t.Errorf("expected spinner output to advance between tick 0 and tick 3")
	}

	// Focus cycle moves between b1 and b2.
	if len(r0.FocusableIDs) != 2 {
		t.Fatalf("FocusableIDs len = %d, want 2", len(r0.FocusableIDs))
	}
	b1 := sess.Store.FindByAttrID("b1").ID
	b2 := sess.Store.FindByAttrID("b2").ID
	eng.SetFocus(sess.ID, b1)
	if got := eng.FocusNext(sess.ID); got != b2 {
		t.Fatalf("FocusNext = %d, want b2 (%d)", got, b2)
	}
	if got := eng.FocusPrev(sess.ID); got != b1 {
		t.Fatalf("FocusPrev = %d, want b1 (%d)", got, b1)
	}
}

