package fyrebubbletea

import (
	"fmt"
	"image/color"
	"math"
	"strconv"
	"strings"

	"charm.land/bubbles/v2/progress"
	"charm.land/bubbles/v2/spinner"
	"charm.land/lipgloss/v2"
	"charm.land/lipgloss/v2/table"
	"github.com/charmbracelet/x/ansi"

	"dev.fyre.bubbletea/pkg/fyrebridge"
)

// RenderContext carries viewport dimensions, terminal capabilities, focus state,
// animation tick, and collectors populated during a single render pass.
type RenderContext struct {
	Width            int
	Height           int
	Profile          fyrebridge.ClientProfile
	FocusedNodeID    fyrebridge.NodeID
	Tick             int
	SelectedRows     map[fyrebridge.NodeID]int
	LifecycleContext map[string]string
	IsOverlayPass    bool

	FocusableIDs   []fyrebridge.NodeID
	OverlayActions map[fyrebridge.NodeID]string
	Diagnostics    []fyrebridge.Diagnostic
	ModalNodes     []*fyrebridge.SubtreeNode

	palette themePalette
}

// RenderResult is the output of RenderSession.
type RenderResult struct {
	Content             string
	FocusableIDs        []fyrebridge.NodeID
	Diagnostics         []fyrebridge.Diagnostic
	ActiveLifecycleTier fyrebridge.LifecycleTemplateTier
	HasModal            bool
	HasDialog           bool
}

type themePalette struct {
	mono        bool
	unicode     bool
	isLight     bool
	fg          color.Color
	fgMuted     color.Color
	fgSubtle    color.Color
	surface     color.Color
	surfaceAlt  color.Color
	border      color.Color
	borderFocus color.Color
	accent      color.Color
	accentFg    color.Color
	secondary   color.Color
	success     color.Color
	warning     color.Color
	danger      color.Color
	info        color.Color
	codeBg      color.Color
	codeFg      color.Color
	selectBg    color.Color
}

func buildPalette(p fyrebridge.ClientProfile) themePalette {
	mono := p.ColorDepth == fyrebridge.ColorDepthMono
	if p.ColorScheme == fyrebridge.ColorSchemeLight {
		return themePalette{
			mono:        mono,
			unicode:     p.Unicode,
			isLight:     true,
			fg:          lipgloss.Color("#0F172A"),
			fgMuted:     lipgloss.Color("#475569"),
			fgSubtle:    lipgloss.Color("#64748B"),
			surface:     lipgloss.Color("#FFFFFF"),
			surfaceAlt:  lipgloss.Color("#F1F5F9"),
			border:      lipgloss.Color("#94A3B8"),
			borderFocus: lipgloss.Color("#4F46E5"),
			accent:      lipgloss.Color("#4F46E5"),
			accentFg:    lipgloss.Color("#FFFFFF"),
			secondary:   lipgloss.Color("#E2E8F0"),
			success:     lipgloss.Color("#059669"),
			warning:     lipgloss.Color("#D97706"),
			danger:      lipgloss.Color("#E11D48"),
			info:        lipgloss.Color("#0284C7"),
			codeBg:      lipgloss.Color("#E2E8F0"),
			codeFg:      lipgloss.Color("#312E81"),
			selectBg:    lipgloss.Color("#E0E7FF"),
		}
	}
	return themePalette{
		mono:        mono,
		unicode:     p.Unicode,
		isLight:     false,
		fg:          lipgloss.Color("#F3F4F6"),
		fgMuted:     lipgloss.Color("#9CA3AF"),
		fgSubtle:    lipgloss.Color("#6B7280"),
		surface:     lipgloss.Color("#181A24"),
		surfaceAlt:  lipgloss.Color("#222638"),
		border:      lipgloss.Color("#434C6B"),
		borderFocus: lipgloss.Color("#38BDF8"),
		accent:      lipgloss.Color("#7C6EF6"),
		accentFg:    lipgloss.Color("#FFFFFF"),
		secondary:   lipgloss.Color("#2B3046"),
		success:     lipgloss.Color("#34D399"),
		warning:     lipgloss.Color("#FBBF24"),
		danger:      lipgloss.Color("#FB7185"),
		info:        lipgloss.Color("#38BDF8"),
		codeBg:      lipgloss.Color("#262B3D"),
		codeFg:      lipgloss.Color("#7DD3FC"),
		selectBg:    lipgloss.Color("#2E3556"),
	}
}

func (p themePalette) applyFg(s lipgloss.Style, c color.Color) lipgloss.Style {
	if p.mono || c == nil {
		return s
	}
	return s.Foreground(c)
}

func (p themePalette) applyBg(s lipgloss.Style, c color.Color) lipgloss.Style {
	if p.mono || c == nil {
		return s
	}
	return s.Background(c)
}

func (p themePalette) applyBorderFg(s lipgloss.Style, c color.Color) lipgloss.Style {
	if p.mono || c == nil {
		return s
	}
	return s.BorderForeground(c)
}

func (p themePalette) roundedBorder() lipgloss.Border {
	if !p.unicode {
		return lipgloss.ASCIIBorder()
	}
	return lipgloss.RoundedBorder()
}

func (p themePalette) doubleBorder() lipgloss.Border {
	if !p.unicode {
		return lipgloss.ASCIIBorder()
	}
	return lipgloss.DoubleBorder()
}

func (p themePalette) normalBorder() lipgloss.Border {
	if !p.unicode {
		return lipgloss.ASCIIBorder()
	}
	return lipgloss.NormalBorder()
}

// NewRenderContext builds a RenderContext for standalone RenderNode calls.
func NewRenderContext(width, height int, profile fyrebridge.ClientProfile, focusedID fyrebridge.NodeID, tick int) *RenderContext {
	if width <= 0 {
		width = 80
	}
	if height <= 0 {
		height = 24
	}
	if profile.Dialect == "" {
		profile = fyrebridge.DefaultClientProfile()
	}
	return &RenderContext{
		Width:            width,
		Height:           height,
		Profile:          profile,
		FocusedNodeID:    focusedID,
		Tick:             tick,
		SelectedRows:     make(map[fyrebridge.NodeID]int),
		LifecycleContext: make(map[string]string),
		OverlayActions:   make(map[fyrebridge.NodeID]string),
		palette:          buildPalette(profile),
	}
}

// RenderSession renders a TabSession's live VML DOM tree, modal overlays,
// VML §5 4-tier lifecycle overlays, and active DialogRequest into a crisp
// Bubble Tea / Lip Gloss string constrained to width x height.
func RenderSession(engine *Engine, session *TabSession, width, height, tick int) RenderResult {
	if width < 20 {
		width = 20
	}
	if height < 6 {
		height = 6
	}
	var profile fyrebridge.ClientProfile
	if engine != nil {
		profile = engine.Profile()
	} else {
		profile = fyrebridge.DefaultClientProfile()
	}

	if session == nil {
		return RenderResult{Content: ""}
	}

	ctx := NewRenderContext(width, height, profile, session.FocusedNodeID(), tick)
	ctx.SelectedRows = session.snapshotSelectedRows()

	body := session.Store.Body()
	baseContent := ""
	if body != nil {
		baseContent = RenderNode(body, ctx, width)
	}

	conn := session.ConnectionState()
	var activeTier fyrebridge.LifecycleTemplateTier
	hasModal := len(ctx.ModalNodes) > 0
	finalContent := baseContent

	// Composite VML <Modal>/<Popup> overlays over the rendered base view.
	if hasModal {
		modalFocusables := make([]fyrebridge.NodeID, 0)
		savedFocusables := ctx.FocusableIDs
		ctx.FocusableIDs = modalFocusables
		for _, m := range ctx.ModalNodes {
			modalStr := renderModalOverlay(m, ctx, width)
			finalContent = compositeCentered(finalContent, modalStr, width, height)
		}
		if len(ctx.FocusableIDs) == 0 {
			ctx.FocusableIDs = savedFocusables
		}
	}

	// VML §5 4-Tier Lifecycle Overlay / Replacement when not connected.
	if engine != nil && conn.Kind != fyrebridge.ConnectionConnected {
		if tmpl := engine.ResolveLifecycleTemplate(session.ID); tmpl != nil && tmpl.Subtree != nil {
			activeTier = tmpl.Tier
			statusStr := ""
			if conn.StatusCode > 0 {
				statusStr = strconv.Itoa(conn.StatusCode)
			}
			errMsg := conn.Reason
			if errMsg == "" {
				errMsg = "Connection state: " + conn.Kind.String()
			}
			failedURL := conn.URL
			if failedURL == "" {
				failedURL = session.CurrentURL()
			}
			overlayCtx := NewRenderContext(width, height, profile, session.FocusedNodeID(), tick)
			overlayCtx.IsOverlayPass = true
			overlayCtx.LifecycleContext = map[string]string{
				"errorMessage": errMsg,
				"statusCode":   statusStr,
				"failedURL":    failedURL,
				"tier":         fmt.Sprintf("Tier %d (%s)", tmpl.Tier, tmpl.Tier.String()),
			}
			overlayBox := renderLifecycleTemplate(tmpl, overlayCtx, width)
			if tmpl.Presentation == fyrebridge.LifecyclePresentationReplace || strings.TrimSpace(baseContent) == "" {
				finalContent = lipgloss.Place(width, maxInt(height, lipgloss.Height(overlayBox)), lipgloss.Center, lipgloss.Center, overlayBox)
			} else {
				finalContent = compositeCentered(finalContent, overlayBox, width, height)
			}
			// Lifecycle overlay buttons capture focus while active.
			ctx.FocusableIDs = overlayCtx.FocusableIDs
			ctx.OverlayActions = overlayCtx.OverlayActions
			ctx.Diagnostics = append(ctx.Diagnostics, overlayCtx.Diagnostics...)
		}
	}

	// Native Modal Dialog overlay (Alert / Confirm / Prompt).
	dlg := session.ActiveDialog()
	if dlg != nil {
		dlgBox := renderDialogOverlay(dlg, session.DialogPromptValue(), ctx.palette, width)
		finalContent = compositeCentered(finalContent, dlgBox, width, height)
	}

	session.Store.SetRenderDiagnostics(ctx.Diagnostics)
	session.updateRenderMetadata(ctx.FocusableIDs, ctx.OverlayActions, activeTier)

	return RenderResult{
		Content:             finalContent,
		FocusableIDs:        append([]fyrebridge.NodeID(nil), ctx.FocusableIDs...),
		Diagnostics:         append([]fyrebridge.Diagnostic(nil), ctx.Diagnostics...),
		ActiveLifecycleTier: activeTier,
		HasModal:            hasModal,
		HasDialog:           dlg != nil,
	}
}

// RenderNode renders a single VML SubtreeNode and its descendants constrained to maxWidth.
func RenderNode(node *fyrebridge.SubtreeNode, ctx *RenderContext, maxWidth int) string {
	if node == nil {
		return ""
	}
	if ctx == nil {
		ctx = NewRenderContext(maxWidth, 24, fyrebridge.DefaultClientProfile(), 0, 0)
	}
	if maxWidth < 8 {
		maxWidth = 8
	}

	switch node.Kind {
	case fyrebridge.NodeKindText:
		txt := normalizeInlineWhitespace(node.Text)
		if txt == "" {
			return ""
		}
		return lipgloss.NewStyle().MaxWidth(maxWidth).Render(txt)

	case fyrebridge.NodeKindFragment:
		return renderVerticalChildren(node.Children, ctx, maxWidth, 0, lipgloss.Left)

	case fyrebridge.NodeKindElement:
		return renderElement(node, ctx, maxWidth)

	default:
		return ""
	}
}

