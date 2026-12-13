package fyrebridge

import (
	"reflect"
	"strings"
	"testing"
)

func resolveTestVSS(
	t *testing.T,
	vml string,
	sources []VSSStylesheetSource,
	profile ClientProfile,
	caps *DialectCapabilities,
	loader VSSImportLoader,
) (*ParsedVMLDocument, *VSSCompiledStylesheetSet, *VSSResolutionResult) {
	t.Helper()
	doc, err := ParseVML(vml)
	if err != nil {
		t.Fatalf("ParseVML failed: %v", err)
	}
	eng := NewLocalVSSEngine()
	compiled := eng.Compile(sources, Dialect, loader)
	res := eng.Resolve(doc.Root, compiled, profile, caps, NewSupportsCache())
	return doc, compiled, res
}

func TestVSSCommentsBOMAndURLPreservation(t *testing.T) {
	src := "\uFEFF/* top comment */\n@import url(https://cdn.fyre.dev/theme.vss); /* keep https:// */\nBox { /* inner */ Content(\"/* literal */\"); Padding(1); }"
	cleaned := StripVSSCommentsAndBOM(src)
	if strings.Contains(cleaned, "top comment") || strings.Contains(cleaned, "inner") {
		t.Fatalf("block comments were not stripped: %q", cleaned)
	}
	if !strings.Contains(cleaned, "https://cdn.fyre.dev/theme.vss") {
		t.Fatalf("// URL was corrupted: %q", cleaned)
	}
	if !strings.Contains(cleaned, `"/* literal */"`) {
		t.Fatalf("quoted string containing /* */ was corrupted: %q", cleaned)
	}
}

func TestVSSImportDepthCycleAndSchemeSanitization(t *testing.T) {
	sheets := map[string]string{
		"/a.vss":      `@import url("/b.vss"); Box { Margin(1); }`,
		"/b.vss":      `@import url("/a.vss"); Box { Padding(2); }`, // cycle back to /a.vss
		"/chain0.vss": `@import "/chain1.vss";`,
		"/chain1.vss": `@import "/chain2.vss";`,
		"/chain2.vss": `@import "/chain3.vss";`,
		"/chain3.vss": `@import "/chain4.vss";`,
		"/chain4.vss": `@import "/chain5.vss";`,
		"/chain5.vss": `@import "/chain6.vss";`,
		"/chain6.vss": `@import "/chain7.vss";`,
		"/chain7.vss": `@import "/chain8.vss";`,
		"/chain8.vss": `@import "/chain9.vss"; Box { Depth8(); }`, // depth 8 -> /chain9 exceeds max 8
		"/chain9.vss": `Box { Depth9Forbidden(); }`,
	}
	loader := func(u string) VSSImportResult {
		body, ok := sheets[u]
		return VSSImportResult{VSS: body, ContentType: VSSMediaType, Found: ok}
	}

	// Cycle + unsafe schemes.
	rootVSS := `
		@import url("javascript:alert(1)");
		@import url("vbscript:msgbox(1)");
		@import url("file:///etc/passwd");
		@import url("/a.vss");
		Box { Bold(true); }
	`
	doc, compiled, res := resolveTestVSS(
		t,
		`<Box id="x"/>`,
		[]VSSStylesheetSource{{VSS: rootVSS, URL: "/root.vss", ContentType: VSSMediaType}},
		DefaultClientProfile(),
		nil,
		loader,
	)

	box := doc.Root.FindByAttrID("x")
	want := []string{"Padding(2)", "Margin(1)", "Bold(true)"}
	if got := res.ByNodeID[box.ID]; !reflect.DeepEqual(got, want) {
		t.Errorf("resolved styles with @import cycle = %v, want %v", got, want)
	}

	var unsafeCount, cycleCount int
	for _, d := range compiled.Diagnostics {
		if d.Code == "VSS_UNSAFE_IMPORT_URL" {
			unsafeCount++
		}
		if d.Code == "VSS_IMPORT_CYCLE" {
			cycleCount++
		}
	}
	if unsafeCount != 3 {
		t.Errorf("expected 3 unsafe URL diagnostics (javascript/vbscript/file), got %d (%+v)", unsafeCount, compiled.Diagnostics)
	}
	if cycleCount != 1 {
		t.Errorf("expected 1 cycle diagnostic, got %d (%+v)", cycleCount, compiled.Diagnostics)
	}

	// Depth > 8 guard.
	doc2, compiled2, res2 := resolveTestVSS(
		t,
		`<Box id="x"/>`,
		[]VSSStylesheetSource{{VSS: sheets["/chain0.vss"], URL: "/chain0.vss", ContentType: VSSMediaType}},
		DefaultClientProfile(),
		nil,
		loader,
	)
	got2 := res2.ByNodeID[doc2.Root.FindByAttrID("x").ID]
	if !reflect.DeepEqual(got2, []string{"Depth8()"}) {
		t.Errorf("depth-8 import styles = %v, want [Depth8()]", got2)
	}
	foundDepthWarn := false
	for _, d := range compiled2.Diagnostics {
		if d.Code == "VSS_IMPORT_MAX_DEPTH" {
			foundDepthWarn = true
		}
	}
	if !foundDepthWarn {
		t.Errorf("expected VSS_IMPORT_MAX_DEPTH diagnostic, got %+v", compiled2.Diagnostics)
	}
}

