package showcase

import (
	"fmt"
	"math/rand"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/fyre-project/fyre-bubbletea/pkg/fyrebridge"
	"github.com/fyre-project/fyre-bubbletea/pkg/fyrebubbletea"
)

// DefaultLifecycleCacheDir returns the default Tier 2 per-origin lifecycle
// template cache directory under the user's OS cache directory.
func DefaultLifecycleCacheDir() string {
	base, err := os.UserCacheDir()
	if err != nil || strings.TrimSpace(base) == "" {
		if home, herr := os.UserHomeDir(); herr == nil && strings.TrimSpace(home) != "" {
			base = filepath.Join(home, ".cache")
		} else {
			return ""
		}
	}
	return filepath.Join(base, "fyre", "bubbletea", "lifecycle")
}

// BenchmarkResult summarizes a 200-op live RenderCommit burst run.
type BenchmarkResult struct {
	Commits   int
	P50Ms     float64
	P95Ms     float64
	TotalMs   float64
	OpsPerSec float64
}

// ShowcaseController wires all 16 showcase routes, VSS stylesheets, live
// interactive handlers, and dialog responses onto a LocalVMLMockHost + Engine.
type ShowcaseController struct {
	Host    *fyrebridge.LocalVMLMockHost
	Engine  *fyrebubbletea.Engine
	Session *fyrebubbletea.TabSession

	mu          sync.Mutex
	state       *ShowcaseState
	rng         *rand.Rand
	nextDynID   fyrebridge.NodeID
	lastVML     string
	unsubs      []func()
	onUpdate    func()
}

// NewShowcaseController initializes the mock host with Tier 2 per-origin disk
// lifecycle caching enabled by default, Bubble Tea engine, routes, stylesheets,
// PWA cache, and navigates to initialRoute (default "/counter").
func NewShowcaseController(profile fyrebridge.ClientProfile, initialRoute string) (*ShowcaseController, error) {
	return NewShowcaseControllerWithCacheDir(profile, initialRoute, DefaultLifecycleCacheDir())
}

// NewShowcaseControllerWithCacheDir initializes a ShowcaseController using an
// explicit Tier 2 lifecycle disk cache directory (or "" for in-memory only).
func NewShowcaseControllerWithCacheDir(profile fyrebridge.ClientProfile, initialRoute, lifecycleCacheDir string) (*ShowcaseController, error) {
	if strings.TrimSpace(profile.Dialect) == "" {
		profile = fyrebridge.DefaultClientProfile()
		profile.Cols = 120
		profile.Rows = 36
	}
	if strings.TrimSpace(initialRoute) == "" {
		initialRoute = "/counter"
	}

	host := fyrebridge.NewLocalVMLMockHost()
	if strings.TrimSpace(lifecycleCacheDir) != "" {
		host.SetLifecycleTemplateStore(fyrebridge.NewLifecycleTemplateStore(lifecycleCacheDir))
	}
	RegisterStylesheets(host)

	engine := fyrebubbletea.NewEngine(host, profile)

	ctrl := &ShowcaseController{
		Host:      host,
		Engine:    engine,
		state:     DefaultShowcaseState(),
		rng:       rand.New(rand.NewSource(42)),
		nextDynID: 100_000,
	}
	ctrl.registerRoutes()
	ctrl.warmLifecycleAndCache()

	ctrl.unsubs = append(ctrl.unsubs,
		host.OnInput(ctrl.handleInput),
		host.OnDialogResponse(ctrl.handleDialogResponse),
	)

	sess, err := engine.CreateTab(initialRoute)
	ctrl.Session = sess
	return ctrl, err
}

// Close releases host subscriptions, engine hooks/sessions, and destroys the
// underlying Zig crane-mock host.
func (c *ShowcaseController) Close() {
	if c == nil {
		return
	}
	c.mu.Lock()
	unsubs := c.unsubs
	c.unsubs = nil
	c.mu.Unlock()
	for _, fn := range unsubs {
		if fn != nil {
			fn()
		}
	}
	if c.Engine != nil {
		c.Engine.Close()
	}
	if c.Host != nil {
		c.Host.Close()
	}
}

// SetOnUpdate registers an optional callback notified when controller state mutates.
func (c *ShowcaseController) SetOnUpdate(fn func()) {
	c.mu.Lock()
	c.onUpdate = fn
	c.mu.Unlock()
}

// StateSnapshot returns a copy of the current ShowcaseState.
func (c *ShowcaseController) StateSnapshot() ShowcaseState {
	c.mu.Lock()
	defer c.mu.Unlock()
	cp := *c.state
	cp.CounterHistory = append([]string(nil), c.state.CounterHistory...)
	cp.ChartSpark = append([]int(nil), c.state.ChartSpark...)
	cp.ChartBars = append([]ChartBarDatum(nil), c.state.ChartBars...)
	cp.BenchRows = append([]string(nil), c.state.BenchRows...)
	return cp
}