func renderElement(node *fyrebridge.SubtreeNode, ctx *RenderContext, maxWidth int) string {
	// Skip non-visual document metadata elements.
	switch node.Tag {
	case "head", "title", "meta", "link", "style", "template", "script":
		return ""
	case "vml":
		for _, ch := range node.Children {
			if ch != nil && ch.Kind == fyrebridge.NodeKindElement && ch.Tag == "body" {
				return RenderNode(ch, ctx, maxWidth)
			}
		}
		return renderVerticalChildren(node.Children, ctx, maxWidth, 0, lipgloss.Left)
	case "body":
		return renderVStack(node, ctx, maxWidth, 1)
	}

	// Defer open Modal/Popup elements to the top-level compositor pass.
	if node.Tag == "Modal" || node.Tag == "Popup" {
		if isNodeVisible(node) {
			ctx.ModalNodes = append(ctx.ModalNodes, node)
		}
		return ""
	}

	switch node.Tag {
	// Layouts
	case "VStack", "Column":
		return renderVStack(node, ctx, maxWidth, 0)
	case "HStack", "Row":
		return renderHStack(node, ctx, maxWidth)
	case "Box", "Card", "Panel", "Block", "Section":
		return renderBox(node, ctx, maxWidth)
	case "Grid":
		return renderGrid(node, ctx, maxWidth)
	case "Spacer":
		return renderSpacer(node)
	case "Divider", "Rule":
		return renderDivider(node, ctx, maxWidth)
	case "ScrollView", "Viewport":
		return renderScrollView(node, ctx, maxWidth)

	// Typography
	case "Text":
		return renderText(node, ctx, maxWidth)
	case "Paragraph":
		return renderParagraph(node, ctx, maxWidth)
	case "Span":
		return renderInlineSpan(node, ctx)
	case "Markdown":
		return renderMarkdown(node, ctx, maxWidth)
	case "Badge", "Tag":
		return renderBadge(node, ctx)
	case "Code":
		return renderCode(node, ctx, maxWidth)

	// Interactive Controls
	case "Button":
		return renderButton(node, ctx, maxWidth)
	case "TextInput":
		return renderTextInput(node, ctx, maxWidth)
	case "Checkbox", "Toggle":
		return renderToggle(node, ctx, maxWidth)
	case "RadioGroup":
		return renderRadioGroup(node, ctx, maxWidth)
	case "RadioItem":
		return renderRadioItem(node, ctx, maxWidth, false)
	case "Slider":
		return renderSlider(node, ctx, maxWidth)
	case "Stepper":
		return renderStepper(node, ctx, maxWidth)
	case "Tabs":
		return renderTabs(node, ctx, maxWidth)
	case "Tab":
		return renderVStack(node, ctx, maxWidth, 0)
	case "Link":
		return renderLink(node, ctx, maxWidth)

	// Data & Motion
	case "List":
		return renderList(node, ctx, maxWidth)
	case "ListItem":
		return renderListItem(node, ctx, maxWidth, false)
	case "Table":
		return renderTable(node, ctx, maxWidth)
	case "Cell", "Header":
		return renderText(node, ctx, maxWidth)
	case "Progress", "Gauge":
		return renderProgress(node, ctx, maxWidth)
	case "Sparkline":
		return renderSparkline(node, ctx, maxWidth)
	case "BarChart":
		return renderBarChart(node, ctx, maxWidth)
	case "Bar":
		return renderSingleBar(node, ctx, maxWidth)
	case "Spinner":
		return renderSpinner(node, ctx, maxWidth)
	case "PhaseAnimator":
		return renderPhaseAnimator(node, ctx, maxWidth)
	case "AnimatedCounter":
		return renderAnimatedCounter(node, ctx, maxWidth)

	default:
		// Fault isolation: record structured diagnostic warning and render resilient fallback.
		ctx.Diagnostics = append(ctx.Diagnostics, fyrebridge.Diagnostic{
			Severity: fyrebridge.DiagnosticWarning,
			Code:     "RENDER_UNKNOWN_TAG",
			Message:  fmt.Sprintf("unknown Bubble Tea VML element <%s>; rendered with fault-isolated fallback", node.Tag),
			NodeID:   node.ID,
		})
		return renderFallbackElement(node, ctx, maxWidth)
	}
}

func isNodeVisible(node *fyrebridge.SubtreeNode) bool {
	if v, ok := node.Attr("open"); ok {
		return isTruthyAttr(v)
	}
	if v, ok := node.Attr("visible"); ok {
		return isTruthyAttr(v)
	}
	return false
}

func isFocused(node *fyrebridge.SubtreeNode, ctx *RenderContext) bool {
	if node == nil || node.ID == 0 {
		return false
	}
	return ctx.FocusedNodeID == node.ID || node.InteractionStates.Has(fyrebridge.InteractionFocus)
}

func registerFocusable(node *fyrebridge.SubtreeNode, ctx *RenderContext) {
	if node == nil || node.ID == 0 {
		return
	}
	if node.InteractionStates.Has(fyrebridge.InteractionDisabled) {
		return
	}
	ctx.FocusableIDs = append(ctx.FocusableIDs, node.ID)
	if ctx.IsOverlayPass {
		if act, ok := node.Attr("action"); ok && strings.TrimSpace(act) != "" {
			ctx.OverlayActions[node.ID] = strings.TrimSpace(act)
		}
	}
}

func resolveNodeStyle(node *fyrebridge.SubtreeNode, base lipgloss.Style, ctx *RenderContext) (lipgloss.Style, LayoutHints) {
	stmts := collectNodeStyleStatements(node)
	if len(stmts) == 0 {
		return base, LayoutHints{}
	}
	opts := StyleApplyOptions{
		NodeID:     node.ID,
		Focused:    isFocused(node, ctx),
		ColorDepth: ctx.Profile.ColorDepth,
		Unicode:    ctx.Profile.Unicode,
	}
	s, hints := ApplyModifiersWithOptions(base, stmts, opts)
	if len(hints.Diagnostics) > 0 {
		ctx.Diagnostics = append(ctx.Diagnostics, hints.Diagnostics...)
	}
	return s, hints
}

func collectNodeStyleStatements(node *fyrebridge.SubtreeNode) []string {
	if node == nil {
		return nil
	}
	if len(node.ResolvedStyles) > 0 {
		return node.ResolvedStyles
	}
	if raw, ok := node.Attr("style"); ok && strings.TrimSpace(raw) != "" {
		return ParseStyleStatements(raw)
	}
	return nil
}

// MARK: - Layout Containers

func renderVStack(node *fyrebridge.SubtreeNode, ctx *RenderContext, maxWidth int, defaultGap int) string {
	style, hints := resolveNodeStyle(node, lipgloss.NewStyle(), ctx)

	gap := defaultGap
	if v, ok := node.Attr("spacing"); ok {
		if n, err := strconv.Atoi(strings.TrimSpace(v)); err == nil && n >= 0 {
			gap = n
		}
	} else if v, ok := node.Attr("gap"); ok {
		if n, err := strconv.Atoi(strings.TrimSpace(v)); err == nil && n >= 0 {
			gap = n
		}
	} else if hints.HasGap {
		gap = hints.Gap
	}

	align := parseHorizontalPos(attrOr(node, "alignment", hints.Align))

	blockW, innerW := computeContainerWidths(style, hints, maxWidth, false)
	content := renderVerticalChildren(node.Children, ctx, innerW, gap, align)

	if hasBoxVisuals(style, hints) {
		if hints.Width > 0 || hints.HasBorder {
			style = style.Width(blockW)
		}
		return style.Render(content)
	}
	return content
}

func renderVerticalChildren(children []*fyrebridge.SubtreeNode, ctx *RenderContext, maxWidth int, gap int, align lipgloss.Position) string {
	parts := make([]string, 0, len(children))
	for _, ch := range children {
		if ch == nil {
			continue
		}
		if ch.Kind == fyrebridge.NodeKindText && strings.TrimSpace(ch.Text) == "" {
			continue
		}
		rendered := RenderNode(ch, ctx, maxWidth)
		if rendered == "" && ch.Tag != "Spacer" {
			continue
		}
		parts = append(parts, rendered)
	}
	if len(parts) == 0 {
		return ""
	}
	if gap <= 0 {
		return lipgloss.JoinVertical(align, parts...)
	}
	spaced := make([]string, 0, len(parts)*2-1)
	spacer := strings.Repeat("\n", gap-1)
	for i, p := range parts {
		if i > 0 {
			spaced = append(spaced, spacer)
		}
		spaced = append(spaced, p)
	}
	return lipgloss.JoinVertical(align, spaced...)
}

func renderHStack(node *fyrebridge.SubtreeNode, ctx *RenderContext, maxWidth int) string {
	style, hints := resolveNodeStyle(node, lipgloss.NewStyle(), ctx)
	gap := 2
	if v, ok := node.Attr("spacing"); ok {
		if n, err := strconv.Atoi(strings.TrimSpace(v)); err == nil && n >= 0 {
			gap = n
		}
	} else if v, ok := node.Attr("gap"); ok {
		if n, err := strconv.Atoi(strings.TrimSpace(v)); err == nil && n >= 0 {
			gap = n
		}
	} else if hints.HasGap {
		gap = hints.Gap
	}

	blockW, innerW := computeContainerWidths(style, hints, maxWidth, false)
	vAlign := parseVerticalPos(attrOr(node, "alignment", hints.AlignVertical))

	// Collect visual children.
	visualChildren := make([]*fyrebridge.SubtreeNode, 0, len(node.Children))
	hasSpacer := false
	for _, ch := range node.Children {
		if ch == nil {
			continue
		}
		if ch.Kind == fyrebridge.NodeKindText && strings.TrimSpace(ch.Text) == "" {
			continue
		}
		if ch.Kind == fyrebridge.NodeKindElement && ch.Tag == "Spacer" {
			hasSpacer = true
		}
		visualChildren = append(visualChildren, ch)
	}
	if len(visualChildren) == 0 {
		return ""
	}

	// Equal-column split mode for side-by-side panels/cards.
	splitMode := isTruthyExplicit(node, "split") || isTruthyExplicit(node, "equal")
	if !splitMode && len(visualChildren) >= 2 && allContainers(visualChildren) {
		splitMode = true
	}

	var out string
	if splitMode {
		cols := len(visualChildren)
		minColW := 34
		if innerW < cols*minColW+gap*(cols-1) {
			// Narrow terminal adaptation: gracefully stack vertically so borders never clip!
			out = renderVerticalChildren(visualChildren, ctx, innerW, 1, lipgloss.Left)
		} else {
			colW := (innerW - gap*(cols-1)) / cols
			rendered := make([]string, 0, cols)
			for i, ch := range visualChildren {
				w := colW
				if i == cols-1 {
					// Give any remainder columns to the last item so right edges align cleanly.
					w = innerW - (colW+gap)*(cols-1)
				}
				rendered = append(rendered, RenderNode(ch, ctx, w))
			}
			out = joinHorizontalWithGap(rendered, gap, vAlign)
		}
	} else if hasSpacer {
		// Push-apart horizontal bar (left items ... spacer ... right items).
		var leftParts, rightParts []string
		seenSpacer := false
		for _, ch := range visualChildren {
			if ch.Kind == fyrebridge.NodeKindElement && ch.Tag == "Spacer" {
				seenSpacer = true
				continue
			}
			r := RenderNode(ch, ctx, innerW)
			if r == "" {
				continue
			}
			if !seenSpacer {
				leftParts = append(leftParts, r)
			} else {
				rightParts = append(rightParts, r)
			}
		}
		leftStr := joinHorizontalWithGap(leftParts, gap, vAlign)
		rightStr := joinHorizontalWithGap(rightParts, gap, vAlign)
		lw := lipgloss.Width(leftStr)
		rw := lipgloss.Width(rightStr)
		if lw+rw+1 <= innerW {
			pad := strings.Repeat(" ", innerW-lw-rw)
			out = lipgloss.JoinHorizontal(vAlign, leftStr, pad, rightStr)
		} else {
			out = lipgloss.JoinVertical(lipgloss.Left, leftStr, rightStr)
		}
	} else {
		// Flow layout: render items and wrap cleanly onto rows if they exceed innerW.
		rendered := make([]string, 0, len(visualChildren))
		for _, ch := range visualChildren {
			r := RenderNode(ch, ctx, innerW)
			if r != "" {
				rendered = append(rendered, r)
			}
		}
		out = wrapHorizontalItems(rendered, innerW, gap, vAlign)
	}

	if hasBoxVisuals(style, hints) {
		if hints.Width > 0 || hints.HasBorder {
			style = style.Width(blockW)
		}
		return style.Render(out)
	}
	return out
}

