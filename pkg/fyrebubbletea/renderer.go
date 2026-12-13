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

// HitRect describes the exact cell-space bounding box of an interactive control
// relative to (0, 0) of RenderResult.Content.
type HitRect struct {
	X, Y, W, H int
	NodeID     fyrebridge.NodeID
	Kind       string // "button", "textinput", "checkbox", "toggle", "radio", "slider", "stepper", "tab", "link", "list", "table", "dialog-ok", "dialog-cancel", "dialog-input", "modal-close"
	RowIndex   int    // for ListItem / Table rows (or -1)
	Action     string // optional lifecycle action / dialog action
}

// Contains reports whether cell coordinate (x, y) lies inside h.
func (h HitRect) Contains(x, y int) bool {
	return h.W > 0 && h.H > 0 && x >= h.X && x < h.X+h.W && y >= h.Y && y < h.Y+h.H
}

// RenderResult is the output of RenderSession.
type RenderResult struct {
	Content             string
	HitRects            []HitRect
	TotalLines          int
	ScrollOffset        int
	FocusableIDs        []fyrebridge.NodeID
	Diagnostics         []fyrebridge.Diagnostic
	ActiveLifecycleTier fyrebridge.LifecycleTemplateTier
	HasModal            bool
	HasDialog           bool
}

// HitTest performs a reverse-order hit test against r.HitRects so that the
// topmost / most-specific interactive control at cell (x, y) wins.
func (r RenderResult) HitTest(x, y int) (HitRect, bool) {
	for i := len(r.HitRects) - 1; i >= 0; i-- {
		if r.HitRects[i].Contains(x, y) {
			return r.HitRects[i], true
		}
	}
	return HitRect{}, false
}

type renderedBlock struct {
	text string
	hits []HitRect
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
	var baseBlock renderedBlock
	if body != nil {
		baseBlock = renderNodeBlock(body, ctx, width)
	}

	// Apply vertical viewport scrollOffset clipping to the base document before
	// compositing any centered overlays so overlays always sit in the visible
	// viewport and HitRects align 1:1 with (0, 0) of RenderResult.Content.
	totalLines := 0
	effectiveScroll := 0
	finalBlock := baseBlock
	if baseBlock.text != "" {
		lines := strings.Split(baseBlock.text, "\n")
		totalLines = len(lines)
		maxScroll := maxInt(0, totalLines-height)
		effectiveScroll = session.ScrollOffset()
		if effectiveScroll > maxScroll {
			effectiveScroll = maxScroll
		}
		if effectiveScroll < 0 {
			effectiveScroll = 0
		}
		if effectiveScroll != session.ScrollOffset() {
			session.SetScrollOffset(effectiveScroll)
		}
		if totalLines > height || effectiveScroll > 0 {
			end := minInt(totalLines, effectiveScroll+height)
			visibleH := end - effectiveScroll
			finalBlock = renderedBlock{
				text: strings.Join(lines[effectiveScroll:end], "\n"),
				hits: clipHits(baseBlock.hits, effectiveScroll, visibleH),
			}
		}
	}

	conn := session.ConnectionState()
	var activeTier fyrebridge.LifecycleTemplateTier
	hasModal := len(ctx.ModalNodes) > 0

	// Composite VML <Modal>/<Popup> overlays over the rendered base view.
	// While a modal is active, ONLY the overlay's HitRects remain active.
	if hasModal {
		modalFocusables := make([]fyrebridge.NodeID, 0)
		savedFocusables := ctx.FocusableIDs
		ctx.FocusableIDs = modalFocusables
		for _, m := range ctx.ModalNodes {
			modalBlock := renderModalOverlayBlock(m, ctx, width)
			finalBlock = compositeCenteredBlock(finalBlock.text, modalBlock, width, height)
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
			overlayBlock := renderLifecycleTemplateBlock(tmpl, overlayCtx, width)
			if tmpl.Presentation == fyrebridge.LifecyclePresentationReplace || strings.TrimSpace(baseBlock.text) == "" {
				finalBlock = placeBlock(width, maxInt(height, lipgloss.Height(overlayBlock.text)), lipgloss.Center, lipgloss.Center, overlayBlock)
			} else {
				finalBlock = compositeCenteredBlock(finalBlock.text, overlayBlock, width, height)
			}
			// Lifecycle overlay buttons capture focus and hits while active.
			ctx.FocusableIDs = overlayCtx.FocusableIDs
			ctx.OverlayActions = overlayCtx.OverlayActions
			ctx.Diagnostics = append(ctx.Diagnostics, overlayCtx.Diagnostics...)
		}
	}

	// Native Modal Dialog overlay (Alert / Confirm / Prompt).
	dlg := session.ActiveDialog()
	if dlg != nil {
		dlgBlock := renderDialogOverlayBlock(dlg, session.DialogPromptValue(), ctx.palette, width)
		finalBlock = compositeCenteredBlock(finalBlock.text, dlgBlock, width, height)
	}

	session.Store.SetRenderDiagnostics(ctx.Diagnostics)
	session.updateRenderMetadata(ctx.FocusableIDs, ctx.OverlayActions, activeTier)

	return RenderResult{
		Content:             finalBlock.text,
		HitRects:            append([]HitRect(nil), finalBlock.hits...),
		TotalLines:          totalLines,
		ScrollOffset:        effectiveScroll,
		FocusableIDs:        append([]fyrebridge.NodeID(nil), ctx.FocusableIDs...),
		Diagnostics:         append([]fyrebridge.Diagnostic(nil), ctx.Diagnostics...),
		ActiveLifecycleTier: activeTier,
		HasModal:            hasModal,
		HasDialog:           dlg != nil,
	}
}

// RenderNode renders a single VML SubtreeNode and its descendants constrained to maxWidth.
func RenderNode(node *fyrebridge.SubtreeNode, ctx *RenderContext, maxWidth int) string {
	return renderNodeBlock(node, ctx, maxWidth).text
}

func renderNodeBlock(node *fyrebridge.SubtreeNode, ctx *RenderContext, maxWidth int) renderedBlock {
	if node == nil {
		return renderedBlock{}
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
			return renderedBlock{}
		}
		return renderedBlock{text: lipgloss.NewStyle().MaxWidth(maxWidth).Render(txt)}

	case fyrebridge.NodeKindFragment:
		return renderVerticalChildrenBlock(node.Children, ctx, maxWidth, 0, lipgloss.Left)

	case fyrebridge.NodeKindElement:
		return renderElementBlock(node, ctx, maxWidth)

	default:
		return renderedBlock{}
	}
}

