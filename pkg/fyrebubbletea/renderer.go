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

	"github.com/fyre-project/fyre-bubbletea/pkg/fyrebridge"
)

// RenderContext carries viewport dimensions, terminal capabilities, focus state,
// animation tick, registries, caches, and collectors populated during a single render pass.
type RenderContext struct {
	Width            int
	Height           int
	ScrollOffset     int
	Profile          fyrebridge.ClientProfile
	FocusedNodeID    fyrebridge.NodeID
	Tick             int
	SelectedRows     map[fyrebridge.NodeID]int
	TextCursors      map[fyrebridge.NodeID]int
	LifecycleContext map[string]string
	IsOverlayPass    bool
	Elements         *ElementRegistry
	Modifiers        *ModifierRegistry
	ImageCache       *ImageCache
	Transitions      *NumericTransitionTracker
	Store            *Store
	BaseURL          string

	FocusableIDs      []fyrebridge.NodeID
	OverlayActions    map[fyrebridge.NodeID]string
	Diagnostics       []fyrebridge.Diagnostic
	ModalNodes        []*fyrebridge.SubtreeNode
	LiveAnnouncements []LiveAnnouncement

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
	LiveAnnouncements   []LiveAnnouncement
	ActiveLifecycleTier fyrebridge.LifecycleTemplateTier
	HasModal            bool
	HasDialog           bool
	HasFilePicker       bool
	IsFrozenSnapshot    bool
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

type nodeBox struct {
	NodeID       fyrebridge.NodeID
	X, Y, W, H   int
	ZOrder       int64
	RenderedText string
	Scroll       *fyrebridge.ScrollMetrics
}

type renderedBlock struct {
	text  string
	hits  []HitRect
	boxes []nodeBox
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
		TextCursors:      make(map[fyrebridge.NodeID]int),
		LifecycleContext: make(map[string]string),
		OverlayActions:   make(map[fyrebridge.NodeID]string),
		Elements:         defaultElementRegistry,
		palette:          buildPalette(profile),
	}
}

var defaultElementRegistry = NewElementRegistry()

// RenderSession renders a TabSession's live VML DOM tree (or frozen back-stack
// snapshot), modal/sheet overlays, VML §5 4-tier lifecycle overlays, active
// DialogRequest, and optional NodeHighlightOverlay into a crisp Bubble Tea /
// Lip Gloss string constrained to width x height, while syncing live cell rects,
// renderedText, scroll metrics, and viewport into session.Geometry.
func RenderSession(engine *Engine, session *TabSession, width, height, tick int) RenderResult {
	if width <= 0 {
		width = 80
	}
	if height <= 0 {
		height = 24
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
	ctx.ScrollOffset = session.ScrollOffset()
	ctx.SelectedRows = session.snapshotSelectedRows()
	ctx.TextCursors = session.snapshotTextCursors()
	ctx.Store = session.Store
	ctx.Transitions = session.Transitions
	ctx.BaseURL = session.CurrentURL()
	if engine != nil {
		ctx.Elements = engine.Elements
		ctx.Modifiers = engine.Modifiers
		ctx.ImageCache = engine.ImageCache
	}

	// Consume pending document-level ScrollToOp before laying out the viewport.
	if docScroll, ok := session.Store.ConsumePendingDocScroll(); ok {
		session.SetScrollOffset(int(math.Round(docScroll.Y)))
		ctx.ScrollOffset = session.ScrollOffset()
	}

	isFrozen := session.IsShowingFrozenSnapshot()
	var body *fyrebridge.SubtreeNode
	if isFrozen {
		body = unwrapBody(session.FrozenRoot())
	} else {
		body = session.Store.BodySnapshot()
	}

	var baseBlock renderedBlock
	if body != nil {
		baseBlock = renderNodeBlock(body, ctx, width)
	}

	// Consume pending ScrollIntoViewOp using exact pre-clip cell boxes.
	if siv, ok := session.Store.ConsumePendingScrollIntoView(); ok {
		if targetBox, found := findNodeBox(baseBlock.boxes, siv.NodeID); found {
			curOff := session.ScrollOffset()
			nextOff := computeScrollIntoViewOffset(targetBox.Y, targetBox.H, curOff, height, siv.Anchor)
			session.SetScrollOffset(nextOff)
		}
	}

	// Apply vertical viewport scrollOffset clipping to the base document before
	// compositing any centered overlays so overlays always sit in the visible
	// viewport and HitRects/Geometry boxes align 1:1 with (0, 0) of RenderResult.Content.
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
				text:  strings.Join(lines[effectiveScroll:end], "\n"),
				hits:  clipHits(baseBlock.hits, effectiveScroll, visibleH),
				boxes: clipBoxes(baseBlock.boxes, effectiveScroll, visibleH),
			}
		}
	}

	// Distinct Sheet vs FullScreenCover navigation presentation hints.
	switch session.PresentationHint() {
	case fyrebridge.PresentationSheet:
		sheetW := minInt(maxInt(24, width-4), 76)
		sheetTitle := SanitizeTerminalText(strings.TrimSpace(session.Title()), true)
		headerText := "━━━ SHEET ━━━"
		if !ctx.palette.unicode {
			headerText = "--- SHEET ---"
		}
		if sheetTitle != "" {
			headerText = "━━━ " + sheetTitle + " (SHEET) ━━━"
			if !ctx.palette.unicode {
				headerText = "--- " + sheetTitle + " (SHEET) ---"
			}
		}
		hdr := renderedBlock{text: ctx.palette.applyFg(lipgloss.NewStyle().Bold(true), ctx.palette.accent).Render(headerText)}
		sheetBody := joinVerticalBlocks(lipgloss.Left, 0, []renderedBlock{hdr, finalBlock})
		sheetStyle := lipgloss.NewStyle().Border(ctx.palette.roundedBorder()).Padding(0, 1).Width(sheetW)
		sheetStyle = ctx.palette.applyBg(ctx.palette.applyBorderFg(sheetStyle, ctx.palette.accent), ctx.palette.surface)
		wrapped := wrapStyleBlock(sheetStyle, sheetBody)
		finalBlock = placeBlock(width, maxInt(height, lipgloss.Height(wrapped.text)), lipgloss.Center, lipgloss.Center, wrapped)
	case fyrebridge.PresentationFullScreenCover:
		coverTitle := SanitizeTerminalText(strings.TrimSpace(session.Title()), true)
		banner := "FULL SCREEN COVER"
		if coverTitle != "" {
			banner = coverTitle + " · FULL SCREEN COVER"
		}
		hdrStyle := lipgloss.NewStyle().Bold(true).Width(maxInt(12, width)).Padding(0, 1)
		if ctx.palette.mono {
			hdrStyle = hdrStyle.Reverse(true)
		} else {
			hdrStyle = ctx.palette.applyBg(ctx.palette.applyFg(hdrStyle, ctx.palette.accentFg), ctx.palette.accent)
		}
		coverBody := joinVerticalBlocks(lipgloss.Left, 0, []renderedBlock{
			{text: hdrStyle.Render(banner)},
			finalBlock,
		})
		finalBlock = placeBlock(width, maxInt(height, lipgloss.Height(coverBody.text)), lipgloss.Left, lipgloss.Top, coverBody)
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
			modalBlock := renderModalOverlayBlock(m, ctx, width, height)
			if strings.EqualFold(attrOr(m, "presentation", ""), "fullscreencover") {
				finalBlock = placeBlock(width, maxInt(height, lipgloss.Height(modalBlock.text)), lipgloss.Left, lipgloss.Top, modalBlock)
			} else {
				finalBlock = compositeCenteredBlock(finalBlock.text, modalBlock, width, height)
			}
		}
		if len(ctx.FocusableIDs) == 0 {
			ctx.FocusableIDs = savedFocusables
		}
	}

	// VML §5 4-Tier Lifecycle Overlay / Replacement when not connected.
	showLifecycle := engine != nil && conn.Kind != fyrebridge.ConnectionConnected &&
		!(conn.Kind == fyrebridge.ConnectionLaunch && strings.TrimSpace(baseBlock.text) != "")
	if showLifecycle {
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
			overlayCtx.Elements = ctx.Elements
			overlayCtx.Modifiers = ctx.Modifiers
			overlayCtx.ImageCache = ctx.ImageCache
			overlayCtx.LifecycleContext = map[string]string{
				"errorMessage": errMsg,
				"statusCode":   statusStr,
				"failedURL":    failedURL,
				"tier":         fmt.Sprintf("Tier %d (%s)", tmpl.Tier, tmpl.Tier.String()),
			}
			overlayBlock := renderLifecycleTemplateBlock(tmpl, overlayCtx, width, height)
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
		dlgBlock := renderDialogOverlayBlock(dlg, session.DialogPromptValue(), session.DialogSelectedButton(), ctx.palette, width, height)
		finalBlock = compositeCenteredBlock(finalBlock.text, dlgBlock, width, height)
	}

	// Interactive TUI File Picker modal overlay (`fyre.filePicker`).
	hasFilePicker := false
	if engine != nil {
		if fp := engine.FilePicker(); fp != nil && fp.IsOpen() {
			hasFilePicker = true
			fpBlock := renderFilePickerOverlayBlock(fp, ctx.palette, width, height)
			finalBlock = compositeCenteredBlock(finalBlock.text, fpBlock, width, height)
		}
	}

	// Sync live GeometrySnapshot (all 14 crane_geometry_* functions) on every render!
	if session.Geometry != nil {
		vp := fyrebridge.ViewportMetrics{
			Width:         float64(width),
			Height:        float64(height),
			ScaleFactor:   1.0,
			RefreshRateHz: 60.0,
		}
		prevVP := session.Geometry.Viewport()
		session.Geometry.Reset()
		session.Geometry.UpdateViewport(vp)

		// Record root/document scroll metrics if body exists.
		if body != nil && body.ID != 0 {
			docScroll := fyrebridge.ScrollMetrics{
				OffsetX:        0,
				OffsetY:        float64(effectiveScroll),
				ContentWidth:   float64(width),
				ContentHeight:  float64(maxInt(totalLines, height)),
				ViewportWidth:  float64(width),
				ViewportHeight: float64(height),
			}
			txt := ansi.Strip(finalBlock.text)
			session.Geometry.UpdateNode(
				body.ID,
				fyrebridge.Rect{X: 0, Y: 0, Width: float64(width), Height: float64(height)},
				true,
				0,
				&docScroll,
				&txt,
			)
		}

		// Sync every tracked element box (cell rects, scroll metrics, renderedText).
		for idx, b := range finalBlock.boxes {
			if b.NodeID == 0 {
				continue
			}
			var txtPtr *string
			if b.RenderedText != "" {
				t := b.RenderedText
				txtPtr = &t
			}
			z := b.ZOrder
			if z == 0 {
				z = int64(idx + 1)
			}
			session.Geometry.UpdateNode(
				b.NodeID,
				fyrebridge.Rect{X: float64(b.X), Y: float64(b.Y), Width: float64(b.W), Height: float64(b.H)},
				true,
				z,
				b.Scroll,
				txtPtr,
			)
			if b.Scroll != nil {
				session.Geometry.UpdateScroll(b.NodeID, *b.Scroll)
			}
		}

		// Ensure interactive controls sit on top in GeometrySnapshot hit-testing.
		for idx, h := range finalBlock.hits {
			if h.NodeID == 0 {
				continue
			}
			var txtPtr *string
			if t := strings.TrimSpace(session.Store.NodeTextContent(h.NodeID)); t != "" {
				txtPtr = &t
			}
			session.Geometry.UpdateNode(
				h.NodeID,
				fyrebridge.Rect{X: float64(h.X), Y: float64(h.Y), Width: float64(h.W), Height: float64(h.H)},
				true,
				int64(1000+idx),
				nil,
				txtPtr,
			)
		}

		if engine != nil && engine.Host != nil && (prevVP.Width != vp.Width || prevVP.Height != vp.Height) {
			_ = engine.Host.SetViewport(session.ID, vp)
		}
	}

	// Composite TUI NodeHighlightOverlay when DevTools / inspector highlights a node.
	outputText := finalBlock.text
	if hiID := session.HighlightedNodeID(); hiID != 0 && session.Geometry != nil {
		outputText = RenderHighlightOverlay(outputText, session.Geometry, session.Store, hiID, width, height, ctx.palette)
	}

	if engine != nil && engine.diagnostics != nil {
		for _, d := range ctx.Diagnostics {
			engine.diagnostics.Emit(d)
		}
	}
	session.Store.SetRenderDiagnostics(ctx.Diagnostics)
	session.setLiveAnnouncements(ctx.LiveAnnouncements)
	session.updateRenderMetadata(ctx.FocusableIDs, ctx.OverlayActions, activeTier)

	return RenderResult{
		Content:             outputText,
		HitRects:            append([]HitRect(nil), finalBlock.hits...),
		TotalLines:          totalLines,
		ScrollOffset:        effectiveScroll,
		FocusableIDs:        append([]fyrebridge.NodeID(nil), ctx.FocusableIDs...),
		Diagnostics:         append([]fyrebridge.Diagnostic(nil), ctx.Diagnostics...),
		LiveAnnouncements:   append([]LiveAnnouncement(nil), ctx.LiveAnnouncements...),
		ActiveLifecycleTier: activeTier,
		HasModal:            hasModal,
		HasDialog:           dlg != nil,
		HasFilePicker:       hasFilePicker,
		IsFrozenSnapshot:    isFrozen,
	}
}

