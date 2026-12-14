package fyrebubbletea

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"hash/crc32"
	"image/color"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"
	"unicode/utf8"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/colorprofile"
	"github.com/charmbracelet/x/ansi"

	"github.com/fyre-project/fyre-bubbletea/pkg/fyrebridge"
)

func newParityEngine(t *testing.T) (*fyrebridge.LocalVMLMockHost, *Engine) {
	t.Helper()
	host := fyrebridge.NewLocalVMLMockHost()
	profile := fyrebridge.DefaultClientProfile()
	profile.Cols = 100
	profile.Rows = 32
	eng := NewEngine(host, profile)
	t.Cleanup(func() {
		eng.Close()
		host.Close()
	})
	return host, eng
}

// 1. DialectManifest boot emission & dynamic refresh on custom registrations.
func TestEngineBootEmitsDialectManifestAndRefreshes(t *testing.T) {
	host, eng := newParityEngine(t)

	m, err := host.QueryDialectManifest()
	if err != nil {
		t.Fatalf("QueryDialectManifest on boot: %v", err)
	}
	if m.Dialect != "bubbletea" || m.ContentType != fyrebridge.VMLMediaType || m.VSSMediaType != fyrebridge.VSSMediaType {
		t.Fatalf("unexpected manifest identity: %+v", m)
	}
	hasLink, hasCanvas := false, false
	for _, el := range m.Elements {
		if el.TagName == "Link" {
			hasLink = true
		}
		if el.TagName == "Canvas" {
			hasCanvas = true
		}
	}
	if !hasLink || !hasCanvas {
		t.Fatalf("expected Link (%v) and Canvas (%v) in boot DialectManifest", hasLink, hasCanvas)
	}
	if len(m.CapabilityIDs) < 4 {
		t.Fatalf("expected >= 4 built-in capabilities in manifest, got %v", m.CapabilityIDs)
	}

	// Register custom element + custom native function -> manifest automatically refreshes!
	if err := eng.Elements.RegisterElement("SparkCard", ElementDescriptor{
		TagName:            "SparkCard",
		ObservedAttributes: []string{"metric"},
		DefaultARIARole:    "region",
	}, func(_ *fyrebridge.SubtreeNode, _ *RenderContext, _ int) string { return "SPARK" }); err != nil {
		t.Fatalf("RegisterElement: %v", err)
	}
	eng.Elements.RegisterFunction("sparkPing", func(_ fyrebridge.TabID, _ fyrebridge.NodeID, _ string) (string, error) {
		return `{"pong":true}`, nil
	})

	refreshed, err := host.QueryDialectManifest()
	if err != nil {
		t.Fatalf("QueryDialectManifest after refresh: %v", err)
	}
	foundElem, foundFn := false, false
	for _, el := range refreshed.Elements {
		if el.TagName == "SparkCard" {
			foundElem = true
		}
	}
	for _, fn := range refreshed.NativeFunctions {
		if fn == "sparkPing" {
			foundFn = true
		}
	}
	if !foundElem || !foundFn {
		t.Fatalf("expected refreshed manifest to include SparkCard (%v) and sparkPing (%v)", foundElem, foundFn)
	}
}

// 2. All 4 built-in TUI capabilities + custom Capability via cgo hook.
type echoCapability struct{}

func (echoCapability) ID() string { return "echo-test" }
func (echoCapability) Invoke(method, payloadJSON string) (string, error) {
	return fmt.Sprintf(`{"echoMethod":%q,"payload":%s}`, method, payloadJSON), nil
}

func TestBuiltInAndCustomCapabilitiesEndToEnd(t *testing.T) {
	host, eng := newParityEngine(t)

	// 2a. OSC52Clipboard (`fyre.clipboard`)
	var clipOut bytes.Buffer
	eng.Clipboard().SetWriter(&clipOut)
	res, err := host.InvokeCapability(ClipboardCapabilityID, "write", `{"text":"fyre-clip"}`)
	if err != nil || !strings.Contains(res, `"ok":true`) {
		t.Fatalf("fyre.clipboard write failed: res=%q err=%v", res, err)
	}
	if eng.Clipboard().ReadText() != "fyre-clip" {
		t.Fatalf("clipboard ReadText = %q, want fyre-clip", eng.Clipboard().ReadText())
	}
	if !strings.HasPrefix(clipOut.String(), "\x1b]52;c;") {
		t.Fatalf("expected OSC-52 sequence written, got %q", clipOut.String())
	}
	readRes, err := eng.InvokeCapability(ClipboardCapabilityID, "read", `{}`)
	if err != nil || !strings.Contains(readRes, "fyre-clip") {
		t.Fatalf("fyre.clipboard read = %q, err = %v", readRes, err)
	}

	// 2b. BellHaptics (`fyre.haptics`)
	var bellOut bytes.Buffer
	eng.Haptics().SetWriter(&bellOut)
	hapRes, err := host.InvokeCapability(HapticsCapabilityID, "trigger", `{"style":"heavy"}`)
	if err != nil || !strings.Contains(hapRes, `"ok":true`) || !strings.Contains(hapRes, `"visualFlash":true`) {
		t.Fatalf("fyre.haptics trigger failed: res=%q err=%v", hapRes, err)
	}
	if bellOut.String() != "\x07" || !eng.Haptics().ConsumeVisualFlash() || eng.Haptics().BellCount() != 1 {
		t.Fatalf("expected BEL byte & visual flash flag, got out=%q count=%d", bellOut.String(), eng.Haptics().BellCount())
	}
	if _, err := eng.InvokeCapability(HapticsCapabilityID, "trigger", `{"style":"bogus"}`); err == nil {
		t.Fatalf("expected invalid haptic style rejected")
	}

	// 2c. OSCNotifications (`fyre.notifications`: requestPermission + post across OSC-9/777/99)
	permRes, err := eng.InvokeCapability(NotificationsCapabilityID, "requestPermission", `{}`)
	if err != nil || !strings.Contains(permRes, `"status":"granted"`) {
		t.Fatalf("fyre.notifications requestPermission = %q, err = %v", permRes, err)
	}
	var notifOut bytes.Buffer
	eng.Notifications().SetWriter(&notifOut)
	for _, proto := range []string{"osc9", "osc777", "osc99"} {
		payload := fmt.Sprintf(`{"title":"Build","body":"Passed","protocol":%q}`, proto)
		postRes, err := host.InvokeCapability(NotificationsCapabilityID, "post", payload)
		if err != nil || !strings.Contains(postRes, `"delivered":true`) {
			t.Fatalf("fyre.notifications post (%s) = %q, err = %v", proto, postRes, err)
		}
	}
	rawNotifs := notifOut.String()
	if !strings.Contains(rawNotifs, "\x1b]9;") || !strings.Contains(rawNotifs, "\x1b]777;notify;") || !strings.Contains(rawNotifs, "\x1b]99;") {
		t.Fatalf("expected OSC-9, OSC-777, and OSC-99 sequences, got %q", rawNotifs)
	}

	// 2d. TUIFilePicker (`fyre.filePicker`): user-initiated pick ONLY; forbidden list/alias rejected!
	tmpDir := t.TempDir()
	sampleFile := filepath.Join(tmpDir, "demo.vml")
	if err := os.WriteFile(sampleFile, []byte("<vml/>"), 0o644); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	for _, forbiddenMethod := range []string{"list", "listDirectory", "readdir", "scan", "navigate"} {
		if _, err := eng.InvokeCapability(FilePickerCapabilityID, forbiddenMethod, `{}`); err == nil {
			t.Fatalf("expected fyre.filePicker.%s to be rejected", forbiddenMethod)
		}
	}
	for _, forbiddenAlias := range []string{"clipboard", "haptics", "notifications", "file-picker", "file_picker"} {
		if _, ok := eng.Capability(forbiddenAlias); ok {
			t.Fatalf("forbidden capability alias %q MUST NOT be registered", forbiddenAlias)
		}
	}
	cancelRes, err := eng.InvokeCapability(FilePickerCapabilityID, "pick", `{}`)
	if err != nil || !strings.Contains(cancelRes, `"cancelled":true`) {
		t.Fatalf("fyre.filePicker pick without user gesture = %q, err = %v", cancelRes, err)
	}
	if err := eng.FilePicker().QueueUserSelection(sampleFile); err != nil {
		t.Fatalf("QueueUserSelection: %v", err)
	}
	pickRes, err := eng.InvokeCapability(FilePickerCapabilityID, "pick", `{"accept":[".vml"],"multiple":false}`)
	if err != nil || !strings.Contains(pickRes, `"cancelled":false`) || !strings.Contains(pickRes, "demo.vml") {
		t.Fatalf("fyre.filePicker pick after user selection = %q, err = %v", pickRes, err)
	}
	if err := eng.FilePicker().Open(tmpDir); err != nil {
		t.Fatalf("FilePicker.Open: %v", err)
	}
	if view := eng.FilePicker().View(); !strings.Contains(view, "demo.vml") {
		t.Fatalf("file-picker View missing demo.vml:\n%s", view)
	}
	eng.FilePicker().Close()

	// 2e. Custom Capability registration & unregistration
	if err := eng.RegisterCapability(echoCapability{}); err != nil {
		t.Fatalf("RegisterCapability(echo-test): %v", err)
	}
	echoRes, err := host.InvokeCapability("echo-test", "ping", `{"v":7}`)
	if err != nil || !strings.Contains(echoRes, `"echoMethod":"ping"`) {
		t.Fatalf("custom capability echo-test failed: %q err=%v", echoRes, err)
	}
	if err := eng.UnregisterCapability("echo-test"); err != nil {
		t.Fatalf("UnregisterCapability(echo-test): %v", err)
	}
	if _, err := host.InvokeCapability("echo-test", "ping", `{}`); err == nil {
		t.Fatalf("expected error invoking unregistered custom capability")
	}
}

