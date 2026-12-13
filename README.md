<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="https://raw.githubusercontent.com/fyre-project/fyre-brand/main/svg/fyre-lockup-dark.svg" />
    <source media="(prefers-color-scheme: light)" srcset="https://raw.githubusercontent.com/fyre-project/fyre-brand/main/svg/fyre-lockup-light.svg" />
    <img alt="fyre" src="https://raw.githubusercontent.com/fyre-project/fyre-brand/main/svg/fyre-lockup-dark.svg" height="64" />
  </picture>
</p>

# Fyre Bubble Tea

A native **Charm Bubble Tea v2** (`charm.land/bubbletea/v2`), **Lip Gloss v2**, and **Bubbles v2** runtime for **VML (`text/bubbletea+vml`)** and **View Style Sheets (`text/bubbletea+vss` & `text/vss`)** in Go.

Fyre Bubble Tea translates live server-driven VML trees, atomic `RenderOp` diffs, and VSS 1.0 Core stylesheets into reactive, keyboard- and mouse-driven Terminal UIs that run across macOS, Linux, Windows, `tmux`, and SSH sessions with zero GUI dependencies.

## Media Types & Dialect

| Concept | Value |
| --- | --- |
| **Dialect** | `bubbletea` |
| **VML Media Type** | `text/bubbletea+vml` (legacy alias `application/bubbletea+vml`) |
| **VSS Media Type** | `text/bubbletea+vss` (legacy alias `application/bubbletea+vss`, generic `text/vss`) |
| **Doctype** | `<!doctype bubbletea+vml>` (or `<!doctype vml>`) |
| **Accept Header** | `Accept: text/bubbletea+vml; target=desktop; color-depth=truecolor; color-scheme=dark; cols=120; rows=36; unicode=true; mouse=true; locale=en-US; os=darwin` |

## Architecture

| Package | Description |
| --- | --- |
| **`pkg/fyrebridge`** | Go cgo bridge (`FYRE_WIRE_V1`) delegating VML 2.0 strict case-preserving XML parsing/serialization (with DTD/XXE rejection), VSS 1.0 Core cascade resolution (`@import`, `@layer`, `@media`, `@supports`, `&` nesting, `--*` tokens, `var()`, `attr()`, `reset;`, inline `style` folding), RFC 9110 `ClientProfile` negotiation, and `LocalVMLMockHost` to the shared Zig `crane-mock` static library (`libcrane_mock.a`), plus the VML §5 4-tier `LifecycleTemplateStore`. |
| **`pkg/fyrebubbletea`** | Thread-safe O(1) DOM `Store`, `Engine` + `TabSession` runtime (history push/back/`popToRoot`, dialogs, lifecycle overlay), authentic Lip Gloss modifier parser/applier (`ParseStyleStatements`, `ApplyModifiers`), and Bubble Tea v2 / Lip Gloss v2 / Bubbles v2 compositor. |
| **`pkg/showcase`** | Interactive **14-screen showcase** (`AppModel`, `ShowcaseController`, `Fixtures`, `VSSFixtures`) with adaptive wide/narrow shells and a live 3-tab Source Inspector (`VML`, `bubbletea.vss`, `tokens.vss`). |
| **`cmd/fyre-bubbletea`** | CLI binary supporting interactive full-screen TUI mode and deterministic headless `--dump` rendering. |

## 14-Screen Showcase Catalog