func renderBox(node *fyrebridge.SubtreeNode, ctx *RenderContext, maxWidth int) string {
	pal := ctx.palette
	base := lipgloss.NewStyle()
	isCard := node.Tag == "Card" || node.Tag == "Panel"
	if isCard {
		base = base.Border(pal.roundedBorder()).Padding(0, 1)
		base = pal.applyBorderFg(base, pal.border)
	}

	style, hints := resolveNodeStyle(node, base, ctx)

	// Allow border attribute shorthand directly on Box/Card/Panel.
	if bAttr, ok := node.Attr("border"); ok && strings.TrimSpace(bAttr) != "" {
		if b, hasB, valid := resolveBorderKind(strings.ToLower(strings.TrimSpace(bAttr)), pal.unicode); valid {
			if hasB {
				style = style.Border(b)
				hints.HasBorder = true
				if style.GetBorderTopForeground() == nil {
					style = pal.applyBorderFg(style, pal.border)
				}
			} else {
				style = style.BorderStyle(lipgloss.Border{}).BorderTop(false).BorderRight(false).BorderBottom(false).BorderLeft(false)
				hints.HasBorder = false
			}
		}
	}
	if pAttr, ok := node.Attr("padding"); ok {
		if n, err := strconv.Atoi(strings.TrimSpace(pAttr)); err == nil && n >= 0 {
			style = style.Padding(n)
		}
	}

	expandFull := isCard || hints.HasBorder || style.GetHorizontalBorderSize() > 0 || isTruthyExplicit(node, "fullWidth")
	blockW, innerW := computeContainerWidths(style, hints, maxWidth, expandFull)

	gap := 0
	if v, ok := node.Attr("spacing"); ok {
		if n, err := strconv.Atoi(strings.TrimSpace(v)); err == nil && n >= 0 {
			gap = n
		}
	} else if hints.HasGap {
		gap = hints.Gap
	}

	var sections []string
	if title := attrOr(node, "title", ""); title != "" {
		titleStyle := pal.applyFg(lipgloss.NewStyle().Bold(true), pal.accent)
		sections = append(sections, titleStyle.MaxWidth(innerW).Render(title))
	}

	body := renderVerticalChildren(node.Children, ctx, innerW, gap, lipgloss.Left)
	if body != "" {
		sections = append(sections, body)
	}
	inner := strings.Join(sections, "\n")

	if expandFull || hints.Width > 0 {
		style = style.Width(blockW)
	}
	return style.Render(inner)
}

func renderGrid(node *fyrebridge.SubtreeNode, ctx *RenderContext, maxWidth int) string {
	style, hints := resolveNodeStyle(node, lipgloss.NewStyle(), ctx)
	blockW, innerW := computeContainerWidths(style, hints, maxWidth, false)

	reqCols := 2
	if cAttr, ok := node.Attr("columns"); ok {
		if n, err := strconv.Atoi(strings.TrimSpace(cAttr)); err == nil && n >= 1 {
			reqCols = n
		}
	}
	gap := 2
	if gAttr, ok := node.Attr("spacing"); ok {
		if n, err := strconv.Atoi(strings.TrimSpace(gAttr)); err == nil && n >= 0 {
			gap = n
		}
	} else if gAttr, ok := node.Attr("gap"); ok {
		if n, err := strconv.Atoi(strings.TrimSpace(gAttr)); err == nil && n >= 0 {
			gap = n
		}
	}

	// Adapt column count to terminal width so cards never crush or clip!
	minCellW := 24
	cols := reqCols
	for cols > 1 && (innerW-gap*(cols-1))/cols < minCellW {
		cols--
	}

	children := make([]*fyrebridge.SubtreeNode, 0, len(node.Children))
	for _, ch := range node.Children {
		if ch != nil && !(ch.Kind == fyrebridge.NodeKindText && strings.TrimSpace(ch.Text) == "") {
			children = append(children, ch)
		}
	}
	if len(children) == 0 {
		return ""
	}

	cellW := (innerW - gap*(cols-1)) / cols
	if cellW < 10 {
		cellW = 10
	}

	var rows []string
	for i := 0; i < len(children); i += cols {
		end := i + cols
		if end > len(children) {
			end = len(children)
		}
		rowItems := make([]string, 0, end-i)
		for j := i; j < end; j++ {
			w := cellW
			if j == end-1 && end-i == cols {
				w = innerW - (cellW+gap)*(cols-1)
			}
			rowItems = append(rowItems, RenderNode(children[j], ctx, w))
		}
		rows = append(rows, joinHorizontalWithGap(rowItems, gap, lipgloss.Top))
	}
	out := lipgloss.JoinVertical(lipgloss.Left, rows...)
	if hasBoxVisuals(style, hints) {
		if hints.Width > 0 || hints.HasBorder {
			style = style.Width(blockW)
		}
		return style.Render(out)
	}
	return out
}

func renderSpacer(node *fyrebridge.SubtreeNode) string {
	size := 1
	if v, ok := node.Attr("size"); ok {
		if n, err := strconv.Atoi(strings.TrimSpace(v)); err == nil && n >= 0 {
			size = n
		}
	}
	if size <= 1 {
		return ""
	}
	return strings.Repeat("\n", size-1)
}

func renderDivider(node *fyrebridge.SubtreeNode, ctx *RenderContext, maxWidth int) string {
	pal := ctx.palette
	ch := "─"
	if !pal.unicode {
		ch = "-"
	}
	lineStyle := pal.applyFg(lipgloss.NewStyle(), pal.border)
	lineStyle, _ = resolveNodeStyle(node, lineStyle, ctx)

	label := attrOr(node, "label", attrOr(node, "title", ""))
	if label == "" {
		return lineStyle.Render(strings.Repeat(ch, maxWidth))
	}
	labelStyled := pal.applyFg(lipgloss.NewStyle().Bold(true), pal.fgMuted).Render(" " + label + " ")
	lw := lipgloss.Width(labelStyled)
	rem := maxWidth - lw
	if rem < 2 {
		return labelStyled
	}
	left := rem / 2
	right := rem - left
	return lineStyle.Render(strings.Repeat(ch, left)) + labelStyled + lineStyle.Render(strings.Repeat(ch, right))
}

func renderScrollView(node *fyrebridge.SubtreeNode, ctx *RenderContext, maxWidth int) string {
	style, hints := resolveNodeStyle(node, lipgloss.NewStyle(), ctx)
	blockW, innerW := computeContainerWidths(style, hints, maxWidth, hints.HasBorder)
	content := renderVerticalChildren(node.Children, ctx, innerW, 0, lipgloss.Left)

	maxH := hints.Height
	if hAttr, ok := node.Attr("height"); ok {
		if n, err := strconv.Atoi(strings.TrimSpace(hAttr)); err == nil && n > 0 {
			maxH = n
		}
	}
	if maxH > 0 {
		lines := strings.Split(content, "\n")
		if len(lines) > maxH {
			visible := lines[:maxH-1]
			more := fmt.Sprintf("… %d more lines", len(lines)-(maxH-1))
			visible = append(visible, ctx.palette.applyFg(lipgloss.NewStyle().Faint(true), ctx.palette.fgMuted).Render(more))
			content = strings.Join(visible, "\n")
		}
	}
	if hasBoxVisuals(style, hints) {
		if hints.Width > 0 || hints.HasBorder {
			style = style.Width(blockW)
		}
		return style.Render(content)
	}
	return content
}

// MARK: - Typography

func renderText(node *fyrebridge.SubtreeNode, ctx *RenderContext, maxWidth int) string {
	pal := ctx.palette
	base := lipgloss.NewStyle()

	switch strings.ToLower(attrOr(node, "variant", "")) {
	case "title":
		base = pal.applyFg(base.Bold(true), pal.accent)
	case "subtitle", "heading":
		base = pal.applyFg(base.Bold(true), pal.fg)
	case "caption", "muted":
		base = pal.applyFg(base.Faint(true), pal.fgMuted)
	case "success":
		base = pal.applyFg(base.Bold(true), pal.success)
	case "warning":
		base = pal.applyFg(base.Bold(true), pal.warning)
	case "error", "danger":
		base = pal.applyFg(base.Bold(true), pal.danger)
	case "info":
		base = pal.applyFg(base, pal.info)
	case "code":
		base = pal.applyBg(pal.applyFg(base.Padding(0, 1), pal.codeFg), pal.codeBg)
	default:
		base = pal.applyFg(base, pal.fg)
	}

	if isTruthyExplicit(node, "bold") {
		base = base.Bold(true)
	}
	if isTruthyExplicit(node, "italic") {
		base = base.Italic(true)
	}
	if isTruthyExplicit(node, "underline") {
		base = base.Underline(true)
	}
	if isTruthyExplicit(node, "faint") || isTruthyExplicit(node, "muted") {
		base = base.Faint(true)
	}
	if cStr := attrOr(node, "color", attrOr(node, "fg", "")); cStr != "" {
		if c, ok := parseColorValue(cStr); ok {
			base = pal.applyFg(base, c)
		}
	}

	style, hints := resolveNodeStyle(node, base, ctx)

	// VML §5 lifecycle context substitution (`<Text context="errorMessage|statusCode|failedURL|tier"/>`).
	var raw string
	hasInlineChildren := hasRichInlineChildren(node)
	if ctxKey := attrOr(node, "context", ""); ctxKey != "" {
		if val, ok := ctx.LifecycleContext[ctxKey]; ok && val != "" {
			raw = val
		} else {
			raw = normalizeInlineWhitespace(node.TextContent())
		}
	} else if !hasInlineChildren {
		raw = normalizeInlineWhitespace(node.TextContent())
	}

	// Built-in formatters (`format="currency|percent|number"`, `currency="USD"`).
	if fmtKind := strings.ToLower(attrOr(node, "format", "")); fmtKind != "" {
		valStr := attrOr(node, "value", raw)
		raw = applyValueFormatter(valStr, fmtKind, attrOr(node, "currency", "USD"), attrOr(node, "decimals", ""))
	}

	if hasInlineChildren && raw == "" {
		raw = renderInlineChildren(node, ctx, style)
		// Wrap rich inline line cleanly if needed.
		if hints.Width > 0 || hints.HasBorder {
			blockW, _ := computeContainerWidths(style, hints, maxWidth, false)
			return style.Width(blockW).Render(raw)
		}
		return lipgloss.NewStyle().Width(maxWidth).Render(raw)
	}

	blockW, innerW := computeContainerWidths(style, hints, maxWidth, false)
	if hints.Width > 0 || hints.HasBorder || lipgloss.Width(raw) > innerW {
		if hints.Width > 0 {
			style = style.Width(blockW)
		} else {
			style = style.Width(minInt(maxWidth, blockW))
		}
	}
	return style.Render(raw)
}

func renderParagraph(node *fyrebridge.SubtreeNode, ctx *RenderContext, maxWidth int) string {
	txt := renderText(node, ctx, maxWidth)
	return txt
}

func hasRichInlineChildren(node *fyrebridge.SubtreeNode) bool {
	for _, ch := range node.Children {
		if ch != nil && ch.Kind == fyrebridge.NodeKindElement {
			return true
		}
	}
	return false
}

func renderInlineChildren(node *fyrebridge.SubtreeNode, ctx *RenderContext, parentStyle lipgloss.Style) string {
	var sb strings.Builder
	for _, ch := range node.Children {
		if ch == nil {
			continue
		}
		switch ch.Kind {
		case fyrebridge.NodeKindText:
			t := collapseSpacesKeepEdges(ch.Text)
			if t != "" {
				sb.WriteString(parentStyle.Render(t))
			}
		case fyrebridge.NodeKindElement:
			switch ch.Tag {
			case "Span":
				sb.WriteString(renderInlineSpan(ch, ctx))
			case "Badge", "Tag":
				sb.WriteString(renderBadge(ch, ctx))
			case "Code":
				sb.WriteString(renderInlineCode(ch, ctx))
			case "Link":
				sb.WriteString(renderLink(ch, ctx, ctx.Width))
			default:
				sb.WriteString(RenderNode(ch, ctx, ctx.Width))
			}
		}
	}
	return sb.String()
}

