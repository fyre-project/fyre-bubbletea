package showcase

import (
	"encoding/base64"
	"fmt"
	"html"
	"strings"

	"github.com/fyre-project/fyre-bubbletea/pkg/fyrebridge"
	"github.com/fyre-project/fyre-bubbletea/pkg/fyrebubbletea"
)

var demoMediaDataURL = "data:image/png;base64," + base64.StdEncoding.EncodeToString(fyrebubbletea.MakeDemoGradientPNGBytes(32, 16))

// ShowcaseState holds the live interactive state rendered by showcase fixtures.
type ShowcaseState struct {
	// /counter
	Counter        int
	CounterHistory []string
	CounterLastMs  float64

	// /vss
	VSSCompact   bool
	VSSHighlight bool
	VSSReset     bool

	// /controls
	ControlAlertsEnabled bool
	ControlCompactMode   bool
	ControlRadioPlan     string
	ControlLastButton    string
	ControlButtonClicks  int
	LastDialogResult     string

	// /forms
	FormName        string
	FormEmail       string
	FormToken       string
	FormSubscribe   bool
	FormAutoSync    bool
	FormWorkers     float64
	FormConcurrency float64

	// /collections
	SelectedListItem string
	ActiveTab        string

	// /charts
	ChartProgress float64
	ChartSpark    []int
	ChartBars     []ChartBarDatum

	// /media
	MediaMode string // "halfblock" or "ascii"

	// /indicators
	IndicatorCPU         float64
	IndicatorMem         float64
	IndicatorNet         float64
	IndicatorAlertSwitch bool
	IndicatorStatus      string

	// /navigation
	NavModalOpen    bool
	NavDialogStatus string

	// /lifecycle
	LifecycleStatus string

	// /resiliency
	ResiliencyLog string

	// /benchmark
	BenchRows      []string
	BenchLastRuns  int
	BenchP50Ms     float64
	BenchP95Ms     float64
	BenchTotalMs   float64
	BenchOpsPerSec float64
}

// ChartBarDatum represents a labeled bar in the /charts showcase.
type ChartBarDatum struct {
	Label string
	Value int
}

// DefaultShowcaseState returns clean, realistic initial data for all 16 routes.
func DefaultShowcaseState() *ShowcaseState {
	rows := make([]string, 20)
	for i := range rows {
		rows[i] = fmt.Sprintf("Row %02d · rev=0 · ready", i+1)
	}
	return &ShowcaseState{
		Counter:              0,
		CounterHistory:       []string{"Initial commit ready"},
		ControlAlertsEnabled: true,
		ControlCompactMode:   false,
		ControlRadioPlan:     "pro",
		ControlLastButton:    "Press or click any button variant above",
		LastDialogResult:     "No dialog triggered yet",
		FormName:             "Ada Lovelace",
		FormEmail:            "ada@fyre.dev",
		FormToken:            "fyre_live_9821",
		FormSubscribe:        true,
		FormAutoSync:         true,
		FormWorkers:          4,
		FormConcurrency:      65,
		SelectedListItem:     "bubbletea",
		ActiveTab:            "overview",
		ChartProgress:        68,
		ChartSpark:           []int{14, 22, 19, 31, 44, 38, 52, 61, 57, 74, 69, 86, 92, 84},
		ChartBars: []ChartBarDatum{
			{Label: "VML Parse", Value: 94},
			{Label: "VSS Resolve", Value: 82},
			{Label: "Diff Apply", Value: 98},
			{Label: "LipGloss", Value: 76},
		},
		MediaMode:            "halfblock",
		IndicatorCPU:         72,
		IndicatorMem:         58,
		IndicatorNet:         84,
		IndicatorAlertSwitch: true,
		IndicatorStatus:      "All cluster nodes healthy — 4/4 online",
		NavDialogStatus: "Ready to push routes or open overlays",
		LifecycleStatus: "Online — Tier 1 live <head> templates ingested & PWA cache warm",
		ResiliencyLog:   "Clean baseline — 0 diagnostics. Inject a fault below to test isolation.",
		BenchRows:       rows,
	}
}

// Fixtures maps every canonical showcase route path to its default VML generator.
var Fixtures = map[string]func(state *ShowcaseState, profile fyrebridge.ClientProfile) string{
	"/counter":              RenderCounterVML,
	"/terminal-native":      RenderTerminalNativeVML,
	"/vss":                  RenderVSSVML,
	"/typography":           RenderTypographyVML,
	"/controls":             RenderControlsVML,
	"/forms":                RenderFormsVML,
	"/layout":               RenderLayoutVML,
	"/collections":          RenderCollectionsVML,
	"/charts":               RenderChartsVML,
	"/media":                RenderMediaVML,
	"/indicators":           RenderIndicatorsVML,
	"/animations":           RenderAnimationsVML,
	"/navigation":           RenderNavigationVML,
	"/navigation/detail/1":  RenderNavigationDetail1VML,
	"/navigation/detail/2":  RenderNavigationDetail2VML,
	"/lifecycle":            RenderLifecycleVML,
	"/lifecycle/cached":     RenderLifecycleCachedVML,
	"/resiliency":           RenderResiliencyVML,
	"/benchmark":            RenderBenchmarkVML,
}

func xmlEsc(s string) string {
	return html.EscapeString(s)
}

func boolStr(b bool) string {
	if b {
		return "true"
	}
	return "false"
}