// CurrentVML returns the raw VML source of the active route for the Source Inspector.
func (c *ShowcaseController) CurrentVML() string {
	c.mu.Lock()
	vml := c.lastVML
	c.mu.Unlock()
	if vml != "" {
		return vml
	}
	if c.Session != nil {
		if root := c.Session.Store.Root(); root != nil {
			return fyrebridge.SerializeVML(root)
		}
	}
	return ""
}

// Navigate switches the active tab to path (restoring online state for non-lifecycle routes).
func (c *ShowcaseController) Navigate(path string) error {
	if !strings.HasPrefix(path, "/lifecycle") && c.Host.IsSimulatedOffline() {
		c.Host.SetSimulatedOffline(false)
	}
	return c.Engine.Navigate(c.Session.ID, path)
}

// ApplyTargetPreset applies a named terminal profile preset ("desktop", "narrow", "ssh", "mono", "light").
func (c *ShowcaseController) ApplyTargetPreset(preset string) error {
	p := c.Engine.Profile()
	switch strings.ToLower(strings.TrimSpace(preset)) {
	case "desktop":
		p.Target = fyrebridge.TargetDesktop
		p.ColorDepth = fyrebridge.ColorDepthTrueColor
		p.ColorScheme = fyrebridge.ColorSchemeDark
		p.Cols = 120
		p.Rows = 36
		p.Unicode = true
		p.Mouse = true
		p.Term = "xterm-256color"
	case "narrow":
		p.Target = fyrebridge.TargetNarrow
		p.ColorDepth = fyrebridge.ColorDepthTrueColor
		p.ColorScheme = fyrebridge.ColorSchemeDark
		p.Cols = 64
		p.Rows = 22
		p.Unicode = true
		p.Mouse = true
	case "ssh":
		p.Target = fyrebridge.TargetSSH
		p.ColorDepth = fyrebridge.ColorDepth256
		p.ColorScheme = fyrebridge.ColorSchemeDark
		p.Cols = 100
		p.Rows = 30
		p.Unicode = true
		p.Mouse = false
		p.Term = "xterm-256color"
	case "mono":
		p.Target = fyrebridge.TargetDumb
		p.ColorDepth = fyrebridge.ColorDepthMono
		p.ColorScheme = fyrebridge.ColorSchemeDark
		p.Unicode = false
		p.Mouse = false
		p.Term = "dumb"
	case "light":
		p.Target = fyrebridge.TargetDesktop
		p.ColorDepth = fyrebridge.ColorDepthTrueColor
		p.ColorScheme = fyrebridge.ColorSchemeLight
		p.Unicode = true
	default:
		return nil
	}
	if err := c.Engine.SyncClientProfile(p); err != nil {
		return err
	}
	if c.Session != nil && (c.Session.CurrentURL() == "/terminal-native" || c.Session.CurrentURL() == "/vss" || c.Session.CurrentURL() == "/layout") {
		return c.Engine.Reload(c.Session.ID)
	}
	return nil
}

// RunBenchmarkBurst executes 200 atomic SetTextOp RenderCommits across the 20
// benchmark rows and returns measured latency percentiles.
func (c *ShowcaseController) RunBenchmarkBurst() BenchmarkResult {
	if c.Session == nil {
		return BenchmarkResult{}
	}
	const totalCommits = 200
	durations := make([]float64, 0, totalCommits)

	// Locate the 20 text child node IDs once for O(1) atomic SetTextOp dispatch.
	rowTextIDs := make([]fyrebridge.NodeID, 20)
	for i := 0; i < 20; i++ {
		if el := c.Session.Store.FindByAttrID(fmt.Sprintf("bench-row-%d", i)); el != nil {
			rowTextIDs[i] = firstTextChildID(el)
		}
	}

	burstStart := time.Now()
	for step := 1; step <= totalCommits; step++ {
		rowIdx := (step - 1) % 20
		textID := rowTextIDs[rowIdx]
		rowLabel := fmt.Sprintf("Row %02d · rev=%d · diff OK", rowIdx+1, step)

		c.mu.Lock()
		c.state.BenchRows[rowIdx] = rowLabel
		c.mu.Unlock()

		t0 := time.Now()
		if textID != 0 {
			_, _ = c.Host.EmitOps(c.Session.ID, []fyrebridge.RenderOp{
				fyrebridge.SetTextOp{NodeID: textID, Text: rowLabel},
			})
		}
		durations = append(durations, float64(time.Since(t0).Microseconds())/1000.0)
	}
	totalMs := float64(time.Since(burstStart).Microseconds()) / 1000.0
	if totalMs <= 0 {
		totalMs = 0.001
	}

	sorted := append([]float64(nil), durations...)
	sort.Float64s(sorted)
	p50 := sorted[len(sorted)/2]
	p95Idx := int(float64(len(sorted)) * 0.95)
	if p95Idx >= len(sorted) {
		p95Idx = len(sorted) - 1
	}
	p95 := sorted[p95Idx]
	opsPerSec := float64(totalCommits) / (totalMs / 1000.0)

	res := BenchmarkResult{
		Commits:   totalCommits,
		P50Ms:     p50,
		P95Ms:     p95,
		TotalMs:   totalMs,
		OpsPerSec: opsPerSec,
	}

	c.mu.Lock()
	c.state.BenchLastRuns = res.Commits
	c.state.BenchP50Ms = res.P50Ms
	c.state.BenchP95Ms = res.P95Ms
	c.state.BenchTotalMs = res.TotalMs
	c.state.BenchOpsPerSec = res.OpsPerSec
	c.mu.Unlock()

	if summaryEl := c.Session.Store.FindByAttrID("bench-summary"); summaryEl != nil {
		if tid := firstTextChildID(summaryEl); tid != 0 {
			summary := fmt.Sprintf(
				"Completed %d commits · p50=%.3f ms · p95=%.3f ms · total=%.2f ms (%.0f ops/sec)",
				res.Commits, res.P50Ms, res.P95Ms, res.TotalMs, res.OpsPerSec,
			)
			_, _ = c.Host.EmitOps(c.Session.ID, []fyrebridge.RenderOp{
				fyrebridge.SetTextOp{NodeID: tid, Text: summary},
			})
		}
	}
	c.notifyUpdate()
	return res
}