func renderElementBlock(node *fyrebridge.SubtreeNode, ctx *RenderContext, maxWidth int) renderedBlock {
	// Skip non-visual document metadata elements.
	switch node.Tag {
	case "head", "title", "meta", "link", "style", "template", "script":
		return renderedBlock{}
	case "vml":
		for _, ch := range node.Children {
			if ch != nil && ch.Kind == fyrebridge.NodeKindElement && ch.Tag == "body" {
				return renderNodeBlock(ch, ctx, maxWidth)
			}
		}
		return renderVerticalChildrenBlock(node.Children, ctx, maxWidth, 0, lipgloss.Left)
	case "body":
		return renderVStackBlock(node, ctx, maxWidth, 1)
	}

	// Defer open Modal/Popup elements to the top-level compositor pass.
	if node.Tag == "Modal" || node.Tag == "Popup" {
		if isNodeVisible(node) {
			ctx.ModalNodes = append(ctx.ModalNodes, node)
		}
		return renderedBlock{}
	}

	switch node.Tag {
	// Layouts
	case "VStack", "Column":
		return renderVStackBlock(node, ctx, maxWidth, 0)
	case "HStack", "Row":
		return renderHStackBlock(node, ctx, maxWidth)
	case "Box", "Card", "Panel", "Block", "Section":
		return renderBoxBlock(node, ctx, maxWidth)
	case "Grid":
		return renderGridBlock(node, ctx, maxWidth)
	case "Spacer":
		return renderedBlock{text: renderSpacer(node)}
	case "Divider", "Rule":
		return renderedBlock{text: renderDivider(node, ctx, maxWidth)}
	case "ScrollView", "Viewport":
		return renderScrollViewBlock(node, ctx, maxWidth)

	// Typography
	case "Text":
		return renderTextBlock(node, ctx, maxWidth)
	case "Paragraph":
		return renderTextBlock(node, ctx, maxWidth)
	case "Span":
		return renderInlineSpanBlock(node, ctx)
	case "Markdown":
		return renderedBlock{text: renderMarkdown(node, ctx, maxWidth)}
	case "Badge", "Tag":
		return renderedBlock{text: renderBadge(node, ctx)}
	case "Code":
		return renderedBlock{text: renderCode(node, ctx, maxWidth)}

	// Interactive Controls
	case "Button":
		return renderButtonBlock(node, ctx, maxWidth)
	case "TextInput":
		return renderTextInputBlock(node, ctx, maxWidth)
	case "Checkbox", "Toggle":
		return renderToggleBlock(node, ctx, maxWidth)
	case "RadioGroup":
		return renderRadioGroupBlock(node, ctx, maxWidth)
	case "RadioItem":
		return renderRadioItemBlock(node, ctx, maxWidth, false)
	case "Slider":
		return renderSliderBlock(node, ctx, maxWidth)
	case "Stepper":
		return renderStepperBlock(node, ctx, maxWidth)
	case "Tabs":
		return renderTabsBlock(node, ctx, maxWidth)
	case "Tab":
		return renderVStackBlock(node, ctx, maxWidth, 0)
	case "Link":
		return renderLinkBlock(node, ctx, maxWidth)

	// Data & Motion
	case "List":
		return renderListBlock(node, ctx, maxWidth)
	case "ListItem":
		return renderListItemBlock(node, ctx, maxWidth, false, -1)
	case "Table":
		return renderTableBlock(node, ctx, maxWidth)
	case "Cell", "Header":
		return renderTextBlock(node, ctx, maxWidth)
	case "Progress", "Gauge":
		return renderedBlock{text: renderProgress(node, ctx, maxWidth)}
	case "Sparkline":
		return renderedBlock{text: renderSparkline(node, ctx, maxWidth)}
	case "BarChart":
		return renderedBlock{text: renderBarChart(node, ctx, maxWidth)}
	case "Bar":
		return renderedBlock{text: renderSingleBar(node, ctx, maxWidth)}
	case "Spinner":
		return renderedBlock{text: renderSpinner(node, ctx, maxWidth)}
	case "PhaseAnimator":
		return renderedBlock{text: renderPhaseAnimator(node, ctx, maxWidth)}
	case "AnimatedCounter":
		return renderedBlock{text: renderAnimatedCounter(node, ctx, maxWidth)}

	default:
		// Fault isolation: record structured diagnostic warning and render resilient fallback.
		ctx.Diagnostics = append(ctx.Diagnostics, fyrebridge.Diagnostic{
			Severity: fyrebridge.DiagnosticWarning,
			Code:     "RENDER_UNKNOWN_TAG",
			Message:  fmt.Sprintf("unknown Bubble Tea VML element <%s>; rendered with fault-isolated fallback", node.Tag),
			NodeID:   node.ID,
		})
		return renderFallbackElementBlock(node, ctx, maxWidth)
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

func renderVStackBlock(node *fyrebridge.SubtreeNode, ctx *RenderContext, maxWidth int, defaultGap int) renderedBlock {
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
	content := renderVerticalChildrenBlock(node.Children, ctx, innerW, gap, align)

	if hasBoxVisuals(style, hints) {
		if hints.Width > 0 || hints.HasBorder {
			style = style.Width(blockW)
		}
		return wrapStyleBlock(style, content)
	}
	return content
}

func renderVerticalChildrenBlock(children []*fyrebridge.SubtreeNode, ctx *RenderContext, maxWidth int, gap int, align lipgloss.Position) renderedBlock {
	parts := make([]renderedBlock, 0, len(children))
	for _, ch := range children {
		if ch == nil {
			continue
		}
		if ch.Kind == fyrebridge.NodeKindText && strings.TrimSpace(ch.Text) == "" {
			continue
		}
		rendered := renderNodeBlock(ch, ctx, maxWidth)
		if rendered.text == "" && ch.Tag != "Spacer" {
			continue
		}
		parts = append(parts, rendered)
	}
	return joinVerticalBlocks(align, gap, parts)
}

func renderHStackBlock(node *fyrebridge.SubtreeNode, ctx *RenderContext, maxWidth int) renderedBlock {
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
		return renderedBlock{}
	}

	// Equal-column split mode for side-by-side panels/cards.
	splitMode := isTruthyExplicit(node, "split") || isTruthyExplicit(node, "equal")
	if !splitMode && len(visualChildren) >= 2 && allContainers(visualChildren) {
		splitMode = true
	}

	var out renderedBlock
	if splitMode {
		cols := len(visualChildren)
		minColW := 34
		if innerW < cols*minColW+gap*(cols-1) {
			// Narrow terminal adaptation: gracefully stack vertically so borders never clip!
			out = renderVerticalChildrenBlock(visualChildren, ctx, innerW, 1, lipgloss.Left)
		} else {
			colW := (innerW - gap*(cols-1)) / cols
			rendered := make([]renderedBlock, 0, cols)
			for i, ch := range visualChildren {
				w := colW
				if i == cols-1 {
					// Give any remainder columns to the last item so right edges align cleanly.
					w = innerW - (colW+gap)*(cols-1)
				}
				rendered = append(rendered, renderNodeBlock(ch, ctx, w))
			}
			out = joinHorizontalBlocksWithGap(rendered, gap, vAlign)
		}
	} else if hasSpacer {
		// Push-apart horizontal bar (left items ... spacer ... right items).
		var leftParts, rightParts []renderedBlock
		seenSpacer := false
		for _, ch := range visualChildren {
			if ch.Kind == fyrebridge.NodeKindElement && ch.Tag == "Spacer" {
				seenSpacer = true
				continue
			}
			r := renderNodeBlock(ch, ctx, innerW)
			if r.text == "" {
				continue
			}
			if !seenSpacer {
				leftParts = append(leftParts, r)
			} else {
				rightParts = append(rightParts, r)
			}
		}
		leftBlk := joinHorizontalBlocksWithGap(leftParts, gap, vAlign)
		rightBlk := joinHorizontalBlocksWithGap(rightParts, gap, vAlign)
		lw := lipgloss.Width(leftBlk.text)
		rw := lipgloss.Width(rightBlk.text)
		if lw+rw+1 <= innerW {
			pad := renderedBlock{text: strings.Repeat(" ", innerW-lw-rw)}
			out = joinHorizontalBlocksWithGap([]renderedBlock{leftBlk, pad, rightBlk}, 0, vAlign)
		} else {
			out = joinVerticalBlocks(lipgloss.Left, 0, []renderedBlock{leftBlk, rightBlk})
		}
	} else {
		// Flow layout: render items and wrap cleanly onto rows if they exceed innerW.
		rendered := make([]renderedBlock, 0, len(visualChildren))
		for _, ch := range visualChildren {
			r := renderNodeBlock(ch, ctx, innerW)
			if r.text != "" {
				rendered = append(rendered, r)
			}
		}
		out = wrapHorizontalBlocks(rendered, innerW, gap, vAlign)
	}

	if hasBoxVisuals(style, hints) {
		if hints.Width > 0 || hints.HasBorder {
			style = style.Width(blockW)
		}
		return wrapStyleBlock(style, out)
	}
	return out
}

func renderBoxBlock(node *fyrebridge.SubtreeNode, ctx *RenderContext, maxWidth int) renderedBlock {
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

	var sections []renderedBlock
	if title := attrOr(node, "title", ""); title != "" {
		titleStyle := pal.applyFg(lipgloss.NewStyle().Bold(true), pal.accent)
		sections = append(sections, renderedBlock{text: titleStyle.MaxWidth(innerW).Render(title)})
	}

	body := renderVerticalChildrenBlock(node.Children, ctx, innerW, gap, lipgloss.Left)
	if body.text != "" {
		sections = append(sections, body)
	}
	inner := joinVerticalBlocks(lipgloss.Left, 0, sections)

	if expandFull || hints.Width > 0 {
		style = style.Width(blockW)
	}
	return wrapStyleBlock(style, inner)
}

func renderGridBlock(node *fyrebridge.SubtreeNode, ctx *RenderContext, maxWidth int) renderedBlock {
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
		return renderedBlock{}
	}

	cellW := (innerW - gap*(cols-1)) / cols
	if cellW < 10 {
		cellW = 10
	}

	var rows []renderedBlock
	for i := 0; i < len(children); i += cols {
		end := i + cols
		if end > len(children) {
			end = len(children)
		}
		rowItems := make([]renderedBlock, 0, end-i)
		for j := i; j < end; j++ {
			w := cellW
			if j == end-1 && end-i == cols {
				w = innerW - (cellW+gap)*(cols-1)
			}
			rowItems = append(rowItems, renderNodeBlock(children[j], ctx, w))
		}
		rows = append(rows, joinHorizontalBlocksWithGap(rowItems, gap, lipgloss.Top))
	}
	out := joinVerticalBlocks(lipgloss.Left, 0, rows)
	if hasBoxVisuals(style, hints) {
		if hints.Width > 0 || hints.HasBorder {
			style = style.Width(blockW)
		}
		return wrapStyleBlock(style, out)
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

func renderScrollViewBlock(node *fyrebridge.SubtreeNode, ctx *RenderContext, maxWidth int) renderedBlock {
	style, hints := resolveNodeStyle(node, lipgloss.NewStyle(), ctx)
	blockW, innerW := computeContainerWidths(style, hints, maxWidth, hints.HasBorder)
	content := renderVerticalChildrenBlock(node.Children, ctx, innerW, 0, lipgloss.Left)

	scrollOff := 0
	if oAttr, ok := node.Attr("offset"); ok {
		if n, err := strconv.Atoi(strings.TrimSpace(oAttr)); err == nil && n > 0 {
			scrollOff = n
		}
	} else if oAttr, ok := node.Attr("scrollOffset"); ok {
		if n, err := strconv.Atoi(strings.TrimSpace(oAttr)); err == nil && n > 0 {
			scrollOff = n
		}
	}

	maxH := hints.Height
	if hAttr, ok := node.Attr("height"); ok {
		if n, err := strconv.Atoi(strings.TrimSpace(hAttr)); err == nil && n > 0 {
			maxH = n
		}
	}
	if maxH > 0 || scrollOff > 0 {
		lines := strings.Split(content.text, "\n")
		if scrollOff >= len(lines) {
			scrollOff = maxInt(0, len(lines)-1)
		}
		sliced := lines[scrollOff:]
		visibleH := len(sliced)
		if maxH > 0 && len(sliced) > maxH {
			visibleH = maxH - 1
			visible := append([]string(nil), sliced[:visibleH]...)
			more := fmt.Sprintf("… %d more lines", len(sliced)-visibleH)
			visible = append(visible, ctx.palette.applyFg(lipgloss.NewStyle().Faint(true), ctx.palette.fgMuted).Render(more))
			content.text = strings.Join(visible, "\n")
			content.hits = clipHits(content.hits, scrollOff, visibleH)
		} else {
			content.text = strings.Join(sliced, "\n")
			content.hits = clipHits(content.hits, scrollOff, visibleH)
		}
	}
	if hasBoxVisuals(style, hints) {
		if hints.Width > 0 || hints.HasBorder {
			style = style.Width(blockW)
		}
		return wrapStyleBlock(style, content)
	}
	return content
}

// MARK: - Typography

func renderTextBlock(node *fyrebridge.SubtreeNode, ctx *RenderContext, maxWidth int) renderedBlock {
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
		inlineBlk := renderInlineChildrenBlock(node, ctx, style)
		// Wrap rich inline line cleanly if needed.
		if hints.Width > 0 || hints.HasBorder {
			blockW, _ := computeContainerWidths(style, hints, maxWidth, false)
			return wrapStyleBlock(style.Width(blockW), inlineBlk)
		}
		return wrapStyleBlock(lipgloss.NewStyle().Width(maxWidth), inlineBlk)
	}

	blockW, innerW := computeContainerWidths(style, hints, maxWidth, false)
	if hints.Width > 0 || hints.HasBorder || lipgloss.Width(raw) > innerW {
		if hints.Width > 0 {
			style = style.Width(blockW)
		} else {
			style = style.Width(minInt(maxWidth, blockW))
		}
	}
	return renderedBlock{text: style.Render(raw)}
}

func hasRichInlineChildren(node *fyrebridge.SubtreeNode) bool {
	for _, ch := range node.Children {
		if ch != nil && ch.Kind == fyrebridge.NodeKindElement {
			return true
		}
	}
	return false
}

func renderInlineChildrenBlock(node *fyrebridge.SubtreeNode, ctx *RenderContext, parentStyle lipgloss.Style) renderedBlock {
	var sb strings.Builder
	var hits []HitRect
	curX := 0
	for _, ch := range node.Children {
		if ch == nil {
			continue
		}
		switch ch.Kind {
		case fyrebridge.NodeKindText:
			t := collapseSpacesKeepEdges(ch.Text)
			if t != "" {
				rendered := parentStyle.Render(t)
				sb.WriteString(rendered)
				curX += lipgloss.Width(rendered)
			}
		case fyrebridge.NodeKindElement:
			var piece renderedBlock
			switch ch.Tag {
			case "Span":
				piece = renderInlineSpanBlock(ch, ctx)
			case "Badge", "Tag":
				piece = renderedBlock{text: renderBadge(ch, ctx)}
			case "Code":
				piece = renderedBlock{text: renderInlineCode(ch, ctx)}
			case "Link":
				piece = renderLinkBlock(ch, ctx, ctx.Width)
			default:
				piece = renderNodeBlock(ch, ctx, ctx.Width)
			}
			if len(piece.hits) > 0 {
				hits = append(hits, offsetHits(piece.hits, curX, 0)...)
			}
			sb.WriteString(piece.text)
			curX += lipgloss.Width(piece.text)
		}
	}
	return renderedBlock{text: sb.String(), hits: hits}
}

func renderInlineSpanBlock(node *fyrebridge.SubtreeNode, ctx *RenderContext) renderedBlock {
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
			return renderedBlock{text: style.Render(val)}
		}
	}
	if hasRichInlineChildren(node) {
		return renderInlineChildrenBlock(node, ctx, style)
	}
	txt := collapseSpacesKeepEdges(node.TextContent())
	if fmtKind := strings.ToLower(attrOr(node, "format", "")); fmtKind != "" {
		txt = applyValueFormatter(attrOr(node, "value", txt), fmtKind, attrOr(node, "currency", "USD"), attrOr(node, "decimals", ""))
	}
	return renderedBlock{text: style.Render(txt)}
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