// RenderCounterVML builds screen 1: /counter.
func RenderCounterVML(st *ShowcaseState, _ fyrebridge.ClientProfile) string {
	var histItems strings.Builder
	for i, entry := range st.CounterHistory {
		histItems.WriteString(fmt.Sprintf(`<Text id="counter-hist-%d" variant="muted">• %s</Text>`, i, xmlEsc(entry)))
	}
	return fmt.Sprintf(`<!doctype bubbletea+vml>
<vml>
  <head>
    <title>Counter &amp; Live Atomic Diffs</title>
  </head>
  <body>
    <VStack spacing="1">
      <Card title="Atomic Diff Counter">
        <VStack spacing="1">
          <HStack spacing="2">
            <Text variant="muted">Live Count:</Text>
            <Text id="counter-value" variant="title" style="Bold(true); Foreground(#38BDF8)">%d</Text>
            <Badge id="counter-latency" variant="info">last diff: %.3f ms</Badge>
          </HStack>
          <HStack spacing="1">
            <Button id="btn-inc-1" variant="primary">+1</Button>
            <Button id="btn-dec-1" variant="secondary">-1</Button>
            <Button id="btn-inc-10" variant="tonal">+10</Button>
            <Button id="btn-reset" variant="danger">Reset</Button>
          </HStack>
        </VStack>
      </Card>
      <Card title="Atomic SetTextOp History">
        <VStack id="counter-history" spacing="0">
          %s
        </VStack>
      </Card>
    </VStack>
  </body>
</vml>`, st.Counter, st.CounterLastMs, histItems.String())
}

// RenderTerminalNativeVML builds screen 2: /terminal-native.
func RenderTerminalNativeVML(_ *ShowcaseState, p fyrebridge.ClientProfile) string {
	layoutMode := "Desktop Split (Wide)"
	if p.Cols < 85 || p.Target == fyrebridge.TargetNarrow {
		layoutMode = "Compact Single-Column (Narrow)"
	}
	return fmt.Sprintf(`<!doctype bubbletea+vml>
<vml>
  <head>
    <title>Terminal Native Negotiation</title>
  </head>
  <body>
    <VStack spacing="1">
      <Card title="RFC 9110 Accept Header">
        <VStack spacing="1">
          <Text variant="muted">Sent automatically on every navigation &amp; profile sync:</Text>
          <Code block="true">%s</Code>
        </VStack>
      </Card>
      <HStack split="true" spacing="2">
        <Card title="Negotiated Capabilities">
          <VStack spacing="0">
            <Text><Span bold="true">Dialect: </Span><Span color="cyan">%s</Span></Text>
            <Text><Span bold="true">Target: </Span><Span color="emerald">%s</Span></Text>
            <Text><Span bold="true">Color Depth: </Span><Span color="amber">%s</Span></Text>
            <Text><Span bold="true">Color Scheme: </Span><Span color="accent">%s</Span></Text>
            <Text><Span bold="true">Viewport: </Span><Span>%d cols × %d rows</Span></Text>
            <Text><Span bold="true">Unicode / Mouse: </Span><Span>%t / %t</Span></Text>
            <Text><Span bold="true">Layout Mode: </Span><Span color="cyan">%s</Span></Text>
          </VStack>
        </Card>
        <Card title="Live Profile Simulator">
          <VStack spacing="1">
            <Text variant="muted">Switch terminal profiles to trigger live VSS @media &amp; negotiation:</Text>
            <HStack spacing="1">
              <Button id="prof-desktop" variant="primary">Desktop 120×36</Button>
              <Button id="prof-narrow" variant="tonal">Narrow 64×22</Button>
              <Button id="prof-ssh" variant="secondary">SSH 256-Color</Button>
              <Button id="prof-mono" variant="outlined">Mono</Button>
              <Button id="prof-light" variant="secondary">Light Theme</Button>
            </HStack>
          </VStack>
        </Card>
      </HStack>
    </VStack>
  </body>
</vml>`,
		xmlEsc(p.AcceptHeader()),
		xmlEsc(p.Dialect),
		xmlEsc(string(p.Target)),
		xmlEsc(string(p.ColorDepth)),
		xmlEsc(string(p.ColorScheme)),
		p.Cols, p.Rows,
		p.Unicode, p.Mouse,
		xmlEsc(layoutMode),
	)
}

func vssCardModeLabel(compact, highlight, reset bool) string {
	if reset {
		return "reset; (ASCII border)"
	}
	if highlight && compact {
		return "Compact + Highlight"
	}
	if highlight {
		return "Highlighted (double border)"
	}
	if compact {
		return "Compact (normal border)"
	}
	return "Default"
}

