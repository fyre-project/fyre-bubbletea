package showcase

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"dev.fyre.bubbletea/pkg/fyrebridge"
	"dev.fyre.bubbletea/pkg/fyrebubbletea"
)

type focusPane uint8

const (
	paneSidebar focusPane = iota
	paneCanvas
)

type tickMsg time.Time

func tickCmd() tea.Cmd {
	return tea.Tick(120*time.Millisecond, func(t time.Time) tea.Msg {
		return tickMsg(t)
	})
}

type uiRect struct {
	X, Y, W, H int
}

func (r uiRect) contains(x, y int) bool {
	return r.W > 0 && r.H > 0 && x >= r.X && x < r.X+r.W && y >= r.Y && y < r.Y+r.H
}

type routeRowRect struct {
	rect     uiRect
	routeIdx int
}

// AppModel is the interactive Bubble Tea v2 shell for the 16-screen Fyre showcase.
type AppModel struct {
	Controller           *ShowcaseController
	routes               []ShowcaseRoute
	selectedIdx          int
	pane                 focusPane
	width                int
	height               int
	tick                 int
	inspectorOpen        bool
	inspectorTab         int // 0=VML, 1=bubbletea.vss, 2=tokens.vss
	inspectorOff         int
	inspectorCopiedUntil int
	lastRender           fyrebubbletea.RenderResult

	// Exact cell-space layout geometry populated on every render for mouse hit testing.
	sidebarRect         uiRect
	routeRowRects       []routeRowRect
	compactPrevRect     uiRect
	compactNextRect     uiRect
	headerInspectorRect uiRect
	canvasRect          uiRect
	canvasOriginX       int
	canvasOriginY       int
	hasScrollIndicator  bool
	inspectorRect       uiRect
	inspectorTabRects   []uiRect
	inspectorCopyRect   uiRect
	inspectorCloseRect  uiRect
	footerRect          uiRect
}

// Compile-time interface verification for Bubble Tea v2 tea.Model.
var _ tea.Model = (*AppModel)(nil)

// NewAppModel constructs an AppModel attached to ctrl starting on initialRoute.
func NewAppModel(ctrl *ShowcaseController, initialRoute string, cols, rows int) *AppModel {
	if cols <= 0 {
		cols = 120
	}
	if rows <= 0 {
		rows = 36
	}
	routes := Routes()
	idx := 0
	if _, found := FindRoute(initialRoute); found >= 0 {
		idx = found
	}
	return &AppModel{
		Controller:  ctrl,
		routes:      routes,
		selectedIdx: idx,
		pane:        paneSidebar,
		width:       cols,
		height:      rows,
	}
}

// Init starts the animation tick loop and queries terminal background color (OSC-11).
func (m *AppModel) Init() tea.Cmd {
	return tea.Batch(tickCmd(), tea.RequestBackgroundColor)
}

// Update handles Bubble Tea v2 terminal resize, env queries, ticks, paste, keyboard, and mouse input.
func (m *AppModel) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		if msg.Width > 0 {
			m.width = msg.Width
		}
		if msg.Height > 0 {
			m.height = msg.Height
		}
		m.syncViewportProfile()
		return m, nil

	case tea.BackgroundColorMsg, tea.ColorProfileMsg, tea.KeyboardEnhancementsMsg:
		if m.Controller != nil && m.Controller.Engine != nil {
			cur := m.Controller.Engine.Profile()
			if next, changed := fyrebubbletea.ApplyTerminalMessage(cur, msg); changed {
				_ = m.Controller.Engine.SyncClientProfile(next)
			}
		}
		return m, nil

	case tickMsg:
		m.tick++
		return m, tickCmd()

	case tea.KeyPressMsg:
		return m.handleKeyPress(msg)

	case tea.PasteMsg:
		return m.handlePaste(msg)

	case tea.MouseClickMsg:
		return m.handleMouseClick(msg)

	case tea.MouseMotionMsg:
		return m.handleMouseMotion(msg)

	case tea.MouseWheelMsg:
		return m.handleMouseWheel(msg)
	}
	return m, nil
}

func (m *AppModel) syncViewportProfile() {
	if m.Controller == nil || m.Controller.Engine == nil {
		return
	}
	p := m.Controller.Engine.Profile()
	p.Cols = m.width
	p.Rows = m.height
	if p.Target == fyrebridge.TargetDesktop && m.width < 85 {
		p.Target = fyrebridge.TargetNarrow
	} else if p.Target == fyrebridge.TargetNarrow && m.width >= 90 {
		p.Target = fyrebridge.TargetDesktop
	}
	_ = m.Controller.Engine.SyncClientProfile(p)
}