func TestVSSLayersCascadeOrdering(t *testing.T) {
	vss := `
		@layer base, components, utilities;

		@layer utilities {
			#hero { Order("utilities"); }
		}
		@layer base {
			#hero { Order("base"); }
		}
		@layer components.sub {
			#hero { Order("components.sub"); }
		}
		@layer components {
			#hero { Order("components"); }
		}
		Box { Order("unlayered"); }
	`
	doc, _, res := resolveTestVSS(
		t,
		`<Box id="hero"/>`,
		[]VSSStylesheetSource{{VSS: vss, ContentType: VSSMediaType}},
		DefaultClientProfile(),
		nil,
		nil,
	)
	// Even though Box has lower specificity (0,0,1) than #hero (1,0,0),
	// unlayered rules ALWAYS outrank layered rules per CSS Cascade 5!
	// Sublayer `components.sub` ranks below parent `components`.
	want := []string{
		`Order("base")`,
		`Order("components.sub")`,
		`Order("components")`,
		`Order("utilities")`,
		`Order("unlayered")`,
	}
	got := res.ByNodeID[doc.Root.FindByAttrID("hero").ID]
	if !reflect.DeepEqual(got, want) {
		t.Errorf("layer cascade order = %v, want %v", got, want)
	}
}

func TestVSSMediaQueriesTerminalFeatures(t *testing.T) {
	vss := `
		Box { Base(); }
		@media (color-scheme: dark) and (color-depth: truecolor) {
			Box { DarkTrueColor(); }
		}
		@media (target: narrow), (max-cols: 60) {
			Box { CompactLayout(); }
		}
		@media (min-cols: 100) and (min-rows: 30) {
			Box { WideTall(); }
		}
		@media (max-rows: 20) {
			Box { ShortRows(); }
		}
		@media (prefers-reduced-motion: reduce) {
			Box { NoSpinner(); }
		}
		@media (unicode: true) and (not (target: dumb)) {
			Box { RoundedBorder(); }
		}
		@media not (unknown-feature: foo) {
			Box { MustNotMatchUnknownNegation(); }
		}
	`

	wideProfile := ClientProfile{
		Dialect:       Dialect,
		Target:        TargetDesktop,
		ColorDepth:    ColorDepthTrueColor,
		ColorScheme:   ColorSchemeDark,
		Cols:          120,
		Rows:          36,
		Unicode:       true,
		ReducedMotion: false,
	}
	doc, _, res := resolveTestVSS(t, `<Box id="b"/>`, []VSSStylesheetSource{{VSS: vss}}, wideProfile, nil, nil)
	wantWide := []string{"Base()", "DarkTrueColor()", "WideTall()", "RoundedBorder()"}
	if got := res.ByNodeID[doc.Root.FindByAttrID("b").ID]; !reflect.DeepEqual(got, wantWide) {
		t.Errorf("wide profile media styles = %v, want %v", got, wantWide)
	}

	narrowDumb := ClientProfile{
		Dialect:       Dialect,
		Target:        TargetDumb,
		ColorDepth:    ColorDepthMono,
		ColorScheme:   ColorSchemeLight,
		Cols:          50,
		Rows:          18,
		Unicode:       false,
		ReducedMotion: true,
	}
	doc2, _, res2 := resolveTestVSS(t, `<Box id="b"/>`, []VSSStylesheetSource{{VSS: vss}}, narrowDumb, nil, nil)
	wantNarrow := []string{"Base()", "CompactLayout()", "ShortRows()", "NoSpinner()"}
	if got := res2.ByNodeID[doc2.Root.FindByAttrID("b").ID]; !reflect.DeepEqual(got, wantNarrow) {
		t.Errorf("narrow dumb profile media styles = %v, want %v", got, wantNarrow)
	}
}