// RenderVSSVML builds screen 3: /vss.
func RenderVSSVML(st *ShowcaseState, p fyrebridge.ClientProfile) string {
	cardClasses := []string{"vss-card"}
	if st.VSSCompact {
		cardClasses = append(cardClasses, "compact")
	}
	if st.VSSHighlight {
		cardClasses = append(cardClasses, "highlighted")
	}
	if st.VSSReset {
		cardClasses = append(cardClasses, "vss-reset-demo")
	}
	modeLabel := vssCardModeLabel(st.VSSCompact, st.VSSHighlight, st.VSSReset)

	responsiveMsg := "@media (min-cols: 90) ACTIVE — wide multi-column styling"
	if p.Cols < 90 {
		responsiveMsg = "@media (max-cols: 89) ACTIVE — narrow compact styling"
	}

	return fmt.Sprintf(`<!doctype bubbletea+vml>
<vml>
  <head>
    <title>View Style Sheets (VSS 1.0 Core)</title>
    <link rel="stylesheet" type="text/bubbletea+vss" href="/styles/bubbletea.vss"/>
    <style type="text/bubbletea+vss">
      .vss-inline-banner {
        Border("rounded");
        BorderForeground(var(--accent-bright));
        Padding(0, 1);
      }
    </style>
  </head>
  <body>
    <VStack spacing="1">
      <Box class="vss-inline-banner">
        <HStack spacing="2">
          <Text class="vss-lead">VSS 1.0 Core Cascade</Text>
          <Text id="vss-media-status" class="vss-responsive-badge">%s</Text>
        </HStack>
      </Box>
      <HStack spacing="1">
        <Button id="vss-toggle-compact" variant="secondary">Compact: %s</Button>
        <Button id="vss-toggle-highlight" variant="tonal">Highlight: %s</Button>
        <Button id="vss-toggle-theme" variant="primary">Theme: %s</Button>
        <Button id="vss-toggle-reset" variant="outlined">reset;: %s</Button>
      </HStack>
      <HStack split="true" spacing="2">
        <Box id="vss-preview-card" class="%s">
          <Text id="vss-card-title" class="vss-card-title">Nested &amp; Layered Card (%s)</Text>
          <Text class="vss-note">Styled via @import tokens.vss, @layer base/components/utilities, &amp; nesting, and var(--accent).</Text>
          <Text id="vss-supports-label" class="vss-supports-probe">@supports (Border("rounded")) and (element(Card)): MATCHED</Text>
        </Box>
        <Box id="vss-attr-card" class="vss-attr-card" data-accent="#34D399">
          <Text variant="heading">Typed attr() + Color Scheme</Text>
          <Text>Border color dynamically resolved from data-accent="#34D399" via attr(data-accent type(&lt;color&gt;), #34D399).</Text>
          <Text variant="muted">Press 'i' to inspect VML, bubbletea.vss &amp; tokens.vss live!</Text>
        </Box>
      </HStack>
    </VStack>
  </body>
</vml>`,
		xmlEsc(responsiveMsg),
		onOff(st.VSSCompact),
		onOff(st.VSSHighlight),
		xmlEsc(string(p.ColorScheme)),
		onOff(st.VSSReset),
		strings.Join(cardClasses, " "),
		xmlEsc(modeLabel),
	)
}

// RenderTypographyVML builds screen 4: /typography.
func RenderTypographyVML(_ *ShowcaseState, _ fyrebridge.ClientProfile) string {
	return `<!doctype bubbletea+vml>
<vml>
  <head>
    <title>Typography, Inline Spans, Markdown &amp; Formatters</title>
  </head>
  <body>
    <VStack spacing="1">
      <Card title="Inline Spans, Badges &amp; Variants">
        <VStack spacing="0">
          <Text variant="title">Fyre Bubble Tea Typography</Text>
          <Text>Mix <Span bold="true" color="cyan">bold cyan</Span>, <Span italic="true" color="amber">italic amber</Span>, <Span underline="true" color="emerald">underlined emerald</Span>, and <Code>text/bubbletea+vml</Code> inline.</Text>
          <HStack spacing="1">
            <Badge variant="accent">VML 2.0</Badge>
            <Badge variant="success">VSS 1.0 Core</Badge>
            <Badge variant="info">Lip Gloss v2</Badge>
            <Badge variant="warning">Zero-Crash</Badge>
            <Badge variant="danger">Race-Free</Badge>
          </HStack>
        </VStack>
      </Card>
      <HStack split="true" spacing="2">
        <Card title="Built-in Formatters">
          <VStack spacing="0">
            <Text><Span bold="true">Revenue (USD): </Span><Span color="emerald" format="currency" currency="USD" value="148290.5"/></Text>
            <Text><Span bold="true">EU ARR (EUR): </Span><Span color="cyan" format="currency" currency="EUR" value="92450.25"/></Text>
            <Text><Span bold="true">Success Rate: </Span><Span color="amber" format="percent" value="0.994"/></Text>
            <Text><Span bold="true">Commits / Sec: </Span><Span bold="true" format="number" value="1248500"/></Text>
          </VStack>
        </Card>
        <Card title="Native Markdown">
          <Markdown>
## Server-Driven TUI
Render **bold**, *italic*, and ` + "`inline code`" + ` cleanly.
- Native **Lip Gloss v2** styles &amp; wrapping
- Zero external browser runtime needed
> Fast, crisp, keyboard-first terminal UX.
          </Markdown>
        </Card>
      </HStack>
    </VStack>
  </body>
</vml>`
}