func (m *AppModel) handleKeyPress(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	keyStr := msg.String()
	key := msg.Key()

	if keyStr == "ctrl+c" {
		return m, tea.Quit
	}

	sess := m.Controller.Session
	eng := m.Controller.Engine

	// 1. Active Modal Dialog captures all keys.
	if sess != nil {
		if dlg := sess.ActiveDialog(); dlg != nil {
			switch keyStr {
			case "enter":
				_ = eng.RespondDialog(sess.ID, true, sess.DialogPromptValue())
			case "esc":
				_ = eng.RespondDialog(sess.ID, false, "")
			case "backspace":
				if dlg.Kind == fyrebridge.DialogPrompt {
					runes := []rune(sess.DialogPromptValue())
					if len(runes) > 0 {
						sess.SetDialogPromptValue(string(runes[:len(runes)-1]))
					}
				}
			case "space":
				if dlg.Kind == fyrebridge.DialogPrompt {
					sess.SetDialogPromptValue(sess.DialogPromptValue() + " ")
				}
			default:
				if dlg.Kind == fyrebridge.DialogPrompt && key.Text != "" {
					sess.SetDialogPromptValue(sess.DialogPromptValue() + key.Text)
				}
			}
			return m, nil
		}
	}

	// 2. Source Inspector overlay captures navigation keys.
	if m.inspectorOpen {
		switch keyStr {
		case "i", "esc":
			m.inspectorOpen = false
			m.inspectorOff = 0
		case "q":
			return m, tea.Quit
		case "1":
			m.inspectorTab = 0
			m.inspectorOff = 0
		case "2":
			m.inspectorTab = 1
			m.inspectorOff = 0
		case "3":
			m.inspectorTab = 2
			m.inspectorOff = 0
		case "c":
			m.copyInspectorSource()
		case "left", "h":
			m.inspectorTab = (m.inspectorTab + 2) % 3
			m.inspectorOff = 0
		case "right", "l", "tab":
			m.inspectorTab = (m.inspectorTab + 1) % 3
			m.inspectorOff = 0
		case "up", "k":
			if m.inspectorOff > 0 {
				m.inspectorOff--
			}
		case "down", "j":
			m.inspectorOff++
		case "pgup":
			m.inspectorOff -= 10
			if m.inspectorOff < 0 {
				m.inspectorOff = 0
			}
		case "pgdown":
			m.inspectorOff += 10
		}
		return m, nil
	}

	// 3. Focused TextInput inside canvas accepts typing directly.
	if sess != nil && m.pane == paneCanvas && eng.IsFocusedTextInput(sess.ID) {
		switch keyStr {
		case "esc":
			m.pane = paneSidebar
			return m, nil
		case "tab":
			eng.FocusNext(sess.ID)
			return m, nil
		case "shift+tab":
			eng.FocusPrev(sess.ID)
			return m, nil
		case "enter":
			eng.FocusNext(sess.ID)
			return m, nil
		case "backspace":
			_, _ = eng.EditFocusedText(sess.ID, "backspace", "")
			return m, nil
		case "ctrl+u":
			_, _ = eng.EditFocusedText(sess.ID, "clear", "")
			return m, nil
		case "space":
			_, _ = eng.EditFocusedText(sess.ID, "insert", " ")
			return m, nil
		default:
			if key.Text != "" {
				_, _ = eng.EditFocusedText(sess.ID, "insert", key.Text)
				return m, nil
			}
		}
	}

	// 4. Global shell shortcuts.
	switch keyStr {
	case "q":
		return m, tea.Quit
	case "i":
		m.inspectorOpen = true
		m.inspectorOff = 0
		return m, nil
	case "r":
		if sess != nil {
			_ = eng.Reload(sess.ID)
		}
		return m, nil
	case "[":
		m.selectRoute(m.selectedIdx - 1)
		return m, nil
	case "]":
		m.selectRoute(m.selectedIdx + 1)
		return m, nil
	case "tab":
		if m.pane == paneSidebar {
			m.pane = paneCanvas
			if sess != nil && sess.FocusedNodeID() == 0 {
				eng.FocusNext(sess.ID)
			}
		} else if sess != nil {
			eng.FocusNext(sess.ID)
		}
		return m, nil
	case "shift+tab":
		if m.pane == paneCanvas && sess != nil {
			eng.FocusPrev(sess.ID)
		} else {
			m.pane = paneSidebar
		}
		return m, nil
	}

	// 5. Pane-specific navigation.
	if m.pane == paneSidebar {
		switch keyStr {
		case "up", "k":
			m.selectRoute(m.selectedIdx - 1)
		case "down", "j":
			m.selectRoute(m.selectedIdx + 1)
		case "enter", "right", "l":
			m.pane = paneCanvas
			if sess != nil && sess.FocusedNodeID() == 0 {
				eng.FocusNext(sess.ID)
			}
		}
		return m, nil
	}

	// Canvas pane interactions.
	if sess != nil {
		switch keyStr {
		case "esc":
			m.pane = paneSidebar
		case "enter", "space":
			_ = eng.ActivateFocused(sess.ID)
		case "left", "-":
			_ = eng.AdjustFocusedRange(sess.ID, -1)
		case "right", "+", "=":
			_ = eng.AdjustFocusedRange(sess.ID, +1)
		case "up", "k":
			if !eng.MoveFocusedSelection(sess.ID, -1) {
				sess.ScrollBy(-1)
			}
		case "down", "j":
			if !eng.MoveFocusedSelection(sess.ID, +1) {
				sess.ScrollBy(+1)
			}
		case "pgup":
			sess.ScrollBy(-8)
		case "pgdown":
			sess.ScrollBy(+8)
		}
	}
	return m, nil
}

