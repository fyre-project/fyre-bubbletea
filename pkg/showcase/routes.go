// Package showcase implements the 16-screen interactive Fyre Bubble Tea v2
// showcase, VSS 1.0 Core stylesheet fixtures, reactive mock controller, and
// native Bubble Tea v2 TUI shell.
package showcase

import "github.com/fyre-project/fyre-bubbletea/pkg/fyrebridge"

// ShowcaseRoute describes one of the 16 interactive showcase screens.
type ShowcaseRoute struct {
	Path        string
	Title       string
	ShortTitle  string
	Category    string
	Description string
}

// Routes returns the ordered 16-screen showcase catalog matching Fyre SwiftUI parity.
func Routes() []ShowcaseRoute {
	return []ShowcaseRoute{
		{
			Path:        "/counter",
			Title:       "Counter & Atomic Diffs",
			ShortTitle:  "Counter",
			Category:    "Core",
			Description: "Live atomic SetTextOp mutations with microsecond diff latency & history.",
		},
		{
			Path:        "/terminal-native",
			Title:       "Terminal Negotiation",
			ShortTitle:  "Terminal Native",
			Category:    "Core",
			Description: "RFC 9110 Accept: text/bubbletea+vml negotiation & live profile simulator.",
		},
		{
			Path:        "/vss",
			Title:       "View Style Sheets (VSS)",
			ShortTitle:  "VSS 1.0 Core",
			Category:    "Styling",
			Description: "External @import, @layer, @media, @supports, & nesting, var(), attr(), reset;.",
		},
		{
			Path:        "/typography",
			Title:       "Typography & Formatters",
			ShortTitle:  "Typography",
			Category:    "UI",
			Description: "Headings, nested inline Spans, Badges, Markdown, Code & value formatters.",
		},
		{
			Path:        "/controls",
			Title:       "Controls & Dialogs",
			ShortTitle:  "Controls",
			Category:    "UI",
			Description: "All 6 Button variants, Checkbox, Toggle, RadioGroup & Alert/Confirm/Prompt.",
		},
		{
			Path:        "/forms",
			Title:       "Reactive Form Controls",
			ShortTitle:  "Forms",
			Category:    "UI",
			Description: "Unidirectional TextInput, Password, Checkbox, Stepper & Slider via EditControlEvent.",
		},
		{
			Path:        "/layout",
			Title:       "Adaptive Layouts & Borders",
			ShortTitle:  "Layouts",
			Category:    "UI",
			Description: "Responsive splits, Grids, Dividers & Lip Gloss border styles.",
		},
		{
			Path:        "/collections",
			Title:       "Lists, Tables & Tabs",
			ShortTitle:  "Collections",
			Category:    "Data",
			Description: "Selectable Lists, lipgloss/v2/table Tables & interactive Tabs.",
		},
		{
			Path:        "/charts",
			Title:       "Data Visualization & Canvas",
			ShortTitle:  "Charts",
			Category:    "Data",
			Description: "Progress bars, Sparklines, BarCharts & Braille/HalfBlock Canvas.",
		},
		{
			Path:        "/media",
			Title:       "Media & System Icons",
			ShortTitle:  "Media",
			Category:    "Media",
			Description: "AsyncImage half-block/ASCII rasterization, Image system icons & Labels.",
		},
		{
			Path:        "/indicators",
			Title:       "Indicators & Status",
			ShortTitle:  "Indicators",
			Category:    "UI",
			Description: "LineGauges, Progress, Spinners, Badges, Switch & aria-live status.",
		},
		{
			Path:        "/animations",
			Title:       "Live Motion & Spinners",
			ShortTitle:  "Animations",
			Category:    "Motion",
			Description: "Bubbles Spinners, PhaseAnimator, AnimatedCounter & Reduced Motion.",
		},
		{
			Path:        "/navigation",
			Title:       "History Stack & Modals",
			ShortTitle:  "Navigation",
			Category:    "Runtime",
			Description: "Multi-level history stack (Detail #1 -> #2 -> Back -> Pop to Root) & Modal.",
		},
		{
			Path:        "/lifecycle",
			Title:       "Lifecycle & Offline Cache",
			ShortTitle:  "Lifecycle",
			Category:    "Runtime",
			Description: "VML §5 <head> 4-tier lifecycle templates, PWA cache hit/miss & HTTP 503.",
		},
		{
			Path:        "/resiliency",
			Title:       "Fault Isolation Lab",
			ShortTitle:  "Resiliency",
			Category:    "Runtime",
			Description: "Inject unknown tags, casing typos & bad modifiers with zero crashes.",
		},
		{
			Path:        "/benchmark",
			Title:       "200-Op Burst Benchmark",
			ShortTitle:  "Benchmark",
			Category:    "Runtime",
			Description: "200 atomic SetTextOp RenderCommits across 20 rows with real p50/p95 stats.",
		},
	}
}