func (c *ShowcaseController) registerRoutes() {
	for path, renderFn := range Fixtures {
		p := path
		fn := renderFn
		c.Host.RegisterRoute(p, func(profile fyrebridge.ClientProfile) string {
			c.mu.Lock()
			vml := fn(c.state, profile)
			c.lastVML = vml
			c.mu.Unlock()
			return vml
		})
	}
}

func (c *ShowcaseController) warmLifecycleAndCache() {
	// Warm the PWA offline route cache for /lifecycle/cached.
	c.Host.MarkCachedRoute("/lifecycle/cached")

	// Also register bundled Tier 3 fallback templates in case Tier 1/2 are cleared.
	_ = c.Engine.LifecycleStore.RegisterBundledVML(`<!doctype bubbletea+vml>
<vml>
  <head>
    <template name="disconnected" presentation="overlay">
      <VStack spacing="1">
        <Text variant="warning" bold="true">App-Bundled Offline Fallback</Text>
        <Text context="errorMessage">Network unavailable.</Text>
        <Button action="retry" variant="primary">Retry</Button>
      </VStack>
    </template>
    <template name="error" presentation="replace">
      <VStack spacing="1">
        <Text variant="error" bold="true">App-Bundled Error Fallback</Text>
        <Text context="errorMessage">Request failed.</Text>
        <Button action="retry" variant="primary">Retry</Button>
      </VStack>
    </template>
  </head>
  <body/>
</vml>`)
}

func (c *ShowcaseController) handleInput(tabID fyrebridge.TabID, event fyrebridge.InputEvent) {
	if c.Session == nil || tabID != c.Session.ID {
		return
	}

	switch ev := event.(type) {
	case fyrebridge.ActivateEvent:
		node := c.Session.Store.Node(ev.NodeID)
		if node == nil {
			return
		}
		domID, _ := node.Attr("id")
		c.handleActivate(domID, node)

	case fyrebridge.EditControlEvent:
		node := c.Session.Store.Node(ev.NodeID)
		if node == nil {
			return
		}
		domID, _ := node.Attr("id")
		c.handleControlEdit(domID, ev.State)
	}
}

