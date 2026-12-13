package showcase

import (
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

// AppModel is the interactive Bubble Tea v2 shell for the 14-screen Fyre showcase.
type AppModel struct {
	Controller    *ShowcaseController
	routes        []ShowcaseRoute
	selectedIdx   int
	pane          focusPane
	width         int
	height        int
	tick          int
	inspectorOpen bool
	inspectorTab  int // 0=VML, 1=bubbletea.vss, 2=tokens.vss
	inspectorOff  int
	lastRender    fyrebubbletea.RenderResult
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

// Init starts the animation tick loop for live spinners & phase animators.
func (m *AppModel) Init() tea.Cmd {
	return tickCmd()
}

// Update handles Bubble Tea v2 terminal resize, ticks, and keyboard input.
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

	case tickMsg:
		m.tick++
		return m, tickCmd()

	case tea.KeyPressMsg:
		return m.handleKeyPress(msg)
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

	// Compact responsive mode when terminal width < 90 cols (including < 85).
	useSidebar := width >= 90

	footer := m.renderFooter(width, useSidebar, pal)
	footerH := lipgloss.Height(footer)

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

		header := m.renderHeader(mainW, route, profile, pal)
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
		canvas := m.renderCanvasPane(m.lastRender.Content, mainW, canvasH, pal)
		rightCol := lipgloss.JoinVertical(lipgloss.Left, header, canvas)
		sidebar := m.renderSidebar(sidebarW, bodyH, pal)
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
		canvas := m.renderCanvasPane(m.lastRender.Content, width, canvasH, pal)
		body = lipgloss.JoinVertical(lipgloss.Left, topBar, canvas)
	}

	frame := lipgloss.JoinVertical(lipgloss.Left, body, footer)

	if m.inspectorOpen {
		insp := m.renderSourceInspector(width, height, pal)
		ow, oh := lipgloss.Size(insp)
		x := (width - ow) / 2
		if x < 0 {
			x = 0
		}
		y := (height - oh) / 2
		if y < 0 {
			y = 0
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
			fg: "#0F172A", muted: "#475569", accent: "#4F46E5",
			info: "#0284C7", success: "#059669", warning: "#D97706", danger: "#E11D48",
			border: "#94A3B8", focus: "#4F46E5", bg: "#FFFFFF", selBg: "#E0E7FF",
		}
	}
	return uiShellPalette{
		mono: mono, unicode: unicode,
		fg: "#F3F4F6", muted: "#9CA3AF", accent: "#7C6EF6",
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
	brandMark := "◆ "
	if !pal.unicode {
		brandMark = "* "
	}
	title := pal.fgStyle(pal.accent).Bold(true).Render(brandMark + "FYRE BUBBLETEA")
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
		items = append(items, st.Render(line))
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
	return box.Render(lipgloss.JoinVertical(lipgloss.Left, items...))
}

func (m *AppModel) renderHeader(width int, route ShowcaseRoute, p fyrebridge.ClientProfile, pal uiShellPalette) string {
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
	right := pal.fgStyle(pal.muted).Render(stats) + pal.fgStyle(diagHex).Bold(true).Render(fmt.Sprintf("Diags:%d", diags))

	innerW := width - 4
	lw := lipgloss.Width(left)
	rw := lipgloss.Width(right)
	var line string
	if lw+rw+2 <= innerW {
		line = left + strings.Repeat(" ", innerW-lw-rw) + right
	} else {
		line = lipgloss.JoinVertical(lipgloss.Left, left, right)
	}

	box := lipgloss.NewStyle().
		Border(pal.borderStyle()).
		Padding(0, 1).
		Width(width)
	if !pal.mono {
		box = box.BorderForeground(lipgloss.Color(pal.border))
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
	left := pal.fgStyle(pal.accent).Bold(true).Render(fmt.Sprintf("%s [%02d/%02d] %s %s", prevArr, m.selectedIdx+1, len(m.routes), route.ShortTitle, nextArr))
	right := pal.fgStyle(pal.muted).Render(fmt.Sprintf("%s · N:%d D:%d · %s", route.Path, nodes, diags, p.ColorScheme))
	innerW := width - 4
	lw, rw := lipgloss.Width(left), lipgloss.Width(right)
	content := left
	if lw+rw+2 <= innerW {
		content = left + strings.Repeat(" ", innerW-lw-rw) + right
	} else {
		content = lipgloss.JoinVertical(lipgloss.Left, left, right)
	}

	box := lipgloss.NewStyle().
		Border(pal.borderStyle()).
		Padding(0, 1).
		Width(width)
	if !pal.mono {
		box = box.BorderForeground(lipgloss.Color(pal.accent))
	}
	return box.Render(content)
}

func (m *AppModel) renderCanvasPane(content string, width, height int, pal uiShellPalette) string {
	sess := m.Controller.Session
	offset := 0
	if sess != nil {
		offset = sess.ScrollOffset()
	}

	lines := strings.Split(content, "\n")
	if offset >= len(lines) {
		offset = max(0, len(lines)-1)
	}
	end := offset + height
	if end > len(lines) {
		end = len(lines)
	}
	visible := lines[offset:end]
	if end < len(lines) && len(visible) > 0 {
		ind := pal.fgStyle(pal.muted).Faint(true).Render(fmt.Sprintf("↓ %d more lines (PgDn / ↓ to scroll)", len(lines)-end))
		visible[len(visible)-1] = ind
	}

	paneStyle := lipgloss.NewStyle().
		Padding(0, 1).
		Width(width).
		Height(height)
	return paneStyle.Render(strings.Join(visible, "\n"))
}

func (m *AppModel) renderFooter(width int, wide bool, pal uiShellPalette) string {
	paneBadge := "SIDEBAR"
	if m.pane == paneCanvas {
		paneBadge = "CANVAS"
	}
	var hints string
	if wide {
		hints = fmt.Sprintf("[%s]  ↑/↓ or j/k nav · Tab focus · Enter activate · i Source Inspector · r Reload · [/] route · q Quit", paneBadge)
	} else {
		hints = fmt.Sprintf("[%s] [/] route · Tab focus · Enter · i src · q quit", paneBadge)
	}
	st := pal.fgStyle(pal.muted).Width(width).Padding(0, 1)
	if !pal.mono {
		st = st.Background(lipgloss.Color(pal.selBg))
	} else {
		st = st.Reverse(true)
	}
	return st.Render(hints)
}

func (m *AppModel) renderSourceInspector(width, height int, pal uiShellPalette) string {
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
			st = pal.fgStyle(pal.muted)
		}
		tabs = append(tabs, st.Render(name))
	}
	tabBar := lipgloss.JoinHorizontal(lipgloss.Top, tabs...)
	closeHint := pal.fgStyle(pal.muted).Faint(true).Render("  (1/2/3 tabs · ↑/↓ scroll · i/Esc close)")

	var src string
	switch m.inspectorTab {
	case 1:
		src = VSSFixtures.BubbleTeaVSS
	case 2:
		src = VSSFixtures.TokensVSS
	default:
		src = m.Controller.CurrentVML()
	}

	rawLines := strings.Split(strings.TrimRight(src, "\n"), "\n")
	if m.inspectorOff >= len(rawLines) {
		m.inspectorOff = max(0, len(rawLines)-1)
	}
	end := m.inspectorOff + innerH
	if end > len(rawLines) {
		end = len(rawLines)
	}

	numbered := make([]string, 0, end-m.inspectorOff)
	for i := m.inspectorOff; i < end; i++ {
		num := pal.fgStyle(pal.muted).Faint(true).Render(fmt.Sprintf("%3d │ ", i+1))
		code := rawLines[i]
		maxCodeW := max(10, innerW-7)
		if len([]rune(code)) > maxCodeW {
			code = string([]rune(code)[:maxCodeW-1]) + "…"
		}
		numbered = append(numbered, num+pal.fgStyle(pal.fg).Render(code))
	}

	body := lipgloss.JoinVertical(lipgloss.Left,
		pal.fgStyle(pal.accent).Bold(true).Render("Source Inspector")+closeHint,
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
	return box.Render(body)
}