| # | Route | Screen | Highlights |
| --- | --- | --- | --- |
| 01 | `/counter` | Counter & Live Diffs | Atomic `SetTextOp` diffs without re-parsing, commit latency telemetry & history |
| 02 | `/terminal-native` | Terminal Native | RFC 9110 `Accept: text/bubbletea+vml` negotiation across `desktop`, `narrow`, `ssh`, `mono`, and `light` presets |
| 03 | `/vss` | View Style Sheets (VSS) | `/styles/bubbletea.vss` + `@import /styles/tokens.vss` + inline `<style>`, `@layer`, `@media`, `@supports`, `&` nesting, `var()`, `attr()`, `reset;` |
| 04 | `/typography` | Typography & Formatters | Nested `<Span>` styles, `<Markdown>`, `<Badge>`, `<Code>`, currency/percent/number formatters |
| 05 | `/controls` | Controls & Dialogs | 6 `Button` variants, `Checkbox`, `RadioGroup`, live event echo, and native `Alert`/`Confirm`/`Prompt` dialogs |
| 06 | `/forms` | Two-Way Forms | Editable `TextInput`, password input, toggles, `Stepper`/`Slider`, live summary echo & Reset |
| 07 | `/layout` | Layouts & Borders | `VStack`, `HStack`, adaptive `Grid`, and Lip Gloss borders (`rounded`, `double`, `thick`, `normal`, `ascii`) |
| 08 | `/collections` | Lists, Tables & Tabs | Selectable `List`, styled `lipgloss/v2/table` `Table`, and live `Tabs` filtering |
| 09 | `/charts` | Data Visualization | `Progress` bars, Unicode `Sparkline`, and labeled `BarChart` with live step/randomize controls |
| 10 | `/animations` | Live Motion | Animated `Spinner`, `PhaseAnimator`, `AnimatedCounter`, and animated progress race |
| 11 | `/navigation` | Navigation & Modals | History stack (`Detail #1` → `Detail #2` → `Go Back` → `Pop to Root`), centered `Modal`, and dialogs |
| 12 | `/lifecycle` | Lifecycle & PWA | VML `<head>` lifecycle templates, PWA offline cache hit/miss, HTTP 503 error recovery & local `action="retry"` |
| 13 | `/resiliency` | Resiliency Lab | Fault-isolated unknown tags, casing typos, and malformed modifiers with live diagnostics |
| 14 | `/benchmark` | 200-Op Burst Benchmark | 200 atomic `SetTextOp` mutations across 20 live rows with nearest-rank `p50`/`p95` latency |

## Quick Start

### Prerequisites

- **Go 1.26+**

### Run, Test, and Dump

```bash
# Run go vet and full race-detector test suite
./scripts/run-showcase.sh test

# Build bin/fyre-bubbletea
./scripts/run-showcase.sh build

# Launch the interactive 14-screen showcase
./scripts/run-showcase.sh run --route /vss

# Deterministic headless snapshot renders (wide, narrow, ANSI color)
./scripts/run-showcase.sh dump --route /vss --cols 120 --rows 36
./scripts/run-showcase.sh dump --route /terminal-native --target narrow --cols 64 --rows 22
./scripts/run-showcase.sh dump --route /charts --ansi
```

### Rendering `text/bubbletea+vml` & `text/bubbletea+vss` in Go

```go
host := fyrebridge.NewLocalVMLMockHost()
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

engine := fyrebubbletea.NewEngine(host)
session := engine.OpenTab("https://app.fyre.local/hello")
output := fyrebubbletea.RenderSession(session, 100, 30, 0)
```

## Keybindings & Mouse Controls

### Mouse (Bubble Tea v2 `MouseModeCellMotion`)
- **Left Click (Sidebar)** — Focus sidebar and jump directly to any catalog route
- **Left Click (Narrow Top Bar `◀` / `▶`)** — Step to previous / next showcase route
- **Left Click (Canvas)** — Focus canvas and click any `Button`, `TextInput` (click to focus & type), `Checkbox`, `Toggle`, `RadioItem`, `Slider`/`Stepper` (left half decrements / right half increments), `Tab`, `Link`, `ListItem`, `Table` row, Modal/Lifecycle action, or Dialog `OK`/`Cancel` button
- **Left Click (Header `[i]` / Source Inspector)** — Open Source Inspector, switch tabs (`1: VML`, `2: bubbletea.vss`, `3: tokens.vss`), or click outside / close hint to dismiss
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

- [VML Specification](https://github.com/fyre-project/vml-spec) (`text/bubbletea+vml`)
- [VSS Specification](https://github.com/fyre-project/vss-spec) (`text/bubbletea+vss` & `text/vss`)
- [Crane Mock Engine](https://github.com/fyre-project/crane-mock) (Shared Zig mock Crane engine)
- [Fyre Client Specification](https://github.com/fyre-project/client-spec) (Fyre Client Specification & Skill)