// 3. ElementRegistry custom elements, FYRE-VIEW-001 panic recovery, FYRE-TAG-002 casing suggestion,
// FYRE-TAG-003 reserved envelope rejection, and JS->Native functions.
func TestElementRegistryFaultBoundaryCasingSuggestionAndNativeFunctions(t *testing.T) {
	host, eng := newParityEngine(t)

	// Reserved lowercase envelope tags (all 9) rejected with FYRE-TAG-004
	for _, reserved := range []string{"vml", "head", "body", "script", "style", "link", "title", "meta", "template"} {
		if err := eng.Elements.RegisterElement(reserved, ElementDescriptor{}, func(*fyrebridge.SubtreeNode, *RenderContext, int) string { return "" }); err == nil || !strings.Contains(err.Error(), fyrebridge.DiagTagReserved) {
			t.Fatalf("expected %s error for reserved tag %q, got %v", fyrebridge.DiagTagReserved, reserved, err)
		}
	}

	// Register healthy custom element + panicking custom element
	if err := eng.Elements.RegisterElement("FancyTag", ElementDescriptor{TagName: "FancyTag"}, func(n *fyrebridge.SubtreeNode, _ *RenderContext, _ int) string {
		return "FANCY:" + strings.TrimSpace(n.TextContent())
	}); err != nil {
		t.Fatalf("RegisterElement(FancyTag): %v", err)
	}
	if err := eng.Elements.RegisterElement("ExplodingTag", ElementDescriptor{TagName: "ExplodingTag"}, func(*fyrebridge.SubtreeNode, *RenderContext, int) string {
		panic("boom inside custom element")
	}); err != nil {
		t.Fatalf("RegisterElement(ExplodingTag): %v", err)
	}

	host.RegisterRoute("/registry", func(_ fyrebridge.ClientProfile) string {
		return `<!doctype bubbletea+vml><vml><body>
			<FancyTag>Hello</FancyTag>
			<ExplodingTag>Unsafe</ExplodingTag>
			<button>Casing Typo</button>
			<TotallyUnknownWidget>Unknown</TotallyUnknownWidget>
		</body></vml>`
	})
	sess, err := eng.CreateTab("/registry")
	if err != nil {
		t.Fatalf("CreateTab: %v", err)
	}

	res := RenderSession(eng, sess, 80, 24, 0)
	plain := ansi.Strip(res.Content)
	if !strings.Contains(plain, "FANCY:Hello") {
		t.Fatalf("expected custom element output FANCY:Hello:\n%s", plain)
	}

	codes := map[string]string{}
	for _, d := range res.Diagnostics {
		codes[d.Code] = d.Message
	}
	if _, ok := codes[fyrebridge.DiagViewPanic]; !ok {
		t.Fatalf("expected %s diagnostic from panicking custom element, got %+v", fyrebridge.DiagViewPanic, res.Diagnostics)
	}
	if msg, ok := codes[fyrebridge.DiagTagCasing]; !ok || !strings.Contains(msg, "<Button>") {
		t.Fatalf("expected %s suggesting <Button>, got %+v", fyrebridge.DiagTagCasing, res.Diagnostics)
	}
	if _, ok := codes[fyrebridge.DiagTagUnknown]; !ok {
		t.Fatalf("expected %s for TotallyUnknownWidget, got %+v", fyrebridge.DiagTagUnknown, res.Diagnostics)
	}

	// Native function invocation via crane-mock cgo hook + panic recovery
	eng.Elements.RegisterFunction("doubleNum", func(_ fyrebridge.TabID, nodeID fyrebridge.NodeID, argJSON string) (string, error) {
		var arg struct {
			N int `json:"n"`
		}
		_ = json.Unmarshal([]byte(argJSON), &arg)
		return fmt.Sprintf(`{"node":%d,"result":%d}`, nodeID, arg.N*2), nil
	})
	eng.Elements.RegisterFunction("panicFn", func(_ fyrebridge.TabID, _ fyrebridge.NodeID, _ string) (string, error) {
		panic("native fn boom")
	})

	fnOut, err := host.InvokeNativeFunction(sess.ID, 5, "doubleNum", `{"n":21}`)
	if err != nil || !strings.Contains(fnOut, `"result":42`) {
		t.Fatalf("InvokeNativeFunction(doubleNum) = %q, err = %v", fnOut, err)
	}
	panicOut, err := host.InvokeNativeFunction(sess.ID, 5, "panicFn", `{}`)
	if err != nil || !strings.Contains(panicOut, fyrebridge.DiagViewPanic) {
		t.Fatalf("expected FYRE-VIEW-001 JSON from panicking native fn, got %q err=%v", panicOut, err)
	}
}

// 4. ModifierRegistry, 512-entry generation-invalidated LRU, 32 KB / 128-modifier caps,
// FYRE-MOD-003 context mismatch, and SafeAttributes (FYRE-ATTR-001).
func TestModifierRegistryLRUCapsContextMismatchAndSafeAttributes(t *testing.T) {
	ClearStyleCache()
	reg := NewModifierRegistry()

	// Custom modifier restricted to Card/Box tags
	reg.RegisterModifier("AccentFrame", []string{"Card", "Box"}, func(s lipgloss.Style, _ []string, hints *LayoutHints, _ StyleApplyOptions) (lipgloss.Style, error) {
		hints.HasBorder = true
		return s.Border(lipgloss.RoundedBorder()), nil
	})

	optsCard := StyleApplyOptions{NodeID: 1, TagName: "Card", ColorDepth: fyrebridge.ColorDepthTrueColor, Unicode: true, Registry: reg}
	_, hints1 := ApplyModifiersWithOptions(lipgloss.NewStyle(), []string{"AccentFrame(); Bold(true)"}, optsCard)
	if !hints1.HasBorder || len(hints1.Diagnostics) != 0 {
		t.Fatalf("AccentFrame on Card failed: %+v", hints1)
	}

	// Second call hits 512-entry LRU cache!
	_, hitsBefore, _ := StyleCacheStats()
	_, _ = ApplyModifiersWithOptions(lipgloss.NewStyle(), []string{"AccentFrame(); Bold(true)"}, optsCard)
	_, hitsAfter, _ := StyleCacheStats()
	if hitsAfter <= hitsBefore {
		t.Fatalf("expected style LRU cache hit increment: before=%d after=%d", hitsBefore, hitsAfter)
	}

	// Registering another modifier bumps generation and invalidates stale LRU entries!
	genBefore := reg.Generation()
	reg.RegisterModifier("CustomGlow", nil, func(s lipgloss.Style, _ []string, _ *LayoutHints, _ StyleApplyOptions) (lipgloss.Style, error) {
		return s.Italic(true), nil
	})
	if reg.Generation() <= genBefore {
		t.Fatalf("expected ModifierRegistry generation bump")
	}

	// Context mismatch (FYRE-MOD-003): AccentFrame on Text, and Gap(2) on Text
	optsText := StyleApplyOptions{NodeID: 2, TagName: "Text", ColorDepth: fyrebridge.ColorDepthTrueColor, Unicode: true, Registry: reg}
	_, hintsMis := ApplyModifiersWithOptions(lipgloss.NewStyle(), []string{"AccentFrame(); Gap(2)"}, optsText)
	mismatchCount := 0
	for _, d := range hintsMis.Diagnostics {
		if d.Code == fyrebridge.DiagModContextMismatch {
			mismatchCount++
		}
	}
	if mismatchCount < 2 {
		t.Fatalf("expected >= 2 %s diagnostics, got %+v", fyrebridge.DiagModContextMismatch, hintsMis.Diagnostics)
	}

	// 512-entry LRU capacity cap verification
	ClearStyleCache()
	for i := 0; i < StyleCacheCapacity+40; i++ {
		_, _ = ApplyModifiersWithOptions(lipgloss.NewStyle(), []string{fmt.Sprintf("Padding(0, %d)", i%500)}, StyleApplyOptions{
			TagName: fmt.Sprintf("T%d", i), ColorDepth: fyrebridge.ColorDepthTrueColor, Unicode: true,
		})
	}
	if entries, _, _ := StyleCacheStats(); entries > StyleCacheCapacity {
		t.Fatalf("style cache entries = %d, exceeded cap %d", entries, StyleCacheCapacity)
	}

	// > 32 KB inline style cap -> FYRE-MOD-004
	huge := strings.Repeat("Bold(true); ", 3200) // > 32 KB
	_, hintsHuge := ApplyModifiersWithOptions(lipgloss.NewStyle(), []string{huge}, optsText)
	hasLimit := false
	for _, d := range hintsHuge.Diagnostics {
		if d.Code == fyrebridge.DiagModLimitExceeded {
			hasLimit = true
		}
	}
	if !hasLimit {
		t.Fatalf("expected %s for >32KB inline style, got %+v", fyrebridge.DiagModLimitExceeded, hintsHuge.Diagnostics)
	}

	// > 128 modifiers cap -> FYRE-MOD-004
	many := make([]string, 140)
	for i := range many {
		many[i] = "Bold(true)"
	}
	_, hintsMany := ApplyModifiersWithOptions(lipgloss.NewStyle(), many, optsText)
	hasModCap := false
	for _, d := range hintsMany.Diagnostics {
		if d.Code == fyrebridge.DiagModLimitExceeded {
			hasModCap = true
		}
	}
	if !hasModCap {
		t.Fatalf("expected %s for >128 modifiers, got %+v", fyrebridge.DiagModLimitExceeded, hintsMany.Diagnostics)
	}

	// SafeAttributes sanitization -> FYRE-ATTR-001
	var attrDiags []fyrebridge.Diagnostic
	node := &fyrebridge.SubtreeNode{
		ID:   9,
		Kind: fyrebridge.NodeKindElement,
		Tag:  "Canvas",
		Attributes: map[string]string{
			"nanVal":  "NaN",
			"infVal":  "+Inf",
			"negVal":  "-15",
			"overInt": "9999",
			"badURL":  "javascript:alert(1)",
			"goodURL": "/safe/path",
		},
	}
	sa := NewSafeAttributesWithSink(node, func(d fyrebridge.Diagnostic) {
		attrDiags = append(attrDiags, d)
	})
	if v := sa.Float("nanVal", 5.0, 0, 100); v != 5.0 {
		t.Fatalf("nanVal = %g, want 5.0", v)
	}
	if v := sa.Float("infVal", 7.0, 0, 100); v != 7.0 {
		t.Fatalf("infVal = %g, want 7.0", v)
	}
	if v := sa.NonNegativeFloat("negVal", 1.0); v != 0 {
		t.Fatalf("negVal = %g, want clamped 0", v)
	}
	if v := sa.Int("overInt", 10, 1, 100); v != 100 {
		t.Fatalf("overInt = %d, want clamped 100", v)
	}
	if _, ok := sa.URL("badURL", "", false); ok {
		t.Fatalf("expected javascript: URL rejected")
	}
	if u, ok := sa.URL("goodURL", "", false); !ok || u != "/safe/path" {
		t.Fatalf("expected /safe/path accepted, got %q ok=%v", u, ok)
	}
	if len(attrDiags) != 5 {
		t.Fatalf("expected 5 %s diagnostics, got %d: %+v", fyrebridge.DiagAttrSanitized, len(attrDiags), attrDiags)
	}
}