func renderButtonBlock(node *fyrebridge.SubtreeNode, ctx *RenderContext, maxWidth int) renderedBlock {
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
	rendered := style.MaxWidth(maxWidth).Render(display)
	var hits []HitRect
	if node.ID != 0 && !disabled {
		action := ""
		if ctx.IsOverlayPass {
			action = strings.TrimSpace(attrOr(node, "action", ""))
		}
		w, h := lipgloss.Size(rendered)
		hits = []HitRect{{
			X: 0, Y: 0, W: w, H: h,
			NodeID:   node.ID,
			Kind:     "button",
			RowIndex: -1,
			Action:   action,
		}}
	}
	return renderedBlock{text: rendered, hits: hits}
}

func renderTextInputBlock(node *fyrebridge.SubtreeNode, ctx *RenderContext, maxWidth int) renderedBlock {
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
	rendered := field
	if label != "" {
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
		rendered = lipgloss.JoinVertical(lipgloss.Left, lblStyle.Render(lblPrefix+label), field)
	}
	var hits []HitRect
	if node.ID != 0 && !disabled {
		w, h := lipgloss.Size(rendered)
		hits = []HitRect{{
			X: 0, Y: 0, W: w, H: h,
			NodeID:   node.ID,
			Kind:     "textinput",
			RowIndex: -1,
		}}
	}
	return renderedBlock{text: rendered, hits: hits}
}

