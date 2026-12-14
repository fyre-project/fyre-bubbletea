<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="https://raw.githubusercontent.com/fyre-project/fyre-brand/main/svg/fyre-lockup-dark.svg" />
    <source media="(prefers-color-scheme: light)" srcset="https://raw.githubusercontent.com/fyre-project/fyre-brand/main/svg/fyre-lockup-light.svg" />
    <img alt="fyre" src="https://raw.githubusercontent.com/fyre-project/fyre-brand/main/svg/fyre-lockup-dark.svg" height="64" />
  </picture>
</p>

# Fyre Bubble Tea

A native **Charm Bubble Tea v2** (`charm.land/bubbletea/v2`), **Lip Gloss v2**, and **Bubbles v2** runtime for **VML 2.1.0 (`text/bubbletea+vml`)**, **View Style Sheets 1.1.0 (`text/bubbletea+vss` & `text/vss`)**, and **`client-spec` v1.2.0** in Go (`github.com/fyre-project/fyre-bubbletea`).

Fyre Bubble Tea translates live server-driven VML trees, atomic `RenderOp` diffs, and VSS stylesheets into reactive, strictly unidirectional, keyboard- and mouse-driven Terminal UIs that run across macOS, Linux, Windows, `tmux`, and SSH sessions with zero GUI dependencies.

## Media Types & Dialect

| Concept | Value |
| --- | --- |
| **Module Path** | `github.com/fyre-project/fyre-bubbletea` |
| **Dialect** | `bubbletea` |
| **VML Media Type** | `text/bubbletea+vml` (legacy alias `application/bubbletea+vml`) |
| **VSS Media Type** | `text/bubbletea+vss` (legacy alias `application/bubbletea+vss`, generic `text/vss`) |
| **Doctype** | `<!doctype bubbletea+vml>` (or `<!doctype vml>`) |
| **Accept Header** | `Accept: text/bubbletea+vml; target=desktop; color-depth=truecolor; color-scheme=dark; cols=120; rows=36; unicode=true; mouse=true; locale=en-US; os=darwin` |

## Architecture

| Package | Description |
| --- | --- |
| **`pkg/fyrebridge`** | Go cgo bridge (`FYRE_WIRE_V1`, `crane-mock` v0.3.0) with strict bounded wire decoding (64 MiB frame, 500k nodes, 100k ops, 32 MiB string, UTF-8 & exact-length checks), VML 2.1.0 strict case-preserving XML parsing/serialization (with DTD/XXE rejection), VSS 1.1.0 cascade resolution, RFC 9110 `ClientProfile` negotiation (including `COLORFGBG` & `high-contrast`), physical TRBL `CSSEnv`, `FontFacePayload` raw binary delivery, `DialectManifest` wire encoding, capability & native-function hooks via `cgo.Handle`, `GeometrySnapshot` (all 14 `crane_geometry_*` C ABI functions), unified `FYRE-*` diagnostic taxonomy (`DiagnosticSink` 1024-key dedupe ring), and the VML §5 4-tier `LifecycleTemplateStore` (with `launch` template & canonical-origin 32-origin LRU). |
| **`pkg/fyrebubbletea`** | Thread-safe O(1) atomic DOM `Store` (rejecting seq 0 & gaps without mutation, `MaxUint64 -> 1` wraparound, batch rollback on invalid ops, `edit_revision` reconciliation, zero-clone cached snapshots, `ScrollToOp`, `ScrollIntoViewOp`, `ShrinkIfNeeded`), `Engine` + `TabSession` runtime (history traversal, 16-entry LRU frozen back-stack snapshots, distinct `Sheet`/`FullScreenCover`, 64 KB `RestorableSessionState`, `DeepLinkRouter`, `ReachabilityMonitor`, build-tag-gated `//go:build fyre_devtools` loopback/Bearer-authenticated `DevToolsServer` & `NodeHighlightOverlay`), canonical TUI capabilities (`fyre.clipboard`, `fyre.filePicker`, `fyre.haptics`, `fyre.notifications`), public `ElementRegistry` (panic fault boundary `FYRE-VIEW-001` & `FYRE-TAG-002` casing suggestions) & `ModifierRegistry` (512-entry LRU cache, 32 KB / 128-modifier caps, `SafeAttributes`), viewport-windowed `<List>`/`<LazyVStack>`/`<Table>`, Braille/HalfBlock `<Canvas>`, dimension-capped `<AsyncImage>`/`<Image>`, WAI-ARIA, and Bubble Tea v2 compositor. |
| **`pkg/showcase`** | Interactive **16-screen showcase** (`AppModel`, `ShowcaseController`, `Fixtures`, `VSSFixtures`) with adaptive wide/narrow shells, live hover & paste IME support, and a syntax-highlighted 3-tab Source Inspector (`VML`, `bubbletea.vss`, `tokens.vss`) with OSC-52 `[Copy]`. |
| **`cmd/fyre-bubbletea`** | CLI binary supporting interactive full-screen TUI mode and deterministic headless `--dump` rendering. |
| **`examples/fyre-starter`** | Minimal starter application demonstrating `LocalVMLMockHost`, `Engine`, custom element registration, VSS styling, and atomic diff updates. |

