package fyrebridge

import (
	"errors"
	"strings"
	"testing"
)

func TestParseVMLFullDocumentAndHeadExtraction(t *testing.T) {
	src := `<!DOCTYPE bubbletea+vml>
<vml>
  <head>
    <title>  Fyre Dashboard  </title>
    <link rel="stylesheet" type="text/bubbletea+vss" href="/styles/app.vss"/>
    <link rel="alternate stylesheet" type="text/bubbletea+vss" href="/styles/alt.vss"/>
    <link rel="stylesheet" type="text/swiftui+vss" href="/styles/ios.vss"/>
    <style type="text/bubbletea+vss">Box { Padding(1); }</style>
    <meta name="theme-color" content="#7D56F4"/>
    <template name="connecting" presentation="overlay">
      <Box id="conn"><Text>Connecting...</Text></Box>
    </template>
    <template name="disconnected" presentation="replace">
      <Box id="disc"><Text>Offline</Text></Box>
    </template>
    <template name="error" presentation="replace">
      <Box id="err"><Text>Server Error</Text></Box>
    </template>
    <template name="not-found" presentation="automatic">
      <Box id="nf"><Text>404 Not Found</Text></Box>
    </template>
  </head>
  <body>
    <VStack id="rootBox" minWidth="40" dataCase="MixedCase">
      <Text>Hello &amp; Welcome &lt;Fyre&gt; &#x2713;</Text>
      <TextInput id="q" value="bubbletea"/>
      <Checkbox id="agree" checked="true"/>
      <Button id="go" disabled="true">Submit</Button>
    </VStack>
  </body>
</vml>`

	doc, err := ParseVML(src)
	if err != nil {
		t.Fatalf("ParseVML failed: %v", err)
	}
	if !doc.IsFullDocument {
		t.Fatalf("expected IsFullDocument=true")
	}
	if doc.Head.Title != "Fyre Dashboard" {
		t.Errorf("Head.Title = %q, want %q", doc.Head.Title, "Fyre Dashboard")
	}
	if len(doc.Head.Stylesheets) != 2 {
		t.Fatalf("len(Head.Stylesheets) = %d, want 2 (alternate skipped): %+v", len(doc.Head.Stylesheets), doc.Head.Stylesheets)
	}
	if doc.Head.Stylesheets[0].Href != "/styles/app.vss" || doc.Head.Stylesheets[0].Type != VSSMediaType {
		t.Errorf("unexpected first stylesheet link: %+v", doc.Head.Stylesheets[0])
	}
	if len(doc.Head.InlineStyles) != 1 || !strings.Contains(doc.Head.InlineStyles[0].Content, "Padding(1)") {
		t.Errorf("unexpected inline styles: %+v", doc.Head.InlineStyles)
	}
	if len(doc.Head.Meta) != 1 || doc.Head.Meta[0].Name != "theme-color" || doc.Head.Meta[0].Content != "#7D56F4" {
		t.Errorf("unexpected meta entries: %+v", doc.Head.Meta)
	}

	// Verify all 4 lifecycle templates extracted with correct presentation modes.
	wantTemplates := map[LifecycleTemplateKind]LifecyclePresentation{
		LifecycleConnecting:   LifecyclePresentationOverlay,
		LifecycleDisconnected: LifecyclePresentationReplace,
		LifecycleError:        LifecyclePresentationReplace,
		LifecycleNotFound:     LifecyclePresentationAutomatic,
	}
	for kind, wantPres := range wantTemplates {
		tmpl := doc.Head.Templates[kind]
		if tmpl == nil {
			t.Errorf("missing lifecycle template %q", kind)
			continue
		}
		if tmpl.Presentation != wantPres {
			t.Errorf("template %q presentation = %q, want %q", kind, tmpl.Presentation, wantPres)
		}
		if tmpl.Subtree == nil || tmpl.Subtree.Tag != "Box" {
			t.Errorf("template %q subtree = %+v, want Box element", kind, tmpl.Subtree)
		}
	}

	// Verify exact tag & attribute casing and control state inference.
	vstack := doc.Body.FindByAttrID("rootBox")
	if vstack == nil || vstack.Tag != "VStack" {
		t.Fatalf("expected VStack #rootBox, got %+v", vstack)
	}
	if vstack.Attributes["minWidth"] != "40" || vstack.Attributes["dataCase"] != "MixedCase" {
		t.Errorf("attribute casing not preserved: %+v", vstack.Attributes)
	}
	if got := vstack.Children[0].TextContent(); got != "Hello & Welcome <Fyre> ✓" {
		t.Errorf("XML entity decoding mismatch: got %q", got)
	}
	q := doc.Body.FindByAttrID("q")
	if q == nil || q.ControlState == nil || q.ControlState.Kind != ControlStateText || q.ControlState.Text != "bubbletea" {
		t.Errorf("TextInput control state mismatch: %+v", q)
	}
	agree := doc.Body.FindByAttrID("agree")
	if agree == nil || agree.ControlState == nil || agree.ControlState.Kind != ControlStateBool || !agree.ControlState.Bool || !agree.InteractionStates.Has(InteractionChecked) {
		t.Errorf("Checkbox control/interaction state mismatch: %+v", agree)
	}
	goBtn := doc.Body.FindByAttrID("go")
	if goBtn == nil || !goBtn.InteractionStates.Has(InteractionDisabled) {
		t.Errorf("Button disabled interaction state not inferred: %+v", goBtn)
	}
}