func (m *AppModel) handleMouseClick(msg tea.MouseClickMsg) (tea.Model, tea.Cmd) {
	if m.Controller == nil {
		return m, nil
	}
	mouse := msg.Mouse()
	if mouse.Button != tea.MouseLeft {
		return m, nil
	}
	mx, my := mouse.X, mouse.Y

	// Ensure layout geometry is populated if a click arrives before the first View().
	if m.canvasRect.W == 0 && m.sidebarRect.W == 0 {
		_ = m.RenderViewString(m.width, m.height)
	}

	// 1. Source Inspector overlay captures all clicks while open.
	if m.inspectorOpen {
		for i, tr := range m.inspectorTabRects {
			if tr.contains(mx, my) {
				m.inspectorTab = i
				m.inspectorOff = 0
				return m, nil
			}
		}
		if m.inspectorCopyRect.contains(mx, my) {
			m.copyInspectorSource()
			return m, nil
		}
		if m.inspectorCloseRect.contains(mx, my) || !m.inspectorRect.contains(mx, my) {
			m.inspectorOpen = false
			m.inspectorOff = 0
		}
		return m, nil
	}

	sess := m.Controller.Session
	eng := m.Controller.Engine

	// 2. Active Native Dialog captures clicks (forward canvas-relative coords to HitTest).
	if sess != nil && sess.ActiveDialog() != nil {
		cx := mx - m.canvasOriginX
		cy := my - m.canvasOriginY
		if hit, ok := m.lastRender.HitTest(cx, cy); ok {
			_ = eng.ClickHit(sess.ID, hit, cx-hit.X)
		}
		return m, nil
	}

	// 3. Header Source Inspector shortcut button (wide mode).
	if m.headerInspectorRect.contains(mx, my) {
		m.inspectorOpen = true
		m.inspectorOff = 0
		return m, nil
	}

	// 4. Wide-mode Sidebar click: switch to clicked route row or focus sidebar.
	if m.sidebarRect.contains(mx, my) {
		m.pane = paneSidebar
		for _, rr := range m.routeRowRects {
			if rr.rect.contains(mx, my) {
				if rr.routeIdx != m.selectedIdx || (sess != nil && sess.CurrentURL() != m.routes[rr.routeIdx].Path) {
					m.selectRoute(rr.routeIdx)
				}
				return m, nil
			}
		}
		return m, nil
	}

	// 5. Narrow-mode Compact Top Bar arrows (◀ / ▶).
	if m.compactPrevRect.contains(mx, my) {
		m.selectRoute(m.selectedIdx - 1)
		return m, nil
	}
	if m.compactNextRect.contains(mx, my) {
		m.selectRoute(m.selectedIdx + 1)
		return m, nil
	}

	// 6. Main Canvas click: focus canvas pane and hit-test controls.
	if m.canvasRect.contains(mx, my) {
		m.pane = paneCanvas
		if sess != nil {
			cx := mx - m.canvasOriginX
			cy := my - m.canvasOriginY
			if m.hasScrollIndicator && cy == m.canvasRect.H-1 {
				sess.ScrollBy(+3)
				return m, nil
			}
			if hit, ok := m.lastRender.HitTest(cx, cy); ok {
				_ = eng.ClickHit(sess.ID, hit, cx-hit.X)
				return m, nil
			}
			// Clicking empty canvas space ensures a focusable control is focused if none yet.
			if sess.FocusedNodeID() == 0 {
				eng.FocusNext(sess.ID)
			}
		}
		return m, nil
	}

	return m, nil
}

func (m *AppModel) handleMouseMotion(msg tea.MouseMotionMsg) (tea.Model, tea.Cmd) {
	if m.Controller == nil || m.Controller.Engine == nil || m.Controller.Session == nil {
		return m, nil
	}
	if m.inspectorOpen {
		return m, nil
	}
	mouse := msg.Mouse()
	mx, my := mouse.X, mouse.Y
	var hoveredID fyrebridge.NodeID
	if m.canvasRect.contains(mx, my) {
		cx := mx - m.canvasOriginX
		cy := my - m.canvasOriginY
		if hit, ok := m.lastRender.HitTest(cx, cy); ok && hit.NodeID != 0 {
			hoveredID = hit.NodeID
		}
	}
	_ = m.Controller.Engine.SetHover(m.Controller.Session.ID, hoveredID)
	return m, nil
}

func (m *AppModel) handlePaste(msg tea.PasteMsg) (tea.Model, tea.Cmd) {
	if m.Controller == nil || m.Controller.Session == nil || msg.Content == "" {
		return m, nil
	}
	sess := m.Controller.Session
	if dlg := sess.ActiveDialog(); dlg != nil {
		if dlg.Kind == fyrebridge.DialogPrompt {
			sess.SetDialogPromptValue(sess.DialogPromptValue() + msg.Content)
		}
		return m, nil
	}
	if m.pane == paneCanvas && !m.inspectorOpen {
		_ = m.Controller.Engine.DispatchPaste(sess.ID, msg.Content)
	}
	return m, nil
}

func (m *AppModel) activeInspectorSource() string {
	switch m.inspectorTab {
	case 1:
		return VSSFixtures.BubbleTeaVSS
	case 2:
		return VSSFixtures.TokensVSS
	default:
		if m.Controller != nil {
			return m.Controller.CurrentVML()
		}
		return ""
	}
}

func (m *AppModel) copyInspectorSource() {
	if m.Controller == nil || m.Controller.Engine == nil {
		return
	}
	src := m.activeInspectorSource()
	payload, err := json.Marshal(struct {
		Text string `json:"text"`
	}{Text: src})
	if err != nil {
		return
	}
	_, _ = m.Controller.Engine.InvokeCapability("clipboard", "write", string(payload))
	m.inspectorCopiedUntil = m.tick + 15
}

func (m *AppModel) handleMouseWheel(msg tea.MouseWheelMsg) (tea.Model, tea.Cmd) {
	if m.Controller == nil {
		return m, nil
	}
	mouse := msg.Mouse()
	mx, my := mouse.X, mouse.Y

	var dir int
	switch mouse.Button {
	case tea.MouseWheelUp:
		dir = -1
	case tea.MouseWheelDown:
		dir = +1
	default:
		return m, nil
	}

	if m.canvasRect.W == 0 && m.sidebarRect.W == 0 {
		_ = m.RenderViewString(m.width, m.height)
	}

	// 1. Over Source Inspector (when open): scroll inspector lines up/down by 3.
	if m.inspectorOpen {
		if m.inspectorRect.contains(mx, my) {
			m.inspectorOff += dir * 3
			if m.inspectorOff < 0 {
				m.inspectorOff = 0
			}
		}
		return m, nil
	}

	sess := m.Controller.Session
	if sess != nil && sess.ActiveDialog() != nil {
		return m, nil
	}

	// 2. Over Sidebar: step previous/next route.
	if m.sidebarRect.contains(mx, my) {
		m.selectRoute(m.selectedIdx + dir)
		return m, nil
	}

	// 3. Over Canvas: scroll viewport by 3 lines.
	if m.canvasRect.contains(mx, my) && sess != nil {
		sess.ScrollBy(dir * 3)
		return m, nil
	}

	return m, nil
}