// 5. All new Ratatui-parity built-in elements (<Canvas> Braille/HalfBlock/ASCII + shapes,
// ZStack/Overlay, Center, Clear, Heading, Label, LineGauge, SearchBar/SearchInput, Switch,
// TextArea, Input, Radio, NumberInput, Select/Option).
func TestAllNewBuiltInElementsRenderAndInteract(t *testing.T) {
	host, eng := newParityEngine(t)

	host.RegisterRoute("/widgets", func(_ fyrebridge.ClientProfile) string {
		return `<!doctype bubbletea+vml><vml><body>
			<Heading level="1">Parity Showcase</Heading>
			<Label icon="star.fill">Starred Label</Label>
			<ZStack>
				<Box border="rounded" width="30"><Text>Base Layer</Text></Box>
				<Badge variant="success">TOP</Badge>
			</ZStack>
			<Center><Text>Centered Line</Text></Center>
			<Clear width="10" height="1"/>
			<LineGauge label="CPU" min="0" max="100" value="65"/>
			<SearchBar id="w-search" placeholder="Find nodes..."/>
			<TextArea id="w-area" label="Notes" rows="3" value="Line 1"/>
			<Input id="w-input" label="Alias" value="ada"/>
			<Switch id="w-switch" checked="false">Dark Telemetry</Switch>
			<Radio id="w-radio" value="fast" checked="true">Fast Mode</Radio>
			<NumberInput id="w-num" label="Workers" min="1" max="16" value="4"/>
			<Select id="w-select" label="Region" value="us-east">
				<Option value="us-east">US East</Option>
				<Option value="eu-west">EU West</Option>
			</Select>
			<Canvas id="c-braille" title="Braille" marker="braille" width="24" height="5">
				<CanvasWave amplitude="30" frequency="2"/>
				<CanvasOrbit cx="50" cy="50" rx="30" ry="30"/>
			</Canvas>
			<Canvas id="c-half" title="HalfBlock" marker="halfblock" width="24" height="5">
				<CanvasRect x="10" y="10" width="30" height="40" fill="true"/>
				<CanvasCircle cx="70" cy="50" r="20"/>
				<CanvasLine x1="0" y1="0" x2="100" y2="100"/>
			</Canvas>
		</body></vml>`
	})

	sess, err := eng.CreateTab("/widgets")
	if err != nil {
		t.Fatalf("CreateTab: %v", err)
	}
	res := RenderSession(eng, sess, 96, 60, 1)
	if len(res.Diagnostics) != 0 {
		t.Fatalf("unexpected diagnostics on /widgets: %+v", res.Diagnostics)
	}
	plain := ansi.Strip(res.Content)
	for _, needle := range []string{
		"Parity Showcase", "Starred Label", "TOP", "Centered Line", "65%",
		"Find nodes...", "Line 1", "Dark Telemetry", "Fast Mode", "Workers", "US East",
		"Braille", "HalfBlock",
	} {
		if !strings.Contains(plain, needle) {
			t.Fatalf("rendered /widgets missing %q:\n%s", needle, plain)
		}
	}
	// Verify actual Braille unicode block characters (U+2800..U+28FF) and HalfBlock chars (▀/▄/█)!
	hasBraille, hasHalf := false, false
	for _, r := range plain {
		if r >= 0x2801 && r <= 0x28FF {
			hasBraille = true
		}
		if r == '▀' || r == '▄' || r == '█' {
			hasHalf = true
		}
	}
	if !hasBraille || !hasHalf {
		t.Fatalf("expected Braille (%v) and HalfBlock (%v) glyphs in <Canvas> output", hasBraille, hasHalf)
	}

	// Verify interactive controls: TextArea newline edit, Select option cycling, NumberInput increment, Switch toggle!
	var edits []fyrebridge.EditControlEvent
	unsub := host.OnInput(func(_ fyrebridge.TabID, ev fyrebridge.InputEvent) {
		if e, ok := ev.(fyrebridge.EditControlEvent); ok {
			edits = append(edits, e)
		}
	})
	defer unsub()

	area := sess.Store.FindByAttrID("w-area")
	eng.SetFocus(sess.ID, area.ID)
	if ok, err := eng.EditFocusedText(sess.ID, "newline", ""); !ok || err != nil {
		t.Fatalf("TextArea newline failed: ok=%v err=%v", ok, err)
	}

	sel := sess.Store.FindByAttrID("w-select")
	if err := eng.ActivateNode(sess.ID, sel.ID); err != nil {
		t.Fatalf("ActivateNode(Select): %v", err)
	}
	num := sess.Store.FindByAttrID("w-num")
	eng.SetFocus(sess.ID, num.ID)
	if err := eng.AdjustFocusedRange(sess.ID, +1); err != nil {
		t.Fatalf("AdjustFocusedRange(NumberInput): %v", err)
	}
	sw := sess.Store.FindByAttrID("w-switch")
	if err := eng.ActivateNode(sess.ID, sw.ID); err != nil {
		t.Fatalf("ActivateNode(Switch): %v", err)
	}
	if len(edits) < 4 {
		t.Fatalf("expected >= 4 EditControlEvents from TextArea/Select/NumberInput/Switch, got %d", len(edits))
	}
}