func TestParseVMLFragmentModesAndGenericDoctype(t *testing.T) {
	// Single-root fragment with safe `<!doctype vml>` and UTF-8 BOM.
	doc, err := ParseVML("\uFEFF<!doctype vml>\n<HStack><Text>Left</Text><Text>Right</Text></HStack>")
	if err != nil {
		t.Fatalf("ParseVML fragment failed: %v", err)
	}
	if doc.IsFullDocument {
		t.Errorf("expected IsFullDocument=false for fragment")
	}
	if doc.Root.Kind != NodeKindElement || doc.Root.Tag != "HStack" || len(doc.Root.Children) != 2 {
		t.Fatalf("unexpected fragment root: %+v", doc.Root)
	}

	// Multi-root fragment wrapped in NodeKindFragment.
	multi, err := ParseVML("<Text>One</Text><Text>Two</Text>")
	if err != nil {
		t.Fatalf("ParseVML multi-root fragment failed: %v", err)
	}
	if multi.Root.Kind != NodeKindFragment || len(multi.Root.Children) != 2 {
		t.Fatalf("expected NodeKindFragment with 2 children, got kind=%v len=%d", multi.Root.Kind, len(multi.Root.Children))
	}
}

func TestParseVMLRejectsXXEDTDAndStrictXMLViolations(t *testing.T) {
	cases := []struct {
		name string
		vml  string
	}{
		{
			name: "internal DTD subset XXE",
			vml:  `<!DOCTYPE vml [ <!ENTITY xxe SYSTEM "file:///etc/passwd"> ]><Box>&xxe;</Box>`,
		},
		{
			name: "external SYSTEM DTD",
			vml:  `<!DOCTYPE bubbletea+vml SYSTEM "http://evil.example/a.dtd"><Box/>`,
		},
		{
			name: "external PUBLIC DTD",
			vml:  `<!DOCTYPE bubbletea+vml PUBLIC "-//W3C//DTD XHTML 1.0//EN" "http://evil.example/a.dtd"><Box/>`,
		},
		{
			name: "bare ENTITY declaration",
			vml:  `<!ENTITY secret "123"><Box/>`,
		},
		{
			name: "ATTLIST declaration",
			vml:  `<!ATTLIST Box id ID #IMPLIED><Box/>`,
		},
		{
			name: "ELEMENT declaration",
			vml:  `<!ELEMENT Box EMPTY><Box/>`,
		},
		{
			name: "NOTATION declaration",
			vml:  `<!NOTATION png SYSTEM "image/png"><Box/>`,
		},
		{
			name: "foreign HTML doctype",
			vml:  `<!DOCTYPE html><Box/>`,
		},
		{
			name: "duplicate safe doctype",
			vml:  `<!doctype bubbletea+vml><!doctype bubbletea+vml><Box/>`,
		},
		{
			name: "doctype after root element",
			vml:  `<Box><!doctype vml></Box>`,
		},
		{
			name: "case mismatch closing tag",
			vml:  `<Box></box>`,
		},
		{
			name: "HTML entity nbsp rejected in strict XML",
			vml:  `<Text>Hello&nbsp;World</Text>`,
		},
		{
			name: "empty input",
			vml:  "   \n\t ",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := ParseVML(tc.vml)
			if err == nil {
				t.Fatalf("expected error for %s, got nil", tc.name)
			}
			var parseErr *VMLParseError
			if !errors.As(err, &parseErr) {
				t.Fatalf("expected *VMLParseError, got %T: %v", err, err)
			}
		})
	}

	// Comments and CDATA containing `<!DOCTYPE` or `<!ENTITY` MUST be allowed.
	safe := `<!-- <!DOCTYPE evil SYSTEM "x"> --><Box><Text><![CDATA[<!ENTITY safe "ok">]]></Text></Box>`
	doc, err := ParseVML(safe)
	if err != nil {
		t.Fatalf("safe comment/CDATA falsely rejected: %v", err)
	}
	if got := doc.Root.TextContent(); got != `<!ENTITY safe "ok">` {
		t.Errorf("CDATA text mismatch: got %q", got)
	}
}