func unwrapBody(root *fyrebridge.SubtreeNode) *fyrebridge.SubtreeNode {
	if root == nil {
		return nil
	}
	if root.Kind == fyrebridge.NodeKindElement && root.Tag == "vml" {
		for _, ch := range root.Children {
			if ch != nil && ch.Kind == fyrebridge.NodeKindElement && ch.Tag == "body" {
				return ch
			}
		}
	}
	return root
}

func findNodeBox(boxes []nodeBox, id fyrebridge.NodeID) (nodeBox, bool) {
	for i := len(boxes) - 1; i >= 0; i-- {
		if boxes[i].NodeID == id {
			return boxes[i], true
		}
	}
	return nodeBox{}, false
}

func computeScrollIntoViewOffset(targetY, targetH, curOffset, viewportH int, anchor fyrebridge.ScrollAnchor) int {
	if viewportH <= 0 {
		return curOffset
	}
	switch anchor {
	case fyrebridge.ScrollAnchorTop, fyrebridge.ScrollAnchorLeading:
		return maxInt(0, targetY)
	case fyrebridge.ScrollAnchorCenter:
		return maxInt(0, targetY-(viewportH-targetH)/2)
	case fyrebridge.ScrollAnchorBottom, fyrebridge.ScrollAnchorTrailing:
		return maxInt(0, targetY+targetH-viewportH)
	default: // nearest
		if targetY < curOffset {
			return maxInt(0, targetY)
		}
		if targetY+targetH > curOffset+viewportH {
			return maxInt(0, targetY+targetH-viewportH)
		}
		return curOffset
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
		blk := renderVStackBlock(node, ctx, maxWidth, 1)
		return attachNodeBox(node, blk)
	}

	// Honor WAI-ARIA `aria-hidden="true"` by omitting the element and subtree from
	// presentation, focus order, and geometry.
	if isARIAHidden(node) {
		return renderedBlock{}
	}

	// Defer open Modal/Popup elements to the top-level compositor pass.
	if node.Tag == "Modal" || node.Tag == "Popup" {
		if isNodeVisible(node) {
			ctx.ModalNodes = append(ctx.ModalNodes, node)
		}
		return renderedBlock{}
	}

	// Record WAI-ARIA live-region announcements for the TUI status bar.
	aria := ParseARIA(node, ctx.Elements)
	if aria.Live == "polite" || aria.Live == "assertive" {
		ann := aria.Label
		if ann == "" {
			ann = aria.ValueText
		}
		if ann == "" {
			ann = normalizeInlineWhitespace(node.TextContent())
		}
		if ann != "" {
			ctx.LiveAnnouncements = append(ctx.LiveAnnouncements, LiveAnnouncement{
				NodeID:     node.ID,
				Politeness: aria.Live,
				Text:       ann,
			})
		}
	}

	// Check custom ElementRegistry first (runs inside panic-recovering FYRE-VIEW-001 boundary).
	if ctx.Elements != nil {
		if _, customRenderer, ok := ctx.Elements.LookupCustom(node.Tag); ok {
			blk := renderCustomWithFaultBoundary(node, customRenderer, ctx, maxWidth)
			return attachNodeBox(node, blk)
		}
	}

	var blk renderedBlock
	switch node.Tag {
	// Layouts
	case "VStack", "Column", "Group":
		blk = renderVStackBlock(node, ctx, maxWidth, 0)
	case "LazyVStack":
		blk = renderLazyVStackBlock(node, ctx, maxWidth)
	case "HStack", "Row":
		blk = renderHStackBlock(node, ctx, maxWidth)
	case "ZStack", "Overlay":
		blk = renderZStackBlock(node, ctx, maxWidth)
	case "Center":
		blk = renderCenterBlock(node, ctx, maxWidth)
	case "Clear":
		blk = renderClearBlock(node, ctx, maxWidth)
	case "Box", "Card", "Panel", "Block", "Section":
		blk = renderBoxBlock(node, ctx, maxWidth)
	case "Grid":
		blk = renderGridBlock(node, ctx, maxWidth)
	case "Spacer":
		blk = renderedBlock{text: renderSpacer(node, ctx)}
	case "Divider", "Rule":
		blk = renderedBlock{text: renderDivider(node, ctx, maxWidth)}
	case "ScrollView", "Viewport":
		blk = renderScrollViewBlock(node, ctx, maxWidth)

	// Typography & Media
	case "Text", "Paragraph":
		blk = renderTextBlock(node, ctx, maxWidth)
	case "Heading":
		blk = renderHeadingBlock(node, ctx, maxWidth)
	case "Label":
		blk = renderLabelBlock(node, ctx, maxWidth)
	case "Span":
		blk = renderInlineSpanBlock(node, ctx)
	case "Markdown":
		blk = renderedBlock{text: renderMarkdown(node, ctx, maxWidth)}
	case "Badge", "Tag":
		blk = renderedBlock{text: renderBadge(node, ctx)}
	case "Code":
		blk = renderedBlock{text: renderCode(node, ctx, maxWidth)}
	case "Image":
		blk = renderImageBlock(node, ctx, maxWidth)
	case "AsyncImage":
		blk = renderAsyncImageBlock(node, ctx, maxWidth)

	// Interactive Controls
	case "Button":
		blk = renderButtonBlock(node, ctx, maxWidth)
	case "TextInput", "TextField", "Input":
		blk = renderTextInputBlock(node, ctx, maxWidth)
	case "TextArea":
		blk = renderTextAreaBlock(node, ctx, maxWidth)
	case "SearchBar", "SearchInput":
		blk = renderSearchBarBlock(node, ctx, maxWidth)
	case "Checkbox", "Toggle", "Switch":
		blk = renderToggleBlock(node, ctx, maxWidth)
	case "RadioGroup":
		blk = renderRadioGroupBlock(node, ctx, maxWidth)
	case "RadioItem", "Radio":
		blk = renderRadioItemBlock(node, ctx, maxWidth, false)
	case "Slider":
		blk = renderSliderBlock(node, ctx, maxWidth)
	case "Stepper":
		blk = renderStepperBlock(node, ctx, maxWidth)
	case "NumberInput":
		blk = renderNumberInputBlock(node, ctx, maxWidth)
	case "Select":
		blk = renderSelectBlock(node, ctx, maxWidth)
	case "Option":
		blk = renderOptionBlock(node, ctx, maxWidth)
	case "Tabs":
		blk = renderTabsBlock(node, ctx, maxWidth)
	case "Tab":
		blk = renderVStackBlock(node, ctx, maxWidth, 0)
	case "Link":
		blk = renderLinkBlock(node, ctx, maxWidth)

	// Data, Graphics & Motion
	case "List":
		blk = renderListBlock(node, ctx, maxWidth)
	case "ListItem":
		blk = renderListItemBlock(node, ctx, maxWidth, false, -1)
	case "Table":
		blk = renderTableBlock(node, ctx, maxWidth)
	case "Cell", "Header":
		blk = renderTextBlock(node, ctx, maxWidth)
	case "Progress", "Gauge":
		blk = renderedBlock{text: renderProgress(node, ctx, maxWidth)}
	case "LineGauge":
		blk = renderedBlock{text: renderLineGauge(node, ctx, maxWidth)}
	case "Canvas":
		blk = renderCanvasBlock(node, ctx, maxWidth)
	case "CanvasLine", "CanvasRect", "CanvasCircle", "CanvasWave", "CanvasOrbit":
		// Canvas child primitives are consumed directly by <Canvas>.
		return renderedBlock{}
	case "Sparkline":
		blk = renderedBlock{text: renderSparkline(node, ctx, maxWidth)}
	case "BarChart":
		blk = renderedBlock{text: renderBarChart(node, ctx, maxWidth)}
	case "Bar":
		blk = renderedBlock{text: renderSingleBar(node, ctx, maxWidth)}
	case "Spinner":
		blk = renderedBlock{text: renderSpinner(node, ctx, maxWidth)}
	case "PhaseAnimator":
		blk = renderedBlock{text: renderPhaseAnimator(node, ctx, maxWidth)}
	case "AnimatedCounter":
		blk = renderedBlock{text: renderAnimatedCounter(node, ctx, maxWidth)}

	default:
		// Fault isolation: emit FYRE-TAG-002 when only casing differs from a registered tag,
		// otherwise emit FYRE-TAG-001, and render a resilient fallback.
		reg := ctx.Elements
		if reg == nil {
			reg = defaultSuggestRegistry
		}
		if canon, ok := reg.SuggestTag(node.Tag); ok {
			ctx.Diagnostics = append(ctx.Diagnostics, fyrebridge.Diagnostic{
				Severity: fyrebridge.DiagnosticWarning,
				Code:     fyrebridge.DiagTagCasing,
				Message:  fmt.Sprintf("unknown tag <%s> — did you mean <%s>? VML element tags are case-sensitive", node.Tag, canon),
				NodeID:   node.ID,
			})
		} else {
			ctx.Diagnostics = append(ctx.Diagnostics, fyrebridge.Diagnostic{
				Severity: fyrebridge.DiagnosticWarning,
				Code:     fyrebridge.DiagTagUnknown,
				Message:  fmt.Sprintf("unknown Bubble Tea VML element <%s>; rendered with fault-isolated fallback", node.Tag),
				NodeID:   node.ID,
			})
		}
		blk = renderFallbackElementBlock(node, ctx, maxWidth)
	}
	return attachNodeBox(node, blk)
}