func (m *AppModel) selectRoute(idx int) {
	if len(m.routes) == 0 {
		return
	}
	if idx < 0 {
		idx = len(m.routes) - 1
	}
	if idx >= len(m.routes) {
		idx = 0
	}
	m.selectedIdx = idx
	_ = m.Controller.Navigate(m.routes[idx].Path)
}

// View returns the Bubble Tea v2 tea.View for the current frame.
func (m *AppModel) View() tea.View {
	content := m.RenderViewString(m.width, m.height)
	v := tea.NewView(content)
	v.AltScreen = true
	v.MouseMode = tea.MouseModeAllMotion
	if m.selectedIdx >= 0 && m.selectedIdx < len(m.routes) {
		v.WindowTitle = "Fyre Bubble Tea — " + m.routes[m.selectedIdx].Title
	}
	return v
}

// RenderHeadless renders a deterministic frame at cols x rows for CLI `--dump` and tests.
func (m *AppModel) RenderHeadless(cols, rows int, stripANSI bool) string {
	m.width = cols
	m.height = rows
	out := m.RenderViewString(cols, rows)
	if stripANSI {
		return ansi.Strip(out)
	}
	return out
}

// RenderViewString builds the complete TUI frame (sidebar or compact bar, header,
// VML canvas, footer, and optional Source Inspector overlay) cleanly bounded to width x height.
func (m *AppModel) RenderViewString(width, height int) string {
	if width < 36 {
		width = 36
	}
	if height < 12 {
		height = 12
	}

	profile := m.Controller.Engine.Profile()
	mono := profile.ColorDepth == fyrebridge.ColorDepthMono
	isLight := profile.ColorScheme == fyrebridge.ColorSchemeLight
	unicode := profile.Unicode

	pal := shellPalette(isLight, mono, unicode)
	sess := m.Controller.Session
	route := m.activeRoute()

	// Reset frame layout geometry before computing exact positions for this frame.
	m.sidebarRect = uiRect{}
	m.routeRowRects = nil
	m.compactPrevRect = uiRect{}
	m.compactNextRect = uiRect{}
	m.headerInspectorRect = uiRect{}
	m.canvasRect = uiRect{}
	m.canvasOriginX = 0
	m.canvasOriginY = 0
	m.hasScrollIndicator = false
	m.inspectorRect = uiRect{}
	m.inspectorTabRects = nil
	m.inspectorCopyRect = uiRect{}
	m.inspectorCloseRect = uiRect{}
	m.footerRect = uiRect{}

	// Compact responsive mode when terminal width < 90 cols (including < 85).
	useSidebar := width >= 90
	const footerH = 1

	var body string
	if useSidebar {
		sidebarW := 26
		mainW := width - sidebarW - 1
		if mainW < 40 {
			mainW = 40
		}
		bodyH := height - footerH
		if bodyH < 8 {
			bodyH = 8
		}

		sidebar := m.renderSidebar(sidebarW, bodyH, pal)
		rightColX := m.sidebarRect.W + 1

		header := m.renderHeader(mainW, rightColX, route, profile, pal)
		headerH := lipgloss.Height(header)
		canvasH := bodyH - headerH - 1
		if canvasH < 4 {
			canvasH = 4
		}

		canvasInnerW := mainW - 2
		if canvasInnerW < 20 {
			canvasInnerW = 20
		}
		m.lastRender = fyrebubbletea.RenderSession(m.Controller.Engine, sess, canvasInnerW, canvasH, m.tick)
		canvas := m.renderCanvasPane(m.lastRender, mainW, canvasH, pal)
		cw, ch := lipgloss.Size(canvas)
		m.canvasRect = uiRect{X: rightColX, Y: headerH, W: cw, H: ch}
		m.canvasOriginX = rightColX + 1
		m.canvasOriginY = headerH

		rightCol := lipgloss.JoinVertical(lipgloss.Left, header, canvas)
		body = lipgloss.JoinHorizontal(lipgloss.Top, sidebar, " ", rightCol)
	} else {
		topBar := m.renderCompactTopBar(width, route, profile, pal)
		topH := lipgloss.Height(topBar)
		canvasH := height - topH - footerH - 1
		if canvasH < 4 {
			canvasH = 4
		}
		canvasInnerW := width - 2
		if canvasInnerW < 20 {
			canvasInnerW = 20
		}
		m.lastRender = fyrebubbletea.RenderSession(m.Controller.Engine, sess, canvasInnerW, canvasH, m.tick)
		canvas := m.renderCanvasPane(m.lastRender, width, canvasH, pal)
		cw, ch := lipgloss.Size(canvas)
		m.canvasRect = uiRect{X: 0, Y: topH, W: cw, H: ch}
		m.canvasOriginX = 1
		m.canvasOriginY = topH

		body = lipgloss.JoinVertical(lipgloss.Left, topBar, canvas)
	}

	footer := m.renderFooter(width, useSidebar, pal)
	m.footerRect = uiRect{X: 0, Y: lipgloss.Height(body), W: lipgloss.Width(footer), H: lipgloss.Height(footer)}
	frame := lipgloss.JoinVertical(lipgloss.Left, body, footer)

	if m.inspectorOpen {
		insp, localTabs, localCopy, localClose := m.renderSourceInspector(width, height, pal)
		ow, oh := lipgloss.Size(insp)
		x := (width - ow) / 2
		if x < 0 {
			x = 0
		}
		y := (height - oh) / 2
		if y < 0 {
			y = 0
		}
		m.inspectorRect = uiRect{X: x, Y: y, W: ow, H: oh}
		m.inspectorTabRects = make([]uiRect, len(localTabs))
		for i, tr := range localTabs {
			m.inspectorTabRects[i] = uiRect{X: x + tr.X, Y: y + tr.Y, W: tr.W, H: tr.H}
		}
		if localCopy.W > 0 {
			m.inspectorCopyRect = uiRect{X: x + localCopy.X, Y: y + localCopy.Y, W: localCopy.W, H: localCopy.H}
		}
		if localClose.W > 0 {
			m.inspectorCloseRect = uiRect{X: x + localClose.X, Y: y + localClose.Y, W: localClose.W, H: localClose.H}
		}
		comp := lipgloss.NewCompositor(
			lipgloss.NewLayer(frame).X(0).Y(0).Z(0),
			lipgloss.NewLayer(insp).X(x).Y(y).Z(20),
		)
		return comp.Render()
	}

	return frame
}