func (c *ShowcaseController) handleActivate(domID string, _ *fyrebridge.SubtreeNode) {
	switch domID {
	// 1. /counter — atomic SetTextOp mutations!
	case "btn-inc-1":
		c.mutateCounter(+1, "+1")
	case "btn-dec-1":
		c.mutateCounter(-1, "-1")
	case "btn-inc-10":
		c.mutateCounter(+10, "+10")
	case "btn-reset":
		c.resetCounter()

	// 2. /terminal-native — live ClientProfile simulation
	case "prof-desktop":
		_ = c.ApplyTargetPreset("desktop")
	case "prof-narrow":
		_ = c.ApplyTargetPreset("narrow")
	case "prof-ssh":
		_ = c.ApplyTargetPreset("ssh")
	case "prof-mono":
		_ = c.ApplyTargetPreset("mono")
	case "prof-light":
		_ = c.ApplyTargetPreset("light")

	// 3. /vss — live VSS cascade toggles
	case "vss-toggle-compact":
		c.mu.Lock()
		c.state.VSSCompact = !c.state.VSSCompact
		c.mu.Unlock()
		c.syncVSSCardClasses()
	case "vss-toggle-highlight":
		c.mu.Lock()
		c.state.VSSHighlight = !c.state.VSSHighlight
		c.mu.Unlock()
		c.syncVSSCardClasses()
	case "vss-toggle-reset":
		c.mu.Lock()
		c.state.VSSReset = !c.state.VSSReset
		c.mu.Unlock()
		c.syncVSSCardClasses()
	case "vss-toggle-theme":
		p := c.Engine.Profile()
		if p.ColorScheme == fyrebridge.ColorSchemeLight {
			p.ColorScheme = fyrebridge.ColorSchemeDark
		} else {
			p.ColorScheme = fyrebridge.ColorSchemeLight
		}
		_ = c.Engine.SyncClientProfile(p)
		_ = c.Engine.Reload(c.Session.ID)

	// 5. /controls — Button variants + native Dialog bridge
	case "ctrl-btn-primary", "ctrl-btn-secondary", "ctrl-btn-tonal", "ctrl-btn-outlined", "ctrl-btn-danger", "ctrl-btn-ghost":
		variant := strings.TrimPrefix(domID, "ctrl-btn-")
		c.mu.Lock()
		c.state.ControlButtonClicks++
		clicks := c.state.ControlButtonClicks
		msg := fmt.Sprintf("Activated %s button (clicks: %d)", strings.ToUpper(variant), clicks)
		c.state.ControlLastButton = msg
		c.mu.Unlock()
		if el := c.Session.Store.FindByAttrID("ctrl-btn-status"); el != nil {
			if tid := firstTextChildID(el); tid != 0 {
				_, _ = c.Host.EmitOps(c.Session.ID, []fyrebridge.RenderOp{
					fyrebridge.SetTextOp{NodeID: tid, Text: msg},
				})
			}
		}
	case "dlg-open-alert":
		c.Host.RequestDialog(c.Session.ID, fyrebridge.DialogRequest{
			Kind:    fyrebridge.DialogAlert,
			Title:   "Deployment Complete",
			Message: "Fyre Bubble Tea renderer committed cleanly with 0 diagnostics.",
		})
	case "dlg-open-confirm":
		c.Host.RequestDialog(c.Session.ID, fyrebridge.DialogRequest{
			Kind:    fyrebridge.DialogConfirm,
			Title:   "Flush Cache?",
			Message: "Invalidate all interned VSS style caches for this session?",
		})
	case "dlg-open-prompt":
		c.Host.RequestDialog(c.Session.ID, fyrebridge.DialogRequest{
			Kind:         fyrebridge.DialogPrompt,
			Title:        "Rename Session",
			Message:      "Enter a new display label for this terminal session:",
			DefaultValue: "fyre-prod-01",
		})

	// 6. /forms — reset
	case "form-reset":
		def := DefaultShowcaseState()
		c.mu.Lock()
		c.state.FormName = def.FormName
		c.state.FormEmail = def.FormEmail
		c.state.FormToken = def.FormToken
		c.state.FormSubscribe = def.FormSubscribe
		c.state.FormAutoSync = def.FormAutoSync
		c.state.FormWorkers = def.FormWorkers
		c.state.FormConcurrency = def.FormConcurrency
		c.mu.Unlock()
		_ = c.Engine.Reload(c.Session.ID)

	// 9. /charts — live chart mutations
	case "chart-step":
		c.mu.Lock()
		c.state.ChartProgress += 10
		if c.state.ChartProgress > 100 {
			c.state.ChartProgress = 10
		}
		val := c.state.ChartProgress
		c.mu.Unlock()
		if prog := c.Session.Store.FindByAttrID("chart-progress"); prog != nil {
			minV, maxV := 0.0, 100.0
			_, _ = c.Host.EmitOps(c.Session.ID, []fyrebridge.RenderOp{
				fyrebridge.SetControlStateOp{
					NodeID: prog.ID,
					State:  fyrebridge.NumberControlState(val, &minV, &maxV, nil),
				},
			})
		}
	case "chart-random":
		c.mu.Lock()
		c.state.ChartProgress = float64(20 + c.rng.Intn(75))
		for i := range c.state.ChartSpark {
			c.state.ChartSpark[i] = 10 + c.rng.Intn(90)
		}
		for i := range c.state.ChartBars {
			c.state.ChartBars[i].Value = 25 + c.rng.Intn(75)
		}
		c.mu.Unlock()
		_ = c.Engine.Reload(c.Session.ID)
	case "chart-reset":
		def := DefaultShowcaseState()
		c.mu.Lock()
		c.state.ChartProgress = def.ChartProgress
		c.state.ChartSpark = def.ChartSpark
		c.state.ChartBars = def.ChartBars
		c.mu.Unlock()
		_ = c.Engine.Reload(c.Session.ID)

	// 10. /media — toggle halfblock <-> ascii raster mode
	case "media-toggle-mode":
		c.mu.Lock()
		if c.state.MediaMode == "ascii" {
			c.state.MediaMode = "halfblock"
		} else {
			c.state.MediaMode = "ascii"
		}
		c.mu.Unlock()
		_ = c.Engine.Reload(c.Session.ID)

	// 11. /indicators — simulate load spike / normalize via incremental ops
	// so <LineGauge animated="true"> smoothly interpolates across ticks!
	case "ind-pulse":
		c.mu.Lock()
		c.state.IndicatorCPU = 94
		c.state.IndicatorMem = 86
		c.state.IndicatorNet = 91
		c.state.IndicatorStatus = "Load spike detected — CPU 94%, autoscaler warming"
		cpu, mem, netV, msg := c.state.IndicatorCPU, c.state.IndicatorMem, c.state.IndicatorNet, c.state.IndicatorStatus
		c.mu.Unlock()
		c.syncIndicatorMetrics(cpu, mem, netV, msg)
	case "ind-reset":
		def := DefaultShowcaseState()
		c.mu.Lock()
		c.state.IndicatorCPU = def.IndicatorCPU
		c.state.IndicatorMem = def.IndicatorMem
		c.state.IndicatorNet = def.IndicatorNet
		c.state.IndicatorStatus = def.IndicatorStatus
		cpu, mem, netV, msg := c.state.IndicatorCPU, c.state.IndicatorMem, c.state.IndicatorNet, c.state.IndicatorStatus
		c.mu.Unlock()
		c.syncIndicatorMetrics(cpu, mem, netV, msg)

	// 12. /animations — toggle reduced motion
	case "anim-toggle-reduced":
		p := c.Engine.Profile()
		p.ReducedMotion = !p.ReducedMotion
		_ = c.Engine.SyncClientProfile(p)
		_ = c.Engine.Reload(c.Session.ID)

	// 11. /navigation — history stack + modal + dialog
	case "nav-push-1":
		_ = c.Engine.Navigate(c.Session.ID, "/navigation/detail/1")
	case "nav-push-2":
		_ = c.Engine.Navigate(c.Session.ID, "/navigation/detail/2")
	case "nav-go-back":
		_ = c.Engine.GoBack(c.Session.ID)
	case "nav-pop-root":
		_ = c.Engine.PopToRoot(c.Session.ID)
	case "nav-open-modal":
		c.mu.Lock()
		c.state.NavModalOpen = true
		c.mu.Unlock()
		if m := c.Session.Store.FindByAttrID("nav-modal"); m != nil {
			_, _ = c.Host.EmitOps(c.Session.ID, []fyrebridge.RenderOp{
				fyrebridge.SetAttributeOp{NodeID: m.ID, Name: "open", Value: "true"},
			})
		}
	case "nav-close-modal":
		c.mu.Lock()
		c.state.NavModalOpen = false
		c.mu.Unlock()
		if m := c.Session.Store.FindByAttrID("nav-modal"); m != nil {
			_, _ = c.Host.EmitOps(c.Session.ID, []fyrebridge.RenderOp{
				fyrebridge.SetAttributeOp{NodeID: m.ID, Name: "open", Value: "false"},
			})
		}
	case "nav-open-confirm":
		c.Host.RequestDialog(c.Session.ID, fyrebridge.DialogRequest{
			Kind:    fyrebridge.DialogConfirm,
			Title:   "Pop Navigation Stack?",
			Message: "Confirm dialog triggered directly from the /navigation route.",
		})

	// 12. /lifecycle — Online / Offline Cache Hit / Offline Cache Miss / HTTP 503 + Retry
	case "lc-online":
		c.Host.SetSimulatedOffline(false)
		c.mu.Lock()
		c.state.LifecycleStatus = "Online — connected cleanly with Tier 1 <head> templates active"
		c.mu.Unlock()
		_ = c.Engine.Navigate(c.Session.ID, "/lifecycle")
	case "lc-cache-hit":
		c.Host.MarkCachedRoute("/lifecycle/cached")
		c.Host.SetSimulatedOffline(true)
		_ = c.Engine.Navigate(c.Session.ID, "/lifecycle/cached")
	case "lc-cache-miss":
		c.Host.SetSimulatedOffline(true)
		_ = c.Engine.Navigate(c.Session.ID, "/lifecycle/uncached")
	case "lc-http-503":
		c.Host.SetSimulatedOffline(false)
		c.Host.RegisterFailingRoute("/lifecycle/unavailable", 503, "Upstream Fyre cluster restarting (simulated 503)")
		_ = c.Engine.Navigate(c.Session.ID, "/lifecycle/unavailable")
		// Arm clean recovery so pressing Retry on the VML §5 error overlay recovers!
		c.Host.RegisterRoute("/lifecycle/unavailable", func(_ fyrebridge.ClientProfile) string {
			return `<!doctype bubbletea+vml>
<vml>
  <head><title>Recovered After Retry</title></head>
  <body>
    <Card title="HTTP 503 Recovered via VML §5 Retry">
      <VStack spacing="1">
        <Badge variant="success">RECOVERED</Badge>
        <Text>Retry action succeeded and restored ConnectionConnected state.</Text>
        <Button id="lc-online" variant="primary">Back to Lifecycle Simulator</Button>
      </VStack>
    </Card>
  </body>
</vml>`
		})

	// 13. /resiliency — live fault injection via EmitOps
	case "res-unknown-tag":
		c.injectFaultTag("TurboWidget", "Unknown tag <TurboWidget> isolated without crashing")
	case "res-casing-typo":
		c.injectFaultTag("button", "Casing typo <button> isolated (VML tags are case-sensitive)")
	case "res-bad-modifier":
		if target := c.Session.Store.FindByAttrID("res-sandbox-target"); target != nil {
			_, _ = c.Host.EmitOps(c.Session.ID, []fyrebridge.RenderOp{
				fyrebridge.SetAttributeOp{NodeID: target.ID, Name: "style", Value: "FakeGlow(99); Bold(true)"},
			})
			c.setResiliencyStatus("Injected bad modifier FakeGlow(99) — warning recorded, Bold(true) still applied")
		}
	case "res-clear":
		c.mu.Lock()
		c.state.ResiliencyLog = "Faults cleared — 0 diagnostics."
		c.mu.Unlock()
		_ = c.Engine.Reload(c.Session.ID)

	// 14. /benchmark — 200-op live RenderCommit burst
	case "bench-run":
		c.RunBenchmarkBurst()
	case "bench-reset":
		def := DefaultShowcaseState()
		c.mu.Lock()
		c.state.BenchRows = def.BenchRows
		c.state.BenchLastRuns = 0
		c.mu.Unlock()
		_ = c.Engine.Reload(c.Session.ID)
	}
	c.notifyUpdate()
}