func TestVSSSupportsMemoizedCapabilities(t *testing.T) {
	sigCalls := 0
	caps := NewDialectCapabilities(
		Dialect,
		[]string{"Box", "Table"},
		[]string{"Border", "Padding"},
		func(sig string) bool {
			sigCalls++
			return sig == "Padding(1, 2)"
		},
	)

	vss := `
		@supports (element(Table)) and (Border()) {
			Box { HasTableAndBorder(); }
		}
		@supports (Padding(1, 2)) {
			Box { HasPad12(); }
		}
		@supports (Padding(1, 2)) or (element(MissingWidget)) {
			Box { MemoizedPad12(); }
		}
		@supports not (element(MissingWidget)) {
			Box { FallbackNoMissing(); }
		}
		@supports (Padding(99)) {
			Box { UnsupportedSig(); }
		}
	`
	doc, err := ParseVML(`<Box id="b"/>`)
	if err != nil {
		t.Fatalf("ParseVML failed: %v", err)
	}
	eng := NewLocalVSSEngine()
	compiled := eng.Compile([]VSSStylesheetSource{{VSS: vss}}, Dialect, nil)
	cache := NewSupportsCache()
	res := eng.Resolve(doc.Root, compiled, DefaultClientProfile(), caps, cache)

	want := []string{"HasTableAndBorder()", "HasPad12()", "MemoizedPad12()", "FallbackNoMissing()"}
	if got := res.ByNodeID[doc.Root.FindByAttrID("b").ID]; !reflect.DeepEqual(got, want) {
		t.Errorf("@supports styles = %v, want %v", got, want)
	}
	// Two distinct signature queries ("Padding(1, 2)" queried twice + "Padding(99)" once) -> exactly 2 probes!
	if sigCalls != 2 {
		t.Errorf("expected exactly 2 memoized signature probe invocations, got %d", sigCalls)
	}
}