func renderInlineSpan(node *fyrebridge.SubtreeNode, ctx *RenderContext) string {
	pal := ctx.palette
	base := lipgloss.NewStyle()
	if isTruthyExplicit(node, "bold") {
		base = base.Bold(true)
	}
	if isTruthyExplicit(node, "italic") {
		base = base.Italic(true)
	}
	if isTruthyExplicit(node, "underline") {
		base = base.Underline(true)
	}
	if isTruthyExplicit(node, "strikethrough") {
		base = base.Strikethrough(true)
	}
	if isTruthyExplicit(node, "faint") {
		base = base.Faint(true)
	}
	if cStr := attrOr(node, "color", attrOr(node, "fg", "")); cStr != "" {
		if c, ok := parseColorValue(cStr); ok {
			base = pal.applyFg(base, c)
		}
	}
	if bgStr := attrOr(node, "bg", ""); bgStr != "" {
		if c, ok := parseColorValue(bgStr); ok {
			base = pal.applyBg(base, c)
		}
	}
	style, _ := resolveNodeStyle(node, base, ctx)
	if ctxKey := attrOr(node, "context", ""); ctxKey != "" {
		if val, ok := ctx.LifecycleContext[ctxKey]; ok && val != "" {
			return style.Render(val)
		}
	}
	if hasRichInlineChildren(node) {
		return renderInlineChildren(node, ctx, style)
	}
	txt := collapseSpacesKeepEdges(node.TextContent())
	if fmtKind := strings.ToLower(attrOr(node, "format", "")); fmtKind != "" {
		txt = applyValueFormatter(attrOr(node, "value", txt), fmtKind, attrOr(node, "currency", "USD"), attrOr(node, "decimals", ""))
	}
	return style.Render(txt)
}

func renderBadge(node *fyrebridge.SubtreeNode, ctx *RenderContext) string {
	pal := ctx.palette
	fg := pal.accentFg
	bg := pal.accent

	switch strings.ToLower(attrOr(node, "variant", "accent")) {
	case "success", "ok":
		fg = lipgloss.Color("#042F2E")
		bg = pal.success
	case "warning", "warn":
		fg = lipgloss.Color("#451A03")
		bg = pal.warning
	case "danger", "error":
		fg = lipgloss.Color("#FFFFFF")
		bg = pal.danger
	case "info":
		fg = lipgloss.Color("#082F49")
		bg = pal.info
	case "neutral", "muted", "secondary":
		fg = pal.fg
		bg = pal.secondary
	}

	base := lipgloss.NewStyle().Bold(true).Padding(0, 1)
	if pal.mono {
		base = base.Reverse(true)
	} else {
		base = pal.applyBg(pal.applyFg(base, fg), bg)
	}
	style, _ := resolveNodeStyle(node, base, ctx)
	label := strings.TrimSpace(node.TextContent())
	if label == "" {
		label = attrOr(node, "label", "")
	}
	return style.Render(label)
}

func renderInlineCode(node *fyrebridge.SubtreeNode, ctx *RenderContext) string {
	pal := ctx.palette
	base := lipgloss.NewStyle().Padding(0, 1)
	if pal.mono {
		base = base.Bold(true)
	} else {
		base = pal.applyBg(pal.applyFg(base, pal.codeFg), pal.codeBg)
	}
	style, _ := resolveNodeStyle(node, base, ctx)
	return style.Render(strings.TrimSpace(node.TextContent()))
}

func renderCode(node *fyrebridge.SubtreeNode, ctx *RenderContext, maxWidth int) string {
	raw := strings.Trim(node.TextContent(), "\n")
	if !isTruthyExplicit(node, "block") && !strings.Contains(raw, "\n") {
		return renderInlineCode(node, ctx)
	}
	pal := ctx.palette
	base := lipgloss.NewStyle().Border(pal.roundedBorder()).Padding(0, 1)
	base = pal.applyBorderFg(pal.applyFg(base, pal.codeFg), pal.border)
	style, hints := resolveNodeStyle(node, base, ctx)
	blockW, _ := computeContainerWidths(style, hints, maxWidth, true)
	return style.Width(blockW).Render(raw)
}

func renderMarkdown(node *fyrebridge.SubtreeNode, ctx *RenderContext, maxWidth int) string {
	pal := ctx.palette
	raw := node.TextContent()
	lines := strings.Split(strings.TrimSpace(raw), "\n")
	out := make([]string, 0, len(lines))

	h1Style := pal.applyFg(lipgloss.NewStyle().Bold(true).Underline(true), pal.accent)
	h2Style := pal.applyFg(lipgloss.NewStyle().Bold(true), pal.info)
	h3Style := pal.applyFg(lipgloss.NewStyle().Bold(true), pal.fg)
	quoteStyle := pal.applyFg(lipgloss.NewStyle().Italic(true).Border(lipgloss.NormalBorder(), false, false, false, true).PaddingLeft(1), pal.fgMuted)
	quoteStyle = pal.applyBorderFg(quoteStyle, pal.accent)
	bulletMark := "• "
	if !pal.unicode {
		bulletMark = "* "
	}

	for _, line := range lines {
		t := strings.TrimSpace(line)
		switch {
		case t == "":
			out = append(out, "")
		case t == "---" || t == "***":
			ch := "─"
			if !pal.unicode {
				ch = "-"
			}
			out = append(out, pal.applyFg(lipgloss.NewStyle(), pal.border).Render(strings.Repeat(ch, maxWidth)))
		case strings.HasPrefix(t, "### "):
			out = append(out, h3Style.Width(maxWidth).Render(strings.TrimPrefix(t, "### ")))
		case strings.HasPrefix(t, "## "):
			out = append(out, h2Style.Width(maxWidth).Render(strings.TrimPrefix(t, "## ")))
		case strings.HasPrefix(t, "# "):
			out = append(out, h1Style.Width(maxWidth).Render(strings.TrimPrefix(t, "# ")))
		case strings.HasPrefix(t, "> "):
			q := renderInlineMarkdown(strings.TrimPrefix(t, "> "), pal)
			out = append(out, quoteStyle.Width(maxWidth).Render(q))
		case strings.HasPrefix(t, "- ") || strings.HasPrefix(t, "* "):
			body := renderInlineMarkdown(strings.TrimSpace(t[2:]), pal)
			bullet := pal.applyFg(lipgloss.NewStyle().Bold(true), pal.accent).Render(bulletMark)
			out = append(out, lipgloss.NewStyle().Width(maxWidth).Render("  "+bullet+body))
		default:
			out = append(out, lipgloss.NewStyle().Width(maxWidth).Render(renderInlineMarkdown(t, pal)))
		}
	}

	style, hints := resolveNodeStyle(node, lipgloss.NewStyle(), ctx)
	joined := strings.Join(out, "\n")
	if hasBoxVisuals(style, hints) {
		blockW, _ := computeContainerWidths(style, hints, maxWidth, hints.HasBorder)
		return style.Width(blockW).Render(joined)
	}
	return joined
}

func renderInlineMarkdown(s string, pal themePalette) string {
	boldStyle := pal.applyFg(lipgloss.NewStyle().Bold(true), pal.fg)
	italicStyle := pal.applyFg(lipgloss.NewStyle().Italic(true), pal.fgMuted)
	codeStyle := pal.applyBg(pal.applyFg(lipgloss.NewStyle().Padding(0, 1), pal.codeFg), pal.codeBg)
	if pal.mono {
		codeStyle = lipgloss.NewStyle().Bold(true)
	}
	normalStyle := pal.applyFg(lipgloss.NewStyle(), pal.fg)

	var sb strings.Builder
	i := 0
	for i < len(s) {
		if strings.HasPrefix(s[i:], "**") {
			if end := strings.Index(s[i+2:], "**"); end >= 0 {
				sb.WriteString(boldStyle.Render(s[i+2 : i+2+end]))
				i += end + 4
				continue
			}
		}
		if s[i] == '`' {
			if end := strings.IndexByte(s[i+1:], '`'); end >= 0 {
				sb.WriteString(codeStyle.Render(s[i+1 : i+1+end]))
				i += end + 2
				continue
			}
		}
		if s[i] == '*' && (i+1 < len(s) && s[i+1] != '*') {
			if end := strings.IndexByte(s[i+1:], '*'); end > 0 {
				sb.WriteString(italicStyle.Render(s[i+1 : i+1+end]))
				i += end + 2
				continue
			}
		}
		// Consume normal chunk up to next special char.
		start := i
		i++
		for i < len(s) && s[i] != '*' && s[i] != '`' {
			i++
		}
		sb.WriteString(normalStyle.Render(s[start:i]))
	}
	return sb.String()
}

func applyValueFormatter(raw, fmtKind, currency, decStr string) string {
	val, err := strconv.ParseFloat(strings.TrimSpace(raw), 64)
	if err != nil {
		return raw
	}
	switch fmtKind {
	case "currency":
		decimals := 2
		if d, err := strconv.Atoi(decStr); err == nil && d >= 0 && d <= 6 {
			decimals = d
		}
		sym := "$"
		switch strings.ToUpper(strings.TrimSpace(currency)) {
		case "EUR":
			sym = "€"
		case "GBP":
			sym = "£"
		case "JPY":
			sym = "¥"
			if decStr == "" {
				decimals = 0
			}
		}
		neg := val < 0
		formatted := formatWithCommas(math.Abs(val), decimals)
		if neg {
			return "-" + sym + formatted
		}
		return sym + formatted

	case "percent":
		decimals := 1
		if d, err := strconv.Atoi(decStr); err == nil && d >= 0 && d <= 4 {
			decimals = d
		}
		pct := val
		if math.Abs(val) <= 1.0 && !strings.Contains(raw, "%") {
			pct = val * 100.0
		}
		return fmt.Sprintf("%.*f%%", decimals, pct)

	case "number":
		decimals := 0
		if d, err := strconv.Atoi(decStr); err == nil && d >= 0 && d <= 6 {
			decimals = d
		} else if math.Floor(val) != val {
			decimals = 2
		}
		neg := val < 0
		formatted := formatWithCommas(math.Abs(val), decimals)
		if neg {
			return "-" + formatted
		}
		return formatted
	}
	return raw
}

func formatWithCommas(absVal float64, decimals int) string {
	raw := fmt.Sprintf("%.*f", decimals, absVal)
	parts := strings.SplitN(raw, ".", 2)
	intPart := parts[0]
	var sb strings.Builder
	rem := len(intPart) % 3
	if rem > 0 {
		sb.WriteString(intPart[:rem])
		if len(intPart) > rem {
			sb.WriteByte(',')
		}
	}
	for i := rem; i < len(intPart); i += 3 {
		if i > rem {
			sb.WriteByte(',')
		}
		sb.WriteString(intPart[i : i+3])
	}
	if len(parts) == 2 {
		sb.WriteByte('.')
		sb.WriteString(parts[1])
	}
	return sb.String()
}

// MARK: - Interactive Controls