// 6. ScrollToOp, ScrollIntoViewOp, GoHistory, MemoryPressure, SeqGap -> Resync,
// DeepLinkRouter, 64KB RestorableSessionState, $binding, CustomEvent JSON validation, Console.
func TestEngineBridgeScrollBindingSeqGapDeepLinkSessionStateAndConsole(t *testing.T) {
	host, eng := newParityEngine(t)

	host.RegisterRoute("/scroll", func(_ fyrebridge.ClientProfile) string {
		var sb strings.Builder
		sb.WriteString(`<!doctype bubbletea+vml><vml><body><VStack spacing="0">`)
		for i := 0; i < 6; i++ {
			fmt.Fprintf(&sb, `<Text id="row-%d">Row number %d</Text>`, i, i)
		}
		sb.WriteString(`<ScrollView id="sv" height="4"><Text>L1</Text><Text>L2</Text><Text>L3</Text><Text>L4</Text><Text>L5</Text><Text>L6</Text></ScrollView>`)
		for i := 6; i < 30; i++ {
			fmt.Fprintf(&sb, `<Text id="row-%d">Row number %d</Text>`, i, i)
		}
		sb.WriteString(`<TextInput id="bound-in" value="ada"/>`)
		sb.WriteString(`</VStack></body></vml>`)
		return sb.String()
	})
	sess, err := eng.CreateTab("/scroll")
	if err != nil {
		t.Fatalf("CreateTab: %v", err)
	}

	// ScrollToOp on ScrollView container + document
	sv := sess.Store.FindByAttrID("sv")
	_, _ = host.EmitOps(sess.ID, []fyrebridge.RenderOp{
		fyrebridge.ScrollToOp{NodeID: sv.ID, X: 0, Y: 2},
		fyrebridge.ScrollToOp{NodeID: 0, X: 0, Y: 5},
	})
	res1 := RenderSession(eng, sess, 80, 12, 0)
	if res1.ScrollOffset != 5 {
		t.Fatalf("ScrollOffset after doc ScrollToOp = %d, want 5", res1.ScrollOffset)
	}
	if sm, ok := sess.Geometry.Scroll(sv.ID); !ok || sm.OffsetY != 2 {
		t.Fatalf("Geometry Scroll(sv) = %+v ok=%v, want OffsetY=2", sm, ok)
	}

	// ScrollIntoViewOp for row-25 -> moves viewport down so row-25 is visible!
	row25 := sess.Store.FindByAttrID("row-25")
	_, _ = host.EmitOps(sess.ID, []fyrebridge.RenderOp{
		fyrebridge.ScrollIntoViewOp{NodeID: row25.ID, Anchor: fyrebridge.ScrollAnchorCenter},
	})
	res2 := RenderSession(eng, sess, 80, 10, 0)
	if res2.ScrollOffset <= 10 || !strings.Contains(ansi.Strip(res2.Content), "Row number 25") {
		t.Fatalf("ScrollIntoViewOp(row-25) failed: offset=%d content:\n%s", res2.ScrollOffset, ansi.Strip(res2.Content))
	}

	// Strict unidirectional input flow: editing dispatches EditControlEvent with
	// monotonic EditRevision and NEVER mutates the DOM attribute locally!
	var editEvents []fyrebridge.EditControlEvent
	unsubIn := host.OnInput(func(_ fyrebridge.TabID, ev fyrebridge.InputEvent) {
		if e, ok := ev.(fyrebridge.EditControlEvent); ok {
			editEvents = append(editEvents, e)
		}
	})
	defer unsubIn()

	boundIn := sess.Store.FindByAttrID("bound-in")
	eng.SetFocus(sess.ID, boundIn.ID)
	_, _ = eng.EditFocusedText(sess.ID, "insert", "!")
	if len(editEvents) == 0 || editEvents[0].State.Text != "ada!" || editEvents[0].EditRevision == 0 {
		t.Fatalf("expected EditControlEvent text='ada!' with EditRevision > 0, got %+v", editEvents)
	}
	if updated := sess.Store.Node(boundIn.ID); updated == nil || updated.Attributes["value"] != "ada" {
		t.Fatalf("unidirectional violation: DOM value attribute mutated locally to %q", updated.Attributes["value"])
	}

	// CustomEvent JSON validation (FYRE-EVT-001)
	if err := eng.DispatchInput(sess.ID, fyrebridge.CustomEvent{NodeID: boundIn.ID, Name: "ping", Detail: `{invalid-json`}); err == nil || !strings.Contains(err.Error(), fyrebridge.DiagEventInvalidJSON) {
		t.Fatalf("expected %s on malformed CustomEvent JSON, got %v", fyrebridge.DiagEventInvalidJSON, err)
	}
	if err := eng.DispatchInput(sess.ID, fyrebridge.CustomEvent{NodeID: boundIn.ID, Name: "ping", Detail: `{"ok":true}`}); err != nil {
		t.Fatalf("valid CustomEvent JSON failed: %v", err)
	}

	// Console event -> FYRE-CONSOLE-001
	host.EmitConsole(fyrebridge.ConsoleWarning, "slow shader skipped")
	foundConsoleDiag := false
	for _, d := range eng.Diagnostics().Records() {
		if d.Code == fyrebridge.DiagConsole && strings.Contains(d.Message, "slow shader skipped") {
			foundConsoleDiag = true
		}
	}
	if !foundConsoleDiag {
		t.Fatalf("expected %s in Diagnostics sink, got %+v", fyrebridge.DiagConsole, eng.Diagnostics().Records())
	}

	// Direct store sequence gap check: MUST reject WITHOUT mutating live store!
	gapRes := sess.Store.ApplyCommit(fyrebridge.RenderCommit{
		TabID:    sess.ID,
		Revision: 9999,
		Ops: []fyrebridge.RenderOp{
			fyrebridge.SetAttributeOp{NodeID: boundIn.ID, Name: "data-seq-direct", Value: "corrupt"},
		},
	})
	if gapRes.Status != CommitRejected || !gapRes.RequestResync {
		t.Fatalf("expected direct sequence gap rejected with RequestResync, got %+v", gapRes)
	}
	if nAfterDirect := sess.Store.Node(boundIn.ID); nAfterDirect != nil {
		if _, leaked := nAfterDirect.Attr("data-seq-direct"); leaked {
			t.Fatalf("corrupt sequence-gap commit MUST NOT mutate live store")
		}
	}

	// Host-level commit sequence gap (FYRE-BRIDGE-001) -> triggers RequestResync automatically!
	sumBefore, _ := host.QuerySummary()
	_, _ = host.EmitOpsWithSequence(sess.ID, []fyrebridge.RenderOp{
		fyrebridge.SetAttributeOp{NodeID: boundIn.ID, Name: "data-seq", Value: "gap"},
	}, 9999)
	sumAfter, _ := host.QuerySummary()
	if sumAfter.ResyncRequestCount <= sumBefore.ResyncRequestCount {
		t.Fatalf("expected automatic RequestResync on commit sequence gap (before=%d after=%d)", sumBefore.ResyncRequestCount, sumAfter.ResyncRequestCount)
	}
	foundSeqDiag := false
	for _, d := range eng.Diagnostics().Records() {
		if d.Code == fyrebridge.DiagBridgeSeqGap {
			foundSeqDiag = true
		}
	}
	if !foundSeqDiag {
		t.Fatalf("expected %s diagnostic on commit sequence gap", fyrebridge.DiagBridgeSeqGap)
	}

	// DeepLinkRouter: pattern match + disallowed scheme -> FYRE-NAV-003
	eng.DeepLinks.Handle("/items/:id", func(m DeepLinkMatch) (string, error) {
		return "/scroll?item=" + m.Params["id"], nil
	})
	if err := eng.DeepLinks.Dispatch(eng, sess.ID, "javascript:evil()"); err == nil || !strings.Contains(err.Error(), fyrebridge.DiagNavInvalid) {
		t.Fatalf("expected %s on disallowed deep link scheme, got %v", fyrebridge.DiagNavInvalid, err)
	}
	match, target, err := eng.DeepLinks.Resolve("fyre://items/42?sort=asc")
	if err != nil || target != "/scroll?item=42" || match.Params["id"] != "42" {
		t.Fatalf("DeepLink Resolve failed: match=%+v target=%q err=%v", match, target, err)
	}

	// Bounded 64 KB RestorableSessionState
	saved, err := eng.SaveSessionState()
	if err != nil || len(saved) == 0 || len(saved) > MaxRestorableStateBytes {
		t.Fatalf("SaveSessionState failed: len=%d err=%v", len(saved), err)
	}
	oversized := RestorableSessionState{
		Version:  1,
		Metadata: map[string]string{"pad": strings.Repeat("x", MaxRestorableStateBytes+1024)},
		Tabs:     []RestorableTabState{{URL: "/scroll", Title: "Scroll"}},
	}
	trimmedBytes, err := oversized.MarshalBounded()
	if err != nil || len(trimmedBytes) > MaxRestorableStateBytes {
		t.Fatalf("expected MarshalBounded to trim oversized metadata cleanly, len=%d err=%v", len(trimmedBytes), err)
	}
	if _, err := UnmarshalRestorableSessionState(make([]byte, MaxRestorableStateBytes+1)); err == nil {
		t.Fatalf("expected UnmarshalRestorableSessionState to reject payload > 64 KB")
	}

	// FlushStorage, SetPreferences, HandleMemoryPressure
	if err := eng.FlushStorage(); err != nil {
		t.Fatalf("FlushStorage: %v", err)
	}
	if err := eng.SetPreferences(fyrebridge.UserPreferences{ColorScheme: fyrebridge.ColorSchemeLight, ReducedMotion: true, HighContrast: true}); err != nil {
		t.Fatalf("SetPreferences: %v", err)
	}
	if !eng.Profile().ReducedMotion || !eng.Profile().HighContrast || eng.Profile().ColorScheme != fyrebridge.ColorSchemeLight {
		t.Fatalf("SetPreferences did not update Engine profile: %+v", eng.Profile())
	}
	if err := eng.HandleMemoryPressure(fyrebridge.MemoryPressureCritical); err != nil {
		t.Fatalf("HandleMemoryPressure: %v", err)
	}
}