func (m *AppModel) activeRoute() ShowcaseRoute {
	if m.Controller != nil && m.Controller.Session != nil {
		curURL := m.Controller.Session.CurrentURL()
		for i, r := range m.routes {
			if r.Path == curURL {
				m.selectedIdx = i
				return r
			}
		}
		if curURL != "" && m.selectedIdx >= 0 && m.selectedIdx < len(m.routes) {
			r := m.routes[m.selectedIdx]
			r.Path = curURL
			if t := m.Controller.Session.Title(); t != "" {
				r.Title = t
			}
			return r
		}
	}
	if m.selectedIdx >= 0 && m.selectedIdx < len(m.routes) {
		return m.routes[m.selectedIdx]
	}
	return m.routes[0]
}

type uiShellPalette struct {
	mono    bool
	unicode bool
	fg      string
	brandFg string
	muted   string
	accent  string
	info    string
	success string
	warning string
	danger  string
	border  string
	focus   string
	bg      string
	selBg   string
}

func shellPalette(isLight, mono, unicode bool) uiShellPalette {
	if isLight {
		return uiShellPalette{
			mono: mono, unicode: unicode,
			fg: "#0F172A", brandFg: "#0F1117", muted: "#475569", accent: "#4F46E5",
			info: "#0284C7", success: "#059669", warning: "#D97706", danger: "#E11D48",
			border: "#94A3B8", focus: "#4F46E5", bg: "#FFFFFF", selBg: "#E0E7FF",
		}
	}
	return uiShellPalette{
		mono: mono, unicode: unicode,
		fg: "#F3F4F6", brandFg: "#F8FAFC", muted: "#9CA3AF", accent: "#7C6EF6",
		info: "#38BDF8", success: "#34D399", warning: "#FBBF24", danger: "#FB7185",
		border: "#434C6B", focus: "#38BDF8", bg: "#181A24", selBg: "#2E3556",
	}
}

func (p uiShellPalette) style() lipgloss.Style { return lipgloss.NewStyle() }
func (p uiShellPalette) fgStyle(hex string) lipgloss.Style {
	s := lipgloss.NewStyle()
	if !p.mono {
		s = s.Foreground(lipgloss.Color(hex))
	}
	return s
}
func (p uiShellPalette) borderStyle() lipgloss.Border {
	if !p.unicode {
		return lipgloss.ASCIIBorder()
	}
	return lipgloss.RoundedBorder()
}
func (p uiShellPalette) doubleBorder() lipgloss.Border {
	if !p.unicode {
		return lipgloss.ASCIIBorder()
	}
	return lipgloss.DoubleBorder()
}

func (m *AppModel) renderSidebar(width, height int, pal uiShellPalette) string {
	innerW := width - 4
	if innerW < 14 {
		innerW = 14
	}
	var title string
	if pal.unicode && !pal.mono {
		title = pal.fgStyle("#D9264E").Render("◆") +
			pal.fgStyle("#FF5A1F").Render("▲") +
			pal.fgStyle("#FFB703").Render("▴") +
			pal.fgStyle(pal.brandFg).Bold(true).Render(" fyre") +
			pal.fgStyle(pal.muted).Render(" bubbletea")
	} else {
		title = pal.fgStyle(pal.brandFg).Bold(true).Render("* fyre") +
			pal.fgStyle(pal.muted).Render(" bubbletea")
	}
	sub := pal.fgStyle(pal.muted).Faint(true).Render("text/bubbletea+vml")
	sepCh := "─"
	if !pal.unicode {
		sepCh = "-"
	}
	sep := pal.fgStyle(pal.border).Render(strings.Repeat(sepCh, innerW))

	maxItems := height - 6
	if maxItems < 4 {
		maxItems = 4
	}
	startIdx := 0
	if m.selectedIdx >= maxItems {
		startIdx = m.selectedIdx - maxItems + 1
	}
	endIdx := startIdx + maxItems
	if endIdx > len(m.routes) {
		endIdx = len(m.routes)
	}

	items := make([]string, 0, endIdx-startIdx+3)
	items = append(items, title, sub, sep)
	rowY := 1 + lipgloss.Height(title) + lipgloss.Height(sub) + lipgloss.Height(sep)
	rowRects := make([]routeRowRect, 0, endIdx-startIdx)
	for i := startIdx; i < endIdx; i++ {
		r := m.routes[i]
		marker := "  "
		if i == m.selectedIdx {
			if pal.unicode {
				marker = "▸ "
			} else {
				marker = "> "
			}
		}
		line := fmt.Sprintf("%s%02d %s", marker, i+1, r.ShortTitle)
		if len([]rune(line)) > innerW {
			runes := []rune(line)
			line = string(runes[:innerW-1]) + "…"
		}
		st := pal.fgStyle(pal.fg).Width(innerW)
		if i == m.selectedIdx {
			if pal.mono {
				st = st.Reverse(true).Bold(true)
			} else {
				st = st.Bold(true).Foreground(lipgloss.Color(pal.focus)).Background(lipgloss.Color(pal.selBg))
			}
		} else {
			st = pal.fgStyle(pal.muted).Width(innerW)
		}
		renderedItem := st.Render(line)
		ih := lipgloss.Height(renderedItem)
		rowRects = append(rowRects, routeRowRect{
			rect:     uiRect{X: 1, Y: rowY, W: max(1, width-2), H: ih},
			routeIdx: i,
		})
		rowY += ih
		items = append(items, renderedItem)
	}

	borderCol := pal.border
	if m.pane == paneSidebar {
		borderCol = pal.focus
	}
	box := lipgloss.NewStyle().
		Border(pal.borderStyle()).
		Padding(0, 1).
		Width(width).
		Height(height)
	if !pal.mono {
		box = box.BorderForeground(lipgloss.Color(borderCol))
	}
	rendered := box.Render(lipgloss.JoinVertical(lipgloss.Left, items...))
	sbW, sbH := lipgloss.Size(rendered)
	m.sidebarRect = uiRect{X: 0, Y: 0, W: sbW, H: sbH}
	m.routeRowRects = rowRects
	return rendered
}