func renderButton(node *fyrebridge.SubtreeNode, ctx *RenderContext, maxWidth int) string {
	registerFocusable(node, ctx)

	pal := ctx.palette
	focused := isFocused(node, ctx)
	disabled := node.InteractionStates.Has(fyrebridge.InteractionDisabled)
	variant := strings.ToLower(attrOr(node, "variant", "secondary"))

	label := strings.TrimSpace(node.TextContent())
	if label == "" {
		label = attrOr(node, "label", "Button")
	}

	prefix := "  "
	if focused {
		if pal.unicode {
			prefix = "▸ "
		} else {
			prefix = "> "
		}
	}

	base := lipgloss.NewStyle().Padding(0, 1).Bold(true)
	if disabled {
		base = pal.applyFg(base.Faint(true), pal.fgSubtle)
		if !pal.mono {
			base = pal.applyBg(base, pal.surfaceAlt)
		}
	} else if pal.mono {
		if focused {
			base = base.Reverse(true).Underline(true)
		} else if variant == "primary" || variant == "danger" {
			base = base.Reverse(true)
		} else if variant == "outlined" {
			label = "[ " + label + " ]"
		}
	} else {
		switch variant {
		case "primary":
			base = pal.applyBg(pal.applyFg(base, pal.accentFg), pal.accent)
		case "danger":
			base = pal.applyBg(pal.applyFg(base, lipgloss.Color("#FFFFFF")), pal.danger)
		case "tonal":
			base = pal.applyBg(pal.applyFg(base, pal.info), pal.surfaceAlt)
		case "outlined":
			base = pal.applyFg(base, pal.fg)
			label = "[ " + label + " ]"
		case "ghost":
			base = pal.applyFg(base, pal.fgMuted)
		default: // secondary
			base = pal.applyBg(pal.applyFg(base, pal.fg), pal.secondary)
		}
		if focused {
			base = pal.applyBg(pal.applyFg(base.Underline(true), lipgloss.Color("#0B1120")), pal.borderFocus)
		}
	}

	style, _ := resolveNodeStyle(node, base, ctx)
	display := prefix + label
	if variant == "ghost" && !focused {
		display = "  " + label
	} else if pal.mono && !focused && variant != "primary" && variant != "danger" && variant != "outlined" {
		display = "[" + label + "]"
	}
	return style.MaxWidth(maxWidth).Render(display)
}

func renderTextInput(node *fyrebridge.SubtreeNode, ctx *RenderContext, maxWidth int) string {
	registerFocusable(node, ctx)

	pal := ctx.palette
	focused := isFocused(node, ctx)
	disabled := node.InteractionStates.Has(fyrebridge.InteractionDisabled)
	label := attrOr(node, "label", "")
	placeholder := attrOr(node, "placeholder", "Type here...")
	isPassword := isTruthyExplicit(node, "password") || strings.EqualFold(attrOr(node, "type", ""), "password")

	val := ""
	if node.ControlState != nil && node.ControlState.Kind == fyrebridge.ControlStateText {
		val = node.ControlState.Text
	} else if v, ok := node.Attr("value"); ok {
		val = v
	}

	displayVal := val
	if isPassword && len(val) > 0 {
		mask := "•"
		if !pal.unicode {
			mask = "*"
		}
		displayVal = strings.Repeat(mask, len([]rune(val)))
	}

	cursor := ""
	if focused && !disabled {
		if pal.unicode {
			cursor = "█"
		} else {
			cursor = "_"
		}
	}

	var inner string
	if displayVal == "" {
		phStyle := pal.applyFg(lipgloss.NewStyle().Faint(true), pal.fgSubtle)
		if focused {
			curStyle := pal.applyFg(lipgloss.NewStyle().Bold(true), pal.borderFocus)
			inner = curStyle.Render(cursor) + phStyle.Render(placeholder)
		} else {
			inner = phStyle.Render(placeholder)
		}
	} else {
		valStyle := pal.applyFg(lipgloss.NewStyle(), pal.fg)
		if disabled {
			valStyle = valStyle.Faint(true)
		}
		curStyle := pal.applyFg(lipgloss.NewStyle().Bold(true), pal.borderFocus)
		inner = valStyle.Render(displayVal) + curStyle.Render(cursor)
	}

	inputW := minInt(maxWidth, 44)
	if wAttr, ok := node.Attr("width"); ok {
		if n, err := strconv.Atoi(strings.TrimSpace(wAttr)); err == nil && n >= 12 {
			inputW = minInt(maxWidth, n)
		}
	}

	borderColor := pal.border
	if focused {
		borderColor = pal.borderFocus
	}
	boxBase := lipgloss.NewStyle().Border(pal.roundedBorder()).Padding(0, 1).Width(inputW)
	boxBase = pal.applyBorderFg(boxBase, borderColor)
	style, hints := resolveNodeStyle(node, boxBase, ctx)
	if hints.Width > 0 {
		style = style.Width(minInt(maxWidth, hints.Width))
	}

	field := style.Render(inner)
	if label == "" {
		return field
	}
	lblPrefix := ""
	if focused {
		if pal.unicode {
			lblPrefix = "▸ "
		} else {
			lblPrefix = "> "
		}
	}
	lblStyle := pal.applyFg(lipgloss.NewStyle().Bold(focused), pal.fgMuted)
	if focused {
		lblStyle = pal.applyFg(lblStyle, pal.borderFocus)
	}
	return lipgloss.JoinVertical(lipgloss.Left, lblStyle.Render(lblPrefix+label), field)
}

func renderToggle(node *fyrebridge.SubtreeNode, ctx *RenderContext, maxWidth int) string {
	registerFocusable(node, ctx)

	pal := ctx.palette
	focused := isFocused(node, ctx)
	disabled := node.InteractionStates.Has(fyrebridge.InteractionDisabled)

	checked := false
	if node.ControlState != nil && node.ControlState.Kind == fyrebridge.ControlStateBool {
		checked = node.ControlState.Bool
	} else if v, ok := node.Attr("checked"); ok {
		checked = isTruthyAttr(v)
	} else if v, ok := node.Attr("isOn"); ok {
		checked = isTruthyAttr(v)
	}

	label := strings.TrimSpace(node.TextContent())
	if label == "" {
		label = attrOr(node, "label", node.Tag)
	}

	var glyph string
	if node.Tag == "Toggle" {
		if pal.unicode {
			if checked {
				glyph = pal.applyFg(lipgloss.NewStyle().Bold(true), pal.success).Render("● ON ")
			} else {
				glyph = pal.applyFg(lipgloss.NewStyle().Faint(true), pal.fgMuted).Render("○ OFF")
			}
		} else {
			if checked {
				glyph = "[ON ]"
			} else {
				glyph = "[OFF]"
			}
		}
	} else {
		if pal.unicode {
			if checked {
				glyph = pal.applyFg(lipgloss.NewStyle().Bold(true), pal.success).Render("[✓]")
			} else {
				glyph = pal.applyFg(lipgloss.NewStyle(), pal.fgMuted).Render("[ ]")
			}
		} else {
			if checked {
				glyph = "[x]"
			} else {
				glyph = "[ ]"
			}
		}
	}

	cursor := "  "
	if focused {
		if pal.unicode {
			cursor = pal.applyFg(lipgloss.NewStyle().Bold(true), pal.borderFocus).Render("▸ ")
		} else {
			cursor = "> "
		}
	}

	txtStyle := pal.applyFg(lipgloss.NewStyle(), pal.fg)
	if focused {
		txtStyle = pal.applyFg(txtStyle.Bold(true).Underline(true), pal.borderFocus)
	}
	if disabled {
		txtStyle = txtStyle.Faint(true)
	}
	style, _ := resolveNodeStyle(node, txtStyle, ctx)
	return lipgloss.NewStyle().MaxWidth(maxWidth).Render(cursor + glyph + " " + style.Render(label))
}

func renderRadioGroup(node *fyrebridge.SubtreeNode, ctx *RenderContext, maxWidth int) string {
	pal := ctx.palette
	selectedVal := ""
	if node.ControlState != nil && len(node.ControlState.Selection) > 0 {
		selectedVal = node.ControlState.Selection[0]
	} else {
		selectedVal = attrOr(node, "value", attrOr(node, "selected", ""))
	}

	var parts []string
	if lbl := attrOr(node, "label", ""); lbl != "" {
		parts = append(parts, pal.applyFg(lipgloss.NewStyle().Bold(true), pal.fgMuted).Render(lbl))
	}
	for _, ch := range node.Children {
		if ch == nil || ch.Kind != fyrebridge.NodeKindElement {
			continue
		}
		if ch.Tag == "RadioItem" {
			itemVal := attrOr(ch, "value", strings.TrimSpace(ch.TextContent()))
			isSel := itemVal != "" && itemVal == selectedVal
			if !isSel && selectedVal == "" {
				if v, ok := ch.Attr("selected"); ok && isTruthyAttr(v) {
					isSel = true
				}
			}
			parts = append(parts, renderRadioItem(ch, ctx, maxWidth, isSel))
		} else {
			parts = append(parts, RenderNode(ch, ctx, maxWidth))
		}
	}
	style, hints := resolveNodeStyle(node, lipgloss.NewStyle(), ctx)
	out := lipgloss.JoinVertical(lipgloss.Left, parts...)
	if hasBoxVisuals(style, hints) {
		blockW, _ := computeContainerWidths(style, hints, maxWidth, hints.HasBorder)
		return style.Width(blockW).Render(out)
	}
	return out
}

func renderRadioItem(node *fyrebridge.SubtreeNode, ctx *RenderContext, maxWidth int, selected bool) string {
	registerFocusable(node, ctx)
	pal := ctx.palette
	focused := isFocused(node, ctx)
	if v, ok := node.Attr("selected"); ok && isTruthyAttr(v) {
		selected = true
	}

	dot := "( )"
	if pal.unicode {
		if selected {
			dot = pal.applyFg(lipgloss.NewStyle().Bold(true), pal.accent).Render("(●)")
		} else {
			dot = pal.applyFg(lipgloss.NewStyle(), pal.fgMuted).Render("(○)")
		}
	} else if selected {
		dot = "(*)"
	}

	cursor := "  "
	if focused {
		if pal.unicode {
			cursor = pal.applyFg(lipgloss.NewStyle().Bold(true), pal.borderFocus).Render("▸ ")
		} else {
			cursor = "> "
		}
	}

	label := strings.TrimSpace(node.TextContent())
	if label == "" {
		label = attrOr(node, "label", attrOr(node, "value", "Option"))
	}
	txtStyle := pal.applyFg(lipgloss.NewStyle().Bold(selected || focused), pal.fg)
	if focused {
		txtStyle = pal.applyFg(txtStyle.Underline(true), pal.borderFocus)
	}
	return lipgloss.NewStyle().MaxWidth(maxWidth).Render(cursor + dot + " " + txtStyle.Render(label))
}

func renderSlider(node *fyrebridge.SubtreeNode, ctx *RenderContext, maxWidth int) string {
	registerFocusable(node, ctx)
	pal := ctx.palette
	focused := isFocused(node, ctx)

	val, minV, maxV := extractNumericRange(node)
	ratio := 0.0
	if maxV > minV {
		ratio = (val - minV) / (maxV - minV)
	}
	ratio = clampFloat(ratio, 0, 1)

	label := attrOr(node, "label", "")
	readout := fmt.Sprintf(" %.0f/%.0f", val, maxV)
	hint := ""
	if focused {
		hint = " (←/→)"
	}
	trackW := minInt(28, maxInt(10, maxWidth-len(label)-len(readout)-len(hint)-6))
	knobPos := int(math.Round(ratio * float64(trackW-1)))

	fillCh, emptyCh, knobCh := "━", "─", "●"
	if !pal.unicode {
		fillCh, emptyCh, knobCh = "=", "-", "O"
	}
	filled := pal.applyFg(lipgloss.NewStyle().Bold(true), pal.accent).Render(strings.Repeat(fillCh, knobPos))
	knob := pal.applyFg(lipgloss.NewStyle().Bold(true), pal.borderFocus).Render(knobCh)
	empty := pal.applyFg(lipgloss.NewStyle(), pal.border).Render(strings.Repeat(emptyCh, maxInt(0, trackW-1-knobPos)))

	cursor := "  "
	if focused {
		if pal.unicode {
			cursor = pal.applyFg(lipgloss.NewStyle().Bold(true), pal.borderFocus).Render("▸ ")
		} else {
			cursor = "> "
		}
	}
	lblStr := ""
	if label != "" {
		lblStr = pal.applyFg(lipgloss.NewStyle().Bold(focused), pal.fg).Render(label) + " "
	}
	valStr := pal.applyFg(lipgloss.NewStyle().Bold(true), pal.info).Render(readout)
	hintStr := pal.applyFg(lipgloss.NewStyle().Faint(true), pal.fgMuted).Render(hint)

	return lipgloss.NewStyle().MaxWidth(maxWidth).Render(cursor + lblStr + filled + knob + empty + valStr + hintStr)
}