// 7. Distinct Sheet vs FullScreenCover, 16-entry LRU FrozenSnapshotCache + FYRE-EVT-002 suppression,
// ReachabilityMonitor + AutoReloadOnReconnect, AsyncImage + Transitions + WAI-ARIA + Geometry + Highlight + DevToolsServer!
func TestPresentationFrozenSnapshotsReachabilityMediaARIAGeometryAndDevTools(t *testing.T) {
	host, eng := newParityEngine(t)

	// 7a. Distinct Sheet vs FullScreenCover presentation hints
	sess, err := eng.CreateTab("")
	if err != nil {
		t.Fatalf("CreateTab: %v", err)
	}
	if err := host.LoadVMLWithHint(sess.ID, "/sheet", `<!doctype bubbletea+vml><vml><head><title>Quick Filter</title></head><body><Text>Sheet Body</Text></body></vml>`, fyrebridge.PresentationSheet); err != nil {
		t.Fatalf("LoadVMLWithHint(Sheet): %v", err)
	}
	sheetRes := RenderSession(eng, sess, 80, 20, 0)
	if !strings.Contains(ansi.Strip(sheetRes.Content), "SHEET") || !strings.Contains(ansi.Strip(sheetRes.Content), "Sheet Body") {
		t.Fatalf("expected distinct SHEET presentation frame:\n%s", ansi.Strip(sheetRes.Content))
	}

	if err := host.LoadVMLWithHint(sess.ID, "/cover", `<!doctype bubbletea+vml><vml><head><title>Onboarding</title></head><body><Text>Cover Body</Text></body></vml>`, fyrebridge.PresentationFullScreenCover); err != nil {
		t.Fatalf("LoadVMLWithHint(FullScreenCover): %v", err)
	}
	coverRes := RenderSession(eng, sess, 80, 20, 0)
	if !strings.Contains(ansi.Strip(coverRes.Content), "FULL SCREEN COVER") || !strings.Contains(ansi.Strip(coverRes.Content), "Cover Body") {
		t.Fatalf("expected distinct FULL SCREEN COVER frame:\n%s", ansi.Strip(coverRes.Content))
	}

	// 7b. 16-entry LRU FrozenSnapshotCache + frozen snapshot event suppression (FYRE-EVT-002)
	cache := NewFrozenSnapshotCache(FrozenSnapshotCapacity)
	for i := 0; i < FrozenSnapshotCapacity+4; i++ {
		cache.Put(FrozenSnapshot{
			URL:  fmt.Sprintf("/page/%d", i),
			Root: &fyrebridge.SubtreeNode{ID: fyrebridge.NodeID(i + 1), Kind: fyrebridge.NodeKindElement, Tag: "Text"},
		})
	}
	if cache.Len() != FrozenSnapshotCapacity {
		t.Fatalf("FrozenSnapshotCache.Len() = %d, want %d", cache.Len(), FrozenSnapshotCapacity)
	}
	if _, ok := cache.Get("/page/0"); ok {
		t.Fatalf("expected oldest /page/0 evicted from 16-entry LRU")
	}

	// Navigate live -> capture frozen snapshot -> ShowFrozenSnapshot -> non-nav events suppressed with FYRE-EVT-002!
	host.RegisterRoute("/snap1", func(_ fyrebridge.ClientProfile) string {
		return `<!doctype bubbletea+vml><vml><body><Button id="snap-btn">Frozen Click</Button></body></vml>`
	})
	host.RegisterRoute("/snap2", func(_ fyrebridge.ClientProfile) string {
		return `<!doctype bubbletea+vml><vml><body><Text>Page 2</Text></body></vml>`
	})
	_ = eng.Navigate(sess.ID, "/snap1")
	_ = eng.Navigate(sess.ID, "/snap2")
	if !eng.ShowFrozenSnapshot(sess.ID, "/snap1") {
		t.Fatalf("expected frozen snapshot available for /snap1")
	}
	frozenRes := RenderSession(eng, sess, 80, 20, 0)
	if !frozenRes.IsFrozenSnapshot || !strings.Contains(ansi.Strip(frozenRes.Content), "Frozen Click") {
		t.Fatalf("expected frozen snapshot rendered, got IsFrozen=%v", frozenRes.IsFrozenSnapshot)
	}
	var suppressedFired bool
	unsubSup := host.OnInput(func(_ fyrebridge.TabID, ev fyrebridge.InputEvent) {
		if _, ok := ev.(fyrebridge.ActivateEvent); ok {
			suppressedFired = true
		}
	})
	_ = eng.DispatchInput(sess.ID, fyrebridge.ActivateEvent{NodeID: 1})
	unsubSup()
	if suppressedFired {
		t.Fatalf("expected ActivateEvent suppressed during frozen snapshot display")
	}
	eng.ClearFrozenSnapshot(sess.ID)

	// 7c. ReachabilityMonitor + AutoReloadOnReconnect
	var reloadCalls atomic.Int32
	host.RegisterRoute("/reconn", func(_ fyrebridge.ClientProfile) string {
		reloadCalls.Add(1)
		return `<!doctype bubbletea+vml><vml><body><Text>Online Again</Text></body></vml>`
	})
	host.SetSimulatedOffline(true)
	_ = eng.Navigate(sess.ID, "/reconn")
	if sess.ConnectionState().Kind != fyrebridge.ConnectionDisconnected {
		t.Fatalf("expected ConnectionDisconnected while offline, got %+v", sess.ConnectionState())
	}

	eng.Reachability.SetAutoReloadOnReconnect(true)
	eng.Reachability.SetState(fyrebridge.ReachabilityState{IsConnected: false, InterfaceKind: "none"})
	host.SetSimulatedOffline(false)
	eng.Reachability.SetState(fyrebridge.ReachabilityState{IsConnected: true, InterfaceKind: "wifi"})
	if reloadCalls.Load() < 1 || sess.ConnectionState().Kind != fyrebridge.ConnectionConnected {
		t.Fatalf("expected AutoReloadOnReconnect to reload disconnected tab (reloads=%d state=%+v)", reloadCalls.Load(), sess.ConnectionState())
	}

	// 7d. AsyncImage (injected HTTP fetcher + data URL + halfblock vs ASCII) & NumericTransitionTracker
	pngBytes := MakeDemoGradientPNGBytes(16, 8)
	eng.ImageCache.SetFetcher(func(_ context.Context, rawURL string) ([]byte, error) {
		if rawURL == "https://assets.fyre.dev/hero.png" {
			return pngBytes, nil
		}
		return nil, fmt.Errorf("404")
	})
	img, err := eng.ImageCache.FetchSync(context.Background(), "https://assets.fyre.dev/hero.png")
	if err != nil || img == nil {
		t.Fatalf("ImageCache.FetchSync failed: %v", err)
	}
	hb := RenderImageToTerminal(img, 12, 4, false, true, "halfblock")
	asc := RenderImageToTerminal(img, 12, 4, false, true, "ascii")
	if !strings.Contains(hb, "▀") || strings.Contains(asc, "▀") || strings.TrimSpace(asc) == "" {
		t.Fatalf("unexpected terminal image renders: hb=%q asc=%q", hb, asc)
	}

	tr := NewNumericTransitionTracker()
	_ = tr.Step(1, 0, 0, false)
	mid := tr.Step(1, 100, 1, false)
	if mid <= 0 || mid >= 100 {
		t.Fatalf("expected smooth intermediate transition value, got %g", mid)
	}
	snapped := tr.Step(1, 100, 2, true) // ReducedMotion snaps immediately!
	if snapped != 100 {
		t.Fatalf("expected ReducedMotion immediate snap to 100, got %g", snapped)
	}

	// 7e. WAI-ARIA + Live GeometrySnapshot sync
	dataURL := "data:image/png;base64," + base64.StdEncoding.EncodeToString(pngBytes)
	host.RegisterRoute("/aria", func(_ fyrebridge.ClientProfile) string {
		return fmt.Sprintf(`<!doctype bubbletea+vml><vml><body>
			<VStack spacing="1">
				<Button id="btn-ok" aria-label="Confirm Order">Confirm</Button>
				<Button id="btn-dis" aria-disabled="true">Disabled ARIA</Button>
				<Text id="txt-hid" aria-hidden="true">Secret Hidden Text</Text>
				<Text id="txt-live" aria-live="assertive" role="status">Deployment Succeeded</Text>
				<AsyncImage id="img-data" src="%s" alt="Inline PNG" width="12" height="3"/>
				<Image systemName="bolt.fill" alt="Bolt"/>
			</VStack>
		</body></vml>`, dataURL)
	})
	_ = eng.Navigate(sess.ID, "/aria")
	btnOK := sess.Store.FindByAttrID("btn-ok")
	btnDis := sess.Store.FindByAttrID("btn-dis")
	txtLive := sess.Store.FindByAttrID("txt-live")

	ariaRes := RenderSession(eng, sess, 84, 28, 0)
	ariaPlain := ansi.Strip(ariaRes.Content)
	if strings.Contains(ariaPlain, "Secret Hidden Text") {
		t.Fatalf("aria-hidden element should not appear in rendered output:\n%s", ariaPlain)
	}
	for _, fid := range ariaRes.FocusableIDs {
		if fid == btnDis.ID {
			t.Fatalf("aria-disabled button must be skipped in FocusableIDs")
		}
	}
	if len(ariaRes.LiveAnnouncements) != 1 || ariaRes.LiveAnnouncements[0].Text != "Deployment Succeeded" || ariaRes.LiveAnnouncements[0].Politeness != "assertive" {
		t.Fatalf("unexpected LiveAnnouncements: %+v", ariaRes.LiveAnnouncements)
	}
	if !strings.Contains(ariaPlain, "Confirm") {
		t.Fatalf("expected Confirm button in rendered output:\n%s", ariaPlain)
	}
	// GeometrySnapshot synced live!
	if box, ok := sess.Geometry.LayoutBox(btnOK.ID); !ok || box.Width <= 0 || box.Height <= 0 {
		t.Fatalf("expected live GeometrySnapshot box for btn-ok, got %+v ok=%v", box, ok)
	}
	if txt, ok := sess.Geometry.RenderedText(txtLive.ID); !ok || !strings.Contains(txt, "Deployment Succeeded") {
		t.Fatalf("expected live GeometrySnapshot renderedText for txt-live, got %q ok=%v", txt, ok)
	}
	// ParseARIA full check
	ariaInfo := ParseARIA(txtLive, eng.Elements)
	if ariaInfo.Role != "status" || ariaInfo.Live != "assertive" {
		t.Fatalf("unexpected ParseARIA: %+v", ariaInfo)
	}

	// 7f. Bubble Tea v2 terminal query messages
	p := fyrebridge.DefaultClientProfile()
	pLight, changed := ApplyTerminalMessage(p, tea.BackgroundColorMsg{Color: color.RGBA{R: 255, G: 255, B: 255, A: 255}})
	if !changed || pLight.ColorScheme != fyrebridge.ColorSchemeLight {
		t.Fatalf("expected light scheme from BackgroundColorMsg, got %+v", pLight)
	}
	pMono, changed := ApplyTerminalMessage(pLight, tea.ColorProfileMsg{Profile: colorprofile.Ascii})
	if !changed || pMono.ColorDepth != fyrebridge.ColorDepthMono {
		t.Fatalf("expected mono depth from ColorProfileMsg(Ascii), got %+v", pMono)
	}
	pKbd, changed := ApplyTerminalMessage(pMono, tea.KeyboardEnhancementsMsg{Flags: 7})
	if !changed || pKbd.KeyboardEnhancements != 7 {
		t.Fatalf("expected KeyboardEnhancements=7, got %+v", pKbd)
	}
}