// RenderControlsVML builds screen 5: /controls.
func RenderControlsVML(st *ShowcaseState, _ fyrebridge.ClientProfile) string {
	return fmt.Sprintf(`<!doctype bubbletea+vml>
<vml>
  <head>
    <title>Interactive Controls &amp; Native Dialogs</title>
  </head>
  <body>
    <VStack spacing="1">
      <Card title="Button Variants (Tab to focus · Enter to activate)">
        <VStack spacing="1">
          <HStack spacing="1">
            <Button id="ctrl-btn-primary" variant="primary">Primary</Button>
            <Button id="ctrl-btn-secondary" variant="secondary">Secondary</Button>
            <Button id="ctrl-btn-tonal" variant="tonal">Tonal</Button>
            <Button id="ctrl-btn-outlined" variant="outlined">Outlined</Button>
            <Button id="ctrl-btn-danger" variant="danger">Danger</Button>
            <Button id="ctrl-btn-ghost" variant="ghost">Ghost</Button>
          </HStack>
          <Text id="ctrl-btn-status" variant="info">%s</Text>
        </VStack>
      </Card>
      <HStack split="true" spacing="2">
        <Card title="Toggles &amp; RadioGroup">
          <VStack spacing="0">
            <Checkbox id="ctrl-checkbox" checked="%s">Enable live telemetry alerts</Checkbox>
            <Toggle id="ctrl-toggle" checked="%s">Compact status badges</Toggle>
            <Divider label="Deployment Tier"/>
            <RadioGroup id="ctrl-radio" value="%s">
              <RadioItem id="radio-starter" value="starter">Starter (1 node)</RadioItem>
              <RadioItem id="radio-pro" value="pro">Pro Cluster (8 nodes)</RadioItem>
              <RadioItem id="radio-enterprise" value="enterprise">Enterprise Mesh (32 nodes)</RadioItem>
            </RadioGroup>
          </VStack>
        </Card>
        <Card title="Native Dialog Bridge">
          <VStack spacing="1">
            <Text variant="muted">Triggers Host.RequestDialog (Alert / Confirm / Prompt):</Text>
            <HStack spacing="1">
              <Button id="dlg-open-alert" variant="primary">Open Alert</Button>
              <Button id="dlg-open-confirm" variant="tonal">Open Confirm</Button>
              <Button id="dlg-open-prompt" variant="secondary">Open Prompt</Button>
            </HStack>
            <Text id="ctrl-dialog-result" variant="info">Last result: %s</Text>
          </VStack>
        </Card>
      </HStack>
    </VStack>
  </body>
</vml>`,
		xmlEsc(st.ControlLastButton),
		boolStr(st.ControlAlertsEnabled),
		boolStr(st.ControlCompactMode),
		xmlEsc(st.ControlRadioPlan),
		xmlEsc(st.LastDialogResult),
	)
}

// RenderFormsVML builds screen 6: /forms.
func RenderFormsVML(st *ShowcaseState, _ fyrebridge.ClientProfile) string {
	maskedLen := len([]rune(st.FormToken))
	return fmt.Sprintf(`<!doctype bubbletea+vml>
<vml>
  <head>
    <title>Reactive Form Controls</title>
  </head>
  <body>
    <HStack split="true" spacing="2">
      <Card title="Interactive Form">
        <VStack spacing="1">
          <TextInput id="form-name" label="Operator Name" placeholder="Enter your name" value="%s"/>
          <TextInput id="form-email" label="Email Address" placeholder="you@fyre.dev" value="%s"/>
          <TextInput id="form-token" label="API Token (Password Mask)" password="true" placeholder="Secret token" value="%s"/>
          <Checkbox id="form-subscribe" checked="%s">Receive release digests</Checkbox>
          <Toggle id="form-autosync" checked="%s">Auto-sync state diffs</Toggle>
          <Stepper id="form-workers" label="Workers" min="1" max="32" step="1" value="%g"/>
          <Slider id="form-concurrency" label="Throughput" min="0" max="100" step="5" value="%g"/>
          <Button id="form-reset" variant="danger">Reset Form</Button>
        </VStack>
      </Card>
      <Card title="Live EditControlEvent Echo">
        <VStack spacing="0">
          <Text variant="muted">Synchronized live via fyrebridge.EditControlEvent:</Text>
          <Spacer size="1"/>
          <Text id="echo-name"><Span bold="true">Name: </Span><Span color="cyan">%s</Span></Text>
          <Text id="echo-email"><Span bold="true">Email: </Span><Span color="cyan">%s</Span></Text>
          <Text id="echo-token"><Span bold="true">Token length: </Span><Span color="amber">%d chars (masked)</Span></Text>
          <Text id="echo-subscribe"><Span bold="true">Subscribe: </Span><Span color="emerald">%t</Span></Text>
          <Text id="echo-autosync"><Span bold="true">Auto-sync: </Span><Span color="emerald">%t</Span></Text>
          <Text id="echo-workers"><Span bold="true">Workers: </Span><Span bold="true">%g</Span></Text>
          <Text id="echo-concurrency"><Span bold="true">Throughput: </Span><Span bold="true">%g%%</Span></Text>
        </VStack>
      </Card>
    </HStack>
  </body>
</vml>`,
		xmlEsc(st.FormName),
		xmlEsc(st.FormEmail),
		xmlEsc(st.FormToken),
		boolStr(st.FormSubscribe),
		boolStr(st.FormAutoSync),
		st.FormWorkers,
		st.FormConcurrency,
		xmlEsc(st.FormName),
		xmlEsc(st.FormEmail),
		maskedLen,
		st.FormSubscribe,
		st.FormAutoSync,
		st.FormWorkers,
		st.FormConcurrency,
	)
}

// RenderLayoutVML builds screen 7: /layout.
func RenderLayoutVML(_ *ShowcaseState, p fyrebridge.ClientProfile) string {
	return fmt.Sprintf(`<!doctype bubbletea+vml>
<vml>
  <head>
    <title>Adaptive Layouts, Grids &amp; Lip Gloss Borders</title>
  </head>
  <body>
    <VStack spacing="1">
      <Card title="Adaptive Grid (3 columns on wide, auto-collapses on narrow)">
        <Grid columns="3" spacing="1">
          <Box style="Border('rounded'); BorderForeground(#7C6EF6); Padding(0, 1)">
            <Text variant="heading">Rounded Border</Text>
            <Text variant="muted">Default card chrome</Text>
          </Box>
          <Box style="Border('double'); BorderForeground(#38BDF8); Padding(0, 1)">
            <Text variant="heading">Double Border</Text>
            <Text variant="muted">Modals &amp; highlights</Text>
          </Box>
          <Box style="Border('thick'); BorderForeground(#34D399); Padding(0, 1)">
            <Text variant="heading">Thick Border</Text>
            <Text variant="muted">Primary callouts</Text>
          </Box>
        </Grid>
      </Card>
      <Divider label="Split Row &amp; Classic Borders"/>
      <HStack split="true" spacing="2">
        <Box style="Border('normal'); BorderForeground(#FBBF24); Padding(0, 1)">
          <Text variant="heading">Normal Border</Text>
          <Text>Clean single-line box drawing for dense inspector panes.</Text>
        </Box>
        <Box style="Border('ascii'); BorderForeground(#9CA3AF); Padding(0, 1)">
          <Text variant="heading">ASCII Border</Text>
          <Text>Universal fallback for TERM=dumb &amp; non-UTF-8 terminals (viewport: %d×%d).</Text>
        </Box>
      </HStack>
    </VStack>
  </body>
</vml>`, p.Cols, p.Rows)
}