func renderStepper(node *fyrebridge.SubtreeNode, ctx *RenderContext, maxWidth int) string {
	registerFocusable(node, ctx)
	pal := ctx.palette
	focused := isFocused(node, ctx)
	val, _, _ := extractNumericRange(node)

	label := attrOr(node, "label", "")
	unit := attrOr(node, "unit", "")
	cursor := "  "
	if focused {
		if pal.unicode {
			cursor = pal.applyFg(lipgloss.NewStyle().Bold(true), pal.borderFocus).Render("▸ ")
		} else {
			cursor = "> "
		}
	}

	minus := "[ - ]"
	plus := "[ + ]"
	if pal.unicode {
		minus = "[ − ]"
	}
	btnStyle := pal.applyBg(pal.applyFg(lipgloss.NewStyle().Bold(true), pal.fg), pal.secondary)
	if focused {
		btnStyle = pal.applyBg(pal.applyFg(lipgloss.NewStyle().Bold(true), lipgloss.Color("#0B1120")), pal.borderFocus)
	}
	valText := fmt.Sprintf(" %g%s ", val, unit)
	valStyle := pal.applyFg(lipgloss.NewStyle().Bold(true), pal.accent)

	lblPart := ""
	if label != "" {
		lblPart = pal.applyFg(lipgloss.NewStyle().Bold(focused), pal.fg).Render(label+": ")
	}
	hint := ""
	if focused {
		hint = pal.applyFg(lipgloss.NewStyle().Faint(true), pal.fgMuted).Render(" (←/→ or Enter)")
	}
	return lipgloss.NewStyle().MaxWidth(maxWidth).Render(cursor + lblPart + btnStyle.Render(minus) + valStyle.Render(valText) + btnStyle.Render(plus) + hint)
}

func renderTabs(node *fyrebridge.SubtreeNode, ctx *RenderContext, maxWidth int) string {
	pal := ctx.palette
	tabs := elementChildrenByTag(node, "Tab")
	if len(tabs) == 0 {
		return ""
	}

	activeVal := ""
	if node.ControlState != nil && len(node.ControlState.Selection) > 0 {
		activeVal = node.ControlState.Selection[0]
	} else {
		activeVal = attrOr(node, "selected", attrOr(node, "value", ""))
	}

	activeIdx := 0
	for i, tab := range tabs {
		v := attrOr(tab, "value", attrOr(tab, "id", attrOr(tab, "label", "")))
		if activeVal != "" && v == activeVal {
			activeIdx = i
			break
		}
		if activeVal == "" {
			if sel, ok := tab.Attr("selected"); ok && isTruthyAttr(sel) {
				activeIdx = i
				break
			}
		}
	}

	headers := make([]string, 0, len(tabs))
	for i, tab := range tabs {
		registerFocusable(tab, ctx)
		lbl := attrOr(tab, "label", attrOr(tab, "title", fmt.Sprintf("Tab %d", i+1)))
		isAct := i == activeIdx
		isFoc := isFocused(tab, ctx)

		s := lipgloss.NewStyle().Padding(0, 1)
		if isAct {
			s = pal.applyBg(pal.applyFg(s.Bold(true), pal.accentFg), pal.accent)
			if pal.mono {
				s = s.Reverse(true)
			}
		} else {
			s = pal.applyBg(pal.applyFg(s, pal.fgMuted), pal.surfaceAlt)
		}
		if isFoc {
			s = s.Underline(true)
			if !pal.mono {
				s = pal.applyBg(pal.applyFg(s.Bold(true), lipgloss.Color("#0B1120")), pal.borderFocus)
			}
		}
		prefix := ""
		if isFoc {
			if pal.unicode {
				prefix = "▸ "
			} else {
				prefix = "> "
			}
		}
		headers = append(headers, s.Render(prefix+lbl))
	}

	bar := wrapHorizontalItems(headers, maxWidth, 1, lipgloss.Top)
	ruleCh := "─"
	if !pal.unicode {
		ruleCh = "-"
	}
	rule := pal.applyFg(lipgloss.NewStyle(), pal.border).Render(strings.Repeat(ruleCh, maxWidth))

	activePanel := renderVStack(tabs[activeIdx], ctx, maxWidth, 0)
	parts := []string{bar, rule}
	if activePanel != "" {
		parts = append(parts, activePanel)
	}
	return lipgloss.JoinVertical(lipgloss.Left, parts...)
}

func renderLink(node *fyrebridge.SubtreeNode, ctx *RenderContext, maxWidth int) string {
	registerFocusable(node, ctx)
	pal := ctx.palette
	focused := isFocused(node, ctx)

	label := strings.TrimSpace(node.TextContent())
	if label == "" {
		label = attrOr(node, "href", "Link")
	}
	arrow := "↗ "
	if !pal.unicode {
		arrow = "-> "
	}
	s := pal.applyFg(lipgloss.NewStyle().Underline(true), pal.info)
	if focused {
		s = pal.applyBg(pal.applyFg(s.Bold(true), lipgloss.Color("#0B1120")), pal.borderFocus)
		if pal.mono {
			s = s.Reverse(true)
		}
	}
	style, _ := resolveNodeStyle(node, s, ctx)
	return style.MaxWidth(maxWidth).Render(arrow + label)
}

// MARK: - Data & Motion Widgets

func renderList(node *fyrebridge.SubtreeNode, ctx *RenderContext, maxWidth int) string {
	pal := ctx.palette
	items := elementChildrenByTag(node, "ListItem")
	if len(items) == 0 {
		return pal.applyFg(lipgloss.NewStyle().Faint(true), pal.fgMuted).Render("(empty list)")
	}

	selectedVal := ""
	if node.ControlState != nil && len(node.ControlState.Selection) > 0 {
		selectedVal = node.ControlState.Selection[0]
	}
	selectedIdx := -1
	if idx, ok := ctx.SelectedRows[node.ID]; ok && idx >= 0 && idx < len(items) {
		selectedIdx = idx
	} else if selectedVal != "" {
		for i, item := range items {
			if attrOr(item, "value", strings.TrimSpace(item.TextContent())) == selectedVal {
				selectedIdx = i
				break
			}
		}
	}

	base := lipgloss.NewStyle().Border(pal.roundedBorder()).Padding(0, 1)
	base = pal.applyBorderFg(base, pal.border)
	style, hints := resolveNodeStyle(node, base, ctx)
	blockW, innerW := computeContainerWidths(style, hints, maxWidth, true)

	rows := make([]string, 0, len(items))
	for i, item := range items {
		isSel := i == selectedIdx
		if !isSel && selectedIdx < 0 {
			if selAttr, ok := item.Attr("selected"); ok && isTruthyAttr(selAttr) {
				isSel = true
			}
		}
		rows = append(rows, renderListItem(item, ctx, innerW, isSel))
	}
	content := lipgloss.JoinVertical(lipgloss.Left, rows...)
	return style.Width(blockW).Render(content)
}

func renderListItem(node *fyrebridge.SubtreeNode, ctx *RenderContext, maxWidth int, selected bool) string {
	registerFocusable(node, ctx)
	pal := ctx.palette
	focused := isFocused(node, ctx)

	primary := strings.TrimSpace(node.TextContent())
	if primary == "" {
		primary = attrOr(node, "title", attrOr(node, "label", "Item"))
	}
	subtitle := attrOr(node, "subtitle", "")
	meta := attrOr(node, "meta", attrOr(node, "badge", ""))

	marker := "  "
	if focused || selected {
		if pal.unicode {
			marker = "▸ "
		} else {
			marker = "> "
		}
	}

	rowStyle := pal.applyFg(lipgloss.NewStyle(), pal.fg)
	if focused {
		rowStyle = pal.applyBg(pal.applyFg(rowStyle.Bold(true), pal.borderFocus), pal.selectBg)
		if pal.mono {
			rowStyle = rowStyle.Reverse(true)
		}
	} else if selected {
		rowStyle = pal.applyFg(rowStyle.Bold(true), pal.accent)
	}
	rowStyle, _ = resolveNodeStyle(node, rowStyle, ctx)

	left := marker + primary
	if subtitle != "" {
		left += "  " + pal.applyFg(lipgloss.NewStyle().Faint(true), pal.fgMuted).Render(subtitle)
	}
	if meta != "" {
		metaStyled := pal.applyFg(lipgloss.NewStyle().Bold(true), pal.info).Render(meta)
		lw := lipgloss.Width(left)
		mw := lipgloss.Width(metaStyled)
		if lw+mw+2 <= maxWidth {
			left = left + strings.Repeat(" ", maxWidth-lw-mw) + metaStyled
		} else {
			left = left + " [" + meta + "]"
		}
	}
	return rowStyle.Width(maxWidth).Render(left)
}

func renderTable(node *fyrebridge.SubtreeNode, ctx *RenderContext, maxWidth int) string {
	registerFocusable(node, ctx)
	pal := ctx.palette
	focused := isFocused(node, ctx)

	var headers []string
	if hAttr := attrOr(node, "headers", ""); hAttr != "" {
		for _, h := range strings.Split(hAttr, ",") {
			headers = append(headers, strings.TrimSpace(h))
		}
	}

	var dataRows [][]string
	for _, ch := range node.Children {
		if ch == nil || ch.Kind != fyrebridge.NodeKindElement {
			continue
		}
		if ch.Tag == "Row" {
			cells := make([]string, 0, len(ch.Children))
			for _, cell := range ch.Children {
				if cell != nil && cell.Kind == fyrebridge.NodeKindElement && (cell.Tag == "Cell" || cell.Tag == "Header" || cell.Tag == "Text") {
					cells = append(cells, strings.TrimSpace(cell.TextContent()))
				}
			}
			if len(cells) == 0 {
				continue
			}
			if isTruthyExplicit(ch, "header") && len(headers) == 0 {
				headers = cells
			} else {
				dataRows = append(dataRows, cells)
			}
		}
	}

	selectedRow := -1
	if focused {
		selectedRow = ctx.SelectedRows[node.ID]
	}

	borderStyle := pal.applyFg(lipgloss.NewStyle(), pal.border)
	if focused {
		borderStyle = pal.applyFg(lipgloss.NewStyle(), pal.borderFocus)
	}

	t := table.New().
		Border(pal.roundedBorder()).
		BorderStyle(borderStyle).
		Width(maxWidth).
		Wrap(true).
		StyleFunc(func(row, col int) lipgloss.Style {
			s := lipgloss.NewStyle().Padding(0, 1)
			if row == table.HeaderRow {
				return pal.applyFg(s.Bold(true), pal.accent)
			}
			if row == selectedRow {
				if pal.mono {
					return s.Reverse(true).Bold(true)
				}
				return pal.applyBg(pal.applyFg(s.Bold(true), pal.fg), pal.selectBg)
			}
			if row%2 == 1 {
				return pal.applyFg(s, pal.fgMuted)
			}
			return pal.applyFg(s, pal.fg)
		})

	if len(headers) > 0 {
		t = t.Headers(headers...)
	}
	if len(dataRows) > 0 {
		t = t.Rows(dataRows...)
	}
	return t.Render()
}