## 16-Screen Showcase Catalog

| # | Route | Screen | Highlights |
| --- | --- | --- | --- |
| 01 | `/counter` | Counter & Live Diffs | Atomic `SetTextOp` diffs without re-parsing, commit latency telemetry & history |
| 02 | `/terminal-native` | Terminal Native | RFC 9110 `Accept: text/bubbletea+vml` negotiation across `desktop`, `narrow`, `ssh`, `mono`, and `light` presets |
| 03 | `/vss` | View Style Sheets (VSS) | `/styles/bubbletea.vss` + `@import /styles/tokens.vss` + inline `<style>`, `@layer`, `@media`, `@supports`, `&` nesting, `var()`, `attr()`, `reset;` |
| 04 | `/typography` | Typography & Formatters | Nested `<Span>` styles, `<Markdown>`, `<Badge>`, `<Code>`, currency/percent/number formatters |
| 05 | `/controls` | Controls & Dialogs | 6 `Button` variants, `Checkbox`, `Toggle`, `RadioGroup`, live event echo, and native `Alert`/`Confirm`/`Prompt` dialogs |
| 06 | `/forms` | Reactive Forms | Editable `TextInput`, password input, toggles, `Stepper`/`Slider`, unidirectional `EditControlEvent` echo & Reset |
| 07 | `/layout` | Layouts & Borders | `VStack`, `HStack`, adaptive `Grid`, and Lip Gloss borders (`rounded`, `double`, `thick`, `normal`, `ascii`) |
| 08 | `/collections` | Lists, Tables & Tabs | Viewport-windowed `List`/`LazyVStack`, styled `lipgloss/v2/table` `Table`, and live `Tabs` filtering |
| 09 | `/charts` | Data Visualization & Canvas | `Progress` bars, Unicode `Sparkline`, `BarChart`, plus Braille (`2×4`/cell) & HalfBlock (`1×2`/cell) `<Canvas>` geometry |
| 10 | `/media` | Media & System Icons | `<AsyncImage>` LRU-cached half-block truecolor / ASCII rasterization, `<Image systemName="..."/>` icon catalog & `<Label>` |
| 11 | `/indicators` | Indicators & Status | `<LineGauge>`, `<Progress>`, `<Spinner>`, `<Badge>` variants, `<Switch>`, and WAI-ARIA `aria-live` status announcements |
| 12 | `/animations` | Live Motion | Animated `Spinner`, `PhaseAnimator`, `AnimatedCounter`, and Reduced Motion toggle |
| 13 | `/navigation` | Navigation & Modals | History stack (`Detail #1` → `Detail #2` → `Go Back` → `Pop to Root`), centered `Modal`, and dialogs |
| 14 | `/lifecycle` | Lifecycle & PWA | VML `<head>` lifecycle templates, PWA offline cache hit/miss, HTTP 503 error recovery & local `action="retry"` |
| 15 | `/resiliency` | Resiliency Lab | Fault-isolated unknown tags (`FYRE-TAG-001`), casing typos (`FYRE-TAG-002`), and malformed modifiers (`FYRE-MOD-001`) |
| 16 | `/benchmark` | 200-Op Burst Benchmark | 200 atomic `SetTextOp` mutations across 20 live rows with nearest-rank `p50`/`p95` latency |

## Quick Start

### Prerequisites

- **Go 1.26+**

### Run, Test, and Dump

```bash
# Run go vet, race-detector tests, cgocheck2, and benchmark budgets
./scripts/benchmark.sh

# Run the fyre-tck conformance adapter
./scripts/run-tck-adapter.sh

# Build bin/fyre-bubbletea (default release build omits DevTools)
./scripts/run-showcase.sh build

# Optional: build with DevTools enabled (loopback + Bearer token auth)
go build -tags fyre_devtools ./cmd/fyre-bubbletea

# Launch the interactive 16-screen showcase
./scripts/run-showcase.sh run --route /vss

# Run the minimal starter example
go run ./examples/fyre-starter --dump

# Deterministic headless snapshot renders (wide, narrow, ANSI color)
./scripts/run-showcase.sh dump --route /vss --cols 120 --rows 36
./scripts/run-showcase.sh dump --route /charts --cols 120 --rows 36
./scripts/run-showcase.sh dump --route /media --cols 120 --rows 36
./scripts/run-showcase.sh dump --route /terminal-native --target narrow --cols 64 --rows 22
```