func TestSerializeVMLDeterministic(t *testing.T) {
	doc, err := ParseVML(`<Box z="1" a="2" m="x&lt;y"><Text>Hi &amp; Bye</Text></Box>`)
	if err != nil {
		t.Fatalf("ParseVML failed: %v", err)
	}
	got := SerializeVML(doc.Root)
	want := `<Box a="2" m="x&lt;y" z="1"><Text>Hi &amp; Bye</Text></Box>`
	if got != want {
		t.Errorf("SerializeVML() = %q, want %q", got, want)
	}
}

func TestParseVMLDirectChildTemplatesControlsAndCloneIsolation(t *testing.T) {
	src := `
		<vml>
			<head>
				<Box id="errTpl" template="error" presentation="overlay"><Text>Direct Error</Text></Box>
			</head>
			<body>
				<Slider id="vol" min="0" max="100" step="5" value="40"/>
				<Select id="tags" multiple="true" values="go, tui, vml"/>
			</body>
		</vml>
	`
	doc, err := ParseVML(src)
	if err != nil {
		t.Fatalf("ParseVML failed: %v", err)
	}
	errTmpl := doc.Head.Templates[LifecycleError]
	if errTmpl == nil || errTmpl.Presentation != LifecyclePresentationOverlay {
		t.Fatalf("expected direct-child error lifecycle template, got %+v", errTmpl)
	}
	if _, stillHasAttr := errTmpl.Subtree.Attr("template"); stillHasAttr {
		t.Errorf("expected `template` attribute stripped from extracted direct-child template clone")
	}

	vol := doc.Body.FindByAttrID("vol")
	if vol == nil || vol.ControlState == nil || vol.ControlState.Kind != ControlStateNumber || vol.ControlState.Number != 40 || *vol.ControlState.Max != 100 || *vol.ControlState.Step != 5 {
		t.Fatalf("Slider control state mismatch: %+v", vol)
	}
	tags := doc.Body.FindByAttrID("tags")
	if tags == nil || tags.ControlState == nil || tags.ControlState.Kind != ControlStateSelection || len(tags.ControlState.Selection) != 3 {
		t.Fatalf("Select control state mismatch: %+v", tags)
	}

	// Verify Clone produces fully isolated copy.
	cloned := doc.Root.Clone()
	cloned.FindByAttrID("vol").Attributes["value"] = "99"
	cloned.FindByAttrID("vol").ControlState.Number = 99
	if doc.Body.FindByAttrID("vol").Attributes["value"] != "40" || doc.Body.FindByAttrID("vol").ControlState.Number != 40 {
		t.Errorf("Clone did not isolate Attributes or ControlState")
	}
}