// 8. Regression tests for P0-2 (Engine.Close clears cgo hooks & breaks GC root cycle),
// P0-4 (NodeHighlightOverlay preserves nested widget content), P1 (<TextField> + cursor editing +
// ImageLoadedMsg wake-up + TUIFilePicker modal).
func TestEngineCloseReleasesCgoHooksAndAllowsGC(t *testing.T) {
	baseHandles := fyrebridge.ActiveCgoHandles()
	host := fyrebridge.NewLocalVMLMockHost()
	hostOnlyHandles := fyrebridge.ActiveCgoHandles()

	collected := make(chan struct{})
	func() {
		eng := NewEngine(host, fyrebridge.DefaultClientProfile())
		runtime.SetFinalizer(eng, func(*Engine) {
			close(collected)
		})
		if got := fyrebridge.ActiveCgoHandles(); got <= hostOnlyHandles {
			t.Fatalf("expected Engine to register cgo hook handles (hostOnly=%d active=%d)", hostOnlyHandles, got)
		}
		// While engine is open, capability hook routes through Engine cleanly.
		res, err := host.InvokeCapability(ClipboardCapabilityID, "read", `{}`)
		if err != nil || !strings.Contains(res, `"text"`) {
			t.Fatalf("expected capability hook active before Close, got res=%q err=%v", res, err)
		}
		eng.Close()

		// Immediately after Engine.Close(), ALL Engine cgo handles must be freed!
		if got := fyrebridge.ActiveCgoHandles(); got != hostOnlyHandles {
			t.Fatalf("Engine.Close() leaked cgo handles: got %d, want %d", got, hostOnlyHandles)
		}
		// Capability hook must be detached from Host!
		resAfter, _ := host.InvokeCapability(ClipboardCapabilityID, "read", `{}`)
		if strings.Contains(resAfter, `"text"`) {
			t.Fatalf("expected Engine.Close() to clear capability hook on Host, still got %q", resAfter)
		}
	}()

	// Prove no cgo.Handle -> Engine -> Host GC root cycle prevents Engine collection!
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		runtime.GC()
		select {
		case <-collected:
			runtime.KeepAlive(host)
			host.Close()
			if got := fyrebridge.ActiveCgoHandles(); got != baseHandles {
				t.Fatalf("host.Close() leaked cgo handles: got %d, want %d", got, baseHandles)
			}
			return
		case <-time.After(15 * time.Millisecond):
		}
	}
	runtime.KeepAlive(host)
	host.Close()
	t.Fatalf("Engine was not garbage-collected after Close() — cgo.Handle GC root cycle still alive!")
}