func renderToggleBlock(node *fyrebridge.SubtreeNode, ctx *RenderContext, maxWidth int) renderedBlock {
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
	rendered := lipgloss.NewStyle().MaxWidth(maxWidth).Render(cursor + glyph + " " + style.Render(label))
	var hits []HitRect
	if node.ID != 0 && !disabled {
		kind := "checkbox"
		if node.Tag == "Toggle" {
			kind = "toggle"
		}
		w, h := lipgloss.Size(rendered)
		hits = []HitRect{{
			X: 0, Y: 0, W: w, H: h,
			NodeID:   node.ID,
			Kind:     kind,
			RowIndex: -1,
		}}
	}
	return renderedBlock{text: rendered, hits: hits}
}

func renderRadioGroupBlock(node *fyrebridge.SubtreeNode, ctx *RenderContext, maxWidth int) renderedBlock {
	pal := ctx.palette
	style, hints := resolveNodeStyle(node, lipgloss.NewStyle(), ctx)
	blockW, innerW := computeContainerWidths(style, hints, maxWidth, hints.HasBorder)
	childMaxW := maxWidth
	if hasBoxVisuals(style, hints) {
		childMaxW = innerW
	}

	selectedVal := ""
	if node.ControlState != nil && len(node.ControlState.Selection) > 0 {
		selectedVal = node.ControlState.Selection[0]
	} else {
		selectedVal = attrOr(node, "value", attrOr(node, "selected", ""))
	}

	var parts []renderedBlock
	if lbl := attrOr(node, "label", ""); lbl != "" {
		parts = append(parts, renderedBlock{text: pal.applyFg(lipgloss.NewStyle().Bold(true), pal.fgMuted).Render(lbl)})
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
			parts = append(parts, renderRadioItemBlock(ch, ctx, childMaxW, isSel))
		} else {
			parts = append(parts, renderNodeBlock(ch, ctx, childMaxW))
		}
	}
	out := joinVerticalBlocks(lipgloss.Left, 0, parts)
	if hasBoxVisuals(style, hints) {
		return wrapStyleBlock(style.Width(blockW), out)
	}
	return out
}