func TestVSSNestingAndMaxDepthGuard(t *testing.T) {
	vss := `
		Card {
			Border("normal");
			&.active {
				Border("thick");
			}
			&:focus {
				BorderForeground("#00FF88");
			}
			> Header {
				Bold(true);
			}
			Text {
				Foreground("#CCCCCC");
			}
		}
	`
	vml := `
		<Card id="c1" class="active">
			<Header id="h1"><Text id="t1">Title</Text></Header>
		</Card>
	`
	doc, err := ParseVML(vml)
	if err != nil {
		t.Fatalf("ParseVML failed: %v", err)
	}
	c1 := doc.Root.FindByAttrID("c1")
	c1.InteractionStates = c1.InteractionStates.With(InteractionFocus)

	eng := NewLocalVSSEngine()
	compiled := eng.Compile([]VSSStylesheetSource{{VSS: vss}}, Dialect, nil)
	res := eng.Resolve(doc.Root, compiled, DefaultClientProfile(), nil, nil)

	if got := res.ByNodeID[c1.ID]; !reflect.DeepEqual(got, []string{`Border("normal")`, `Border("thick")`, `BorderForeground("#00FF88")`}) {
		t.Errorf("nested & styles on Card = %v", got)
	}
	if got := res.ByNodeID[doc.Root.FindByAttrID("h1").ID]; !reflect.DeepEqual(got, []string{`Bold(true)`}) {
		t.Errorf("nested > Header styles = %v", got)
	}
	if got := res.ByNodeID[doc.Root.FindByAttrID("t1").ID]; !reflect.DeepEqual(got, []string{`Foreground("#CCCCCC")`}) {
		t.Errorf("nested descendant Text styles = %v", got)
	}

	// Verify max depth 64 guard does not crash and emits diagnostic.
	var deep strings.Builder
	for i := 0; i < 70; i++ {
		deep.WriteString("Box { ")
	}
	deep.WriteString("TooDeep();")
	for i := 0; i < 70; i++ {
		deep.WriteString(" }")
	}
	parsed := NewLocalVSSParser().Parse(deep.String(), "")
	foundMaxNest := false
	for _, d := range parsed.Diagnostics {
		if d.Code == "VSS_MAX_NESTING" {
			foundMaxNest = true
		}
	}
	if !foundMaxNest {
		t.Errorf("expected VSS_MAX_NESTING diagnostic for 70-deep nesting")
	}
}

func TestVSSCaseSensitiveSelectorsCombinatorsAndPseudoClasses(t *testing.T) {
	vml := `
		<VStack id="root">
			<Box id="first" class="item" data-role="nav-main" data-href="https://fyre.dev/docs/vss">
				<Button id="btn1" disabled="true">Disabled</Button>
				<Checkbox id="chk1" checked="true"/>
			</Box>
			<Box id="second" class="item active" data-role="panel"/>
			<Box id="third" class="item"/>
		</VStack>
	`
	vss := `
		:root { RootRule(); }
		box { LowercaseMustNotMatch(); }
		Box { TypeMatch(); }
		VStack > Box.item:first-child { FirstChild(); }
		VStack > Box:last-child { LastChild(); }
		Box:nth-child(2n) { EvenChild(); }
		#first + Box { NextSibling(); }
		#first ~ Box.item { SubSibling(); }
		Box[data-role^="nav"] { PrefixAttr(); }
		Box[data-href$=".dev/docs/vss"] { SuffixAttr(); }
		Box[data-href*="fyre.dev"] { SubstrAttr(); }
		Box[data-role="panel"] { ExactAttr(); }
		Button:disabled { DisabledBtn(); }
		Checkbox:checked { CheckedBox(); }
		VStack Button, Checkbox { ListRule(); }
		Box:hover { HoverRule(); }
		Box:active { ActiveRule(); }
		Box:focus { FocusRule(); }
		Box:focus-within { FocusWithinRule(); }
	`

	doc, err := ParseVML(vml)
	if err != nil {
		t.Fatalf("ParseVML failed: %v", err)
	}
	first := doc.Root.FindByAttrID("first")
	second := doc.Root.FindByAttrID("second")
	third := doc.Root.FindByAttrID("third")
	btn1 := doc.Root.FindByAttrID("btn1")
	chk1 := doc.Root.FindByAttrID("chk1")

	second.InteractionStates = second.InteractionStates.With(InteractionHover).With(InteractionActive)
	btn1.InteractionStates = btn1.InteractionStates.With(InteractionFocus)

	eng := NewLocalVSSEngine()
	compiled := eng.Compile([]VSSStylesheetSource{{VSS: vss}}, Dialect, nil)
	res := eng.Resolve(doc.Root, compiled, DefaultClientProfile(), nil, nil)

	assertContains := func(id NodeID, want ...string) {
		t.Helper()
		got := res.ByNodeID[id]
		for _, w := range want {
			found := false
			for _, g := range got {
				if g == w {
					found = true
					break
				}
			}
			if !found {
				t.Errorf("node %d styles %v missing %q", id, got, w)
			}
		}
	}
	assertNotContains := func(id NodeID, forbidden string) {
		t.Helper()
		for _, g := range res.ByNodeID[id] {
			if g == forbidden {
				t.Errorf("node %d unexpectedly matched %q", id, forbidden)
			}
		}
	}

	assertContains(doc.Root.ID, "RootRule()")
	assertNotContains(first.ID, "LowercaseMustNotMatch()")
	assertContains(first.ID, "TypeMatch()", "FirstChild()", "PrefixAttr()", "SuffixAttr()", "SubstrAttr()", "FocusWithinRule()")
	assertContains(second.ID, "TypeMatch()", "EvenChild()", "NextSibling()", "SubSibling()", "ExactAttr()", "HoverRule()", "ActiveRule()")
	assertContains(third.ID, "TypeMatch()", "LastChild()", "SubSibling()")
	assertContains(btn1.ID, "DisabledBtn()", "ListRule()")
	assertContains(chk1.ID, "CheckedBox()", "ListRule()")
}