func TestTextFieldCursorEditingAndAsyncImageWakeupAndFilePickerModal(t *testing.T) {
	host, eng := newParityEngine(t)

	// 1. <TextField> + real cursor index (Left/Right/Delete/Home/End/Insert/Backspace)
	host.RegisterStaticRoute("/edit", `<!doctype bubbletea+vml><vml><body>
		<VStack spacing="1">
			<TextField id="tf-name" label="Field" value="abcd"/>
			<TextArea id="ta-notes" label="Notes" rows="3" value="line1"/>
		</VStack>
	</body></vml>`)
	sess, err := eng.CreateTab("/edit")
	if err != nil {
		t.Fatalf("CreateTab: %v", err)
	}

	tf := sess.Store.FindByAttrID("tf-name")
	if tf == nil {
		t.Fatalf("tf-name not found")
	}
	eng.SetFocus(sess.ID, tf.ID)
	if !eng.IsFocusedTextInput(sess.ID) {
		t.Fatalf("expected IsFocusedTextInput == true for <TextField>")
	}
	resTF := RenderSession(eng, sess, 70, 20, 0)
	if len(resTF.Diagnostics) != 0 {
		t.Fatalf("<TextField> produced diagnostics: %+v", resTF.Diagnostics)
	}
	if !strings.Contains(ansi.Strip(resTF.Content), "abcd") {
		t.Fatalf("<TextField> value missing:\n%s", ansi.Strip(resTF.Content))
	}

	// Move cursor left twice (pos 4 -> 2), insert "X" -> "abXcd", delete -> "abXd", home + ">" -> ">abXd", end + "!" -> ">abXd!"
	_, _ = eng.EditFocusedText(sess.ID, "left", "")
	_, _ = eng.EditFocusedText(sess.ID, "left", "")
	_, _ = eng.EditFocusedText(sess.ID, "insert", "X")
	_, _ = eng.EditFocusedText(sess.ID, "delete", "")
	_, _ = eng.EditFocusedText(sess.ID, "home", "")
	_, _ = eng.EditFocusedText(sess.ID, "insert", ">")
	_, _ = eng.EditFocusedText(sess.ID, "end", "")
	_, _ = eng.EditFocusedText(sess.ID, "insert", "!")

	gotTF := sess.Store.Node(tf.ID).ControlState.Text
	if gotTF != ">abXd!" {
		t.Fatalf("<TextField> after cursor edits = %q, want \">abXd!\"", gotTF)
	}

	// 2. AsyncImage WaitImageLoadedCmd wake-up without any tick timer!
	pngBytes := MakeDemoGradientPNGBytes(12, 6)
	eng.ImageCache.SetFetcher(func(_ context.Context, rawURL string) ([]byte, error) {
		return pngBytes, nil
	})
	wakeCh := make(chan tea.Msg, 1)
	waitCmd := eng.WaitImageLoadedCmd()
	go func() {
		wakeCh <- waitCmd()
	}()

	host.RegisterStaticRoute("/img", `<!doctype bubbletea+vml><vml><body><AsyncImage id="ai" src="https://assets.fyre.dev/wake.png" alt="Wake" width="12" height="3"/></body></vml>`)
	_ = eng.Navigate(sess.ID, "/img")
	first := RenderSession(eng, sess, 60, 12, 0)
	if !strings.Contains(ansi.Strip(first.Content), "Loading") {
		t.Fatalf("expected Loading placeholder on first async render:\n%s", ansi.Strip(first.Content))
	}
	select {
	case msg := <-wakeCh:
		loaded, ok := msg.(ImageLoadedMsg)
		if !ok || loaded.URL != "https://assets.fyre.dev/wake.png" || loaded.Err != nil {
			t.Fatalf("unexpected ImageLoadedMsg: %#v", msg)
		}
	case <-time.After(2 * time.Second):
		t.Fatalf("timed out waiting for ImageLoadedMsg wake-up command")
	}
	second := RenderSession(eng, sess, 60, 12, 0)
	if !strings.Contains(second.Content, "▀") {
		t.Fatalf("expected decoded halfblock image after ImageLoadedMsg repaint")
	}

	// 3. User-initiated TUIFilePicker modal rendering, ClickHit selection, and canonical pick!
	tmpDir := t.TempDir()
	targetPath := filepath.Join(tmpDir, "notes.vml")
	if err := os.WriteFile(targetPath, []byte("<vml/>"), 0o644); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	if err := eng.FilePicker().Open(tmpDir); err != nil {
		t.Fatalf("FilePicker.Open: %v", err)
	}
	fpRes := RenderSession(eng, sess, 70, 18, 0)
	if !fpRes.HasFilePicker {
		t.Fatalf("expected HasFilePicker == true when file picker modal is open")
	}
	if !strings.Contains(ansi.Strip(fpRes.Content), "notes.vml") {
		t.Fatalf("expected notes.vml in rendered file picker modal:\n%s", ansi.Strip(fpRes.Content))
	}
	var itemHit HitRect
	foundItem := false
	for _, h := range fpRes.HitRects {
		if h.Kind == "filepicker-item" {
			itemHit, foundItem = h, true
			break
		}
	}
	if !foundItem {
		t.Fatalf("expected filepicker-item HitRect, got %+v", fpRes.HitRects)
	}
	if err := eng.ClickHit(sess.ID, itemHit, 1); err != nil {
		t.Fatalf("ClickHit(filepicker-item): %v", err)
	}
	if eng.FilePicker().IsOpen() || eng.FilePicker().SelectedPath() != targetPath {
		t.Fatalf("expected modal closed & selected=%q, got open=%v selected=%q",
			targetPath, eng.FilePicker().IsOpen(), eng.FilePicker().SelectedPath())
	}
	pickRes, err := eng.InvokeCapability(FilePickerCapabilityID, "pick", `{}`)
	if err != nil || !strings.Contains(pickRes, `"cancelled":false`) || !strings.Contains(pickRes, "notes.vml") {
		t.Fatalf("fyre.filePicker pick after user ClickHit = %q, err = %v", pickRes, err)
	}
}