func (m *AppModel) renderHeader(width, originX int, route ShowcaseRoute, p fyrebridge.ClientProfile, pal uiShellPalette) string {
	sess := m.Controller.Session
	nodes := 0
	diffMs := 0.0
	diags := 0
	if sess != nil {
		nodes = sess.Store.NodeCount()
		diffMs = float64(sess.Store.LastApplyDuration().Microseconds()) / 1000.0
		diags = sess.Store.DiagnosticCount()
	}

	titleStr := pal.fgStyle(pal.fg).Bold(true).Render(route.Title)
	pathStr := pal.fgStyle(pal.info).Render(" " + route.Path)
	left := titleStr + pathStr

	diagHex := pal.success
	if diags > 0 {
		diagHex = pal.warning
	}
	stats := fmt.Sprintf(
		"Nodes:%d · Diff:%.2fms · %s/%s · ",
		nodes, diffMs, p.ColorScheme, p.ColorDepth,
	)
	inspBtn := pal.fgStyle(pal.accent).Bold(true).Render(" [i]")
	right := pal.fgStyle(pal.muted).Render(stats) + pal.fgStyle(diagHex).Bold(true).Render(fmt.Sprintf("Diags:%d", diags)) + inspBtn

	innerW := width - 4
	lw := lipgloss.Width(left)
	rw := lipgloss.Width(right)
	inspW := lipgloss.Width(inspBtn)
	var line string
	if lw+rw+2 <= innerW {
		gap := innerW - lw - rw
		line = left + strings.Repeat(" ", gap) + right
		m.headerInspectorRect = uiRect{
			X: originX + 2 + lw + gap + (rw - inspW),
			Y: 1,
			W: inspW,
			H: 1,
		}
	} else {
		line = lipgloss.JoinVertical(lipgloss.Left, left, right)
		m.headerInspectorRect = uiRect{
			X: originX + 2 + max(0, rw-inspW),
			Y: 1 + lipgloss.Height(left),
			W: inspW,
			H: 1,
		}
	}

	borderCol := pal.border
	if m.pane == paneCanvas {
		borderCol = pal.focus
	}
	box := lipgloss.NewStyle().
		Border(pal.borderStyle()).
		Padding(0, 1).
		Width(width)
	if !pal.mono {
		box = box.BorderForeground(lipgloss.Color(borderCol))
	}
	return box.Render(line)
}

func (m *AppModel) renderCompactTopBar(width int, route ShowcaseRoute, p fyrebridge.ClientProfile, pal uiShellPalette) string {
	sess := m.Controller.Session
	nodes, diags := 0, 0
	if sess != nil {
		nodes = sess.Store.NodeCount()
		diags = sess.Store.DiagnosticCount()
	}
	prevArr, nextArr := "◀", "▶"
	if !pal.unicode {
		prevArr, nextArr = "<", ">"
	}
	midText := fmt.Sprintf(" [%02d/%02d] %s ", m.selectedIdx+1, len(m.routes), route.ShortTitle)
	left := pal.fgStyle(pal.accent).Bold(true).Render(prevArr + midText + nextArr)
	right := pal.fgStyle(pal.muted).Render(fmt.Sprintf("%s · N:%d D:%d · %s", route.Path, nodes, diags, p.ColorScheme))
	innerW := width - 4
	lw, rw := lipgloss.Width(left), lipgloss.Width(right)
	content := left
	if lw+rw+2 <= innerW {
		content = left + strings.Repeat(" ", innerW-lw-rw) + right
	} else {
		content = lipgloss.JoinVertical(lipgloss.Left, left, right)
	}

	prevW := lipgloss.Width(prevArr)
	midW := lipgloss.Width(midText)
	nextW := lipgloss.Width(nextArr)
	m.compactPrevRect = uiRect{X: 1, Y: 1, W: prevW + 2, H: 1}
	nextX := 2 + prevW + midW
	m.compactNextRect = uiRect{X: nextX - 1, Y: 1, W: nextW + 2, H: 1}

	box := lipgloss.NewStyle().
		Border(pal.borderStyle()).
		Padding(0, 1).
		Width(width)
	if !pal.mono {
		box = box.BorderForeground(lipgloss.Color(pal.accent))
	}
	return box.Render(content)
}