// FindRoute looks up a ShowcaseRoute by exact path (or returns index -1).
func FindRoute(path string) (ShowcaseRoute, int) {
	for i, r := range Routes() {
		if r.Path == path {
			return r, i
		}
	}
	return ShowcaseRoute{}, -1
}

// VSSFixtures exposes the canonical Bubble Tea VSS 1.0 Core stylesheets served
// by the showcase host and displayed in the Source Inspector.
var VSSFixtures = struct {
	TokensPath    string
	TokensVSS     string
	BubbleTeaPath string
	BubbleTeaVSS  string
}{
	TokensPath:    "/styles/tokens.vss",
	BubbleTeaPath: "/styles/bubbletea.vss",
	TokensVSS: `/* Fyre Bubble Tea VSS 1.0 Core Design Tokens (text/bubbletea+vss) */
:root {
  --accent: #7C6EF6;
  --accent-bright: #38BDF8;
  --surface-border: #434C6B;
  --text-primary: #F3F4F6;
  --text-muted: #9CA3AF;
  --success: #34D399;
  --warning: #FBBF24;
  --highlight-border: #F59E0B;
}

@media (color-scheme: light) {
  :root {
    --accent: #4F46E5;
    --accent-bright: #0284C7;
    --surface-border: #94A3B8;
    --text-primary: #0F172A;
    --text-muted: #475569;
    --success: #059669;
    --warning: #D97706;
    --highlight-border: #E11D48;
  }
}
`,
	BubbleTeaVSS: `/* Fyre Bubble Tea VSS 1.0 Core Stylesheet (text/bubbletea+vss) */
@layer base, components, utilities;
@import "/styles/tokens.vss";

@layer base {
  .vss-stage {
    Border("rounded");
    BorderForeground(var(--surface-border));
    Padding(0, 1);
  }

  .vss-lead {
    Foreground(var(--text-primary));
    Bold(true);
  }

  .vss-note {
    Foreground(var(--text-muted));
    Italic(true);
  }
}

@layer components {
  .vss-card {
    Border("rounded");
    BorderForeground(var(--accent));
    Padding(1, 2);

    &.compact {
      Padding(0, 1);
      Border("normal");
    }

    &.highlighted {
      Border("double");
      BorderForeground(var(--highlight-border));
    }

    > .vss-card-title {
      Foreground(var(--accent-bright));
      Bold(true);
    }
  }

  .vss-attr-card {
    Border("rounded");
    BorderForeground(attr(data-accent type(<color>), #34D399));
    Padding(0, 2);
  }
}

@layer utilities {
  .vss-reset-demo {
    reset;
    Border("ascii");
    Padding(0, 1);
    Foreground(var(--text-primary));
  }
}

@media (min-cols: 90) {
  .vss-responsive-badge {
    Foreground(var(--success));
    Bold(true);
  }
}

@media (max-cols: 89) {
  .vss-responsive-badge {
    Foreground(var(--warning));
    Bold(true);
  }
}

@supports (Border("rounded")) and (element(Card)) {
  .vss-supports-probe {
    Foreground(var(--success));
    Bold(true);
  }
}
`,
}

// RegisterStylesheets registers the showcase's external VSS stylesheets on host.
func RegisterStylesheets(host *fyrebridge.LocalVMLMockHost) {
	host.RegisterStylesheet(VSSFixtures.TokensPath, fyrebridge.VSSMediaType, VSSFixtures.TokensVSS)
	host.RegisterStylesheet(VSSFixtures.BubbleTeaPath, fyrebridge.VSSMediaType, VSSFixtures.BubbleTeaVSS)
	host.RegisterCachedStylesheet(VSSFixtures.TokensPath, fyrebridge.VSSMediaType, VSSFixtures.TokensVSS)
	host.RegisterCachedStylesheet(VSSFixtures.BubbleTeaPath, fyrebridge.VSSMediaType, VSSFixtures.BubbleTeaVSS)
}