func TestVSSCustomPropsVarBillionLaughsAttrResetAndInlineFolding(t *testing.T) {
	// 1. Inheritance, var(), attr(), reset;, and both inline style syntaxes.
	vml := `
		<VStack id="parent">
			<Box id="dot" class="card" data-fg="#FF00AA" data-pad="3" style=".Bold(true).Margin(1, 2)"/>
			<Box id="semi" class="card" style="--accent: #00FF88; reset; Foreground(var(--accent)); Padding(4)"/>
		</VStack>
	`
	vss := `
		#parent {
			--accent: #7D56F4;
			--cyclic-a: var(--cyclic-b);
			--cyclic-b: var(--cyclic-a);
		}
		Box {
			Background("#111111");
			Foreground(var(--accent));
		}
		.card {
			BorderForeground(attr(data-fg type(<color>), #FFFFFF));
			Padding(attr(data-pad type(<integer>), 1));
			Title(attr(data-missing, "fallback"));
			CycleFallback(var(--cyclic-a, "safe"));
			CycleNoFallback(var(--cyclic-a));
		}
	`
	doc, _, res := resolveTestVSS(t, vml, []VSSStylesheetSource{{VSS: vss}}, DefaultClientProfile(), nil, nil)

	dot := doc.Root.FindByAttrID("dot")
	wantDot := []string{
		`Background("#111111")`,
		`Foreground(#7D56F4)`,
		`BorderForeground(#FF00AA)`,
		`Padding(3)`,
		`Title("fallback")`,
		`CycleFallback("safe")`,
		`Bold(true)`,
		`Margin(1, 2)`,
	}
	if got := res.ByNodeID[dot.ID]; !reflect.DeepEqual(got, wantDot) {
		t.Errorf("dot-chain inline + cascade styles:\n got: %v\nwant: %v", got, wantDot)
	}

	semi := doc.Root.FindByAttrID("semi")
	wantSemi := []string{
		`Foreground(#00FF88)`,
		`Padding(4)`,
	}
	if got := res.ByNodeID[semi.ID]; !reflect.DeepEqual(got, wantSemi) {
		t.Errorf("reset + semicolon inline styles:\n got: %v\nwant: %v", got, wantSemi)
	}

	// 2. Billion-laughs exponential var() DoS guard (4KB byte budget).
	bombVSS := `
		Box {
			--v0: "0123456789abcdef";
			--v1: var(--v0) var(--v0);
			--v2: var(--v1) var(--v1);
			--v3: var(--v2) var(--v2);
			--v4: var(--v3) var(--v3);
			--v5: var(--v4) var(--v4);
			--v6: var(--v5) var(--v5);
			--v7: var(--v6) var(--v6);
			--v8: var(--v7) var(--v7);
			--v9: var(--v8) var(--v8);
			Explode(var(--v9));
			Survivor();
		}
	`
	docBomb, _, resBomb := resolveTestVSS(t, `<Box id="b"/>`, []VSSStylesheetSource{{VSS: bombVSS}}, DefaultClientProfile(), nil, nil)
	if got := resBomb.ByNodeID[docBomb.Root.FindByAttrID("b").ID]; !reflect.DeepEqual(got, []string{"Survivor()"}) {
		t.Errorf("billion-laughs guard failed, got %v", got)
	}
	foundBudget := false
	for _, d := range resBomb.Diagnostics {
		if d.Code == "VSS_VAR_BUDGET_EXCEEDED" {
			foundBudget = true
		}
	}
	if !foundBudget {
		t.Errorf("expected VSS_VAR_BUDGET_EXCEEDED diagnostic, got %+v", resBomb.Diagnostics)
	}
}