func (m *AppModel) renderCanvasPane(res fyrebubbletea.RenderResult, width, height int, pal uiShellPalette) string {
	lines := strings.Split(res.Content, "\n")
	if len(lines) > height {
		lines = lines[:height]
	}
	m.hasScrollIndicator = false
	hasOverlay := res.HasDialog || res.HasModal || res.ActiveLifecycleTier != 0
	remaining := res.TotalLines - (res.ScrollOffset + height)
	if !hasOverlay && remaining > 0 && len(lines) >= height && height > 0 {
		ind := pal.fgStyle(pal.muted).Faint(true).Render(fmt.Sprintf("↓ %d more lines (wheel / PgDn / ↓ to scroll)", remaining))
		lines[height-1] = ind
		m.hasScrollIndicator = true
	}

	paneStyle := lipgloss.NewStyle().
		Padding(0, 1).
		Width(width).
		Height(height)
	return paneStyle.Render(strings.Join(lines, "\n"))
}

func (m *AppModel) renderFooter(width int, wide bool, pal uiShellPalette) string {
	paneBadge := "SIDEBAR"
	if m.pane == paneCanvas {
		paneBadge = "CANVAS"
	}
	var hints string
	if wide {
		hints = fmt.Sprintf("[%s]  Click/↑↓ nav · Tab focus · Enter · i src · r reload · [/] route · q quit", paneBadge)
		if len(m.lastRender.LiveAnnouncements) > 0 {
			ann := m.lastRender.LiveAnnouncements[len(m.lastRender.LiveAnnouncements)-1].Text
			if ann != "" {
				cand := hints + "  │  " + ann
				if lipgloss.Width(cand) <= width-2 {
					hints = cand
				}
			}
		}
	} else {
		hints = fmt.Sprintf("[%s] Click · [/] route · Tab · Enter · i src · q quit", paneBadge)
	}
	st := pal.fgStyle(pal.muted).Width(width).Padding(0, 1)
	if !pal.mono {
		st = st.Background(lipgloss.Color(pal.selBg))
	} else {
		st = st.Reverse(true)
	}
	return st.Render(hints)
}

func (m *AppModel) renderSourceInspector(width, height int, pal uiShellPalette) (string, []uiRect, uiRect, uiRect) {
	boxW := width - 8
	if boxW > 104 {
		boxW = 104
	}
	if boxW < 40 {
		boxW = width - 2
	}
	boxH := height - 6
	if boxH < 10 {
		boxH = height - 2
	}
	innerW := boxW - 6
	innerH := boxH - 6

	tabNames := []string{"1: VML", "2: bubbletea.vss", "3: tokens.vss"}
	tabs := make([]string, 0, len(tabNames))
	for i, name := range tabNames {
		st := lipgloss.NewStyle().Padding(0, 1)
		if i == m.inspectorTab {
			if pal.mono {
				st = st.Reverse(true).Bold(true)
			} else {
				st = st.Bold(true).Foreground(lipgloss.Color("#0B1120")).Background(lipgloss.Color(pal.focus))
			}
		} else {
			st = pal.fgStyle(pal.muted).Padding(0, 1)
		}
		tabs = append(tabs, st.Render(name))
	}

	copyLabel := "[Copy]"
	copyStyle := lipgloss.NewStyle().Bold(true).Padding(0, 1)
	if m.tick < m.inspectorCopiedUntil {
		copyLabel = "[Copied!]"
		if pal.mono {
			copyStyle = copyStyle.Reverse(true)
		} else {
			copyStyle = copyStyle.Foreground(lipgloss.Color("#042F2E")).Background(lipgloss.Color(pal.success))
		}
	} else if pal.mono {
		copyStyle = copyStyle.Underline(true)
	} else {
		copyStyle = copyStyle.Foreground(lipgloss.Color(pal.accent))
	}
	copyBtn := copyStyle.Render(copyLabel)

	tabsJoined := lipgloss.JoinHorizontal(lipgloss.Top, tabs...)
	copyGap := 2
	tabBar := tabsJoined + strings.Repeat(" ", copyGap) + copyBtn

	titlePart := pal.fgStyle(pal.accent).Bold(true).Render("Source Inspector")
	closeText := "  (1-3 tabs · c Copy · wheel/↑↓ scroll · i/Esc close)"
	if lipgloss.Width(titlePart)+len(closeText) > innerW {
		closeText = "  [Esc/Click close]"
	}
	closeHint := pal.fgStyle(pal.muted).Faint(true).Render(closeText)
	titleLine := titlePart + closeHint

	// Box frame offset: Border(double)=1 left / 1 top, Padding(1, 2)=2 left / 1 top -> inner origin at (3, 2).
	const innerOriginX = 3
	const innerOriginY = 2
	localClose := uiRect{
		X: innerOriginX + lipgloss.Width(titlePart),
		Y: innerOriginY,
		W: lipgloss.Width(closeHint),
		H: lipgloss.Height(closeHint),
	}
	tabY := innerOriginY + lipgloss.Height(titleLine)
	localTabs := make([]uiRect, 0, len(tabs))
	tx := innerOriginX
	for _, ts := range tabs {
		tw, th := lipgloss.Size(ts)
		localTabs = append(localTabs, uiRect{X: tx, Y: tabY, W: tw, H: th})
		tx += tw
	}
	cw, ch := lipgloss.Size(copyBtn)
	localCopy := uiRect{X: tx + copyGap, Y: tabY, W: cw, H: ch}

	src := m.activeInspectorSource()

	rawLines := strings.Split(strings.TrimRight(src, "\n"), "\n")
	if m.inspectorOff >= len(rawLines) {
		m.inspectorOff = max(0, len(rawLines)-1)
	}
	end := m.inspectorOff + innerH
	if end > len(rawLines) {
		end = len(rawLines)
	}

	isVSS := m.inspectorTab != 0
	numbered := make([]string, 0, end-m.inspectorOff)
	for i := m.inspectorOff; i < end; i++ {
		num := pal.fgStyle(pal.muted).Faint(true).Render(fmt.Sprintf("%3d │ ", i+1))
		code := rawLines[i]
		maxCodeW := max(10, innerW-7)
		if len([]rune(code)) > maxCodeW {
			code = string([]rune(code)[:maxCodeW-1]) + "…"
		}
		var highlighted string
		if pal.mono {
			highlighted = code
		} else if isVSS {
			highlighted = highlightVSSLine(code, pal)
		} else {
			highlighted = highlightVMLLine(code, pal)
		}
		numbered = append(numbered, num+highlighted)
	}

	body := lipgloss.JoinVertical(lipgloss.Left,
		titleLine,
		tabBar,
		"",
		strings.Join(numbered, "\n"),
	)

	box := lipgloss.NewStyle().
		Border(pal.doubleBorder()).
		Padding(1, 2).
		Width(boxW).
		Height(boxH)
	if !pal.mono {
		box = box.BorderForeground(lipgloss.Color(pal.focus)).Background(lipgloss.Color(pal.bg))
	}
	return box.Render(body), localTabs, localCopy, localClose
}