// makeMinimalPNGHeader creates a valid PNG IHDR chunk with arbitrary width/height
// without allocating a giant pixel buffer, for testing DecodeConfig dimension bomb defenses.
func makeMinimalPNGHeader(w, h uint32) []byte {
	var buf bytes.Buffer
	buf.Write([]byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'})
	ihdr := make([]byte, 13)
	binary.BigEndian.PutUint32(ihdr[0:4], w)
	binary.BigEndian.PutUint32(ihdr[4:8], h)
	ihdr[8] = 8 // bit depth
	ihdr[9] = 6 // RGBA
	var lenBuf [4]byte
	binary.BigEndian.PutUint32(lenBuf[:], uint32(len(ihdr)))
	buf.Write(lenBuf[:])
	buf.WriteString("IHDR")
	buf.Write(ihdr)
	crc := crc32.ChecksumIEEE(append([]byte("IHDR"), ihdr...))
	binary.BigEndian.PutUint32(lenBuf[:], crc)
	buf.Write(lenBuf[:])
	return buf.Bytes()
}

func TestSecurityOOMCPUHangUTF8EscapeAndFontFaceDefenses(t *testing.T) {
	host, eng := newParityEngine(t)

	// 1. Spacer OOM & Canvas CPU hang defenses
	host.RegisterStaticRoute("/dos", `<!doctype bubbletea+vml><vml><body>
		<VStack spacing="999999999">
			<Spacer size="1000000000"/>
			<Canvas width="99999" height="99999">
				<CanvasRect x="-1000000" y="-1000000" width="1000000000" height="1000000000" fill="true"/>
				<CanvasCircle cx="50" cy="50" r="1000000000" fill="true"/>
				<CanvasLine x1="-1000000" y1="-1000000" x2="1000000" y2="1000000"/>
			</Canvas>
			<Link id="evil-link" href="javascript:alert(1)">Click Me</Link>
		</VStack>
	</body></vml>`)
	sess, err := eng.CreateTab("/dos")
	if err != nil {
		t.Fatalf("CreateTab(/dos): %v", err)
	}
	t0 := time.Now()
	res := RenderSession(eng, sess, 80, 24, 0)
	if elapsed := time.Since(t0); elapsed > 500*time.Millisecond {
		t.Fatalf("DoS fixture render took %v (expected < 500ms)", elapsed)
	}
	if res.TotalLines > 200 {
		t.Fatalf("Spacer/VStack clamping failed: TotalLines=%d", res.TotalLines)
	}
	// Evil link must be rejected on ActivateNode too!
	evilLink := sess.Store.FindByAttrID("evil-link")
	if err := eng.ActivateNode(sess.ID, evilLink.ID); err == nil {
		t.Fatalf("expected ActivateNode on javascript: Link to be rejected")
	}
	// Direct Engine.Navigate to dangerous URLs must be rejected!
	for _, bad := range []string{"javascript:alert(1)", "file:///etc/passwd", "//evil.example/phish", "https://example.com/\r\nX: 1"} {
		if err := eng.Navigate(sess.ID, bad); err == nil {
			t.Fatalf("expected Engine.Navigate(%q) rejected", bad)
		}
	}

	// 2. PNG dimension bomb (>4096x4096) rejected by DecodeConfig BEFORE pixel allocation!
	bombPNG := makeMinimalPNGHeader(10000, 10000)
	if _, _, err := decodeBoundedImage(bombPNG); err == nil || !strings.Contains(err.Error(), "safety cap") {
		t.Fatalf("expected 10000x10000 PNG bomb rejected, got %v", err)
	}
	// SSRF image fetch URLs blocked by defaultHTTPImageFetcher!
	for _, ssrf := range []string{
		"http://127.0.0.1/secret.png",
		"http://169.254.169.254/latest/meta-data/",
		"http://10.0.0.1/internal.png",
		"file:///etc/passwd",
		"data:image/svg+xml,<svg onload=alert(1)>",
	} {
		if _, err := defaultHTTPImageFetcher(context.Background(), ssrf); err == nil {
			t.Fatalf("expected SSRF/unsafe image URL %q blocked", ssrf)
		}
	}

	// 3. Mid-rune UTF-8 slicing safety (style cap, clampRenderedText, OSC52Clipboard)
	emojiStyle := strings.Repeat("🚀", 9000) // > 32 KiB, 4 bytes per rune
	_, hints := ApplyModifiersWithOptions(lipgloss.NewStyle(), []string{emojiStyle}, DefaultStyleApplyOptions())
	if len(hints.Diagnostics) == 0 {
		t.Fatalf("expected diagnostic on oversized emoji style")
	}
	clamped := clampRenderedText(strings.Repeat("界", 100)) // 300 bytes
	if !utf8.ValidString(clamped) || len(clamped) > 256 {
		t.Fatalf("clampRenderedText produced invalid UTF-8 or exceeded 256 bytes: len=%d valid=%v", len(clamped), utf8.ValidString(clamped))
	}
	clip := NewOSC52Clipboard(nil)
	clip.maxBytes = 10
	_, _ = clip.WriteText("🚀🔥🎉✨")
	if !utf8.ValidString(clip.ReadText()) || len(clip.ReadText()) > 10 {
		t.Fatalf("OSC52Clipboard mid-rune truncation corrupted UTF-8: %q", clip.ReadText())
	}
	if s := truncatePlain("hello", -3); s != "" {
		t.Fatalf("truncatePlain(-3) = %q, want empty string", s)
	}

	// 4. ANSI/OSC/C0/C1 escape injection (both raw 8-bit and UTF-8 C1) stripped from untrusted terminal text & notifications!
	injected := "Safe\x1b]52;c;ZXZpbA==\x07\x1b[31mText\x9b2J\x9d0;pwn\x9c\u009b31m\u009d0;u8\u009cEnd"
	cleaned := SanitizeTerminalText(injected, true)
	if cleaned != "SafeTextEnd" {
		t.Fatalf("SanitizeTerminalText = %q, want %q", cleaned, "SafeTextEnd")
	}
	notifSeq := FormatOSCNotification("Hi\x1b]52;c;bad\x07;X", "Body\x9d0;pwn\x9c", "osc777")
	if strings.Contains(notifSeq, "bad") || strings.Contains(notifSeq, "pwn") || strings.Contains(notifSeq, "\x9d") {
		t.Fatalf("FormatOSCNotification leaked escape payload: %q", notifSeq)
	}

	// 5. CRANE_EVENT_FONT_FACE -> dispatches "load" on valid font, "error" on invalid font!
	var fontEvents []fyrebridge.CustomEvent
	unsubFont := host.OnInput(func(_ fyrebridge.TabID, ev fyrebridge.InputEvent) {
		if ce, ok := ev.(fyrebridge.CustomEvent); ok && (ce.Name == "load" || ce.Name == "error") {
			fontEvents = append(fontEvents, ce)
		}
	})
	defer unsubFont()

	goodURL := "https://cdn.fyre.dev/fonts/inter.woff2"
	host.EmitFontFace(fyrebridge.FontFacePayload{
		NodeID:    77,
		Family:    "Inter",
		Weight:    600,
		Style:     fyrebridge.FontStyleNormal,
		Display:   fyrebridge.FontDisplaySwap,
		SrcURL:    &goodURL,
		FontBytes: []byte{0x00, 0x01, 0x00, 0x00, 0xff, 0xfe, 0x80},
	})
	badURL := "https://cdn.fyre.dev/fonts/evil.exe"
	host.EmitFontFace(fyrebridge.FontFacePayload{
		NodeID: 78,
		Family: "BadFont",
		Weight: 400,
		SrcURL: &badURL,
	})
	if len(fontEvents) != 2 || fontEvents[0].NodeID != 77 || fontEvents[0].Name != "load" || fontEvents[1].NodeID != 78 || fontEvents[1].Name != "error" {
		t.Fatalf("unexpected font CustomEvents: %+v", fontEvents)
	}
}

func TestVirtualizedLargeListLazyVStackAndTablePerf(t *testing.T) {
	const totalRows = 10_000
	makeItems := func(tag string) *fyrebridge.SubtreeNode {
		children := make([]*fyrebridge.SubtreeNode, totalRows)
		for i := 0; i < totalRows; i++ {
			if tag == "List" {
				children[i] = &fyrebridge.SubtreeNode{
					ID:         fyrebridge.NodeID(100 + i),
					Kind:       fyrebridge.NodeKindElement,
					Tag:        "ListItem",
					Attributes: map[string]string{"value": fmt.Sprintf("item-%d", i)},
					Children: []*fyrebridge.SubtreeNode{
						{ID: fyrebridge.NodeID(20000 + i), Kind: fyrebridge.NodeKindText, Text: fmt.Sprintf("Row %d", i)},
					},
				}
			} else if tag == "LazyVStack" {
				children[i] = &fyrebridge.SubtreeNode{
					ID:   fyrebridge.NodeID(100 + i),
					Kind: fyrebridge.NodeKindElement,
					Tag:  "Text",
					Children: []*fyrebridge.SubtreeNode{
						{ID: fyrebridge.NodeID(20000 + i), Kind: fyrebridge.NodeKindText, Text: fmt.Sprintf("Lazy %d", i)},
					},
				}
			} else {
				children[i] = &fyrebridge.SubtreeNode{
					ID:   fyrebridge.NodeID(100 + i),
					Kind: fyrebridge.NodeKindElement,
					Tag:  "Row",
					Children: []*fyrebridge.SubtreeNode{
						{
							ID:   fyrebridge.NodeID(20000 + i),
							Kind: fyrebridge.NodeKindElement,
							Tag:  "Cell",
							Children: []*fyrebridge.SubtreeNode{
								{ID: fyrebridge.NodeID(40000 + i), Kind: fyrebridge.NodeKindText, Text: fmt.Sprintf("Cell %d", i)},
							},
						},
					},
				}
			}
		}
		attrs := map[string]string{}
		if tag == "Table" {
			attrs["headers"] = "Name"
		}
		return &fyrebridge.SubtreeNode{
			ID:         1,
			Kind:       fyrebridge.NodeKindElement,
			Tag:        tag,
			Attributes: attrs,
			Children:   children,
		}
	}

	for _, tag := range []string{"List", "LazyVStack", "Table"} {
		root := makeItems(tag)
		ctx := NewRenderContext(80, 24, fyrebridge.DefaultClientProfile(), 0, 0)
		ctx.SelectedRows[1] = 5000

		t0 := time.Now()
		blk := renderNodeBlock(root, ctx, 80)
		elapsed := time.Since(t0)
		if elapsed > 100*time.Millisecond {
			t.Fatalf("10,000-row <%s> render took %v (expected < 100ms)", tag, elapsed)
		}
		plain := ansi.Strip(blk.text)
		if !strings.Contains(plain, "5000") {
			t.Fatalf("10,000-row <%s> missing anchored row 5000:\n%s", tag, plain)
		}
		if lines := strings.Count(plain, "\n") + 1; lines > 100 {
			t.Fatalf("10,000-row <%s> was not windowed: rendered %d lines", tag, lines)
		}
	}
}

// MARK: - Benchmarks (Enforced by scripts/benchmark.sh)

func BenchmarkStoreApplyCommit200Ops(b *testing.B) {
	store := NewStore()
	root := &fyrebridge.SubtreeNode{ID: 1, Kind: fyrebridge.NodeKindElement, Tag: "VStack"}
	ops := make([]fyrebridge.RenderOp, 200)
	for i := 0; i < 200; i++ {
		tid := fyrebridge.NodeID(i + 10)
		root.Children = append(root.Children, &fyrebridge.SubtreeNode{ID: tid, Kind: fyrebridge.NodeKindText, Text: "initial"})
		ops[i] = fyrebridge.SetTextOp{NodeID: tid, Text: fmt.Sprintf("updated-%d", i)}
	}
	store.ApplyCommit(fyrebridge.RenderCommit{TabID: 1, Revision: 1, Ops: []fyrebridge.RenderOp{fyrebridge.ReplaceRootOp{Root: root}}})

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		store.ApplyCommit(fyrebridge.RenderCommit{
			TabID:    1,
			Revision: uint64(i + 2),
			Ops:      ops,
		})
	}
}

func BenchmarkStyleCacheHit(b *testing.B) {
	ClearStyleCache()
	opts := DefaultStyleApplyOptions()
	opts.TagName = "Card"
	stmts := []string{`Border("rounded"); BorderForeground(#7C6EF6); Padding(1, 2); Bold(true)`}
	_, _ = ApplyModifiersWithOptions(lipgloss.NewStyle(), stmts, opts)

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_, _ = ApplyModifiersWithOptions(lipgloss.NewStyle(), stmts, opts)
	}
}

func BenchmarkCanvasBrailleRender(b *testing.B) {
	doc, err := fyrebridge.ParseVML(`<!doctype bubbletea+vml><vml><body>
		<Canvas marker="braille" width="44" height="8">
			<CanvasWave amplitude="30" frequency="2" color="#38BDF8"/>
			<CanvasOrbit cx="50" cy="50" rx="34" ry="34" color="#7C6EF6"/>
		</Canvas>
	</body></vml>`)
	if err != nil {
		b.Fatal(err)
	}
	ctx := NewRenderContext(90, 24, fyrebridge.DefaultClientProfile(), 0, 0)
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		ctx.Tick = i
		_ = RenderNode(doc.Root, ctx, 90)
	}
}

func BenchmarkRenderSessionFullScreen(b *testing.B) {
	host := fyrebridge.NewLocalVMLMockHost()
	defer host.Close()
	profile := fyrebridge.DefaultClientProfile()
	profile.Cols, profile.Rows = 120, 36
	eng := NewEngine(host, profile)
	defer eng.Close()

	host.RegisterRoute("/bench", func(_ fyrebridge.ClientProfile) string {
		return `<!doctype bubbletea+vml><vml><body>
			<VStack spacing="1">
				<Heading level="1">Benchmark Dashboard</Heading>
				<HStack split="true" spacing="2">
					<Card title="Metrics"><VStack><LineGauge label="CPU" value="72"/><LineGauge label="Mem" value="58"/><Sparkline values="10,20,30,45,60,55,75,88"/></VStack></Card>
					<Card title="Actions"><HStack spacing="1"><Button variant="primary">Deploy</Button><Button variant="secondary">Rollback</Button></HStack></Card>
				</HStack>
			</VStack>
		</body></vml>`
	})
	sess, err := eng.CreateTab("/bench")
	if err != nil {
		b.Fatal(err)
	}

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = RenderSession(eng, sess, 96, 30, i)
	}
}