### Rendering `text/bubbletea+vml` & `text/bubbletea+vss` in Go

```go
package main

import (
	"fmt"

	"github.com/fyre-project/fyre-bubbletea/pkg/fyrebridge"
	"github.com/fyre-project/fyre-bubbletea/pkg/fyrebubbletea"
)

func main() {
	host := fyrebridge.NewLocalVMLMockHost()
	defer host.Close()

	host.RegisterStylesheet("/styles/app.vss", "text/bubbletea+vss", `
@layer components {
    .hero {
        Border("rounded");
        BorderForeground("#7C3AED");
        Padding(1, 2);
    }
}
`)
	host.RegisterStaticRoute("/hello", `<!doctype bubbletea+vml>
<vml>
  <head>
    <title>Hello Fyre</title>
    <link rel="stylesheet" type="text/bubbletea+vss" href="/styles/app.vss" />
  </head>
  <body>
    <Box class="hero">
      <VStack spacing="1">
        <Text style="Bold(true); Foreground('#F8FAFC')">Hello from Fyre Bubble Tea</Text>
        <Button id="btn-ping" variant="primary">Ping Host</Button>
      </VStack>
    </Box>
  </body>
</vml>`)

	engine := fyrebubbletea.NewEngine(host, fyrebridge.DefaultClientProfile())
	defer engine.Close()

	session, err := engine.CreateTab("/hello")
	if err != nil {
		panic(err)
	}
	res := fyrebubbletea.RenderSession(engine, session, 100, 30, 0)
	fmt.Println(res.Content)
}
```

## Keybindings & Mouse Controls

### Mouse (Bubble Tea v2 `MouseModeAllMotion`)
- **Live Hover** — Moving the pointer over interactive controls dispatches `HoverEvent` enter/leave transitions to VSS `:hover` rules
- **Left Click (Sidebar)** — Focus sidebar and jump directly to any catalog route
- **Left Click (Narrow Top Bar `◀` / `▶`)** — Step to previous / next showcase route
- **Left Click (Canvas)** — Focus canvas and click any interactive control (`Button`, `TextInput`, `TextArea`, `SearchBar`, `Checkbox`, `Toggle`, `Switch`, `RadioItem`, `Slider`, `Stepper`, `NumberInput`, `Select`, `Tab`, `Link`, `ListItem`, `Table` row, Modal/Lifecycle action, or Dialog `OK`/`Cancel`)
- **Left Click (Header `[i]` / Source Inspector)** — Open Source Inspector, switch syntax-highlighted tabs (`1: VML`, `2: bubbletea.vss`, `3: tokens.vss`), click `[Copy]` (or press `c`) to copy via OSC-52 clipboard, or click outside / close hint to dismiss
- **Scroll Wheel** — Scroll the canvas viewport (or Source Inspector lines), or step routes when hovering the sidebar

### Keyboard
- `↑`/`↓` or `j`/`k` — Navigate routes (sidebar) or scroll/select list & table rows (canvas)
- `Tab` / `Shift+Tab` — Switch focus to canvas and cycle interactive controls
- `Enter` / `Space` — Activate focused button, toggle, radio, tab, or link
- `←`/`→` or `-`/`+` — Adjust focused `Slider` / `Stepper`
- `i` — Toggle live **Source Inspector** (`1: VML` · `2: bubbletea.vss` · `3: tokens.vss`)
- `r` — Reload current route / retry failed navigation
- `[` / `]` — Previous / next showcase route
- `q` / `Ctrl+C` — Quit

## Specifications & Shared Engine

- [VML Specification](https://github.com/fyre-project/vml-spec) (`text/bubbletea+vml`, v2.1.0)
- [VSS Specification](https://github.com/fyre-project/vss-spec) (`text/bubbletea+vss` & `text/vss`, v1.1.0)
- [Crane Mock Engine](https://github.com/fyre-project/crane-mock) (Shared Zig mock Crane engine, v0.3.0)
- [Fyre Client Specification](https://github.com/fyre-project/client-spec) (Fyre Client Specification v1.2.0)