func renderRadioItemBlock(node *fyrebridge.SubtreeNode, ctx *RenderContext, maxWidth int, selected bool) renderedBlock {
	registerFocusable(node, ctx)
	pal := ctx.palette
	focused := isFocused(node, ctx)
	disabled := node.InteractionStates.Has(fyrebridge.InteractionDisabled)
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
	rendered := lipgloss.NewStyle().MaxWidth(maxWidth).Render(cursor + dot + " " + txtStyle.Render(label))
	var hits []HitRect
	if node.ID != 0 && !disabled {
		w, h := lipgloss.Size(rendered)
		hits = []HitRect{{
			X: 0, Y: 0, W: w, H: h,
			NodeID:   node.ID,
			Kind:     "radio",
			RowIndex: -1,
		}}
	}
	return renderedBlock{text: rendered, hits: hits}
}

func renderSliderBlock(node *fyrebridge.SubtreeNode, ctx *RenderContext, maxWidth int) renderedBlock {
	registerFocusable(node, ctx)
	pal := ctx.palette
	focused := isFocused(node, ctx)
	disabled := node.InteractionStates.Has(fyrebridge.InteractionDisabled)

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

	rendered := lipgloss.NewStyle().MaxWidth(maxWidth).Render(cursor + lblStr + filled + knob + empty + valStr + hintStr)
	var hits []HitRect
	if node.ID != 0 && !disabled {
		w, h := lipgloss.Size(rendered)
		hits = []HitRect{{
			X: 0, Y: 0, W: w, H: h,
			NodeID:   node.ID,
			Kind:     "slider",
			RowIndex: -1,
		}}
	}
	return renderedBlock{text: rendered, hits: hits}
}

func renderStepperBlock(node *fyrebridge.SubtreeNode, ctx *RenderContext, maxWidth int) renderedBlock {
	registerFocusable(node, ctx)
	pal := ctx.palette
	focused := isFocused(node, ctx)
	disabled := node.InteractionStates.Has(fyrebridge.InteractionDisabled)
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
	minusRendered := btnStyle.Render(minus)
	valRendered := valStyle.Render(valText)
	plusRendered := btnStyle.Render(plus)

	rendered := lipgloss.NewStyle().MaxWidth(maxWidth).Render(cursor + lblPart + minusRendered + valRendered + plusRendered + hint)
	var hits []HitRect
	if node.ID != 0 && !disabled {
		w, h := lipgloss.Size(rendered)
		// Base stepper hit rect (left half decrements, right half increments).
		hits = append(hits, HitRect{
			X: 0, Y: 0, W: w, H: h,
			NodeID:   node.ID,
			Kind:     "stepper",
			RowIndex: -1,
		})
		// Exact sub-rects on `[ − ]` and `[ + ]` so clicking either button directly
		// always decrements/increments accurately regardless of label width.
		minusX := lipgloss.Width(cursor) + lipgloss.Width(lblPart)
		minusW := lipgloss.Width(minusRendered)
		plusX := minusX + minusW + lipgloss.Width(valRendered)
		plusW := lipgloss.Width(plusRendered)
		if minusX+minusW <= w {
			hits = append(hits, HitRect{
				X: minusX, Y: 0, W: minusW, H: h,
				NodeID:   node.ID,
				Kind:     "stepper",
				RowIndex: -1,
				Action:   "dec",
			})
		}
		if plusX+plusW <= w {
			hits = append(hits, HitRect{
				X: plusX, Y: 0, W: plusW, H: h,
				NodeID:   node.ID,
				Kind:     "stepper",
				RowIndex: -1,
				Action:   "inc",
			})
		}
	}
	return renderedBlock{text: rendered, hits: hits}
}