func TestVSSDialectMismatchFilteringAndInternedStyleDiff(t *testing.T) {
	sources := []VSSStylesheetSource{
		{VSS: `Box { FromBubbleTea(); }`, ContentType: VSSMediaType},
		{VSS: `Box { FromLegacyBubbleTea(); }`, ContentType: LegacyVSSMediaType},
		{VSS: `Box { FromGeneric(); }`, ContentType: GenericVSSMediaType},
		{VSS: `Box { FromSwiftUI(); }`, ContentType: "text/swiftui+vss"},
		{VSS: `Box { FromJetpack(); }`, ContentType: "text/jetpack+vss"},
	}

	doc, compiled, res := resolveTestVSS(t, `<VStack><Box id="a"/><Box id="b"/></VStack>`, sources, DefaultClientProfile(), nil, nil)

	a := doc.Root.FindByAttrID("a")
	b := doc.Root.FindByAttrID("b")
	want := []string{"FromBubbleTea()", "FromLegacyBubbleTea()", "FromGeneric()"}
	if got := res.ByNodeID[a.ID]; !reflect.DeepEqual(got, want) {
		t.Errorf("dialect-filtered styles = %v, want %v", got, want)
	}

	infoCount := 0
	for _, d := range compiled.Diagnostics {
		if d.Severity == DiagnosticInfo && d.Code == "VSS_DIALECT_MISMATCH" {
			infoCount++
		}
	}
	if infoCount != 2 {
		t.Errorf("expected 2 VSS_DIALECT_MISMATCH info diagnostics, got %d (%+v)", infoCount, compiled.Diagnostics)
	}

	// Verify interned diff deduplicates identical strings across nodes a and b.
	diff := BuildInternedStyleDiff(nil, res.ResolvedStyles)
	if len(diff.StyleTable) != 3 {
		t.Fatalf("expected 3 deduplicated StyleTable entries, got %d: %v", len(diff.StyleTable), diff.StyleTable)
	}
	if len(diff.Ops) != 2 {
		t.Fatalf("expected 2 SetInternedStylesOp ops (for a and b), got %d: %+v", len(diff.Ops), diff.Ops)
	}
	for _, op := range diff.Ops {
		setOp, ok := op.(SetInternedStylesOp)
		if !ok {
			t.Fatalf("expected SetInternedStylesOp, got %T", op)
		}
		if setOp.NodeID != a.ID && setOp.NodeID != b.ID {
			t.Errorf("unexpected NodeID %d in interned diff", setOp.NodeID)
		}
		if !reflect.DeepEqual(setOp.Indices, []int{0, 1, 2}) {
			t.Errorf("indices = %v, want [0 1 2]", setOp.Indices)
		}
	}

	// Clearing styles emits ClearStylesOp.
	cleared := BuildInternedStyleDiff(
		map[NodeID][]string{a.ID: want, b.ID: want},
		[]ResolvedNodeStyle{{NodeID: a.ID, Statements: nil}, {NodeID: b.ID, Statements: want}},
	)
	if len(cleared.Ops) != 1 {
		t.Fatalf("expected 1 ClearStylesOp for node a only, got %+v", cleared.Ops)
	}
	if clr, ok := cleared.Ops[0].(ClearStylesOp); !ok || clr.NodeID != a.ID {
		t.Errorf("expected ClearStylesOp{NodeID: %d}, got %+v", a.ID, cleared.Ops[0])
	}
}