// RenderCollectionsVML builds screen 8: /collections.
func RenderCollectionsVML(st *ShowcaseState, _ fyrebridge.ClientProfile) string {
	return fmt.Sprintf(`<!doctype bubbletea+vml>
<vml>
  <head>
    <title>Lists, Lip Gloss Tables &amp; Interactive Tabs</title>
  </head>
  <body>
    <VStack spacing="1">
      <Card title="Lip Gloss v2 Styled Table">
        <Table id="coll-table" headers="Client,Media Type,Latency">
          <Row><Cell>Bubble Tea</Cell><Cell>text/bubbletea+vml</Cell><Cell>0.18 ms</Cell></Row>
          <Row><Cell>SwiftUI</Cell><Cell>text/swiftui+vml</Cell><Cell>0.42 ms</Cell></Row>
          <Row><Cell>Compose</Cell><Cell>text/compose+vml</Cell><Cell>0.51 ms</Cell></Row>
        </Table>
      </Card>
      <HStack split="true" spacing="2">
        <Card id="coll-list-card" title="Selectable List (selected: %s)">
          <List id="coll-list" selection="%s">
            <ListItem id="li-bt" value="bubbletea" subtitle="Go + Lip Gloss v2" meta="ACTIVE">Fyre Bubble Tea</ListItem>
            <ListItem id="li-swift" value="swiftui" subtitle="iOS / macOS native" meta="NATIVE">Fyre SwiftUI</ListItem>
            <ListItem id="li-jetpack" value="jetpack" subtitle="Android Compose" meta="NATIVE">Fyre Jetpack</ListItem>
            <ListItem id="li-web" value="html" subtitle="Browser LiveView" meta="WEB">Phoenix LiveView</ListItem>
          </List>
        </Card>
        <Card title="Interactive Tabs">
          <Tabs id="coll-tabs" selected="%s">
            <Tab id="tab-overview" value="overview" label="Overview">
              <Text>Active panel: <Span bold="true" color="cyan">Overview</Span> — Bubble Tea v2 renders server-driven VML natively with full keyboard focus.</Text>
            </Tab>
            <Tab id="tab-specs" value="specs" label="Specs">
              <Text>Active panel: <Span bold="true" color="emerald">Specs</Span> — Supports VML 2.0, VSS 1.0 Core, RFC 9110 Accept negotiation, and 4-tier lifecycle overlays.</Text>
            </Tab>
            <Tab id="tab-metrics" value="metrics" label="Metrics">
              <Text>Active panel: <Span bold="true" color="amber">Metrics</Span> — O(1) Store node index, deduplicated interned style tables, and zero-allocation diff loops.</Text>
            </Tab>
          </Tabs>
        </Card>
      </HStack>
    </VStack>
  </body>
</vml>`,
		xmlEsc(st.SelectedListItem),
		xmlEsc(st.SelectedListItem),
		xmlEsc(st.ActiveTab),
	)
}

// RenderChartsVML builds screen 9: /charts.
func RenderChartsVML(st *ShowcaseState, _ fyrebridge.ClientProfile) string {
	sparkStrs := make([]string, len(st.ChartSpark))
	for i, v := range st.ChartSpark {
		sparkStrs[i] = fmt.Sprintf("%d", v)
	}
	var barsXML strings.Builder
	for _, b := range st.ChartBars {
		barsXML.WriteString(fmt.Sprintf(`<Bar label="%s" value="%d"/>`, xmlEsc(b.Label), b.Value))
	}
	return fmt.Sprintf(`<!doctype bubbletea+vml>
<vml>
  <head>
    <title>Data Visualization</title>
  </head>
  <body>
    <VStack spacing="1">
      <HStack spacing="1">
        <Button id="chart-step" variant="primary">Step +10%%</Button>
        <Button id="chart-random" variant="tonal">Randomize Data</Button>
        <Button id="chart-reset" variant="secondary">Reset</Button>
      </HStack>
      <Card title="Bubbles v2 Progress &amp; Unicode Sparkline">
        <VStack spacing="1">
          <Progress id="chart-progress" label="Cluster Sync" min="0" max="100" value="%g"/>
          <Sparkline id="chart-sparkline" label="Commits/s" values="%s"/>
        </VStack>
      </Card>
      <Card title="Stage Throughput (BarChart)">
        <BarChart id="chart-bars">
          %s
        </BarChart>
      </Card>
      <HStack split="true" spacing="2">
        <Canvas id="chart-canvas-braille" title="Braille Canvas (2x4/cell)" marker="braille" width="38" height="6">
          <CanvasWave amplitude="30" frequency="2" color="#38BDF8"/>
          <CanvasOrbit cx="50" cy="50" rx="34" ry="34" color="#7C6EF6"/>
        </Canvas>
        <Canvas id="chart-canvas-halfblock" title="HalfBlock Canvas (1x2/cell)" marker="halfblock" width="38" height="6">
          <CanvasRect x="10" y="16" width="30" height="54" fill="true" color="#34D399"/>
          <CanvasCircle cx="70" cy="50" r="24" color="#FBBF24"/>
          <CanvasLine x1="5" y1="86" x2="95" y2="14" color="#FB7185"/>
        </Canvas>
      </HStack>
    </VStack>
  </body>
</vml>`, st.ChartProgress, strings.Join(sparkStrs, ","), barsXML.String())
}