func highlightVMLLine(line string, pal uiShellPalette) string {
	trimmed := strings.TrimSpace(line)
	if strings.HasPrefix(trimmed, "<!--") || strings.HasPrefix(trimmed, "<!doctype") || strings.HasPrefix(trimmed, "<!DOCTYPE") {
		return pal.fgStyle(pal.muted).Italic(true).Render(line)
	}
	tagStyle := pal.fgStyle(pal.info).Bold(true)
	attrStyle := pal.fgStyle(pal.warning)
	strStyle := pal.fgStyle(pal.success)
	punctStyle := pal.fgStyle(pal.muted)
	textStyle := pal.fgStyle(pal.fg)

	var sb strings.Builder
	i := 0
	for i < len(line) {
		if line[i] == '<' {
			end := strings.IndexByte(line[i:], '>')
			if end < 0 {
				sb.WriteString(tagStyle.Render(line[i:]))
				break
			}
			tagBody := line[i : i+end+1]
			sb.WriteString(highlightVMLTag(tagBody, tagStyle, attrStyle, strStyle, punctStyle))
			i += end + 1
			continue
		}
		next := strings.IndexByte(line[i:], '<')
		if next < 0 {
			sb.WriteString(textStyle.Render(line[i:]))
			break
		}
		sb.WriteString(textStyle.Render(line[i : i+next]))
		i += next
	}
	return sb.String()
}

func highlightVMLTag(tag string, tagStyle, attrStyle, strStyle, punctStyle lipgloss.Style) string {
	var sb strings.Builder
	i := 0
	// Leading `<` or `</`
	if strings.HasPrefix(tag, "</") {
		sb.WriteString(punctStyle.Render("</"))
		i = 2
	} else if strings.HasPrefix(tag, "<") {
		sb.WriteString(punctStyle.Render("<"))
		i = 1
	}
	// Tag name
	start := i
	for i < len(tag) && tag[i] != ' ' && tag[i] != '>' && tag[i] != '/' && tag[i] != '\t' {
		i++
	}
	if i > start {
		sb.WriteString(tagStyle.Render(tag[start:i]))
	}
	// Attributes & closing bracket
	for i < len(tag) {
		ch := tag[i]
		if ch == '>' || (ch == '/' && i+1 < len(tag) && tag[i+1] == '>') {
			sb.WriteString(punctStyle.Render(tag[i:]))
			break
		}
		if ch == '"' || ch == '\'' {
			q := ch
			j := i + 1
			for j < len(tag) && tag[j] != q {
				j++
			}
			if j < len(tag) {
				j++
			}
			sb.WriteString(strStyle.Render(tag[i:j]))
			i = j
			continue
		}
		if ch == ' ' || ch == '\t' || ch == '=' {
			sb.WriteString(punctStyle.Render(string(ch)))
			i++
			continue
		}
		// Attribute name
		j := i
		for j < len(tag) && tag[j] != '=' && tag[j] != ' ' && tag[j] != '>' && tag[j] != '/' {
			j++
		}
		sb.WriteString(attrStyle.Render(tag[i:j]))
		i = j
	}
	return sb.String()
}

func highlightVSSLine(line string, pal uiShellPalette) string {
	trimmed := strings.TrimSpace(line)
	if strings.HasPrefix(trimmed, "/*") || strings.HasPrefix(trimmed, "*") || strings.HasPrefix(trimmed, "//") {
		return pal.fgStyle(pal.muted).Italic(true).Render(line)
	}
	atStyle := pal.fgStyle(pal.accent).Bold(true)
	selStyle := pal.fgStyle(pal.info).Bold(true)
	varStyle := pal.fgStyle(pal.warning)
	strStyle := pal.fgStyle(pal.success)
	textStyle := pal.fgStyle(pal.fg)

	if strings.HasPrefix(trimmed, "@") {
		return atStyle.Render(line)
	}
	if strings.HasPrefix(trimmed, "--") {
		if colon := strings.IndexByte(line, ':'); colon > 0 {
			return varStyle.Render(line[:colon]) + textStyle.Render(":") + strStyle.Render(line[colon+1:])
		}
		return varStyle.Render(line)
	}
	if strings.HasSuffix(trimmed, "{") {
		return selStyle.Render(line)
	}
	if openP := strings.IndexByte(line, '('); openP > 0 {
		closeP := strings.LastIndexByte(line, ')')
		if closeP > openP {
			return selStyle.Render(line[:openP]) + textStyle.Render("(") + strStyle.Render(line[openP+1:closeP]) + textStyle.Render(line[closeP:])
		}
	}
	return textStyle.Render(line)
}