func (c *ShowcaseController) handleControlEdit(domID string, state fyrebridge.ControlState) {
	switch domID {
	case "ctrl-checkbox":
		c.mu.Lock()
		c.state.ControlAlertsEnabled = state.Bool
		c.mu.Unlock()
	case "ctrl-toggle":
		c.mu.Lock()
		c.state.ControlCompactMode = state.Bool
		c.mu.Unlock()
	case "ctrl-radio":
		if len(state.Selection) > 0 {
			c.mu.Lock()
			c.state.ControlRadioPlan = state.Selection[0]
			c.mu.Unlock()
		}

	// /forms live unidirectional EditControlEvent echo via atomic SetTextOp (keeps focus on the active input!)
	case "form-name":
		c.mu.Lock()
		c.state.FormName = state.Text
		c.mu.Unlock()
		c.updateEchoSpan("echo-name", state.Text)
	case "form-email":
		c.mu.Lock()
		c.state.FormEmail = state.Text
		c.mu.Unlock()
		c.updateEchoSpan("echo-email", state.Text)
	case "form-token":
		c.mu.Lock()
		c.state.FormToken = state.Text
		c.mu.Unlock()
		c.updateEchoSpan("echo-token", fmt.Sprintf("%d chars (masked)", len([]rune(state.Text))))
	case "form-subscribe":
		c.mu.Lock()
		c.state.FormSubscribe = state.Bool
		c.mu.Unlock()
		c.updateEchoSpan("echo-subscribe", fmt.Sprintf("%t", state.Bool))
	case "form-autosync":
		c.mu.Lock()
		c.state.FormAutoSync = state.Bool
		c.mu.Unlock()
		c.updateEchoSpan("echo-autosync", fmt.Sprintf("%t", state.Bool))
	case "form-workers":
		c.mu.Lock()
		c.state.FormWorkers = state.Number
		c.mu.Unlock()
		c.updateEchoSpan("echo-workers", fmt.Sprintf("%g", state.Number))
	case "form-concurrency":
		c.mu.Lock()
		c.state.FormConcurrency = state.Number
		c.mu.Unlock()
		c.updateEchoSpan("echo-concurrency", fmt.Sprintf("%g%%", state.Number))

	// /collections
	case "coll-list":
		if len(state.Selection) > 0 {
			sel := state.Selection[0]
			c.mu.Lock()
			c.state.SelectedListItem = sel
			c.mu.Unlock()
			if card := c.Session.Store.FindByAttrID("coll-list-card"); card != nil {
				_, _ = c.Host.EmitOps(c.Session.ID, []fyrebridge.RenderOp{
					fyrebridge.SetAttributeOp{
						NodeID: card.ID,
						Name:   "title",
						Value:  fmt.Sprintf("Selectable List (selected: %s)", sel),
					},
				})
			}
		}
	case "coll-tabs":
		if len(state.Selection) > 0 {
			c.mu.Lock()
			c.state.ActiveTab = state.Selection[0]
			c.mu.Unlock()
		}

	// /indicators
	case "ind-switch":
		c.mu.Lock()
		c.state.IndicatorAlertSwitch = state.Bool
		if state.Bool {
			c.state.IndicatorStatus = "Live alert monitoring enabled"
		} else {
			c.state.IndicatorStatus = "Live alert monitoring paused"
		}
		c.mu.Unlock()
		if el := c.Session.Store.FindByAttrID("ind-live-status"); el != nil {
			if tid := firstTextChildID(el); tid != 0 {
				c.mu.Lock()
				msg := c.state.IndicatorStatus
				c.mu.Unlock()
				_, _ = c.Host.EmitOps(c.Session.ID, []fyrebridge.RenderOp{
					fyrebridge.SetTextOp{NodeID: tid, Text: msg},
				})
			}
		}
	}
	c.notifyUpdate()
}