var defaultSuggestRegistry = NewElementRegistry()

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
	if isARIADisabled(node) || isARIAHidden(node) {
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
		TagName:    node.Tag,
		Focused:    isFocused(node, ctx),
		ColorDepth: ctx.Profile.ColorDepth,
		Unicode:    ctx.Profile.Unicode,
		Registry:   ctx.Modifiers,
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
		return []string{raw}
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
	if gap > 16 {
		gap = 16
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

func computeRowWindow(totalRows, anchorRow, windowSize int) (start, end int) {
	if windowSize <= 0 {
		windowSize = 24
	}
	if totalRows <= windowSize {
		return 0, totalRows
	}
	if anchorRow < 0 {
		anchorRow = 0
	}
	if anchorRow >= totalRows {
		anchorRow = totalRows - 1
	}
	start = anchorRow - windowSize/3
	if start < 0 {
		start = 0
	}
	if start+windowSize > totalRows {
		start = totalRows - windowSize
	}
	return start, start + windowSize
}

func viewportRowWindowSize(ctx *RenderContext) int {
	h := 24
	if ctx != nil && ctx.Height > 0 {
		h = ctx.Height + 4
	}
	if h < 24 {
		h = 24
	}
	if h > 64 {
		h = 64
	}
	return h
}

func renderLazyVStackBlock(node *fyrebridge.SubtreeNode, ctx *RenderContext, maxWidth int) renderedBlock {
	style, hints := resolveNodeStyle(node, lipgloss.NewStyle(), ctx)

	gap := 0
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
	if gap > 16 {
		gap = 16
	}

	align := parseHorizontalPos(attrOr(node, "alignment", hints.Align))
	blockW, innerW := computeContainerWidths(style, hints, maxWidth, false)

	visual := make([]*fyrebridge.SubtreeNode, 0, len(node.Children))
	for _, ch := range node.Children {
		if ch == nil {
			continue
		}
		if ch.Kind == fyrebridge.NodeKindText && strings.TrimSpace(ch.Text) == "" {
			continue
		}
		visual = append(visual, ch)
	}
	if len(visual) == 0 {
		return renderedBlock{}
	}

	windowSize := viewportRowWindowSize(ctx)
	anchor := 0
	if ctx != nil {
		if idx, ok := ctx.SelectedRows[node.ID]; ok && idx >= 0 {
			anchor = idx
		} else if ctx.Store != nil && node.ID != 0 {
			if pos, ok := ctx.Store.ScrollPosition(node.ID); ok && pos.Y > 0 {
				anchor = int(math.Round(pos.Y))
			}
		}
		if anchor == 0 && ctx.ScrollOffset > 0 {
			anchor = ctx.ScrollOffset
		}
	}
	start, end := computeRowWindow(len(visual), anchor, windowSize)
	parts := make([]renderedBlock, 0, (end-start)+2)
	if start > 0 {
		note := fmt.Sprintf("… %d items above", start)
		parts = append(parts, renderedBlock{text: ctx.palette.applyFg(lipgloss.NewStyle().Faint(true), ctx.palette.fgMuted).Render(note)})
	}
	for i := start; i < end; i++ {
		rendered := renderNodeBlock(visual[i], ctx, innerW)
		if rendered.text == "" && visual[i].Tag != "Spacer" {
			continue
		}
		parts = append(parts, rendered)
	}
	if end < len(visual) {
		note := fmt.Sprintf("… %d items below", len(visual)-end)
		parts = append(parts, renderedBlock{text: ctx.palette.applyFg(lipgloss.NewStyle().Faint(true), ctx.palette.fgMuted).Render(note)})
	}
	content := joinVerticalBlocks(align, gap, parts)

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
	if gap > 16 {
		gap = 16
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
			if n > 16 {
				n = 16
			}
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
	if gap > 16 {
		gap = 16
	}

	var sections []renderedBlock
	if title := SanitizeTerminalText(attrOr(node, "title", ""), true); title != "" {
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
	if reqCols > 16 {
		reqCols = 16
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
	if gap > 16 {
		gap = 16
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

func renderSpacer(node *fyrebridge.SubtreeNode, ctx *RenderContext) string {
	sa := NewSafeAttributes(node, ctx)
	size := sa.Int("size", 1, 0, 64)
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

	label := SanitizeTerminalText(attrOr(node, "label", attrOr(node, "title", "")), true)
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
	if ctx.Store != nil && node.ID != 0 {
		if pos, ok := ctx.Store.ScrollPosition(node.ID); ok && pos.Y >= 0 {
			scrollOff = int(math.Round(pos.Y))
		}
	}
	if scrollOff == 0 {
		if oAttr, ok := node.Attr("offset"); ok {
			if n, err := strconv.Atoi(strings.TrimSpace(oAttr)); err == nil && n > 0 {
				scrollOff = n
			}
		} else if oAttr, ok := node.Attr("scrollOffset"); ok {
			if n, err := strconv.Atoi(strings.TrimSpace(oAttr)); err == nil && n > 0 {
				scrollOff = n
			}
		}
	}

	totalW, totalH := lipgloss.Size(content.text)
	visibleH := totalH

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
		visibleH = len(sliced)
		if maxH > 0 && len(sliced) > maxH {
			visibleH = maxH - 1
			visible := append([]string(nil), sliced[:visibleH]...)
			more := fmt.Sprintf("… %d more lines", len(sliced)-visibleH)
			visible = append(visible, ctx.palette.applyFg(lipgloss.NewStyle().Faint(true), ctx.palette.fgMuted).Render(more))
			content.text = strings.Join(visible, "\n")
			content.hits = clipHits(content.hits, scrollOff, visibleH)
			content.boxes = clipBoxes(content.boxes, scrollOff, visibleH)
		} else {
			content.text = strings.Join(sliced, "\n")
			content.hits = clipHits(content.hits, scrollOff, visibleH)
			content.boxes = clipBoxes(content.boxes, scrollOff, visibleH)
		}
	}

	var out renderedBlock
	if hasBoxVisuals(style, hints) {
		if hints.Width > 0 || hints.HasBorder {
			style = style.Width(blockW)
		}
		out = wrapStyleBlock(style, content)
	} else {
		out = content
	}

	if node.ID != 0 {
		outW, outH := lipgloss.Size(out.text)
		scrollCopy := fyrebridge.ScrollMetrics{
			OffsetX:        0,
			OffsetY:        float64(scrollOff),
			ContentWidth:   float64(maxInt(totalW, innerW)),
			ContentHeight:  float64(totalH),
			ViewportWidth:  float64(innerW),
			ViewportHeight: float64(maxInt(visibleH, 1)),
		}
		selfBox := nodeBox{
			NodeID:       node.ID,
			X:            0,
			Y:            0,
			W:            outW,
			H:            outH,
			RenderedText: clampRenderedText(out.text),
			Scroll:       &scrollCopy,
		}
		out.boxes = append([]nodeBox{selfBox}, out.boxes...)
	}
	return out
}

func renderZStackBlock(node *fyrebridge.SubtreeNode, ctx *RenderContext, maxWidth int) renderedBlock {
	style, hints := resolveNodeStyle(node, lipgloss.NewStyle(), ctx)
	blockW, innerW := computeContainerWidths(style, hints, maxWidth, hints.HasBorder)

	children := make([]renderedBlock, 0, len(node.Children))
	maxW, maxH := 0, 0
	for _, ch := range node.Children {
		if ch == nil || (ch.Kind == fyrebridge.NodeKindText && strings.TrimSpace(ch.Text) == "") {
			continue
		}
		r := renderNodeBlock(ch, ctx, innerW)
		if r.text == "" {
			continue
		}
		w, h := lipgloss.Size(r.text)
		if w > maxW {
			maxW = w
		}
		if h > maxH {
			maxH = h
		}
		children = append(children, r)
	}
	if len(children) == 0 {
		return renderedBlock{}
	}
	if len(children) == 1 {
		if hasBoxVisuals(style, hints) {
			if hints.Width > 0 || hints.HasBorder {
				style = style.Width(blockW)
			}
			return wrapStyleBlock(style, children[0])
		}
		return children[0]
	}

	hAlign := parseHorizontalPos(attrOr(node, "alignment", hints.Align))
	vAlign := parseVerticalPos(attrOr(node, "valign", hints.AlignVertical))

	layers := make([]*lipgloss.Layer, 0, len(children))
	var hits []HitRect
	var boxes []nodeBox
	for i, ch := range children {
		cw, chH := lipgloss.Size(ch.text)
		dx := 0
		if gapW := maxW - cw; gapW > 0 {
			switch hAlign {
			case lipgloss.Center:
				dx = gapW / 2
			case lipgloss.Right:
				dx = gapW
			}
		}
		dy := 0
		if gapH := maxH - chH; gapH > 0 {
			switch vAlign {
			case lipgloss.Center:
				dy = gapH / 2
			case lipgloss.Bottom:
				dy = gapH
			}
		}
		layers = append(layers, lipgloss.NewLayer(ch.text).X(dx).Y(dy).Z(i*2))
		if len(ch.hits) > 0 {
			hits = append(hits, offsetHits(ch.hits, dx, dy)...)
		}
		if len(ch.boxes) > 0 {
			shifted := offsetBoxes(ch.boxes, dx, dy)
			for j := range shifted {
				shifted[j].ZOrder += int64(i * 2)
			}
			boxes = append(boxes, shifted...)
		}
	}
	comp := lipgloss.NewCompositor(layers...)
	out := renderedBlock{
		text:  comp.Render(),
		hits:  hits,
		boxes: boxes,
	}
	if hasBoxVisuals(style, hints) {
		if hints.Width > 0 || hints.HasBorder {
			style = style.Width(blockW)
		}
		return wrapStyleBlock(style, out)
	}
	return out
}

func renderCenterBlock(node *fyrebridge.SubtreeNode, ctx *RenderContext, maxWidth int) renderedBlock {
	style, hints := resolveNodeStyle(node, lipgloss.NewStyle(), ctx)
	blockW, innerW := computeContainerWidths(style, hints, maxWidth, true)
	inner := renderVerticalChildrenBlock(node.Children, ctx, innerW, 0, lipgloss.Center)
	if inner.text == "" {
		return renderedBlock{}
	}
	_, h := lipgloss.Size(inner.text)
	targetH := h
	if hints.Height > targetH {
		targetH = hints.Height
	}
	if hAttr, ok := node.Attr("height"); ok {
		if n, err := strconv.Atoi(strings.TrimSpace(hAttr)); err == nil && n > targetH {
			targetH = n
		}
	}
	placed := placeBlock(innerW, targetH, lipgloss.Center, lipgloss.Center, inner)
	if hasBoxVisuals(style, hints) {
		if hints.Width > 0 || hints.HasBorder {
			style = style.Width(blockW)
		}
		return wrapStyleBlock(style, placed)
	}
	return placed
}

func renderClearBlock(node *fyrebridge.SubtreeNode, ctx *RenderContext, maxWidth int) renderedBlock {
	sa := NewSafeAttributes(node, ctx)
	w := sa.Int("width", maxWidth, 1, maxInt(1, maxWidth))
	h := sa.Int("height", 1, 1, 64)
	row := strings.Repeat(" ", w)
	lines := make([]string, h)
	for i := range lines {
		lines[i] = row
	}
	return renderedBlock{text: strings.Join(lines, "\n")}
}

func renderHeadingBlock(node *fyrebridge.SubtreeNode, ctx *RenderContext, maxWidth int) renderedBlock {
	pal := ctx.palette
	sa := NewSafeAttributes(node, ctx)
	level := sa.Int("level", 1, 1, 6)

	base := lipgloss.NewStyle().Bold(true)
	switch level {
	case 1:
		base = pal.applyFg(base.Underline(true), pal.accent)
	case 2:
		base = pal.applyFg(base, pal.info)
	case 3:
		base = pal.applyFg(base, pal.fg)
	default:
		base = pal.applyFg(base, pal.fgMuted)
	}
	style, hints := resolveNodeStyle(node, base, ctx)
	raw := normalizeInlineWhitespace(node.TextContent())
	if raw == "" {
		raw = SanitizeTerminalText(attrOr(node, "title", attrOr(node, "label", "")), true)
	}
	blockW, _ := computeContainerWidths(style, hints, maxWidth, false)
	if hints.Width > 0 || hints.HasBorder {
		style = style.Width(blockW)
	} else {
		style = style.MaxWidth(maxWidth)
	}
	return renderedBlock{text: style.Render(raw)}
}

func renderLabelBlock(node *fyrebridge.SubtreeNode, ctx *RenderContext, maxWidth int) renderedBlock {
	pal := ctx.palette
	iconName := attrOr(node, "icon", attrOr(node, "systemName", ""))
	text := normalizeInlineWhitespace(node.TextContent())
	if text == "" {
		text = SanitizeTerminalText(attrOr(node, "title", attrOr(node, "label", "")), true)
	}

	base := pal.applyFg(lipgloss.NewStyle(), pal.fg)
	if cStr := attrOr(node, "color", ""); cStr != "" {
		if c, ok := parseColorValue(cStr); ok {
			base = pal.applyFg(base, c)
		}
	}
	style, _ := resolveNodeStyle(node, base, ctx)
	if iconName != "" {
		glyph := ResolveSystemIcon(iconName, pal.unicode)
		iconStyled := pal.applyFg(lipgloss.NewStyle().Bold(true), pal.accent).Render(glyph)
		if text != "" {
			return renderedBlock{text: lipgloss.NewStyle().MaxWidth(maxWidth).Render(iconStyled + " " + style.Render(text))}
		}
		return renderedBlock{text: iconStyled}
	}
	return renderedBlock{text: style.MaxWidth(maxWidth).Render(text)}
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
			raw = SanitizeTerminalText(val, true)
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
	var boxes []nodeBox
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
				piece = attachNodeBox(ch, renderInlineSpanBlock(ch, ctx))
			case "Badge", "Tag":
				piece = attachNodeBox(ch, renderedBlock{text: renderBadge(ch, ctx)})
			case "Code":
				piece = attachNodeBox(ch, renderedBlock{text: renderInlineCode(ch, ctx)})
			case "Link":
				piece = attachNodeBox(ch, renderLinkBlock(ch, ctx, ctx.Width))
			default:
				piece = renderNodeBlock(ch, ctx, ctx.Width)
			}
			if len(piece.hits) > 0 {
				hits = append(hits, offsetHits(piece.hits, curX, 0)...)
			}
			if len(piece.boxes) > 0 {
				boxes = append(boxes, offsetBoxes(piece.boxes, curX, 0)...)
			}
			sb.WriteString(piece.text)
			curX += lipgloss.Width(piece.text)
		}
	}
	return renderedBlock{text: sb.String(), hits: hits, boxes: boxes}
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
			return renderedBlock{text: style.Render(SanitizeTerminalText(val, true))}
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
	label := SanitizeTerminalText(strings.TrimSpace(node.TextContent()), true)
	if label == "" {
		label = SanitizeTerminalText(attrOr(node, "label", ""), true)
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
	return style.Render(SanitizeTerminalText(strings.TrimSpace(node.TextContent()), true))
}

func renderCode(node *fyrebridge.SubtreeNode, ctx *RenderContext, maxWidth int) string {
	raw := SanitizeTerminalText(strings.Trim(node.TextContent(), "\n"), false)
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
	raw := SanitizeTerminalText(node.TextContent(), false)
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
	disabled := isARIADisabled(node)
	variant := strings.ToLower(attrOr(node, "variant", "secondary"))

	label := SanitizeTerminalText(strings.TrimSpace(node.TextContent()), true)
	if label == "" {
		label = SanitizeTerminalText(attrOr(node, "label", "Button"), true)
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
	disabled := isARIADisabled(node)
	label := SanitizeTerminalText(attrOr(node, "label", ""), true)
	placeholder := SanitizeTerminalText(attrOr(node, "placeholder", "Type here..."), true)
	isPassword := isTruthyExplicit(node, "password") || strings.EqualFold(attrOr(node, "type", ""), "password")

	val := ""
	if node.ControlState != nil && node.ControlState.Kind == fyrebridge.ControlStateText {
		val = node.ControlState.Text
	} else if v, ok := node.Attr("value"); ok {
		val = v
	}
	val = SanitizeTerminalText(val, true)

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

	valStyle := pal.applyFg(lipgloss.NewStyle(), pal.fg)
	if disabled {
		valStyle = valStyle.Faint(true)
	}
	curStyle := pal.applyFg(lipgloss.NewStyle().Bold(true), pal.borderFocus)

	var inner string
	if displayVal == "" {
		phStyle := pal.applyFg(lipgloss.NewStyle().Faint(true), pal.fgSubtle)
		if focused && !disabled {
			inner = curStyle.Render(cursor) + phStyle.Render(placeholder)
		} else {
			inner = phStyle.Render(placeholder)
		}
	} else {
		pos := textCursorPos(ctx, node.ID, len([]rune(displayVal)))
		inner = renderTextWithCursor(displayVal, pos, focused && !disabled, valStyle, curStyle, cursor, pal)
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

func renderTextAreaBlock(node *fyrebridge.SubtreeNode, ctx *RenderContext, maxWidth int) renderedBlock {
	registerFocusable(node, ctx)

	pal := ctx.palette
	focused := isFocused(node, ctx)
	disabled := isARIADisabled(node)
	sa := NewSafeAttributes(node, ctx)
	label := SanitizeTerminalText(attrOr(node, "label", ""), true)
	placeholder := SanitizeTerminalText(attrOr(node, "placeholder", "Enter text..."), true)

	val := ""
	if node.ControlState != nil && node.ControlState.Kind == fyrebridge.ControlStateText {
		val = node.ControlState.Text
	} else if v, ok := node.Attr("value"); ok {
		val = v
	} else if txt := strings.TrimSpace(node.TextContent()); txt != "" {
		val = txt
	}
	val = SanitizeTerminalText(val, false)

	rows := sa.Int("rows", 4, 2, 24)
	areaW := minInt(maxWidth, sa.Int("width", minInt(maxWidth, 56), 14, maxInt(14, maxWidth)))

	cursor := ""
	if focused && !disabled {
		if pal.unicode {
			cursor = "█"
		} else {
			cursor = "_"
		}
	}

	var lines []string
	cursorLineIdx := 0
	if val == "" {
		phStyle := pal.applyFg(lipgloss.NewStyle().Faint(true), pal.fgSubtle)
		if focused && !disabled {
			curStyle := pal.applyFg(lipgloss.NewStyle().Bold(true), pal.borderFocus)
			lines = []string{curStyle.Render(cursor) + phStyle.Render(placeholder)}
		} else {
			lines = []string{phStyle.Render(placeholder)}
		}
	} else {
		runes := []rune(val)
		pos := textCursorPos(ctx, node.ID, len(runes))
		spans := computeRuneLines(runes)
		curLine, curCol := lineIndexForCursor(spans, pos)
		cursorLineIdx = curLine

		valStyle := pal.applyFg(lipgloss.NewStyle(), pal.fg)
		if disabled {
			valStyle = valStyle.Faint(true)
		}
		curStyle := pal.applyFg(lipgloss.NewStyle().Bold(true), pal.borderFocus)
		for i, sp := range spans {
			ln := string(runes[sp.start:sp.end])
			if i == curLine && cursor != "" {
				lines = append(lines, renderTextWithCursor(ln, curCol, true, valStyle, curStyle, cursor, pal))
			} else {
				lines = append(lines, valStyle.Render(ln))
			}
		}
	}
	for len(lines) < rows {
		lines = append(lines, "")
	}
	if len(lines) > rows {
		startLine := 0
		if cursorLineIdx >= rows {
			startLine = cursorLineIdx - rows + 1
		}
		if startLine+rows > len(lines) {
			startLine = len(lines) - rows
		}
		lines = lines[startLine : startLine+rows]
	}

	borderColor := pal.border
	if focused {
		borderColor = pal.borderFocus
	}
	boxBase := lipgloss.NewStyle().Border(pal.roundedBorder()).Padding(0, 1).Width(areaW)
	boxBase = pal.applyBorderFg(boxBase, borderColor)
	style, hints := resolveNodeStyle(node, boxBase, ctx)
	if hints.Width > 0 {
		style = style.Width(minInt(maxWidth, hints.Width))
	}

	field := style.Render(strings.Join(lines, "\n"))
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

func renderSearchBarBlock(node *fyrebridge.SubtreeNode, ctx *RenderContext, maxWidth int) renderedBlock {
	registerFocusable(node, ctx)

	pal := ctx.palette
	focused := isFocused(node, ctx)
	disabled := isARIADisabled(node)
	placeholder := SanitizeTerminalText(attrOr(node, "placeholder", "Search..."), true)

	val := ""
	if node.ControlState != nil && node.ControlState.Kind == fyrebridge.ControlStateText {
		val = node.ControlState.Text
	} else if v, ok := node.Attr("value"); ok {
		val = v
	}
	val = SanitizeTerminalText(val, true)

	icon := ResolveSystemIcon("magnifyingglass", pal.unicode)
	iconRendered := pal.applyFg(lipgloss.NewStyle().Bold(true), pal.info).Render(icon)

	cursor := ""
	if focused && !disabled {
		if pal.unicode {
			cursor = "█"
		} else {
			cursor = "_"
		}
	}

	var body string
	if val == "" {
		phStyle := pal.applyFg(lipgloss.NewStyle().Faint(true), pal.fgSubtle)
		if focused && !disabled {
			curStyle := pal.applyFg(lipgloss.NewStyle().Bold(true), pal.borderFocus)
			body = curStyle.Render(cursor) + phStyle.Render(placeholder)
		} else {
			body = phStyle.Render(placeholder)
		}
	} else {
		valStyle := pal.applyFg(lipgloss.NewStyle(), pal.fg)
		if disabled {
			valStyle = valStyle.Faint(true)
		}
		curStyle := pal.applyFg(lipgloss.NewStyle().Bold(true), pal.borderFocus)
		pos := textCursorPos(ctx, node.ID, len([]rune(val)))
		body = renderTextWithCursor(val, pos, focused && !disabled, valStyle, curStyle, cursor, pal)
	}

	searchW := minInt(maxWidth, 48)
	if wAttr, ok := node.Attr("width"); ok {
		if n, err := strconv.Atoi(strings.TrimSpace(wAttr)); err == nil && n >= 14 {
			searchW = minInt(maxWidth, n)
		}
	}
	borderColor := pal.border
	if focused {
		borderColor = pal.borderFocus
	}
	boxBase := lipgloss.NewStyle().Border(pal.roundedBorder()).Padding(0, 1).Width(searchW)
	boxBase = pal.applyBorderFg(boxBase, borderColor)
	style, hints := resolveNodeStyle(node, boxBase, ctx)
	if hints.Width > 0 {
		style = style.Width(minInt(maxWidth, hints.Width))
	}
	rendered := style.Render(iconRendered + " " + body)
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
	disabled := isARIADisabled(node)

	checked := false
	if node.ControlState != nil && node.ControlState.Kind == fyrebridge.ControlStateBool {
		checked = node.ControlState.Bool
	} else if v, ok := node.Attr("checked"); ok {
		checked = isTruthyAttr(v)
	} else if v, ok := node.Attr("isOn"); ok {
		checked = isTruthyAttr(v)
	} else if v, ok := node.Attr("aria-checked"); ok {
		checked = isTruthyAttr(v)
	}

	label := SanitizeTerminalText(strings.TrimSpace(node.TextContent()), true)
	if label == "" {
		label = SanitizeTerminalText(attrOr(node, "label", node.Tag), true)
	}

	var glyph string
	switch node.Tag {
	case "Switch":
		if pal.unicode {
			if checked {
				glyph = pal.applyFg(lipgloss.NewStyle().Bold(true), pal.success).Render("━━● ON ")
			} else {
				glyph = pal.applyFg(lipgloss.NewStyle().Faint(true), pal.fgMuted).Render("○━━ OFF")
			}
		} else {
			if checked {
				glyph = "[==O ON ]"
			} else {
				glyph = "[O== OFF]"
			}
		}
	case "Toggle":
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
	default:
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
		if node.Tag == "Toggle" || node.Tag == "Switch" {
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
	if lbl := SanitizeTerminalText(attrOr(node, "label", ""), true); lbl != "" {
		parts = append(parts, renderedBlock{text: pal.applyFg(lipgloss.NewStyle().Bold(true), pal.fgMuted).Render(lbl)})
	}
	for _, ch := range node.Children {
		if ch == nil || ch.Kind != fyrebridge.NodeKindElement {
			continue
		}
		if ch.Tag == "RadioItem" || ch.Tag == "Radio" {
			itemVal := attrOr(ch, "value", strings.TrimSpace(ch.TextContent()))
			isSel := itemVal != "" && itemVal == selectedVal
			if !isSel && selectedVal == "" {
				if v, ok := ch.Attr("selected"); ok && isTruthyAttr(v) {
					isSel = true
				} else if v, ok := ch.Attr("checked"); ok && isTruthyAttr(v) {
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
	disabled := isARIADisabled(node)
	if !selected {
		if node.ControlState != nil && node.ControlState.Kind == fyrebridge.ControlStateBool {
			selected = node.ControlState.Bool
		} else if v, ok := node.Attr("selected"); ok && isTruthyAttr(v) {
			selected = true
		} else if v, ok := node.Attr("checked"); ok && isTruthyAttr(v) {
			selected = true
		} else if v, ok := node.Attr("aria-checked"); ok && isTruthyAttr(v) {
			selected = true
		}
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

	label := SanitizeTerminalText(strings.TrimSpace(node.TextContent()), true)
	if label == "" {
		label = SanitizeTerminalText(attrOr(node, "label", attrOr(node, "value", "Option")), true)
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
	disabled := isARIADisabled(node)

	val, minV, maxV := extractNumericRange(node)
	ratio := 0.0
	if maxV > minV {
		ratio = (val - minV) / (maxV - minV)
	}
	ratio = clampFloat(ratio, 0, 1)

	label := SanitizeTerminalText(attrOr(node, "label", ""), true)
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
	disabled := isARIADisabled(node)
	val, _, _ := extractNumericRange(node)

	label := SanitizeTerminalText(attrOr(node, "label", ""), true)
	unit := SanitizeTerminalText(attrOr(node, "unit", ""), true)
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

func renderNumberInputBlock(node *fyrebridge.SubtreeNode, ctx *RenderContext, maxWidth int) renderedBlock {
	registerFocusable(node, ctx)
	pal := ctx.palette
	focused := isFocused(node, ctx)
	disabled := isARIADisabled(node)
	val, _, _ := extractNumericRange(node)

	label := SanitizeTerminalText(attrOr(node, "label", ""), true)
	unit := SanitizeTerminalText(attrOr(node, "unit", ""), true)
	cursor := "  "
	if focused {
		if pal.unicode {
			cursor = pal.applyFg(lipgloss.NewStyle().Bold(true), pal.borderFocus).Render("▸ ")
		} else {
			cursor = "> "
		}
	}

	minus := "[-]"
	plus := "[+]"
	if pal.unicode {
		minus = "[−]"
	}
	btnStyle := pal.applyBg(pal.applyFg(lipgloss.NewStyle().Bold(true), pal.fg), pal.secondary)
	if focused {
		btnStyle = pal.applyBg(pal.applyFg(lipgloss.NewStyle().Bold(true), lipgloss.Color("#0B1120")), pal.borderFocus)
	}
	borderColor := pal.border
	if focused {
		borderColor = pal.borderFocus
	}
	numBox := pal.applyBorderFg(lipgloss.NewStyle().Border(pal.roundedBorder()).Padding(0, 1), borderColor)
	numRendered := numBox.Render(pal.applyFg(lipgloss.NewStyle().Bold(true), pal.accent).Render(fmt.Sprintf("%g%s", val, unit)))

	minusRendered := btnStyle.Render(minus)
	plusRendered := btnStyle.Render(plus)

	row := lipgloss.JoinHorizontal(lipgloss.Center, cursor, minusRendered, " ", numRendered, " ", plusRendered)
	rendered := row
	lblH := 0
	if label != "" {
		lblStyle := pal.applyFg(lipgloss.NewStyle().Bold(focused), pal.fgMuted)
		if focused {
			lblStyle = pal.applyFg(lblStyle, pal.borderFocus)
		}
		lblStr := lblStyle.Render(label)
		lblH = lipgloss.Height(lblStr)
		rendered = lipgloss.JoinVertical(lipgloss.Left, lblStr, row)
	}
	var hits []HitRect
	if node.ID != 0 && !disabled {
		w, h := lipgloss.Size(rendered)
		hits = append(hits, HitRect{
			X: 0, Y: 0, W: w, H: h,
			NodeID:   node.ID,
			Kind:     "stepper",
			RowIndex: -1,
		})
		minusX := lipgloss.Width(cursor)
		minusW := lipgloss.Width(minusRendered)
		plusX := minusX + minusW + 1 + lipgloss.Width(numRendered) + 1
		plusW := lipgloss.Width(plusRendered)
		rowH := maxInt(1, h-lblH)
		if minusX+minusW <= w {
			hits = append(hits, HitRect{
				X: minusX, Y: lblH, W: minusW, H: rowH,
				NodeID:   node.ID,
				Kind:     "stepper",
				RowIndex: -1,
				Action:   "dec",
			})
		}
		if plusX+plusW <= w {
			hits = append(hits, HitRect{
				X: plusX, Y: lblH, W: plusW, H: rowH,
				NodeID:   node.ID,
				Kind:     "stepper",
				RowIndex: -1,
				Action:   "inc",
			})
		}
	}
	return renderedBlock{text: rendered, hits: hits}
}

func renderSelectBlock(node *fyrebridge.SubtreeNode, ctx *RenderContext, maxWidth int) renderedBlock {
	registerFocusable(node, ctx)
	pal := ctx.palette
	focused := isFocused(node, ctx)
	disabled := isARIADisabled(node)
	label := SanitizeTerminalText(attrOr(node, "label", ""), true)

	opts := elementChildrenByTag(node, "Option")
	selectedVal := ""
	if node.ControlState != nil && len(node.ControlState.Selection) > 0 {
		selectedVal = node.ControlState.Selection[0]
	} else {
		selectedVal = attrOr(node, "value", attrOr(node, "selected", ""))
	}

	display := SanitizeTerminalText(attrOr(node, "placeholder", "Select..."), true)
	for i, opt := range opts {
		ov := attrOr(opt, "value", strings.TrimSpace(opt.TextContent()))
		ol := SanitizeTerminalText(strings.TrimSpace(opt.TextContent()), true)
		if ol == "" {
			ol = SanitizeTerminalText(attrOr(opt, "label", ov), true)
		}
		if selectedVal != "" && ov == selectedVal {
			display = ol
			break
		}
		if selectedVal == "" && i == 0 {
			display = ol
		}
	}

	chevron := " ▾"
	if !pal.unicode {
		chevron = " v"
	}
	borderColor := pal.border
	if focused {
		borderColor = pal.borderFocus
	}
	boxW := minInt(maxWidth, 36)
	boxBase := pal.applyBorderFg(lipgloss.NewStyle().Border(pal.roundedBorder()).Padding(0, 1).Width(boxW), borderColor)
	style, hints := resolveNodeStyle(node, boxBase, ctx)
	if hints.Width > 0 {
		style = style.Width(minInt(maxWidth, hints.Width))
	}

	valStyle := pal.applyFg(lipgloss.NewStyle().Bold(focused), pal.fg)
	if disabled {
		valStyle = valStyle.Faint(true)
	}
	chevStyle := pal.applyFg(lipgloss.NewStyle().Bold(true), pal.accent)
	field := style.Render(valStyle.Render(display) + chevStyle.Render(chevron))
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
			Kind:     "button",
			RowIndex: -1,
		}}
	}
	return renderedBlock{text: rendered, hits: hits}
}

func renderOptionBlock(node *fyrebridge.SubtreeNode, ctx *RenderContext, maxWidth int) renderedBlock {
	pal := ctx.palette
	label := SanitizeTerminalText(strings.TrimSpace(node.TextContent()), true)
	if label == "" {
		label = SanitizeTerminalText(attrOr(node, "label", attrOr(node, "value", "Option")), true)
	}
	return renderedBlock{text: pal.applyFg(lipgloss.NewStyle().MaxWidth(maxWidth), pal.fg).Render("• " + label)}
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
		lbl := SanitizeTerminalText(attrOr(tab, "label", attrOr(tab, "title", fmt.Sprintf("Tab %d", i+1))), true)
		isAct := i == activeIdx
		isFoc := isFocused(tab, ctx)
		disabled := isARIADisabled(tab)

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
	disabled := isARIADisabled(node)

	if _, hasHref := node.Attr("href"); hasHref {
		sa := NewSafeAttributes(node, ctx)
		if _, safe := sa.URL("href", ctx.BaseURL, false); !safe {
			disabled = true
		}
	}

	label := SanitizeTerminalText(strings.TrimSpace(node.TextContent()), true)
	if label == "" {
		label = SanitizeTerminalText(attrOr(node, "href", "Link"), true)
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
		// Bounded scan for selectedVal when selection index is not already cached.
		for i, item := range items {
			if attrOr(item, "value", "") == selectedVal {
				selectedIdx = i
				break
			}
			if i < 256 && strings.TrimSpace(item.TextContent()) == selectedVal {
				selectedIdx = i
				break
			}
		}
	}

	base := lipgloss.NewStyle().Border(pal.roundedBorder()).Padding(0, 1)
	base = pal.applyBorderFg(base, pal.border)
	style, hints := resolveNodeStyle(node, base, ctx)
	blockW, innerW := computeContainerWidths(style, hints, maxWidth, true)

	windowSize := viewportRowWindowSize(ctx)
	anchor := 0
	if selectedIdx >= 0 {
		anchor = selectedIdx
	} else if ctx != nil {
		if ctx.Store != nil && node.ID != 0 {
			if pos, ok := ctx.Store.ScrollPosition(node.ID); ok && pos.Y > 0 {
				anchor = int(math.Round(pos.Y))
			}
		}
		if anchor == 0 && ctx.ScrollOffset > 0 {
			anchor = ctx.ScrollOffset
		}
	}
	start, end := computeRowWindow(len(items), anchor, windowSize)

	rows := make([]renderedBlock, 0, (end-start)+2)
	if start > 0 {
		note := fmt.Sprintf("… %d items above", start)
		rows = append(rows, renderedBlock{text: pal.applyFg(lipgloss.NewStyle().Faint(true), pal.fgMuted).Render(note)})
	}
	for i := start; i < end; i++ {
		item := items[i]
		isSel := i == selectedIdx
		if !isSel && selectedIdx < 0 {
			if selAttr, ok := item.Attr("selected"); ok && isTruthyAttr(selAttr) {
				isSel = true
			}
		}
		rows = append(rows, renderListItemBlock(item, ctx, innerW, isSel, i))
	}
	if end < len(items) {
		note := fmt.Sprintf("… %d items below", len(items)-end)
		rows = append(rows, renderedBlock{text: pal.applyFg(lipgloss.NewStyle().Faint(true), pal.fgMuted).Render(note)})
	}
	content := joinVerticalBlocks(lipgloss.Left, 0, rows)
	return wrapStyleBlock(style.Width(blockW), content)
}

func renderListItemBlock(node *fyrebridge.SubtreeNode, ctx *RenderContext, maxWidth int, selected bool, rowIndex int) renderedBlock {
	registerFocusable(node, ctx)
	pal := ctx.palette
	focused := isFocused(node, ctx)
	disabled := isARIADisabled(node)

	primary := SanitizeTerminalText(strings.TrimSpace(node.TextContent()), true)
	if primary == "" {
		primary = SanitizeTerminalText(attrOr(node, "title", attrOr(node, "label", "Item")), true)
	}
	subtitle := SanitizeTerminalText(attrOr(node, "subtitle", ""), true)
	meta := SanitizeTerminalText(attrOr(node, "meta", attrOr(node, "badge", "")), true)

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
	disabled := isARIADisabled(node)

	var headers []string
	if hAttr := attrOr(node, "headers", ""); hAttr != "" {
		for _, h := range strings.Split(hAttr, ",") {
			headers = append(headers, SanitizeTerminalText(strings.TrimSpace(h), true))
		}
	}

	var dataRowNodes []*fyrebridge.SubtreeNode
	for _, ch := range node.Children {
		if ch == nil || ch.Kind != fyrebridge.NodeKindElement || ch.Tag != "Row" {
			continue
		}
		if isTruthyExplicit(ch, "header") && len(headers) == 0 {
			for _, cell := range ch.Children {
				if cell != nil && cell.Kind == fyrebridge.NodeKindElement && (cell.Tag == "Cell" || cell.Tag == "Header" || cell.Tag == "Text") {
					headers = append(headers, SanitizeTerminalText(strings.TrimSpace(cell.TextContent()), true))
				}
			}
			continue
		}
		dataRowNodes = append(dataRowNodes, ch)
	}

	selectedRow := -1
	if focused {
		selectedRow = ctx.SelectedRows[node.ID]
	}

	windowSize := viewportRowWindowSize(ctx)
	anchor := 0
	if selectedRow >= 0 {
		anchor = selectedRow
	} else if idx, ok := ctx.SelectedRows[node.ID]; ok && idx > 0 {
		anchor = idx
	} else if ctx != nil {
		if ctx.Store != nil && node.ID != 0 {
			if pos, ok := ctx.Store.ScrollPosition(node.ID); ok && pos.Y > 0 {
				anchor = int(math.Round(pos.Y))
			}
		}
		if anchor == 0 && ctx.ScrollOffset > 0 {
			anchor = ctx.ScrollOffset
		}
	}
	startRow, endRow := computeRowWindow(len(dataRowNodes), anchor, windowSize)

	dataRows := make([][]string, 0, endRow-startRow)
	rowDataIndices := make([]int, 0, endRow-startRow)
	for i := startRow; i < endRow; i++ {
		ch := dataRowNodes[i]
		cells := make([]string, 0, len(ch.Children))
		for _, cell := range ch.Children {
			if cell != nil && cell.Kind == fyrebridge.NodeKindElement && (cell.Tag == "Cell" || cell.Tag == "Header" || cell.Tag == "Text") {
				cells = append(cells, SanitizeTerminalText(strings.TrimSpace(cell.TextContent()), true))
			}
		}
		if len(cells) == 0 {
			continue
		}
		dataRows = append(dataRows, cells)
		rowDataIndices = append(rowDataIndices, i)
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
			origRow := row
			if row >= 0 && row < len(rowDataIndices) {
				origRow = rowDataIndices[row]
			}
			if selectedRow >= 0 && origRow == selectedRow {
				if pal.mono {
					return s.Reverse(true).Bold(true)
				}
				return pal.applyBg(pal.applyFg(s.Bold(true), pal.fg), pal.selectBg)
			}
			if origRow%2 == 1 {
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
						RowIndex: rowDataIndices[i],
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
							RowIndex: rowDataIndices[i],
						})
					}
				}
			}
		}
	}
	if startRow > 0 || endRow < len(dataRowNodes) {
		footer := pal.applyFg(lipgloss.NewStyle().Faint(true), pal.fgMuted).Render(
			fmt.Sprintf("Showing rows %d–%d of %d", startRow+1, endRow, len(dataRowNodes)),
		)
		rendered = rendered + "\n" + footer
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
	if ctx.Transitions != nil && (isTruthyExplicit(node, "animated") || isTruthyExplicit(node, "transition")) {
		val = ctx.Transitions.StepKey(transitionKeyForNode(node), val, ctx.Tick, ctx.Profile.ReducedMotion)
	}
	ratio := 0.0
	if maxV > minV {
		ratio = (val - minV) / (maxV - minV)
	}
	ratio = clampFloat(ratio, 0, 1)

	label := SanitizeTerminalText(attrOr(node, "label", ""), true)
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

func renderLineGauge(node *fyrebridge.SubtreeNode, ctx *RenderContext, maxWidth int) string {
	pal := ctx.palette
	val, minV, maxV := extractNumericRange(node)
	if ctx.Transitions != nil && (isTruthyExplicit(node, "animated") || isTruthyExplicit(node, "transition")) {
		val = ctx.Transitions.StepKey(transitionKeyForNode(node), val, ctx.Tick, ctx.Profile.ReducedMotion)
	}
	ratio := 0.0
	if maxV > minV {
		ratio = (val - minV) / (maxV - minV)
	}
	ratio = clampFloat(ratio, 0, 1)

	label := SanitizeTerminalText(attrOr(node, "label", ""), true)
	pctText := fmt.Sprintf(" %3.0f%%", ratio*100)
	trackW := maxWidth - lipgloss.Width(pctText)
	if label != "" {
		trackW -= lipgloss.Width(label) + 2
	}
	if trackW < 8 {
		trackW = 8
	}
	if trackW > 46 {
		trackW = 46
	}

	filledN := int(math.Round(ratio * float64(trackW)))
	if filledN > trackW {
		filledN = trackW
	}
	emptyN := trackW - filledN

	fillCh, headCh, emptyCh := "━", "╸", "─"
	if !pal.unicode {
		fillCh, headCh, emptyCh = "=", ">", "-"
	}

	var filledStr, emptyStr string
	if filledN > 0 && emptyN > 0 {
		filledStr = strings.Repeat(fillCh, filledN-1) + headCh
	} else {
		filledStr = strings.Repeat(fillCh, filledN)
	}
	emptyStr = strings.Repeat(emptyCh, emptyN)

	fillColor := pal.accent
	if cStr := attrOr(node, "color", ""); cStr != "" {
		if parsed, ok := parseColorValue(cStr); ok {
			fillColor = parsed
		}
	}
	gauge := pal.applyFg(lipgloss.NewStyle().Bold(true), fillColor).Render(filledStr) +
		pal.applyFg(lipgloss.NewStyle(), pal.border).Render(emptyStr) +
		pal.applyFg(lipgloss.NewStyle().Bold(true), pal.fg).Render(pctText)

	if label == "" {
		return lipgloss.NewStyle().MaxWidth(maxWidth).Render(gauge)
	}
	lblRendered := pal.applyFg(lipgloss.NewStyle().Bold(true), pal.fg).Render(label)
	if lipgloss.Width(lblRendered)+lipgloss.Width(gauge)+2 <= maxWidth {
		return lblRendered + "  " + gauge
	}
	return lipgloss.JoinVertical(lipgloss.Left, lblRendered, gauge)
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

	label := SanitizeTerminalText(attrOr(node, "label", ""), true)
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
		lbl := fmt.Sprintf("%-*s", maxLabel, truncatePlain(SanitizeTerminalText(e.label, true), maxLabel))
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
	label := SanitizeTerminalText(attrOr(node, "label", strings.TrimSpace(node.TextContent())), true)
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
		label := SanitizeTerminalText(strings.TrimSpace(ph), true)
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
	lbl := SanitizeTerminalText(attrOr(node, "label", ""), true)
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
	} else if ctx.Transitions != nil && (isTruthyExplicit(node, "animated") || isTruthyExplicit(node, "transition")) {
		display = ctx.Transitions.StepKey(transitionKeyForNode(node), target, ctx.Tick, ctx.Profile.ReducedMotion)
	}
	prefix := SanitizeTerminalText(attrOr(node, "prefix", ""), true)
	suffix := SanitizeTerminalText(attrOr(node, "suffix", ""), true)
	label := SanitizeTerminalText(attrOr(node, "label", ""), true)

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
	header := renderedBlock{text: pal.applyFg(lipgloss.NewStyle().Bold(true), pal.warning).Render(fmt.Sprintf("⚠ Fault-Isolated <%s>", SanitizeTerminalText(node.Tag, true)))}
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

func textCursorPos(ctx *RenderContext, nodeID fyrebridge.NodeID, textLen int) int {
	if ctx != nil && ctx.TextCursors != nil {
		if pos, ok := ctx.TextCursors[nodeID]; ok {
			if pos < 0 {
				return 0
			}
			if pos > textLen {
				return textLen
			}
			return pos
		}
	}
	return textLen
}

func renderTextWithCursor(val string, pos int, showCursor bool, valStyle, curStyle lipgloss.Style, cursorGlyph string, pal themePalette) string {
	if !showCursor || cursorGlyph == "" {
		return valStyle.Render(val)
	}
	runes := []rune(val)
	if pos < 0 {
		pos = 0
	}
	if pos >= len(runes) {
		return valStyle.Render(val) + curStyle.Render(cursorGlyph)
	}
	before := string(runes[:pos])
	under := string(runes[pos : pos+1])
	after := string(runes[pos+1:])
	cellCur := lipgloss.NewStyle().Bold(true)
	if pal.mono {
		cellCur = cellCur.Reverse(true)
	} else {
		cellCur = pal.applyBg(pal.applyFg(cellCur, lipgloss.Color("#0B1120")), pal.borderFocus)
	}
	return valStyle.Render(before) + cellCur.Render(under) + valStyle.Render(after)
}

func clampOverlayBodyToHeight(body renderedBlock, maxBodyH int) renderedBlock {
	if maxBodyH <= 0 || body.text == "" {
		return body
	}
	lines := strings.Split(body.text, "\n")
	if len(lines) <= maxBodyH {
		return body
	}
	// Keep bottom interactive buttons/controls visible by scrolling down to cover
	// the lowest HitRect (or bottom of body) when the terminal is short.
	scrollOff := len(lines) - maxBodyH
	if len(body.hits) > 0 {
		maxHitBottom := 0
		for _, h := range body.hits {
			if b := h.Y + h.H; b > maxHitBottom {
				maxHitBottom = b
			}
		}
		if maxHitBottom <= maxBodyH {
			scrollOff = 0
		} else {
			scrollOff = minInt(len(lines)-maxBodyH, maxHitBottom-maxBodyH)
		}
	}
	if scrollOff < 0 {
		scrollOff = 0
	}
	end := minInt(len(lines), scrollOff+maxBodyH)
	visH := end - scrollOff
	return renderedBlock{
		text:  strings.Join(lines[scrollOff:end], "\n"),
		hits:  clipHits(body.hits, scrollOff, visH),
		boxes: clipBoxes(body.boxes, scrollOff, visH),
	}
}

func renderModalOverlayBlock(node *fyrebridge.SubtreeNode, ctx *RenderContext, maxWidth, maxHeight int) renderedBlock {
	pal := ctx.palette
	modalW := minInt(maxWidth-4, 62)
	if modalW < 28 {
		modalW = maxWidth
	}
	if modalW < 12 {
		modalW = maxInt(8, maxWidth)
	}
	padV, padH := 1, 2
	useSpacer := true
	if maxHeight > 0 && maxHeight < 14 {
		padV = 0
		padH = 1
		useSpacer = maxHeight >= 11
	}

	title := SanitizeTerminalText(attrOr(node, "title", "Modal"), true)
	innerW := maxInt(8, modalW-2-padH*2)
	titlePrefix := "◆ "
	if !pal.unicode {
		titlePrefix = "* "
	}
	titleText := truncatePlain(titlePrefix+title, innerW)
	titleLine := pal.applyFg(lipgloss.NewStyle().Bold(true), pal.accent).Render(titleText)
	if !pal.unicode {
		titleLine = lipgloss.NewStyle().Bold(true).Render(titleText)
	}
	bodyGap := 1
	if maxHeight > 0 && maxHeight < 12 {
		bodyGap = 0
	}
	body := renderVerticalChildrenBlock(node.Children, ctx, innerW, bodyGap, lipgloss.Left)

	if maxHeight > 0 {
		chromeH := 2 + padV*2 + lipgloss.Height(titleLine)
		if useSpacer {
			chromeH++
		}
		maxBodyH := maxInt(1, maxHeight-chromeH)
		body = clampOverlayBodyToHeight(body, maxBodyH)
	}

	parts := []renderedBlock{{text: titleLine}}
	if useSpacer {
		parts = append(parts, renderedBlock{text: ""})
	}
	parts = append(parts, body)
	content := joinVerticalBlocks(lipgloss.Left, 0, parts)

	box := lipgloss.NewStyle().
		Border(pal.doubleBorder()).
		Padding(padV, padH).
		Width(modalW)
	box = pal.applyBg(pal.applyBorderFg(box, pal.accent), pal.surface)
	return wrapStyleBlock(box, content)
}

func renderDialogOverlayBlock(req *fyrebridge.DialogRequest, promptVal string, selectedBtn int, pal themePalette, maxWidth, maxHeight int) renderedBlock {
	dlgW := minInt(maxWidth-4, 58)
	if dlgW < 28 {
		dlgW = maxWidth
	}
	if dlgW < 12 {
		dlgW = maxInt(8, maxWidth)
	}

	padV, padH := 1, 2
	useSpacers := true
	compactInput := false
	if maxHeight > 0 && maxHeight < 15 {
		padV = 0
		padH = 1
		useSpacers = maxHeight >= 13
		compactInput = maxHeight < 11
	}
	innerW := maxInt(8, dlgW-2-padH*2)

	title := SanitizeTerminalText(req.Title, true)
	if title == "" {
		title = strings.ToUpper(req.Kind.String())
	}
	kindLabel := strings.ToUpper(req.Kind.String())
	badge := pal.applyBg(pal.applyFg(lipgloss.NewStyle().Bold(true).Padding(0, 1), pal.accentFg), pal.accent).Render(kindLabel)
	if pal.mono {
		badge = lipgloss.NewStyle().Reverse(true).Bold(true).Render(" " + kindLabel + " ")
	}
	availTitleW := maxInt(4, innerW-lipgloss.Width(badge)-2)
	header := badge + "  " + pal.applyFg(lipgloss.NewStyle().Bold(true), pal.fg).Render(truncatePlain(title, availTitleW))

	var inputBlock renderedBlock
	inputH := 0
	if req.Kind == fyrebridge.DialogPrompt {
		promptVal = SanitizeTerminalText(promptVal, true)
		cursor := "█"
		if !pal.unicode {
			cursor = "_"
		}
		if compactInput {
			prefix := pal.applyFg(lipgloss.NewStyle().Bold(true), pal.borderFocus).Render("> ")
			availValW := maxInt(4, innerW-3)
			dispVal := promptVal
			if runes := []rune(dispVal); len(runes) > availValW {
				dispVal = string(runes[len(runes)-availValW:])
			}
			inputStr := prefix + pal.applyFg(lipgloss.NewStyle(), pal.fg).Render(dispVal) + pal.applyFg(lipgloss.NewStyle().Bold(true), pal.borderFocus).Render(cursor)
			iw, ih := lipgloss.Size(inputStr)
			inputH = ih
			inputBlock = renderedBlock{
				text: inputStr,
				hits: []HitRect{{
					X: 0, Y: 0, W: iw, H: ih,
					Kind:     "dialog-input",
					RowIndex: -1,
					Action:   "dialog-prompt",
				}},
			}
		} else {
			inputBox := lipgloss.NewStyle().Border(pal.roundedBorder()).Padding(0, 1).Width(innerW)
			inputBox = pal.applyBorderFg(inputBox, pal.borderFocus)
			inputStr := inputBox.Render(pal.applyFg(lipgloss.NewStyle(), pal.fg).Render(promptVal) + pal.applyFg(lipgloss.NewStyle().Bold(true), pal.borderFocus).Render(cursor))
			iw, ih := lipgloss.Size(inputStr)
			inputH = ih
			inputBlock = renderedBlock{
				text: inputStr,
				hits: []HitRect{{
					X: 0, Y: 0, W: iw, H: ih,
					Kind:     "dialog-input",
					RowIndex: -1,
					Action:   "dialog-prompt",
				}},
			}
		}
	}

	okSelected := req.Kind == fyrebridge.DialogAlert || selectedBtn == 0
	cancelSelected := req.Kind != fyrebridge.DialogAlert && selectedBtn == 1

	okPrefix := ""
	cancelPrefix := ""
	if okSelected && req.Kind != fyrebridge.DialogAlert {
		if pal.unicode {
			okPrefix = "▸ "
		} else {
			okPrefix = "> "
		}
	} else if cancelSelected {
		if pal.unicode {
			cancelPrefix = "▸ "
		} else {
			cancelPrefix = "> "
		}
	}

	okStyle := lipgloss.NewStyle().Bold(okSelected).Padding(0, 1)
	if pal.mono {
		if okSelected {
			okStyle = okStyle.Reverse(true).Underline(true)
		}
	} else if okSelected {
		okStyle = pal.applyBg(pal.applyFg(okStyle.Underline(true), lipgloss.Color("#0B1120")), pal.borderFocus)
	} else {
		okStyle = pal.applyBg(pal.applyFg(okStyle, pal.fg), pal.secondary)
	}
	okLabel := okPrefix + "Enter · OK"
	if pal.mono {
		okLabel = okPrefix + "Enter: OK"
	}
	okBtn := okStyle.Render(okLabel)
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
		cancelStyle := lipgloss.NewStyle().Bold(cancelSelected).Padding(0, 1)
		if pal.mono {
			if cancelSelected {
				cancelStyle = cancelStyle.Reverse(true).Underline(true)
			}
		} else if cancelSelected {
			cancelStyle = pal.applyBg(pal.applyFg(cancelStyle.Underline(true), lipgloss.Color("#0B1120")), pal.borderFocus)
		} else {
			cancelStyle = pal.applyBg(pal.applyFg(cancelStyle, pal.fg), pal.secondary)
		}
		cancelLabel := cancelPrefix + "Esc · Cancel"
		if pal.mono {
			cancelLabel = cancelPrefix + "Esc: Cancel"
		}
		cancelBtn := cancelStyle.Render(cancelLabel)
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
		gap := 2
		if okW+cW+gap > innerW {
			gap = 1
		}
		actionsBlock = joinHorizontalBlocksWithGap([]renderedBlock{okBlock, cancelBlock}, gap, lipgloss.Top)
	}

	msg := pal.applyFg(lipgloss.NewStyle().Width(innerW), pal.fgMuted).Render(SanitizeTerminalText(req.Message, false))
	if maxHeight > 0 {
		spacerCount := 0
		if useSpacers {
			spacerCount = 2
			if req.Kind == fyrebridge.DialogPrompt {
				spacerCount = 3
			}
		}
		reservedH := 2 + padV*2 + lipgloss.Height(header) + inputH + lipgloss.Height(actionsBlock.text) + spacerCount
		maxMsgH := maxHeight - reservedH
		if maxMsgH < 1 {
			maxMsgH = 1
		}
		msgLines := strings.Split(msg, "\n")
		if len(msgLines) > maxMsgH {
			msgLines = msgLines[:maxMsgH]
			last := ansi.Strip(msgLines[maxMsgH-1])
			msgLines[maxMsgH-1] = pal.applyFg(lipgloss.NewStyle(), pal.fgMuted).Render(truncatePlain(last, maxInt(4, innerW-1)) + "…")
			msg = strings.Join(msgLines, "\n")
		}
	}

	sections := []renderedBlock{{text: header}}
	if useSpacers {
		sections = append(sections, renderedBlock{text: ""})
	}
	if strings.TrimSpace(req.Message) != "" {
		sections = append(sections, renderedBlock{text: msg})
	}
	if req.Kind == fyrebridge.DialogPrompt {
		if useSpacers {
			sections = append(sections, renderedBlock{text: ""})
		}
		sections = append(sections, inputBlock)
	}
	if useSpacers {
		sections = append(sections, renderedBlock{text: ""})
	}
	sections = append(sections, actionsBlock)

	box := lipgloss.NewStyle().
		Border(pal.doubleBorder()).
		Padding(padV, padH).
		Width(dlgW)
	box = pal.applyBg(pal.applyBorderFg(box, pal.borderFocus), pal.surface)
	return wrapStyleBlock(box, joinVerticalBlocks(lipgloss.Left, 0, sections))
}

func renderFilePickerOverlayBlock(fp *TUIFilePicker, pal themePalette, maxWidth, maxHeight int) renderedBlock {
	boxW := minInt(maxWidth-4, 68)
	if boxW < 30 {
		boxW = maxWidth
	}
	if boxW < 14 {
		boxW = maxInt(10, maxWidth)
	}
	padV, padH := 1, 2
	if maxHeight > 0 && maxHeight < 15 {
		padV = 0
		padH = 1
	}
	innerW := maxInt(10, boxW-2-padH*2)

	title := SanitizeTerminalText(fp.Title(), true)
	curDir := SanitizeTerminalText(fp.CurrentDir(), true)
	entries := fp.Entries()
	cursor := fp.Cursor()

	headerText := truncatePlain("📁 "+title+": "+curDir, innerW)
	if !pal.unicode {
		headerText = truncatePlain("[D] "+title+": "+curDir, innerW)
	}
	header := pal.applyFg(lipgloss.NewStyle().Bold(true), pal.accent).Render(headerText)

	upLabel := "  .. (parent directory)"
	upLine := pal.applyFg(lipgloss.NewStyle().Faint(true), pal.info).Render(truncatePlain(upLabel, innerW))
	upW, upH := lipgloss.Size(upLine)
	upBlock := renderedBlock{
		text: upLine,
		hits: []HitRect{{
			X: 0, Y: 0, W: maxInt(upW, innerW), H: upH,
			Kind:     "filepicker-up",
			RowIndex: -1,
			Action:   "up",
		}},
	}

	okBtn := pal.applyBg(pal.applyFg(lipgloss.NewStyle().Bold(true).Padding(0, 1), lipgloss.Color("#0B1120")), pal.borderFocus).Render("Enter · Select")
	cancelBtn := pal.applyBg(pal.applyFg(lipgloss.NewStyle().Padding(0, 1), pal.fg), pal.secondary).Render("Esc · Cancel")
	if pal.mono {
		okBtn = lipgloss.NewStyle().Reverse(true).Render(" Enter: Select ")
		cancelBtn = "[ Esc: Cancel ]"
	}
	okW, okH := lipgloss.Size(okBtn)
	cW, cH := lipgloss.Size(cancelBtn)
	actionsBlock := joinHorizontalBlocksWithGap([]renderedBlock{
		{
			text: okBtn,
			hits: []HitRect{{X: 0, Y: 0, W: okW, H: okH, Kind: "filepicker-confirm", RowIndex: -1, Action: "confirm"}},
		},
		{
			text: cancelBtn,
			hits: []HitRect{{X: 0, Y: 0, W: cW, H: cH, Kind: "filepicker-cancel", RowIndex: -1, Action: "cancel"}},
		},
	}, 2, lipgloss.Top)

	// Fit entry rows cleanly inside maxHeight so action buttons NEVER clip.
	maxRows := 10
	if maxHeight > 0 {
		reserved := 2 + padV*2 + lipgloss.Height(header) + upH + lipgloss.Height(actionsBlock.text) + 1
		maxRows = maxInt(1, maxHeight-reserved)
		if maxRows > 12 {
			maxRows = 12
		}
	}

	var rowBlocks []renderedBlock
	if len(entries) == 0 {
		rowBlocks = append(rowBlocks, renderedBlock{
			text: pal.applyFg(lipgloss.NewStyle().Faint(true), pal.fgMuted).Render("  (empty directory)"),
		})
	} else {
		start := 0
		if cursor >= maxRows {
			start = cursor - maxRows + 1
		}
		end := minInt(len(entries), start+maxRows)
		for i := start; i < end; i++ {
			ent := entries[i]
			marker := "  "
			if i == cursor {
				if pal.unicode {
					marker = "▸ "
				} else {
					marker = "> "
				}
			}
			suffix := ""
			if ent.IsDir {
				suffix = "/"
			}
			line := truncatePlain(marker+SanitizeTerminalText(ent.Name, true)+suffix, innerW)
			st := pal.applyFg(lipgloss.NewStyle().Width(innerW), pal.fg)
			if i == cursor {
				if pal.mono {
					st = st.Reverse(true).Bold(true)
				} else {
					st = pal.applyBg(pal.applyFg(st.Bold(true), pal.borderFocus), pal.selectBg)
				}
			} else if ent.IsDir {
				st = pal.applyFg(st.Bold(true), pal.info)
			}
			rendered := st.Render(line)
			rw, rh := lipgloss.Size(rendered)
			rowBlocks = append(rowBlocks, renderedBlock{
				text: rendered,
				hits: []HitRect{{
					X: 0, Y: 0, W: rw, H: rh,
					Kind:     "filepicker-item",
					RowIndex: i,
				}},
			})
		}
	}

	sections := []renderedBlock{
		{text: header},
		upBlock,
	}
	sections = append(sections, rowBlocks...)
	if maxHeight <= 0 || maxHeight >= 12 {
		sections = append(sections, renderedBlock{text: ""})
	}
	sections = append(sections, actionsBlock)

	box := lipgloss.NewStyle().
		Border(pal.doubleBorder()).
		Padding(padV, padH).
		Width(boxW)
	box = pal.applyBg(pal.applyBorderFg(box, pal.accent), pal.surface)
	return wrapStyleBlock(box, joinVerticalBlocks(lipgloss.Left, 0, sections))
}

func renderLifecycleTemplateBlock(tmpl *fyrebridge.LifecycleTemplate, ctx *RenderContext, maxWidth, maxHeight int) renderedBlock {
	pal := ctx.palette
	boxW := minInt(maxWidth-4, 66)
	if boxW < 30 {
		boxW = maxWidth
	}
	if boxW < 12 {
		boxW = maxInt(8, maxWidth)
	}
	padV, padH := 1, 2
	useSpacer := true
	if maxHeight > 0 && maxHeight < 14 {
		padV = 0
		padH = 1
		useSpacer = maxHeight >= 11
	}
	innerW := maxInt(8, boxW-2-padH*2)

	tierBadge := pal.applyBg(pal.applyFg(lipgloss.NewStyle().Bold(true).Padding(0, 1), lipgloss.Color("#0B1120")), pal.warning).Render(fmt.Sprintf("VML §5 · Tier %d (%s)", tmpl.Tier, tmpl.Tier.String()))
	if pal.mono {
		tierBadge = lipgloss.NewStyle().Reverse(true).Render(fmt.Sprintf(" VML s5 Tier %d (%s) ", tmpl.Tier, tmpl.Tier.String()))
	}
	body := renderNodeBlock(tmpl.Subtree, ctx, innerW)
	if maxHeight > 0 {
		chromeH := 2 + padV*2 + lipgloss.Height(tierBadge)
		if useSpacer {
			chromeH++
		}
		body = clampOverlayBodyToHeight(body, maxInt(1, maxHeight-chromeH))
	}
	parts := []renderedBlock{{text: tierBadge}}
	if useSpacer {
		parts = append(parts, renderedBlock{text: ""})
	}
	parts = append(parts, body)
	content := joinVerticalBlocks(lipgloss.Left, 0, parts)

	box := lipgloss.NewStyle().
		Border(pal.doubleBorder()).
		Padding(padV, padH).
		Width(boxW)
	box = pal.applyBg(pal.applyBorderFg(box, pal.warning), pal.surface)
	return wrapStyleBlock(box, content)
}

func compositeCenteredBlock(base string, overlay renderedBlock, width, height int) renderedBlock {
	overlayW, overlayH := lipgloss.Size(overlay.text)
	canvasW := maxInt(width, overlayW)
	canvasH := maxInt(height, overlayH)

	if strings.TrimSpace(base) == "" {
		return placeBlock(canvasW, canvasH, lipgloss.Center, lipgloss.Center, overlay)
	}

	// Keep base bounded to canvasH so compositing never pushes a centered overlay
	// below the visible viewport height on short terminals.
	baseLines := strings.Split(base, "\n")
	if len(baseLines) > canvasH {
		base = strings.Join(baseLines[:canvasH], "\n")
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
	shiftedBoxes := offsetBoxes(overlay.boxes, x, y)
	for i := range shiftedBoxes {
		shiftedBoxes[i].ZOrder += 10
	}
	return renderedBlock{
		text:  comp.Render(),
		hits:  offsetHits(overlay.hits, x, y),
		boxes: shiftedBoxes,
	}
}

// MARK: - HitRect, Geometry Box & Block Composition Helpers

func clampRenderedText(rendered string) string {
	plain := strings.TrimSpace(ansi.Strip(rendered))
	if len(plain) > 256 {
		return truncateUTF8Bytes(plain, 256)
	}
	return plain
}

func attachNodeBox(node *fyrebridge.SubtreeNode, blk renderedBlock) renderedBlock {
	if node == nil || node.ID == 0 || (blk.text == "" && len(blk.boxes) == 0) {
		return blk
	}
	for _, b := range blk.boxes {
		if b.NodeID == node.ID {
			return blk
		}
	}
	w, h := lipgloss.Size(blk.text)
	self := nodeBox{
		NodeID:       node.ID,
		X:            0,
		Y:            0,
		W:            w,
		H:            h,
		RenderedText: clampRenderedText(blk.text),
	}
	boxes := make([]nodeBox, 0, len(blk.boxes)+1)
	boxes = append(boxes, self)
	boxes = append(boxes, blk.boxes...)
	blk.boxes = boxes
	return blk
}

func offsetBoxes(boxes []nodeBox, dx, dy int) []nodeBox {
	if len(boxes) == 0 {
		return nil
	}
	out := make([]nodeBox, len(boxes))
	for i, b := range boxes {
		b.X += dx
		b.Y += dy
		out[i] = b
	}
	return out
}

func clipBoxes(boxes []nodeBox, scrollOffset, visibleHeight int) []nodeBox {
	if len(boxes) == 0 || visibleHeight <= 0 {
		return nil
	}
	out := make([]nodeBox, 0, len(boxes))
	for _, b := range boxes {
		y0 := b.Y - scrollOffset
		y1 := y0 + b.H
		if y1 <= 0 || y0 >= visibleHeight {
			continue
		}
		if y0 < 0 {
			y0 = 0
		}
		if y1 > visibleHeight {
			y1 = visibleHeight
		}
		b.Y = y0
		b.H = y1 - y0
		if b.H > 0 && b.W > 0 {
			out = append(out, b)
		}
	}
	return out
}

func clampBoxesToBounds(boxes []nodeBox, maxW, maxH int) []nodeBox {
	if len(boxes) == 0 {
		return nil
	}
	out := make([]nodeBox, 0, len(boxes))
	for _, b := range boxes {
		x0, y0 := b.X, b.Y
		x1, y1 := b.X+b.W, b.Y+b.H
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
			b.X = x0
			b.Y = y0
			b.W = x1 - x0
			b.H = y1 - y0
			out = append(out, b)
		}
	}
	return out
}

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
	if len(inner.hits) == 0 && len(inner.boxes) == 0 {
		return renderedBlock{text: rendered}
	}
	dx, dy := styleContentOffset(style, inner.text)
	outW, outH := lipgloss.Size(rendered)
	return renderedBlock{
		text:  rendered,
		hits:  clampHitsToBounds(offsetHits(inner.hits, dx, dy), outW, outH),
		boxes: clampBoxesToBounds(offsetBoxes(inner.boxes, dx, dy), outW, outH),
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
	var boxes []nodeBox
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

		if len(b.hits) > 0 || len(b.boxes) > 0 {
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
			if len(b.hits) > 0 {
				hits = append(hits, offsetHits(b.hits, dx, curY)...)
			}
			if len(b.boxes) > 0 {
				boxes = append(boxes, offsetBoxes(b.boxes, dx, curY)...)
			}
		}
		curY += strings.Count(b.text, "\n") + 1
	}

	return renderedBlock{
		text:  lipgloss.JoinVertical(align, parts...),
		hits:  hits,
		boxes: boxes,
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
	var boxes []nodeBox
	curX := 0
	for i, b := range blocks {
		if i > 0 && gap > 0 {
			curX += gap
		}
		bw := lipgloss.Width(b.text)
		bh := strings.Count(b.text, "\n") + 1
		if len(b.hits) > 0 || len(b.boxes) > 0 {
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
			if len(b.hits) > 0 {
				hits = append(hits, offsetHits(b.hits, curX, dy)...)
			}
			if len(b.boxes) > 0 {
				boxes = append(boxes, offsetBoxes(b.boxes, curX, dy)...)
			}
		}
		curX += bw
	}

	return renderedBlock{
		text:  joinHorizontalWithGap(texts, gap, align),
		hits:  hits,
		boxes: boxes,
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
	if len(b.hits) == 0 && len(b.boxes) == 0 {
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
		text:  rendered,
		hits:  offsetHits(b.hits, dx, dy),
		boxes: offsetBoxes(b.boxes, dx, dy),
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
	fields := strings.Fields(SanitizeTerminalText(raw, true))
	return strings.Join(fields, " ")
}

func collapseSpacesKeepEdges(raw string) string {
	raw = SanitizeTerminalText(raw, true)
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
	if maxLen <= 0 {
		return ""
	}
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