// RenderMediaVML builds screen 10: /media.
func RenderMediaVML(st *ShowcaseState, _ fyrebridge.ClientProfile) string {
	mode := st.MediaMode
	if mode == "" {
		mode = "halfblock"
	}
	return fmt.Sprintf(`<!doctype bubbletea+vml>
<vml>
  <head>
    <title>Media &amp; System Icons</title>
  </head>
  <body>
    <VStack spacing="1">
      <HStack spacing="2">
        <Button id="media-toggle-mode" variant="primary">Raster Mode: %s</Button>
        <Badge variant="info">LRU ImageCache Active</Badge>
      </HStack>
      <HStack split="true" spacing="2">
        <Card title="AsyncImage Terminal Raster">
          <VStack spacing="1">
            <AsyncImage id="media-demo-img" src="%s" alt="Fyre Gradient Asset (32x16 PNG)" width="24" height="6" mode="%s"/>
            <AsyncImage id="media-fallback-img" src="" alt="Alt-Text Graceful Fallback"/>
          </VStack>
        </Card>
        <Card title="System Icons &amp; Labels">
          <VStack spacing="0">
            <HStack spacing="2">
              <Image systemName="star.fill" alt="Featured" color="#FBBF24"/>
              <Image systemName="bolt.fill" alt="Fast Diff" color="#38BDF8"/>
              <Image systemName="terminal" alt="Bubble Tea v2" color="#7C6EF6"/>
            </HStack>
            <HStack spacing="2">
              <Image systemName="wifi" alt="Connected" color="#34D399"/>
              <Image systemName="lock.fill" alt="Strict XML" color="#38BDF8"/>
              <Image systemName="chart.bar" alt="Telemetry" color="#FBBF24"/>
            </HStack>
            <Divider/>
            <Label icon="sparkles">Adaptive Unicode / ASCII icon catalog</Label>
            <Label icon="checkmark.circle">Zero external font binaries needed</Label>
          </VStack>
        </Card>
      </HStack>
    </VStack>
  </body>
</vml>`, xmlEsc(strings.ToUpper(mode)), demoMediaDataURL, xmlEsc(mode))
}

// RenderIndicatorsVML builds screen 11: /indicators.
func RenderIndicatorsVML(st *ShowcaseState, _ fyrebridge.ClientProfile) string {
	overall := (st.IndicatorCPU + st.IndicatorMem + st.IndicatorNet) / 3.0
	return fmt.Sprintf(`<!doctype bubbletea+vml>
<vml>
  <head>
    <title>Indicators &amp; Status</title>
  </head>
  <body>
    <VStack spacing="1">
      <HStack spacing="2">
        <Button id="ind-pulse" variant="primary">Simulate Load Spike</Button>
        <Button id="ind-reset" variant="secondary">Normalize</Button>
        <Switch id="ind-switch" checked="%s">Live Alert Monitoring</Switch>
      </HStack>
      <HStack split="true" spacing="2">
        <Card title="LineGauges &amp; Progress">
          <VStack spacing="1">
            <LineGauge id="ind-cpu" label="CPU " min="0" max="100" value="%g" animated="true" color="#38BDF8"/>
            <LineGauge id="ind-mem" label="Mem " min="0" max="100" value="%g" animated="true" color="#34D399"/>
            <LineGauge id="ind-net" label="Net " min="0" max="100" value="%g" animated="true" color="#FBBF24"/>
            <Divider/>
            <Progress id="ind-overall" label="Load" min="0" max="100" value="%.0f"/>
          </VStack>
        </Card>
        <Card title="Spinners &amp; Status Badges">
          <VStack spacing="1">
            <HStack spacing="1">
              <Badge variant="success">HEALTHY</Badge>
              <Badge variant="info">SYNCING</Badge>
              <Badge variant="warning">DEGRADED</Badge>
              <Badge variant="danger">CRITICAL</Badge>
              <Badge variant="neutral">IDLE</Badge>
            </HStack>
            <Spinner kind="minidot" label="Control plane heartbeat"/>
            <Spinner kind="meter" label="Telemetry stream"/>
            <Divider/>
            <Text id="ind-live-status" aria-live="polite" variant="info">%s</Text>
          </VStack>
        </Card>
      </HStack>
    </VStack>
  </body>
</vml>`,
		boolStr(st.IndicatorAlertSwitch),
		st.IndicatorCPU,
		st.IndicatorMem,
		st.IndicatorNet,
		overall,
		xmlEsc(st.IndicatorStatus),
	)
}