func (c *ShowcaseController) handleDialogResponse(resp fyrebridge.DialogResponse) {
	status := "Cancelled"
	if resp.Accepted {
		if resp.Value != "" {
			status = fmt.Sprintf("Accepted (%q)", resp.Value)
		} else {
			status = "Accepted (OK)"
		}
	}
	c.mu.Lock()
	c.state.LastDialogResult = status
	c.state.NavDialogStatus = "Dialog response: " + status
	c.mu.Unlock()

	if c.Session != nil {
		if el := c.Session.Store.FindByAttrID("ctrl-dialog-result"); el != nil {
			if tid := firstTextChildID(el); tid != 0 {
				_, _ = c.Host.EmitOps(c.Session.ID, []fyrebridge.RenderOp{
					fyrebridge.SetTextOp{NodeID: tid, Text: "Last result: " + status},
				})
			}
		}
		if el := c.Session.Store.FindByAttrID("nav-status"); el != nil {
			if tid := firstTextChildID(el); tid != 0 {
				_, _ = c.Host.EmitOps(c.Session.ID, []fyrebridge.RenderOp{
					fyrebridge.SetTextOp{NodeID: tid, Text: "Dialog response: " + status},
				})
			}
		}
	}
	c.notifyUpdate()
}

func (c *ShowcaseController) mutateCounter(delta int, opLabel string) {
	c.mu.Lock()
	c.state.Counter += delta
	newVal := c.state.Counter
	c.mu.Unlock()

	valEl := c.Session.Store.FindByAttrID("counter-value")
	latEl := c.Session.Store.FindByAttrID("counter-latency")

	var ops []fyrebridge.RenderOp
	if tid := firstTextChildID(valEl); tid != 0 {
		ops = append(ops, fyrebridge.SetTextOp{NodeID: tid, Text: fmt.Sprintf("%d", newVal)})
	}

	t0 := time.Now()
	if len(ops) > 0 {
		_, _ = c.Host.EmitOps(c.Session.ID, ops)
	}
	diffMs := float64(time.Since(t0).Microseconds()) / 1000.0

	c.mu.Lock()
	c.state.CounterLastMs = diffMs
	entry := fmt.Sprintf("SetTextOp (%s -> %d) in %.3f ms", opLabel, newVal, diffMs)
	c.state.CounterHistory = append([]string{entry}, c.state.CounterHistory...)
	if len(c.state.CounterHistory) > 5 {
		c.state.CounterHistory = c.state.CounterHistory[:5]
	}
	c.mu.Unlock()

	var followOps []fyrebridge.RenderOp
	if tid := firstTextChildID(latEl); tid != 0 {
		followOps = append(followOps, fyrebridge.SetTextOp{NodeID: tid, Text: fmt.Sprintf("last diff: %.3f ms", diffMs)})
	}
	if histBox := c.Session.Store.FindByAttrID("counter-history"); histBox != nil {
		elemID := c.allocNodeID()
		txtID := c.allocNodeID()
		followOps = append(followOps, fyrebridge.InsertChildOp{
			ParentID: histBox.ID,
			Index:    fyrebridge.IntPtr(0),
			Node: &fyrebridge.SubtreeNode{
				ID:         elemID,
				Kind:       fyrebridge.NodeKindElement,
				Tag:        "Text",
				Attributes: map[string]string{"variant": "muted"},
				Children: []*fyrebridge.SubtreeNode{
					{ID: txtID, Kind: fyrebridge.NodeKindText, Text: "• " + entry},
				},
			},
		})
		if len(histBox.Children) >= 5 {
			if last := histBox.Children[len(histBox.Children)-1]; last != nil && last.ID != 0 {
				followOps = append(followOps, fyrebridge.RemoveNodeOp{NodeID: last.ID})
			}
		}
	}
	if len(followOps) > 0 {
		_, _ = c.Host.EmitOps(c.Session.ID, followOps)
	}
}