func renderTabsBlock(node *fyrebridge.SubtreeNode, ctx *RenderContext, maxWidth int) renderedBlock {
	pal := ctx.palette
	tabs := elementChildrenByTag(node, "Tab")
	if len(tabs) == 0 {
		return renderedBlock{}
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

	headerBlocks := make([]renderedBlock, 0, len(tabs))
	for i, tab := range tabs {
		registerFocusable(tab, ctx)
		lbl := attrOr(tab, "label", attrOr(tab, "title", fmt.Sprintf("Tab %d", i+1)))
		isAct := i == activeIdx
		isFoc := isFocused(tab, ctx)
		disabled := tab.InteractionStates.Has(fyrebridge.InteractionDisabled)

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
		tabStr := s.Render(prefix + lbl)
		var hits []HitRect
		if tab.ID != 0 && !disabled {
			tw, th := lipgloss.Size(tabStr)
			hits = []HitRect{{
				X: 0, Y: 0, W: tw, H: th,
				NodeID:   tab.ID,
				Kind:     "tab",
				RowIndex: i,
			}}
		}
		headerBlocks = append(headerBlocks, renderedBlock{text: tabStr, hits: hits})
	}

	bar := wrapHorizontalBlocks(headerBlocks, maxWidth, 1, lipgloss.Top)
	ruleCh := "─"
	if !pal.unicode {
		ruleCh = "-"
	}
	rule := renderedBlock{text: pal.applyFg(lipgloss.NewStyle(), pal.border).Render(strings.Repeat(ruleCh, maxWidth))}

	activePanel := renderVStackBlock(tabs[activeIdx], ctx, maxWidth, 0)
	parts := []renderedBlock{bar, rule}
	if activePanel.text != "" {
		parts = append(parts, activePanel)
	}
	return joinVerticalBlocks(lipgloss.Left, 0, parts)
}

func renderLinkBlock(node *fyrebridge.SubtreeNode, ctx *RenderContext, maxWidth int) renderedBlock {
	registerFocusable(node, ctx)
	pal := ctx.palette
	focused := isFocused(node, ctx)
	disabled := node.InteractionStates.Has(fyrebridge.InteractionDisabled)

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
	rendered := style.MaxWidth(maxWidth).Render(arrow + label)
	var hits []HitRect
	if node.ID != 0 && !disabled {
		w, h := lipgloss.Size(rendered)
		hits = []HitRect{{
			X: 0, Y: 0, W: w, H: h,
			NodeID:   node.ID,
			Kind:     "link",
			RowIndex: -1,
		}}
	}
	return renderedBlock{text: rendered, hits: hits}
}

// MARK: - Data & Motion Widgets

func renderListBlock(node *fyrebridge.SubtreeNode, ctx *RenderContext, maxWidth int) renderedBlock {
	pal := ctx.palette
	items := elementChildrenByTag(node, "ListItem")
	if len(items) == 0 {
		return renderedBlock{text: pal.applyFg(lipgloss.NewStyle().Faint(true), pal.fgMuted).Render("(empty list)")}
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

	rows := make([]renderedBlock, 0, len(items))
	for i, item := range items {
		isSel := i == selectedIdx
		if !isSel && selectedIdx < 0 {
			if selAttr, ok := item.Attr("selected"); ok && isTruthyAttr(selAttr) {
				isSel = true
			}
		}
		rows = append(rows, renderListItemBlock(item, ctx, innerW, isSel, i))
	}
	content := joinVerticalBlocks(lipgloss.Left, 0, rows)
	return wrapStyleBlock(style.Width(blockW), content)
}

func renderListItemBlock(node *fyrebridge.SubtreeNode, ctx *RenderContext, maxWidth int, selected bool, rowIndex int) renderedBlock {
	registerFocusable(node, ctx)
	pal := ctx.palette
	focused := isFocused(node, ctx)
	disabled := node.InteractionStates.Has(fyrebridge.InteractionDisabled)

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
	rendered := rowStyle.Width(maxWidth).Render(left)
	var hits []HitRect
	if node.ID != 0 && !disabled {
		w, h := lipgloss.Size(rendered)
		hits = []HitRect{{
			X: 0, Y: 0, W: w, H: h,
			NodeID:   node.ID,
			Kind:     "list",
			RowIndex: rowIndex,
		}}
	}
	return renderedBlock{text: rendered, hits: hits}
}

func renderTableBlock(node *fyrebridge.SubtreeNode, ctx *RenderContext, maxWidth int) renderedBlock {
	registerFocusable(node, ctx)
	pal := ctx.palette
	focused := isFocused(node, ctx)
	disabled := node.InteractionStates.Has(fyrebridge.InteractionDisabled)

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
	rendered := t.Render()
	var hits []HitRect
	if node.ID != 0 && !disabled && rendered != "" {
		tw, th := lipgloss.Size(rendered)
		// Base table hit rect so clicking border/header focuses the table.
		hits = append(hits, HitRect{
			X: 0, Y: 0, W: tw, H: th,
			NodeID:   node.ID,
			Kind:     "table",
			RowIndex: -1,
		})
		// Individual data row hit rects (emitted after container rect so reverse HitTest matches row first).
		lines := strings.Split(rendered, "\n")
		dataStartY := 1
		if len(headers) > 0 {
			dataStartY = 3
		}
		dataEndY := len(lines) - 1
		if dataEndY > dataStartY && len(dataRows) > 0 {
			dataLineCount := dataEndY - dataStartY
			if dataLineCount == len(dataRows) {
				for i := range dataRows {
					hits = append(hits, HitRect{
						X: 0, Y: dataStartY + i, W: tw, H: 1,
						NodeID:   node.ID,
						Kind:     "table",
						RowIndex: i,
					})
				}
			} else {
				// Wrapped rows: locate each row's starting line by scanning forward.
				starts := make([]int, len(dataRows))
				cur := dataStartY
				for i, row := range dataRows {
					starts[i] = cur
					if i == 0 {
						cur++
						continue
					}
					probe := firstTableRowProbe(row)
					found := -1
					if probe != "" {
						for y := cur; y < dataEndY; y++ {
							if strings.Contains(ansi.Strip(lines[y]), probe) {
								found = y
								break
							}
						}
					}
					if found >= cur {
						starts[i] = found
						cur = found + 1
					} else if cur < dataEndY {
						starts[i] = cur
						cur++
					}
				}
				for i := range dataRows {
					y0 := starts[i]
					y1 := dataEndY
					if i+1 < len(dataRows) && starts[i+1] > y0 {
						y1 = starts[i+1]
					}
					if y1 > y0 {
						hits = append(hits, HitRect{
							X: 0, Y: y0, W: tw, H: y1 - y0,
							NodeID:   node.ID,
							Kind:     "table",
							RowIndex: i,
						})
					}
				}
			}
		}
	}
	return renderedBlock{text: rendered, hits: hits}
}

func firstTableRowProbe(cells []string) string {
	for _, c := range cells {
		fields := strings.Fields(c)
		if len(fields) > 0 {
			return fields[0]
		}
	}
	return ""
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

func renderFallbackElementBlock(node *fyrebridge.SubtreeNode, ctx *RenderContext, maxWidth int) renderedBlock {
	pal := ctx.palette
	header := renderedBlock{text: pal.applyFg(lipgloss.NewStyle().Bold(true), pal.warning).Render(fmt.Sprintf("⚠ Fault-Isolated <%s>", node.Tag))}
	innerW := maxInt(12, maxWidth-4)
	children := renderVerticalChildrenBlock(node.Children, ctx, innerW, 0, lipgloss.Left)
	body := header
	if children.text != "" {
		body = joinVerticalBlocks(lipgloss.Left, 0, []renderedBlock{header, children})
	}
	box := lipgloss.NewStyle().Border(pal.roundedBorder()).Padding(0, 1).Width(maxWidth)
	box = pal.applyBorderFg(box, pal.warning)
	return wrapStyleBlock(box, body)
}

func renderModalOverlayBlock(node *fyrebridge.SubtreeNode, ctx *RenderContext, maxWidth int) renderedBlock {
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
	innerW := maxInt(16, modalW-6)
	body := renderVerticalChildrenBlock(node.Children, ctx, innerW, 1, lipgloss.Left)
	content := joinVerticalBlocks(lipgloss.Left, 0, []renderedBlock{
		{text: titleLine},
		{text: ""},
		body,
	})

	box := lipgloss.NewStyle().
		Border(pal.doubleBorder()).
		Padding(1, 2).
		Width(modalW)
	box = pal.applyBg(pal.applyBorderFg(box, pal.accent), pal.surface)
	return wrapStyleBlock(box, content)
}

func renderDialogOverlayBlock(req *fyrebridge.DialogRequest, promptVal string, pal themePalette, maxWidth int) renderedBlock {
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

	sections := []renderedBlock{
		{text: header},
		{text: ""},
		{text: msg},
	}

	if req.Kind == fyrebridge.DialogPrompt {
		cursor := "█"
		if !pal.unicode {
			cursor = "_"
		}
		inputBox := lipgloss.NewStyle().Border(pal.roundedBorder()).Padding(0, 1).Width(innerW)
		inputBox = pal.applyBorderFg(inputBox, pal.borderFocus)
		inputStr := inputBox.Render(pal.applyFg(lipgloss.NewStyle(), pal.fg).Render(promptVal) + pal.applyFg(lipgloss.NewStyle().Bold(true), pal.borderFocus).Render(cursor))
		iw, ih := lipgloss.Size(inputStr)
		sections = append(sections,
			renderedBlock{text: ""},
			renderedBlock{
				text: inputStr,
				hits: []HitRect{{
					X: 0, Y: 0, W: iw, H: ih,
					Kind:     "dialog-input",
					RowIndex: -1,
					Action:   "dialog-prompt",
				}},
			},
		)
	}

	okBtn := pal.applyBg(pal.applyFg(lipgloss.NewStyle().Bold(true).Padding(0, 1), pal.accentFg), pal.accent).Render("Enter · OK")
	if pal.mono {
		okBtn = lipgloss.NewStyle().Reverse(true).Render(" Enter: OK ")
	}
	okW, okH := lipgloss.Size(okBtn)
	okBlock := renderedBlock{
		text: okBtn,
		hits: []HitRect{{
			X: 0, Y: 0, W: okW, H: okH,
			Kind:     "dialog-ok",
			RowIndex: -1,
			Action:   "ok",
		}},
	}
	actionsBlock := okBlock
	if req.Kind != fyrebridge.DialogAlert {
		cancelBtn := pal.applyBg(pal.applyFg(lipgloss.NewStyle().Padding(0, 1), pal.fg), pal.secondary).Render("Esc · Cancel")
		if pal.mono {
			cancelBtn = "[ Esc: Cancel ]"
		}
		cW, cH := lipgloss.Size(cancelBtn)
		cancelBlock := renderedBlock{
			text: cancelBtn,
			hits: []HitRect{{
				X: 0, Y: 0, W: cW, H: cH,
				Kind:     "dialog-cancel",
				RowIndex: -1,
				Action:   "cancel",
			}},
		}
		actionsBlock = joinHorizontalBlocksWithGap([]renderedBlock{okBlock, cancelBlock}, 2, lipgloss.Top)
	}
	sections = append(sections, renderedBlock{text: ""}, actionsBlock)

	box := lipgloss.NewStyle().
		Border(pal.doubleBorder()).
		Padding(1, 2).
		Width(dlgW)
	box = pal.applyBg(pal.applyBorderFg(box, pal.borderFocus), pal.surface)
	return wrapStyleBlock(box, joinVerticalBlocks(lipgloss.Left, 0, sections))
}

func renderLifecycleTemplateBlock(tmpl *fyrebridge.LifecycleTemplate, ctx *RenderContext, maxWidth int) renderedBlock {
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
	body := renderNodeBlock(tmpl.Subtree, ctx, innerW)
	content := joinVerticalBlocks(lipgloss.Left, 0, []renderedBlock{
		{text: tierBadge},
		{text: ""},
		body,
	})

	box := lipgloss.NewStyle().
		Border(pal.doubleBorder()).
		Padding(1, 2).
		Width(boxW)
	box = pal.applyBg(pal.applyBorderFg(box, pal.warning), pal.surface)
	return wrapStyleBlock(box, content)
}

func compositeCenteredBlock(base string, overlay renderedBlock, width, height int) renderedBlock {
	baseH := lipgloss.Height(base)
	overlayW, overlayH := lipgloss.Size(overlay.text)
	canvasW := maxInt(width, maxInt(lipgloss.Width(base), overlayW))
	canvasH := maxInt(height, maxInt(baseH, overlayH+2))

	if strings.TrimSpace(base) == "" {
		return placeBlock(canvasW, canvasH, lipgloss.Center, lipgloss.Center, overlay)
	}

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
		lipgloss.NewLayer(overlay.text).X(x).Y(y).Z(10),
	)
	return renderedBlock{
		text: comp.Render(),
		hits: offsetHits(overlay.hits, x, y),
	}
}

// MARK: - HitRect & Block Composition Helpers

func offsetHits(hits []HitRect, dx, dy int) []HitRect {
	if len(hits) == 0 {
		return nil
	}
	out := make([]HitRect, len(hits))
	for i, h := range hits {
		h.X += dx
		h.Y += dy
		out[i] = h
	}
	return out
}

func clipHits(hits []HitRect, scrollOffset, visibleHeight int) []HitRect {
	if len(hits) == 0 || visibleHeight <= 0 {
		return nil
	}
	out := make([]HitRect, 0, len(hits))
	for _, h := range hits {
		y0 := h.Y - scrollOffset
		y1 := y0 + h.H
		if y1 <= 0 || y0 >= visibleHeight {
			continue
		}
		if y0 < 0 {
			y0 = 0
		}
		if y1 > visibleHeight {
			y1 = visibleHeight
		}
		h.Y = y0
		h.H = y1 - y0
		if h.H > 0 && h.W > 0 {
			out = append(out, h)
		}
	}
	return out
}

func clampHitsToBounds(hits []HitRect, maxW, maxH int) []HitRect {
	if len(hits) == 0 {
		return nil
	}
	out := make([]HitRect, 0, len(hits))
	for _, h := range hits {
		x0, y0 := h.X, h.Y
		x1, y1 := h.X+h.W, h.Y+h.H
		if x0 < 0 {
			x0 = 0
		}
		if y0 < 0 {
			y0 = 0
		}
		if maxW > 0 && x1 > maxW {
			x1 = maxW
		}
		if maxH > 0 && y1 > maxH {
			y1 = maxH
		}
		if x1 > x0 && y1 > y0 {
			h.X = x0
			h.Y = y0
			h.W = x1 - x0
			h.H = y1 - y0
			out = append(out, h)
		}
	}
	return out
}

func styleContentOffset(style lipgloss.Style, inner string) (dx, dy int) {
	dx = style.GetMarginLeft() + style.GetBorderLeftSize() + style.GetPaddingLeft()
	dy = style.GetMarginTop() + style.GetBorderTopSize() + style.GetPaddingTop()

	innerW, innerH := 0, 1
	if inner != "" {
		innerW, innerH = lipgloss.Size(inner)
	}

	if h := style.GetHeight(); h > 0 {
		targetH := h - style.GetVerticalBorderSize()
		paddedH := innerH + style.GetVerticalPadding()
		if targetH > paddedH {
			extra := targetH - paddedH
			switch style.GetAlignVertical() {
			case lipgloss.Center:
				dy += extra / 2
			case lipgloss.Bottom:
				dy += extra
			}
		}
	}

	if w := style.GetWidth(); w > 0 {
		targetW := w - style.GetHorizontalBorderSize()
		paddedW := innerW + style.GetHorizontalPadding()
		if targetW > paddedW {
			extra := targetW - paddedW
			switch style.GetAlignHorizontal() {
			case lipgloss.Center:
				dx += extra / 2
			case lipgloss.Right:
				dx += extra
			}
		}
	}
	return dx, dy
}

func wrapStyleBlock(style lipgloss.Style, inner renderedBlock) renderedBlock {
	rendered := style.Render(inner.text)
	if len(inner.hits) == 0 {
		return renderedBlock{text: rendered}
	}
	dx, dy := styleContentOffset(style, inner.text)
	shifted := offsetHits(inner.hits, dx, dy)
	outW, outH := lipgloss.Size(rendered)
	return renderedBlock{
		text: rendered,
		hits: clampHitsToBounds(shifted, outW, outH),
	}
}

func joinVerticalBlocks(align lipgloss.Position, gap int, blocks []renderedBlock) renderedBlock {
	if len(blocks) == 0 {
		return renderedBlock{}
	}
	if len(blocks) == 1 {
		return blocks[0]
	}

	maxW := 0
	for _, b := range blocks {
		if w := lipgloss.Width(b.text); w > maxW {
			maxW = w
		}
	}

	var hits []HitRect
	parts := make([]string, 0, len(blocks)*2)
	spacer := ""
	if gap > 0 {
		spacer = strings.Repeat("\n", gap-1)
	}

	curY := 0
	for i, b := range blocks {
		if i > 0 && gap > 0 {
			parts = append(parts, spacer)
			curY += gap
		}
		parts = append(parts, b.text)

		if len(b.hits) > 0 {
			bw := lipgloss.Width(b.text)
			dx := 0
			if w := maxW - bw; w > 0 {
				switch align {
				case lipgloss.Left:
					dx = 0
				case lipgloss.Right:
					dx = w
				default:
					dx = int(math.Round(float64(w) * float64(align)))
				}
			}
			hits = append(hits, offsetHits(b.hits, dx, curY)...)
		}
		curY += strings.Count(b.text, "\n") + 1
	}

	return renderedBlock{
		text: lipgloss.JoinVertical(align, parts...),
		hits: hits,
	}
}

func joinHorizontalBlocksWithGap(blocks []renderedBlock, gap int, align lipgloss.Position) renderedBlock {
	if len(blocks) == 0 {
		return renderedBlock{}
	}
	if len(blocks) == 1 {
		return blocks[0]
	}

	maxH := 0
	texts := make([]string, len(blocks))
	for i, b := range blocks {
		texts[i] = b.text
		if h := strings.Count(b.text, "\n") + 1; h > maxH {
			maxH = h
		}
	}

	var hits []HitRect
	curX := 0
	for i, b := range blocks {
		if i > 0 && gap > 0 {
			curX += gap
		}
		bw := lipgloss.Width(b.text)
		bh := strings.Count(b.text, "\n") + 1
		if len(b.hits) > 0 {
			dy := 0
			if extra := maxH - bh; extra > 0 {
				switch align {
				case lipgloss.Top:
					dy = 0
				case lipgloss.Bottom:
					dy = extra
				default:
					dy = int(math.Round(float64(extra) * float64(align)))
				}
			}
			hits = append(hits, offsetHits(b.hits, curX, dy)...)
		}
		curX += bw
	}

	return renderedBlock{
		text: joinHorizontalWithGap(texts, gap, align),
		hits: hits,
	}
}

func wrapHorizontalBlocks(items []renderedBlock, maxWidth, gap int, align lipgloss.Position) renderedBlock {
	if len(items) == 0 {
		return renderedBlock{}
	}
	var rows []renderedBlock
	var cur []renderedBlock
	curW := 0

	for _, it := range items {
		w := lipgloss.Width(it.text)
		addW := w
		if len(cur) > 0 {
			addW += gap
		}
		if len(cur) > 0 && curW+addW > maxWidth {
			rows = append(rows, joinHorizontalBlocksWithGap(cur, gap, align))
			cur = []renderedBlock{it}
			curW = w
		} else {
			cur = append(cur, it)
			curW += addW
		}
	}
	if len(cur) > 0 {
		rows = append(rows, joinHorizontalBlocksWithGap(cur, gap, align))
	}
	return joinVerticalBlocks(lipgloss.Left, 0, rows)
}

func placeBlock(width, height int, hPos, vPos lipgloss.Position, b renderedBlock) renderedBlock {
	rendered := lipgloss.Place(width, height, hPos, vPos, b.text)
	if len(b.hits) == 0 {
		return renderedBlock{text: rendered}
	}
	cw, ch := lipgloss.Size(b.text)
	dx := 0
	if gapW := width - cw; gapW > 0 {
		switch hPos {
		case lipgloss.Left:
			dx = 0
		case lipgloss.Right:
			dx = gapW
		default:
			split := int(math.Round(float64(gapW) * float64(hPos)))
			dx = gapW - split
		}
	}
	dy := 0
	if gapH := height - ch; gapH > 0 {
		switch vPos {
		case lipgloss.Top:
			dy = 0
		case lipgloss.Bottom:
			dy = gapH
		default:
			split := int(math.Round(float64(gapH) * float64(vPos)))
			dy = gapH - split
		}
	}
	return renderedBlock{
		text: rendered,
		hits: offsetHits(b.hits, dx, dy),
	}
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