// RenderAnimationsVML builds screen 10: /animations.
func RenderAnimationsVML(_ *ShowcaseState, p fyrebridge.ClientProfile) string {
	motionState := "Live Motion Enabled"
	if p.ReducedMotion {
		motionState = "Reduced Motion Active (static frames)"
	}
	return fmt.Sprintf(`<!doctype bubbletea+vml>
<vml>
  <head>
    <title>Live Motion, Spinners &amp; PhaseAnimator</title>
  </head>
  <body>
    <VStack spacing="1">
      <HStack spacing="2">
        <Button id="anim-toggle-reduced" variant="primary">Toggle Reduced Motion</Button>
        <Badge variant="info">%s</Badge>
      </HStack>
      <HStack split="true" spacing="2">
        <Card title="Bubbles v2 Spinners">
          <VStack spacing="0">
            <Spinner kind="minidot" label="MiniDot — Diff engine active"/>
            <Spinner kind="dot" label="Dot — Syncing VSS tokens"/>
            <Spinner kind="pulse" label="Pulse — Streaming telemetry"/>
            <Spinner kind="points" label="Points — Negotiating profile"/>
            <Spinner kind="meter" label="Meter — Rendering canvas"/>
            <Spinner kind="line" label="Line — ASCII safe fallback"/>
          </VStack>
        </Card>
        <Card title="PhaseAnimator &amp; AnimatedCounter">
          <VStack spacing="1">
            <PhaseAnimator label="Pipeline" phases="Idle|Fetch|Diff|Commit" speed="5"/>
            <AnimatedCounter label="Frames Rendered" value="1200" live="true"/>
            <Progress label="Render Budget" min="0" max="100" value="84"/>
          </VStack>
        </Card>
      </HStack>
    </VStack>
  </body>
</vml>`, xmlEsc(motionState))
}

// RenderNavigationVML builds screen 11: /navigation.
func RenderNavigationVML(st *ShowcaseState, _ fyrebridge.ClientProfile) string {
	return fmt.Sprintf(`<!doctype bubbletea+vml>
<vml>
  <head>
    <title>History Stack, Modal &amp; Dialogs</title>
  </head>
  <body>
    <VStack spacing="1">
      <Card title="Navigation Stack Root (/navigation)">
        <VStack spacing="1">
          <Text>Push nested VML views onto the tab's real history stack, then pop back cleanly:</Text>
          <HStack spacing="1">
            <Button id="nav-push-1" variant="primary">Push Detail #1</Button>
            <Button id="nav-open-modal" variant="tonal">Open Modal</Button>
            <Button id="nav-open-confirm" variant="secondary">Open Confirm Dialog</Button>
          </HStack>
          <Text id="nav-status" variant="muted">%s</Text>
        </VStack>
      </Card>
      <Modal id="nav-modal" title="Native VML Modal Overlay" open="%s">
        <VStack spacing="1">
          <Text>Composited centered using Lip Gloss v2 z-index layers over the live VML canvas.</Text>
          <Button id="nav-close-modal" variant="primary">Close Modal</Button>
        </VStack>
      </Modal>
    </VStack>
  </body>
</vml>`, xmlEsc(st.NavDialogStatus), boolStr(st.NavModalOpen))
}

// RenderNavigationDetail1VML builds /navigation/detail/1.
func RenderNavigationDetail1VML(_ *ShowcaseState, _ fyrebridge.ClientProfile) string {
	return `<!doctype bubbletea+vml>
<vml>
  <head>
    <title>Navigation Detail #1</title>
  </head>
  <body>
    <Card title="Detail Level 1 (/navigation/detail/1)">
      <VStack spacing="1">
        <Badge variant="info">History Depth +1</Badge>
        <Text>You navigated from /navigation to Detail #1 via the Host history stack.</Text>
        <HStack spacing="1">
          <Button id="nav-push-2" variant="primary">Push Detail #2</Button>
          <Button id="nav-go-back" variant="secondary">Go Back</Button>
          <Button id="nav-pop-root" variant="danger">Pop to Root</Button>
        </HStack>
      </VStack>
    </Card>
  </body>
</vml>`
}

// RenderNavigationDetail2VML builds /navigation/detail/2.
func RenderNavigationDetail2VML(_ *ShowcaseState, _ fyrebridge.ClientProfile) string {
	return `<!doctype bubbletea+vml>
<vml>
  <head>
    <title>Navigation Detail #2</title>
  </head>
  <body>
    <Card title="Detail Level 2 (/navigation/detail/2)">
      <VStack spacing="1">
        <Badge variant="success">Deep Stack Entry</Badge>
        <Text>Two levels deep! Go Back returns to Detail #1, or Pop to Root jumps straight to entry 0.</Text>
        <HStack spacing="1">
          <Button id="nav-go-back" variant="secondary">Go Back</Button>
          <Button id="nav-pop-root" variant="danger">Pop to Root</Button>
        </HStack>
      </VStack>
    </Card>
  </body>
</vml>`
}

// RenderLifecycleVML builds screen 12: /lifecycle (with VML §5 <head> templates!).
func RenderLifecycleVML(st *ShowcaseState, _ fyrebridge.ClientProfile) string {
	return fmt.Sprintf(`<!doctype bubbletea+vml>
<vml>
  <head>
    <title>VML Lifecycle Templates &amp; Offline Cache</title>
    <template name="disconnected" presentation="overlay">
      <VStack spacing="1">
        <Text variant="warning" bold="true">Offline — Route Not In PWA Cache</Text>
        <Text context="errorMessage">Unable to reach server while offline.</Text>
        <Text variant="muted">Failed URL: <Span context="failedURL"/></Text>
        <HStack spacing="1">
          <Button id="lc-overlay-retry" variant="primary" action="retry">Retry Connection</Button>
          <Button id="lc-overlay-back" variant="secondary" action="back">Go Back</Button>
        </HStack>
      </VStack>
    </template>
    <template name="error" presentation="replace">
      <VStack spacing="1">
        <Text variant="error" bold="true">Service Unavailable (HTTP <Span context="statusCode"/>)</Text>
        <Text context="errorMessage">Server returned an error response.</Text>
        <Text variant="muted">Endpoint: <Span context="failedURL"/></Text>
        <HStack spacing="1">
          <Button id="lc-error-retry" variant="primary" action="retry">Retry</Button>
          <Button id="lc-error-back" variant="secondary" action="back">Go Back</Button>
        </HStack>
      </VStack>
    </template>
  </head>
  <body>
    <VStack spacing="1">
      <Card title="VML §5 4-Tier Lifecycle &amp; PWA Cache Simulator">
        <VStack spacing="1">
          <Text>This page registers Tier 1 live &lt;head&gt; templates for disconnected &amp; error states and warms /lifecycle/cached.</Text>
          <HStack spacing="1">
            <Button id="lc-online" variant="primary">Go Online</Button>
            <Button id="lc-cache-hit" variant="tonal">Offline (Cache Hit)</Button>
            <Button id="lc-cache-miss" variant="secondary">Offline (Cache Miss)</Button>
            <Button id="lc-http-503" variant="danger">HTTP 503 Error</Button>
          </HStack>
          <Text id="lc-status" variant="info">%s</Text>
        </VStack>
      </Card>
    </VStack>
  </body>
</vml>`, xmlEsc(st.LifecycleStatus))
}