func TestVSSSpecificityAndSourceOrderTieBreaking(t *testing.T) {
	vml := `<VStack><Box id="hero" class="primary"><Text>Hi</Text></Box></VStack>`
	vss := `
		#hero { Step("id"); }
		:where(#hero) { Step("where-zero"); }
		.primary { Step("class-1"); }
		Box:not(.other) { Step("type-plus-not-class"); }
		.primary { Step("class-2"); }
		Box:has(> Text) { Step("type-plus-has-type"); }
		Box { Step("type"); }
	`
	doc, _, res := resolveTestVSS(t, vml, []VSSStylesheetSource{{VSS: vss}}, DefaultClientProfile(), nil, nil)
	hero := doc.Root.FindByAttrID("hero")
	// Expected ascending (specificity, sourceOrder):
	// (0,0,0) :where(#hero)
	// (0,0,1) Box
	// (0,0,2) Box:has(> Text)
	// (0,1,0) .primary (sourceOrder 2)
	// (0,1,0) .primary (sourceOrder 4)
	// (0,1,1) Box:not(.other)
	// (1,0,0) #hero
	want := []string{
		`Step("where-zero")`,
		`Step("type")`,
		`Step("type-plus-has-type")`,
		`Step("class-1")`,
		`Step("class-2")`,
		`Step("type-plus-not-class")`,
		`Step("id")`,
	}
	if got := res.ByNodeID[hero.ID]; !reflect.DeepEqual(got, want) {
		t.Errorf("specificity + source order cascade:\n got: %v\nwant: %v", got, want)
	}
}

func TestVSSAttrAllTypesAndInjectionRejection(t *testing.T) {
	vml := `<Box id="ok"
		data-str="hi &quot;there&quot;"
		data-num="3.5"
		data-int="-12"
		data-len="16ch"
		data-ansi="205"
		data-rgb="rgb(10, 20, 30)"
		data-ang="90deg"
		data-url="https://fyre.dev/icon.png"
		data-bool="TRUE"
		data-ident="rounded"
		data-any="Pair(1, [2])"
		evil-any="A(); B()"
		evil-url="javascript:alert(1)"
		evil-color="notacolor"
		evil-num="12f"/>`
	vss := `
		#ok {
			S(attr(data-str));
			N(attr(data-num type(<number>)));
			I(attr(data-int type(<integer>)));
			L(attr(data-len type(<length>)));
			C1(attr(data-ansi type(<color>)));
			C2(attr(data-rgb type(<color>)));
			A(attr(data-ang type(<angle>)));
			U(attr(data-url type(<url>)));
			B(attr(data-bool type(<boolean>)));
			Id(attr(data-ident type(<ident>)));
			Any(attr(data-any type(*)));
			SafeAny(attr(evil-any type(*), Safe()));
			SafeURL(attr(evil-url type(<url>), url("https://fyre.dev/safe.png")));
			SafeColor(attr(evil-color type(<color>), #FFFFFF));
			SafeNum(attr(evil-num type(<number>), 0));
		}
	`
	doc, _, res := resolveTestVSS(t, vml, []VSSStylesheetSource{{VSS: vss}}, DefaultClientProfile(), nil, nil)
	want := []string{
		`S("hi \"there\"")`,
		`N(3.5)`,
		`I(-12)`,
		`L(16ch)`,
		`C1(205)`,
		`C2(rgb(10, 20, 30))`,
		`A(90deg)`,
		`U(url("https://fyre.dev/icon.png"))`,
		`B(true)`,
		`Id(rounded)`,
		`Any(Pair(1, [2]))`,
		`SafeAny(Safe())`,
		`SafeURL(url("https://fyre.dev/safe.png"))`,
		`SafeColor(#FFFFFF)`,
		`SafeNum(0)`,
	}
	if got := res.ByNodeID[doc.Root.FindByAttrID("ok").ID]; !reflect.DeepEqual(got, want) {
		t.Errorf("attr() all types + injection guard mismatch:\n got: %v\nwant: %v", got, want)
	}
}