func (c *ShowcaseController) resetCounter() {
	c.mu.Lock()
	c.state.Counter = 0
	c.state.CounterLastMs = 0
	c.state.CounterHistory = []string{"Counter reset to 0"}
	c.mu.Unlock()
	_ = c.Engine.Reload(c.Session.ID)
}

func (c *ShowcaseController) syncIndicatorMetrics(cpu, mem, netV float64, status string) {
	if c.Session == nil {
		return
	}
	minV, maxV := 0.0, 100.0
	overall := (cpu + mem + netV) / 3.0
	var ops []fyrebridge.RenderOp

	addGaugeOps := func(id string, val float64) {
		if el := c.Session.Store.FindByAttrID(id); el != nil {
			ops = append(ops,
				fyrebridge.SetControlStateOp{
					NodeID: el.ID,
					State:  fyrebridge.NumberControlState(val, &minV, &maxV, nil),
				},
				fyrebridge.SetAttributeOp{
					NodeID: el.ID,
					Name:   "value",
					Value:  fmt.Sprintf("%g", val),
				},
			)
		}
	}
	addGaugeOps("ind-cpu", cpu)
	addGaugeOps("ind-mem", mem)
	addGaugeOps("ind-net", netV)
	addGaugeOps("ind-overall", overall)

	if el := c.Session.Store.FindByAttrID("ind-live-status"); el != nil {
		if tid := firstTextChildID(el); tid != 0 {
			ops = append(ops, fyrebridge.SetTextOp{NodeID: tid, Text: status})
		}
	}
	if len(ops) > 0 {
		_, _ = c.Host.EmitOps(c.Session.ID, ops)
	} else {
		_ = c.Engine.Reload(c.Session.ID)
	}
}