func renderProgress(node *fyrebridge.SubtreeNode, ctx *RenderContext, maxWidth int) string {
	pal := ctx.palette
	val, minV, maxV := extractNumericRange(node)
	ratio := 0.0
	if maxV > minV {
		ratio = (val - minV) / (maxV - minV)
	}
	ratio = clampFloat(ratio, 0, 1)

	label := attrOr(node, "label", "")
	barW := maxWidth
	if label != "" {
		barW = maxWidth - lipgloss.Width(label) - 2
	}
	if barW < 14 {
		barW = maxInt(14, maxWidth)
	}
	barW = minInt(barW, 46)

	opts := []progress.Option{progress.WithWidth(barW)}
	if pal.mono || !pal.unicode {
		opts = append(opts, progress.WithFillCharacters('#', '-'))
	} else {
		opts = append(opts, progress.WithColors(pal.accent, pal.info))
	}
	bar := progress.New(opts...)
	if !pal.mono {
		bar.PercentageStyle = pal.applyFg(lipgloss.NewStyle().Bold(true), pal.fg)
	}
	renderedBar := bar.ViewAs(ratio)

	if label == "" {
		return renderedBar
	}
	lblStyle := pal.applyFg(lipgloss.NewStyle().Bold(true), pal.fg)
	if lipgloss.Width(label)+lipgloss.Width(renderedBar)+2 <= maxWidth {
		return lblStyle.Render(label) + "  " + renderedBar
	}
	return lipgloss.JoinVertical(lipgloss.Left, lblStyle.Render(label), renderedBar)
}

func renderSparkline(node *fyrebridge.SubtreeNode, ctx *RenderContext, maxWidth int) string {
	pal := ctx.palette
	rawVals := attrOr(node, "values", strings.TrimSpace(node.TextContent()))
	nums := parseFloatList(rawVals)
	if len(nums) == 0 {
		return pal.applyFg(lipgloss.NewStyle().Faint(true), pal.fgMuted).Render("(no data)")
	}

	minV, maxV := nums[0], nums[0]
	for _, v := range nums[1:] {
		if v < minV {
			minV = v
		}
		if v > maxV {
			maxV = v
		}
	}

	blocks := []rune("▁▂▃▄▅▆▇█")
	if !pal.unicode {
		blocks = []rune("._-=+*#%#")
	}

	var sb strings.Builder
	for _, v := range nums {
		idx := len(blocks) / 2
		if maxV > minV {
			norm := (v - minV) / (maxV - minV)
			idx = int(math.Round(norm * float64(len(blocks)-1)))
			if idx < 0 {
				idx = 0
			}
			if idx >= len(blocks) {
				idx = len(blocks) - 1
			}
		}
		sb.WriteRune(blocks[idx])
	}

	sparkStyle := pal.applyFg(lipgloss.NewStyle().Bold(true), pal.info)
	sparkStyle, _ = resolveNodeStyle(node, sparkStyle, ctx)
	spark := sparkStyle.Render(sb.String())

	label := attrOr(node, "label", "")
	stats := pal.applyFg(lipgloss.NewStyle().Faint(true), pal.fgMuted).Render(fmt.Sprintf(" min %.0f · max %.0f · last %.0f", minV, maxV, nums[len(nums)-1]))
	if label != "" {
		lbl := pal.applyFg(lipgloss.NewStyle().Bold(true), pal.fg).Render(label + ": ")
		if lipgloss.Width(lbl)+lipgloss.Width(spark)+lipgloss.Width(stats) <= maxWidth {
			return lbl + spark + stats
		}
		return lipgloss.JoinVertical(lipgloss.Left, lbl+spark, stats)
	}
	return lipgloss.NewStyle().MaxWidth(maxWidth).Render(spark + stats)
}

func renderBarChart(node *fyrebridge.SubtreeNode, ctx *RenderContext, maxWidth int) string {
	pal := ctx.palette
	type barEntry struct {
		label string
		val   float64
		color string
	}
	var entries []barEntry

	if raw := attrOr(node, "data", ""); raw != "" {
		for _, tok := range strings.Split(raw, ",") {
			kv := strings.SplitN(strings.TrimSpace(tok), ":", 2)
			if len(kv) != 2 {
				continue
			}
			if v, err := strconv.ParseFloat(strings.TrimSpace(kv[1]), 64); err == nil {
				entries = append(entries, barEntry{label: strings.TrimSpace(kv[0]), val: v})
			}
		}
	}
	for _, ch := range elementChildrenByTag(node, "Bar") {
		lbl := attrOr(ch, "label", strings.TrimSpace(ch.TextContent()))
		v, _ := strconv.ParseFloat(attrOr(ch, "value", "0"), 64)
		entries = append(entries, barEntry{label: lbl, val: v, color: attrOr(ch, "color", "")})
	}
	if len(entries) == 0 {
		return pal.applyFg(lipgloss.NewStyle().Faint(true), pal.fgMuted).Render("(empty chart)")
	}

	maxVal := 0.0
	maxLabel := 0
	for _, e := range entries {
		if e.val > maxVal {
			maxVal = e.val
		}
		if len(e.label) > maxLabel {
			maxLabel = len(e.label)
		}
	}
	if maxVal <= 0 {
		maxVal = 1
	}
	if maxLabel > 14 {
		maxLabel = 14
	}

	barMaxW := maxWidth - maxLabel - 10
	if barMaxW < 8 {
		barMaxW = 8
	}
	if barMaxW > 40 {
		barMaxW = 40
	}

	paletteCycle := []color.Color{pal.accent, pal.info, pal.success, pal.warning, pal.danger}
	fillCh := "█"
	halfCh := "▌"
	if !pal.unicode {
		fillCh = "#"
		halfCh = "="
	}

	rows := make([]string, 0, len(entries))
	for i, e := range entries {
		ratio := clampFloat(e.val/maxVal, 0, 1)
		exact := ratio * float64(barMaxW)
		full := int(math.Floor(exact))
		rem := exact - float64(full)
		barStr := strings.Repeat(fillCh, full)
		if rem >= 0.4 && full < barMaxW {
			barStr += halfCh
		}
		if barStr == "" && e.val > 0 {
			barStr = halfCh
		}

		c := paletteCycle[i%len(paletteCycle)]
		if e.color != "" {
			if parsed, ok := parseColorValue(e.color); ok {
				c = parsed
			}
		}
		lbl := fmt.Sprintf("%-*s", maxLabel, truncatePlain(e.label, maxLabel))
		lblRendered := pal.applyFg(lipgloss.NewStyle(), pal.fgMuted).Render(lbl)
		barRendered := pal.applyFg(lipgloss.NewStyle(), c).Render(barStr)
		valRendered := pal.applyFg(lipgloss.NewStyle().Bold(true), pal.fg).Render(fmt.Sprintf(" %g", e.val))
		rows = append(rows, lblRendered+" "+barRendered+valRendered)
	}
	return lipgloss.JoinVertical(lipgloss.Left, rows...)
}

func renderSingleBar(node *fyrebridge.SubtreeNode, ctx *RenderContext, maxWidth int) string {
	wrapper := &fyrebridge.SubtreeNode{
		Kind:     fyrebridge.NodeKindElement,
		Tag:      "BarChart",
		Children: []*fyrebridge.SubtreeNode{node},
	}
	return renderBarChart(wrapper, ctx, maxWidth)
}

func renderSpinner(node *fyrebridge.SubtreeNode, ctx *RenderContext, maxWidth int) string {
	pal := ctx.palette
	kind := strings.ToLower(attrOr(node, "kind", attrOr(node, "variant", "minidot")))
	sp := resolveSpinnerPreset(kind, pal.unicode)

	frameIdx := 0
	if !ctx.Profile.ReducedMotion && len(sp.Frames) > 0 {
		frameIdx = ctx.Tick % len(sp.Frames)
	}
	frame := sp.Frames[frameIdx]

	base := pal.applyFg(lipgloss.NewStyle().Bold(true), pal.accent)
	style, _ := resolveNodeStyle(node, base, ctx)
	label := attrOr(node, "label", strings.TrimSpace(node.TextContent()))
	if label != "" {
		return lipgloss.NewStyle().MaxWidth(maxWidth).Render(style.Render(frame) + " " + pal.applyFg(lipgloss.NewStyle(), pal.fg).Render(label))
	}
	return style.Render(frame)
}

func resolveSpinnerPreset(kind string, unicode bool) spinner.Spinner {
	if !unicode {
		return spinner.Line
	}
	switch kind {
	case "dot":
		return spinner.Dot
	case "line":
		return spinner.Line
	case "pulse":
		return spinner.Pulse
	case "points":
		return spinner.Points
	case "meter":
		return spinner.Meter
	case "globe":
		return spinner.Globe
	case "moon":
		return spinner.Moon
	case "ellipsis":
		return spinner.Ellipsis
	case "jump":
		return spinner.Jump
	default:
		return spinner.MiniDot
	}
}

func renderPhaseAnimator(node *fyrebridge.SubtreeNode, ctx *RenderContext, maxWidth int) string {
	pal := ctx.palette
	raw := attrOr(node, "phases", "Idle|Connecting|Diffing|Committed")
	phases := strings.Split(raw, "|")
	if len(phases) == 0 {
		phases = []string{"Active"}
	}
	speed := 4
	if sAttr, ok := node.Attr("speed"); ok {
		if n, err := strconv.Atoi(strings.TrimSpace(sAttr)); err == nil && n > 0 {
			speed = n
		}
	}
	idx := 0
	if !ctx.Profile.ReducedMotion {
		idx = (ctx.Tick / speed) % len(phases)
	}

	pills := make([]string, 0, len(phases))
	for i, ph := range phases {
		label := strings.TrimSpace(ph)
		s := lipgloss.NewStyle().Padding(0, 1)
		if i == idx {
			if pal.mono {
				s = s.Reverse(true).Bold(true)
			} else {
				s = pal.applyBg(pal.applyFg(s.Bold(true), pal.accentFg), pal.accent)
			}
		} else {
			s = pal.applyFg(s.Faint(true), pal.fgMuted)
		}
		pills = append(pills, s.Render(label))
	}
	sep := pal.applyFg(lipgloss.NewStyle().Faint(true), pal.border).Render(" → ")
	if !pal.unicode {
		sep = " -> "
	}
	chain := strings.Join(pills, sep)
	lbl := attrOr(node, "label", "")
	if lbl != "" {
		lblRendered := pal.applyFg(lipgloss.NewStyle().Bold(true), pal.fg).Render(lbl + ": ")
		if lipgloss.Width(lblRendered)+lipgloss.Width(chain) <= maxWidth {
			return lblRendered + chain
		}
		return lipgloss.JoinVertical(lipgloss.Left, pal.applyFg(lipgloss.NewStyle().Bold(true), pal.fg).Render(lbl+":"), wrapHorizontalItems(pills, maxWidth, 1, lipgloss.Top))
	}
	if lipgloss.Width(chain) <= maxWidth {
		return chain
	}
	return wrapHorizontalItems(pills, maxWidth, 1, lipgloss.Top)
}

func renderAnimatedCounter(node *fyrebridge.SubtreeNode, ctx *RenderContext, maxWidth int) string {
	pal := ctx.palette
	target, err := strconv.ParseFloat(attrOr(node, "value", strings.TrimSpace(node.TextContent())), 64)
	if err != nil {
		target = 0
	}
	display := target
	if !ctx.Profile.ReducedMotion && isTruthyExplicit(node, "live") {
		display = target + float64(ctx.Tick%100)
	}
	prefix := attrOr(node, "prefix", "")
	suffix := attrOr(node, "suffix", "")
	label := attrOr(node, "label", "")

	valStr := prefix + formatWithCommas(math.Abs(display), 0) + suffix
	if display < 0 {
		valStr = "-" + valStr
	}
	valStyle := pal.applyFg(lipgloss.NewStyle().Bold(true), pal.success)
	valStyle, _ = resolveNodeStyle(node, valStyle, ctx)
	if label != "" {
		return lipgloss.NewStyle().MaxWidth(maxWidth).Render(pal.applyFg(lipgloss.NewStyle(), pal.fgMuted).Render(label+": ") + valStyle.Render(valStr))
	}
	return valStyle.MaxWidth(maxWidth).Render(valStr)
}

// MARK: - Overlays & Fault Isolation