func TestVSSMediaRangeSyntaxAndConditionalImport(t *testing.T) {
	sheets := map[string]string{
		"/dark.vss": `Box { FromDarkImport(); }`,
	}
	loader := func(u string) VSSImportResult {
		body, ok := sheets[u]
		return VSSImportResult{VSS: body, ContentType: VSSMediaType, Found: ok}
	}
	vss := `
		@layer theme;
		@import url("/dark.vss") layer(theme) supports(Border()) (color-scheme: dark) and (60 <= cols <= 120);
		@media (color-depth >= 256) and (cols >= 80) {
			Box { HighSpec(); }
		}
	`
	caps := NewDialectCapabilities(Dialect, []string{"Box"}, []string{"Border"}, nil)
	p := DefaultClientProfile()
	p.ColorScheme = ColorSchemeDark
	p.ColorDepth = ColorDepth256
	p.Cols = 100

	doc, _, res := resolveTestVSS(
		t,
		`<Box id="b"/>`,
		[]VSSStylesheetSource{{VSS: vss, URL: "/main.vss", ContentType: VSSMediaType}},
		p,
		caps,
		loader,
	)
	want := []string{"FromDarkImport()", "HighSpec()"}
	if got := res.ByNodeID[doc.Root.FindByAttrID("b").ID]; !reflect.DeepEqual(got, want) {
		t.Errorf("conditional @import + MQ4 range styles = %v, want %v", got, want)
	}
}

func TestVSSDeepTreeZeroStackOverflow(t *testing.T) {
	const depth = 2500
	root := &SubtreeNode{ID: 1, Kind: NodeKindElement, Tag: "Box"}
	cur := root
	for i := 2; i <= depth; i++ {
		child := &SubtreeNode{ID: NodeID(i), Kind: NodeKindElement, Tag: "Box"}
		if i == depth {
			child.Attributes = map[string]string{"id": "leaf"}
		}
		cur.Children = []*SubtreeNode{child}
		cur = child
	}

	eng := NewLocalVSSEngine()
	compiled := eng.Compile([]VSSStylesheetSource{{VSS: `Box #leaf { LeafHit(); }`}}, Dialect, nil)
	res := eng.Resolve(root, compiled, DefaultClientProfile(), nil, nil)
	AttachResolvedStyles(root, res.ByNodeID)

	cloned := root.Clone()
	leaf := cloned.FindByAttrID("leaf")
	if leaf == nil || !reflect.DeepEqual(leaf.ResolvedStyles, []string{"LeafHit()"}) {
		t.Fatalf("deep 2500-node leaf resolution failed: %+v", leaf)
	}
	if xmlOut := SerializeVML(cloned); !strings.Contains(xmlOut, `id="leaf"`) {
		t.Fatalf("SerializeVML failed on deep tree")
	}
}