func (c *ShowcaseController) syncVSSCardClasses() {
	c.mu.Lock()
	compact := c.state.VSSCompact
	highlight := c.state.VSSHighlight
	reset := c.state.VSSReset
	c.mu.Unlock()

	classes := []string{"vss-card"}
	if compact {
		classes = append(classes, "compact")
	}
	if highlight {
		classes = append(classes, "highlighted")
	}
	if reset {
		classes = append(classes, "vss-reset-demo")
	}

	var ops []fyrebridge.RenderOp
	if card := c.Session.Store.FindByAttrID("vss-preview-card"); card != nil {
		ops = append(ops, fyrebridge.SetAttributeOp{
			NodeID: card.ID,
			Name:   "class",
			Value:  strings.Join(classes, " "),
		})
	}
	if titleEl := c.Session.Store.FindByAttrID("vss-card-title"); titleEl != nil {
		if tid := firstTextChildID(titleEl); tid != 0 {
			ops = append(ops, fyrebridge.SetTextOp{
				NodeID: tid,
				Text:   fmt.Sprintf("Nested & Layered Card (%s)", vssCardModeLabel(compact, highlight, reset)),
			})
		}
	}
	if btn := c.Session.Store.FindByAttrID("vss-toggle-compact"); btn != nil {
		if tid := firstTextChildID(btn); tid != 0 {
			ops = append(ops, fyrebridge.SetTextOp{NodeID: tid, Text: "Compact: " + onOff(compact)})
		}
	}
	if btn := c.Session.Store.FindByAttrID("vss-toggle-highlight"); btn != nil {
		if tid := firstTextChildID(btn); tid != 0 {
			ops = append(ops, fyrebridge.SetTextOp{NodeID: tid, Text: "Highlight: " + onOff(highlight)})
		}
	}
	if btn := c.Session.Store.FindByAttrID("vss-toggle-reset"); btn != nil {
		if tid := firstTextChildID(btn); tid != 0 {
			ops = append(ops, fyrebridge.SetTextOp{NodeID: tid, Text: "reset;: " + onOff(reset)})
		}
	}
	if len(ops) > 0 {
		_, _ = c.Host.EmitOps(c.Session.ID, ops)
	}
}

func (c *ShowcaseController) updateEchoSpan(echoID, newVal string) {
	el := c.Session.Store.FindByAttrID(echoID)
	if el == nil {
		return
	}
	// Each echo <Text> has two <Span> children: label + value.
	var spans []*fyrebridge.SubtreeNode
	for _, ch := range el.Children {
		if ch != nil && ch.Kind == fyrebridge.NodeKindElement && ch.Tag == "Span" {
			spans = append(spans, ch)
		}
	}
	if len(spans) >= 2 {
		if tid := firstTextChildID(spans[1]); tid != 0 {
			_, _ = c.Host.EmitOps(c.Session.ID, []fyrebridge.RenderOp{
				fyrebridge.SetTextOp{NodeID: tid, Text: newVal},
			})
		}
	}
}

func (c *ShowcaseController) allocNodeID() fyrebridge.NodeID {
	c.mu.Lock()
	id := c.nextDynID
	c.nextDynID++
	c.mu.Unlock()
	return id
}

func (c *ShowcaseController) injectFaultTag(tag, status string) {
	sandbox := c.Session.Store.FindByAttrID("res-sandbox")
	if sandbox == nil {
		return
	}
	outerID := c.allocNodeID()
	innerID := c.allocNodeID()
	txtID := c.allocNodeID()
	_, _ = c.Host.EmitOps(c.Session.ID, []fyrebridge.RenderOp{
		fyrebridge.InsertChildOp{
			ParentID: sandbox.ID,
			Node: &fyrebridge.SubtreeNode{
				ID:   outerID,
				Kind: fyrebridge.NodeKindElement,
				Tag:  tag,
				Children: []*fyrebridge.SubtreeNode{
					{
						ID:   innerID,
						Kind: fyrebridge.NodeKindElement,
						Tag:  "Text",
						Children: []*fyrebridge.SubtreeNode{
							{ID: txtID, Kind: fyrebridge.NodeKindText, Text: fmt.Sprintf("Child inside fault-isolated <%s>", tag)},
						},
					},
				},
			},
		},
	})
	c.setResiliencyStatus(status)
}

func (c *ShowcaseController) setResiliencyStatus(msg string) {
	c.mu.Lock()
	c.state.ResiliencyLog = msg
	c.mu.Unlock()
	if el := c.Session.Store.FindByAttrID("res-status"); el != nil {
		if tid := firstTextChildID(el); tid != 0 {
			_, _ = c.Host.EmitOps(c.Session.ID, []fyrebridge.RenderOp{
				fyrebridge.SetTextOp{NodeID: tid, Text: msg},
			})
		}
	}
}

func (c *ShowcaseController) notifyUpdate() {
	c.mu.Lock()
	fn := c.onUpdate
	c.mu.Unlock()
	if fn != nil {
		fn()
	}
}

func firstTextChildID(n *fyrebridge.SubtreeNode) fyrebridge.NodeID {
	if n == nil {
		return 0
	}
	if n.Kind == fyrebridge.NodeKindText {
		return n.ID
	}
	for _, ch := range n.Children {
		if ch != nil && ch.Kind == fyrebridge.NodeKindText {
			return ch.ID
		}
	}
	return 0
}