// RenderLifecycleCachedVML builds /lifecycle/cached (served from PWA cache when offline!).
func RenderLifecycleCachedVML(_ *ShowcaseState, _ fyrebridge.ClientProfile) string {
	return `<!doctype bubbletea+vml>
<vml>
  <head>
    <title>PWA Offline Cache Hit</title>
  </head>
  <body>
    <Card title="Served From Offline PWA Cache (/lifecycle/cached)">
      <VStack spacing="1">
        <Badge variant="success">PWA CACHE HIT</Badge>
        <Text>This route rendered seamlessly while simulated network connectivity is OFFLINE!</Text>
        <HStack spacing="1">
          <Button id="lc-online" variant="primary">Restore Online &amp; Return</Button>
          <Button id="lc-cache-miss" variant="secondary">Trigger Cache Miss</Button>
        </HStack>
      </VStack>
    </Card>
  </body>
</vml>`
}

// RenderResiliencyVML builds screen 13: /resiliency.
func RenderResiliencyVML(st *ShowcaseState, _ fyrebridge.ClientProfile) string {
	return fmt.Sprintf(`<!doctype bubbletea+vml>
<vml>
  <head>
    <title>Fault Isolation &amp; Diagnostics Lab</title>
  </head>
  <body>
    <VStack spacing="1">
      <Card title="Fault Injection Controls (Zero Crashes Guaranteed)">
        <VStack spacing="1">
          <Text>Inject malformed tags, lowercase casing typos, or unknown Lip Gloss modifiers live:</Text>
          <HStack spacing="1">
            <Button id="res-unknown-tag" variant="tonal">Inject Unknown Tag</Button>
            <Button id="res-casing-typo" variant="secondary">Inject Casing Typo</Button>
            <Button id="res-bad-modifier" variant="outlined">Inject Bad Modifier</Button>
            <Button id="res-clear" variant="primary">Clear Faults</Button>
          </HStack>
          <Text id="res-status" variant="muted">%s</Text>
        </VStack>
      </Card>
      <Card title="Fault Sandbox">
        <VStack id="res-sandbox" spacing="1">
          <Text id="res-sandbox-target">Sandbox healthy — valid Bubble Tea VML subtree.</Text>
        </VStack>
      </Card>
    </VStack>
  </body>
</vml>`, xmlEsc(st.ResiliencyLog))
}

// RenderBenchmarkVML builds screen 14: /benchmark.
func RenderBenchmarkVML(st *ShowcaseState, _ fyrebridge.ClientProfile) string {
	var leftCol, rightCol strings.Builder
	for i := 0; i < 10 && i < len(st.BenchRows); i++ {
		leftCol.WriteString(fmt.Sprintf(`<Text id="bench-row-%d">%s</Text>`, i, xmlEsc(st.BenchRows[i])))
	}
	for i := 10; i < 20 && i < len(st.BenchRows); i++ {
		rightCol.WriteString(fmt.Sprintf(`<Text id="bench-row-%d">%s</Text>`, i, xmlEsc(st.BenchRows[i])))
	}
	summary := "Press 'Run 200-Op Burst' to benchmark 200 atomic SetTextOp commits across 20 rows."
	if st.BenchLastRuns > 0 {
		summary = fmt.Sprintf(
			"Completed %d commits · p50=%.3f ms · p95=%.3f ms · total=%.2f ms (%.0f ops/sec)",
			st.BenchLastRuns, st.BenchP50Ms, st.BenchP95Ms, st.BenchTotalMs, st.BenchOpsPerSec,
		)
	}
	return fmt.Sprintf(`<!doctype bubbletea+vml>
<vml>
  <head>
    <title>200-Op Live RenderCommit Burst Benchmark</title>
  </head>
  <body>
    <VStack spacing="1">
      <Card title="Atomic RenderCommit Burst">
        <VStack spacing="1">
          <HStack spacing="1">
            <Button id="bench-run" variant="primary">Run 200-Op Burst</Button>
            <Button id="bench-reset" variant="secondary">Reset Rows</Button>
          </HStack>
          <Text id="bench-summary" variant="success">%s</Text>
        </VStack>
      </Card>
      <HStack split="true" spacing="2">
        <Card title="Rows 01–10">
          <VStack spacing="0">
            %s
          </VStack>
        </Card>
        <Card title="Rows 11–20">
          <VStack spacing="0">
            %s
          </VStack>
        </Card>
      </HStack>
    </VStack>
  </body>
</vml>`, xmlEsc(summary), leftCol.String(), rightCol.String())
}

func onOff(v bool) string {
	if v {
		return "ON"
	}
	return "OFF"
}