func renderFallbackElement(node *fyrebridge.SubtreeNode, ctx *RenderContext, maxWidth int) string {
	pal := ctx.palette
	header := pal.applyFg(lipgloss.NewStyle().Bold(true), pal.warning).Render(fmt.Sprintf("⚠ Fault-Isolated <%s>", node.Tag))
	innerW := maxInt(12, maxWidth-4)
	children := renderVerticalChildren(node.Children, ctx, innerW, 0, lipgloss.Left)
	body := header
	if children != "" {
		body = lipgloss.JoinVertical(lipgloss.Left, header, children)
	}
	box := lipgloss.NewStyle().Border(pal.roundedBorder()).Padding(0, 1).Width(maxWidth)
	box = pal.applyBorderFg(box, pal.warning)
	return box.Render(body)
}

func renderModalOverlay(node *fyrebridge.SubtreeNode, ctx *RenderContext, maxWidth int) string {
	pal := ctx.palette
	modalW := minInt(maxWidth-4, 62)
	if modalW < 28 {
		modalW = maxWidth
	}
	title := attrOr(node, "title", "Modal")
	titleLine := pal.applyFg(lipgloss.NewStyle().Bold(true), pal.accent).Render("◆ " + title)
	if !pal.unicode {
		titleLine = lipgloss.NewStyle().Bold(true).Render("* " + title)
	}
	innerW := maxInt(16, modalW-4)
	body := renderVerticalChildren(node.Children, ctx, innerW, 1, lipgloss.Left)
	content := lipgloss.JoinVertical(lipgloss.Left, titleLine, "", body)

	box := lipgloss.NewStyle().
		Border(pal.doubleBorder()).
		Padding(1, 2).
		Width(modalW)
	box = pal.applyBg(pal.applyBorderFg(box, pal.accent), pal.surface)
	return box.Render(content)
}

func renderDialogOverlay(req *fyrebridge.DialogRequest, promptVal string, pal themePalette, maxWidth int) string {
	dlgW := minInt(maxWidth-4, 58)
	if dlgW < 28 {
		dlgW = maxWidth
	}
	innerW := maxInt(16, dlgW-6)

	title := req.Title
	if title == "" {
		title = strings.ToUpper(req.Kind.String())
	}
	badge := pal.applyBg(pal.applyFg(lipgloss.NewStyle().Bold(true).Padding(0, 1), pal.accentFg), pal.accent).Render(strings.ToUpper(req.Kind.String()))
	if pal.mono {
		badge = lipgloss.NewStyle().Reverse(true).Bold(true).Render(" " + strings.ToUpper(req.Kind.String()) + " ")
	}
	header := badge + "  " + pal.applyFg(lipgloss.NewStyle().Bold(true), pal.fg).Render(title)
	msg := pal.applyFg(lipgloss.NewStyle().Width(innerW), pal.fgMuted).Render(req.Message)

	sections := []string{header, "", msg}

	if req.Kind == fyrebridge.DialogPrompt {
		cursor := "█"
		if !pal.unicode {
			cursor = "_"
		}
		inputBox := lipgloss.NewStyle().Border(pal.roundedBorder()).Padding(0, 1).Width(innerW)
		inputBox = pal.applyBorderFg(inputBox, pal.borderFocus)
		sections = append(sections, "", inputBox.Render(pal.applyFg(lipgloss.NewStyle(), pal.fg).Render(promptVal)+pal.applyFg(lipgloss.NewStyle().Bold(true), pal.borderFocus).Render(cursor)))
	}

	okBtn := pal.applyBg(pal.applyFg(lipgloss.NewStyle().Bold(true).Padding(0, 1), pal.accentFg), pal.accent).Render("Enter · OK")
	if pal.mono {
		okBtn = lipgloss.NewStyle().Reverse(true).Render(" Enter: OK ")
	}
	actions := okBtn
	if req.Kind != fyrebridge.DialogAlert {
		cancelBtn := pal.applyBg(pal.applyFg(lipgloss.NewStyle().Padding(0, 1), pal.fg), pal.secondary).Render("Esc · Cancel")
		if pal.mono {
			cancelBtn = "[ Esc: Cancel ]"
		}
		actions = lipgloss.JoinHorizontal(lipgloss.Top, okBtn, "  ", cancelBtn)
	}
	sections = append(sections, "", actions)

	box := lipgloss.NewStyle().
		Border(pal.doubleBorder()).
		Padding(1, 2).
		Width(dlgW)
	box = pal.applyBg(pal.applyBorderFg(box, pal.borderFocus), pal.surface)
	return box.Render(lipgloss.JoinVertical(lipgloss.Left, sections...))
}

func renderLifecycleTemplate(tmpl *fyrebridge.LifecycleTemplate, ctx *RenderContext, maxWidth int) string {
	pal := ctx.palette
	boxW := minInt(maxWidth-4, 66)
	if boxW < 30 {
		boxW = maxWidth
	}
	innerW := maxInt(16, boxW-6)

	tierBadge := pal.applyBg(pal.applyFg(lipgloss.NewStyle().Bold(true).Padding(0, 1), lipgloss.Color("#0B1120")), pal.warning).Render(fmt.Sprintf("VML §5 · Tier %d (%s)", tmpl.Tier, tmpl.Tier.String()))
	if pal.mono {
		tierBadge = lipgloss.NewStyle().Reverse(true).Render(fmt.Sprintf(" VML s5 Tier %d (%s) ", tmpl.Tier, tmpl.Tier.String()))
	}
	body := RenderNode(tmpl.Subtree, ctx, innerW)
	content := lipgloss.JoinVertical(lipgloss.Left, tierBadge, "", body)

	box := lipgloss.NewStyle().
		Border(pal.doubleBorder()).
		Padding(1, 2).
		Width(boxW)
	box = pal.applyBg(pal.applyBorderFg(box, pal.warning), pal.surface)
	return box.Render(content)
}

func compositeCentered(base, overlay string, width, height int) string {
	baseH := lipgloss.Height(base)
	overlayW, overlayH := lipgloss.Size(overlay)
	canvasW := maxInt(width, maxInt(lipgloss.Width(base), overlayW))
	canvasH := maxInt(height, maxInt(baseH, overlayH+2))

	x := (canvasW - overlayW) / 2
	if x < 0 {
		x = 0
	}
	y := (canvasH - overlayH) / 2
	if y < 0 {
		y = 0
	}

	comp := lipgloss.NewCompositor(
		lipgloss.NewLayer(base).X(0).Y(0).Z(0),
		lipgloss.NewLayer(overlay).X(x).Y(y).Z(10),
	)
	return comp.Render()
}

// MARK: - Helpers

func computeContainerWidths(style lipgloss.Style, hints LayoutHints, maxWidth int, expand bool) (blockW, innerW int) {
	avail := maxWidth - style.GetHorizontalMargins()
	if avail < 6 {
		avail = 6
	}
	blockW = avail
	if hints.Width > 0 && hints.Width < blockW {
		blockW = hints.Width
	}
	if hints.MaxWidth > 0 && hints.MaxWidth < blockW {
		blockW = hints.MaxWidth
	}
	frame := style.GetHorizontalBorderSize() + style.GetHorizontalPadding()
	innerW = blockW - frame
	if innerW < 4 {
		innerW = 4
		if !expand {
			blockW = innerW + frame
		}
	}
	return blockW, innerW
}

func hasBoxVisuals(style lipgloss.Style, hints LayoutHints) bool {
	return hints.HasBorder ||
		hints.Width > 0 ||
		hints.Height > 0 ||
		style.GetHorizontalBorderSize() > 0 ||
		style.GetVerticalBorderSize() > 0 ||
		style.GetHorizontalPadding() > 0 ||
		style.GetVerticalPadding() > 0 ||
		style.GetHorizontalMargins() > 0 ||
		style.GetVerticalMargins() > 0 ||
		style.GetBackground() != nil
}

func allContainers(nodes []*fyrebridge.SubtreeNode) bool {
	for _, n := range nodes {
		if n == nil || n.Kind != fyrebridge.NodeKindElement {
			return false
		}
		switch n.Tag {
		case "Card", "Panel", "Box", "Block", "Section", "VStack", "Column":
		default:
			return false
		}
	}
	return true
}

func joinHorizontalWithGap(items []string, gap int, align lipgloss.Position) string {
	if len(items) == 0 {
		return ""
	}
	if len(items) == 1 || gap <= 0 {
		return lipgloss.JoinHorizontal(align, items...)
	}
	spacer := strings.Repeat(" ", gap)
	args := make([]string, 0, len(items)*2-1)
	for i, it := range items {
		if i > 0 {
			args = append(args, spacer)
		}
		args = append(args, it)
	}
	return lipgloss.JoinHorizontal(align, args...)
}

func wrapHorizontalItems(items []string, maxWidth, gap int, align lipgloss.Position) string {
	if len(items) == 0 {
		return ""
	}
	var rows []string
	var cur []string
	curW := 0

	for _, it := range items {
		w := lipgloss.Width(it)
		addW := w
		if len(cur) > 0 {
			addW += gap
		}
		if len(cur) > 0 && curW+addW > maxWidth {
			rows = append(rows, joinHorizontalWithGap(cur, gap, align))
			cur = []string{it}
			curW = w
		} else {
			cur = append(cur, it)
			curW += addW
		}
	}
	if len(cur) > 0 {
		rows = append(rows, joinHorizontalWithGap(cur, gap, align))
	}
	return lipgloss.JoinVertical(lipgloss.Left, rows...)
}

func parseHorizontalPos(raw string) lipgloss.Position {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "center", "middle":
		return lipgloss.Center
	case "right", "trailing":
		return lipgloss.Right
	default:
		return lipgloss.Left
	}
}

func parseVerticalPos(raw string) lipgloss.Position {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "center", "middle":
		return lipgloss.Center
	case "bottom":
		return lipgloss.Bottom
	default:
		return lipgloss.Top
	}
}

func isTruthyExplicit(n *fyrebridge.SubtreeNode, key string) bool {
	v, ok := n.Attr(key)
	if !ok {
		return false
	}
	return isTruthyAttr(v)
}

func normalizeInlineWhitespace(raw string) string {
	fields := strings.Fields(raw)
	return strings.Join(fields, " ")
}

func collapseSpacesKeepEdges(raw string) string {
	if raw == "" {
		return ""
	}
	leadSpace := raw[0] == ' ' || raw[0] == '\t' || raw[0] == '\n'
	trailSpace := raw[len(raw)-1] == ' ' || raw[len(raw)-1] == '\t' || raw[len(raw)-1] == '\n'
	core := normalizeInlineWhitespace(raw)
	if core == "" {
		if leadSpace || trailSpace {
			return " "
		}
		return ""
	}
	if leadSpace {
		core = " " + core
	}
	if trailSpace {
		core += " "
	}
	return core
}

func extractNumericRange(node *fyrebridge.SubtreeNode) (val, minV, maxV float64) {
	minV = 0
	maxV = 100
	val = 0
	if node.ControlState != nil && node.ControlState.Kind == fyrebridge.ControlStateNumber {
		val = node.ControlState.Number
		if node.ControlState.Min != nil {
			minV = *node.ControlState.Min
		}
		if node.ControlState.Max != nil {
			maxV = *node.ControlState.Max
		}
		return val, minV, maxV
	}
	if v, err := strconv.ParseFloat(attrOr(node, "min", "0"), 64); err == nil {
		minV = v
	}
	if v, err := strconv.ParseFloat(attrOr(node, "max", "100"), 64); err == nil {
		maxV = v
	}
	if v, err := strconv.ParseFloat(attrOr(node, "value", "0"), 64); err == nil {
		val = v
	}
	return val, minV, maxV
}

func parseFloatList(raw string) []float64 {
	parts := strings.Split(raw, ",")
	out := make([]float64, 0, len(parts))
	for _, p := range parts {
		if v, err := strconv.ParseFloat(strings.TrimSpace(p), 64); err == nil {
			out = append(out, v)
		}
	}
	return out
}

func truncatePlain(s string, maxLen int) string {
	plain := ansi.Strip(s)
	runes := []rune(plain)
	if len(runes) <= maxLen {
		return plain
	}
	if maxLen <= 1 {
		return string(runes[:maxLen])
	}
	return string(runes[:maxLen-1]) + "…"
}

func clampFloat(v, lo, hi float64) float64 {
	if math.IsNaN(v) || v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}
