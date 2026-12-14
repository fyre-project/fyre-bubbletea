package fyrebubbletea

import (
	"container/list"
	"fmt"
	"image/color"
	"strconv"
	"strings"
	"sync"
	"unicode/utf8"

	"charm.land/lipgloss/v2"

	"github.com/fyre-project/fyre-bubbletea/pkg/fyrebridge"
)

// Modifier safety & cache bounds.
const (
	StyleCacheCapacity  = 512
	MaxInlineStyleBytes = 32 * 1024
	MaxModifiersPerNode = 128
)

// StyleApplyOptions controls terminal-aware style application (focus overrides,
// monochrome fallback, ASCII border fallback, element tag context, and custom
// modifier registry).
type StyleApplyOptions struct {
	NodeID     fyrebridge.NodeID
	TagName    string
	Focused    bool
	ColorDepth fyrebridge.ColorDepth
	Unicode    bool
	Registry   *ModifierRegistry
}

type styleCacheKey struct {
	generation uint64
	focused    bool
	colorDepth fyrebridge.ColorDepth
	unicode    bool
	tagName    string
	rawKey     string
}

type styleCacheEntry struct {
	key   styleCacheKey
	style lipgloss.Style
	hints LayoutHints
}

type styleLRUCache struct {
	mu          sync.Mutex
	capacity    int
	generation  uint64
	items       map[styleCacheKey]*list.Element
	order       *list.List
	hits, misses uint64
}

var globalStyleCache = newStyleLRUCache(StyleCacheCapacity)

func newStyleLRUCache(capacity int) *styleLRUCache {
	return &styleLRUCache{
		capacity: capacity,
		items:    make(map[styleCacheKey]*list.Element, capacity),
		order:    list.New(),
	}
}

func (c *styleLRUCache) get(key styleCacheKey) (lipgloss.Style, LayoutHints, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if key.generation != c.generation {
		c.clearLocked(key.generation)
		c.misses++
		return lipgloss.Style{}, LayoutHints{}, false
	}
	if el, ok := c.items[key]; ok {
		c.order.MoveToFront(el)
		c.hits++
		ent := el.Value.(*styleCacheEntry)
		return ent.style, cloneLayoutHints(ent.hints), true
	}
	c.misses++
	return lipgloss.Style{}, LayoutHints{}, false
}

func (c *styleLRUCache) put(key styleCacheKey, style lipgloss.Style, hints LayoutHints) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if key.generation != c.generation {
		c.clearLocked(key.generation)
	}
	if el, ok := c.items[key]; ok {
		c.order.MoveToFront(el)
		ent := el.Value.(*styleCacheEntry)
		ent.style = style
		ent.hints = cloneLayoutHints(hints)
		return
	}
	if c.order.Len() >= c.capacity {
		if back := c.order.Back(); back != nil {
			old := back.Value.(*styleCacheEntry)
			delete(c.items, old.key)
			c.order.Remove(back)
		}
	}
	ent := &styleCacheEntry{key: key, style: style, hints: cloneLayoutHints(hints)}
	c.items[key] = c.order.PushFront(ent)
}

func (c *styleLRUCache) clearLocked(newGen uint64) {
	c.generation = newGen
	c.items = make(map[styleCacheKey]*list.Element, c.capacity)
	c.order.Init()
}

func (c *styleLRUCache) clear() {
	c.mu.Lock()
	c.clearLocked(c.generation)
	c.mu.Unlock()
}

func (c *styleLRUCache) stats() (entries int, hits, misses uint64) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.order.Len(), c.hits, c.misses
}

// ClearStyleCache flushes the global 512-entry LRU modifier cache (also invoked
// automatically on ModifierRegistry mutations and memory pressure).
func ClearStyleCache() {
	globalStyleCache.clear()
}

// StyleCacheStats returns current LRU entry count, cache hits, and cache misses.
func StyleCacheStats() (entries int, hits, misses uint64) {
	return globalStyleCache.stats()
}

func cloneLayoutHints(h LayoutHints) LayoutHints {
	if len(h.Diagnostics) > 0 {
		cp := make([]fyrebridge.Diagnostic, len(h.Diagnostics))
		copy(cp, h.Diagnostics)
		h.Diagnostics = cp
	}
	return h
}

// LayoutHints carries parsed layout, focus-override, and diagnostic metadata
// extracted while applying Lip Gloss modifier statements.
type LayoutHints struct {
	Width           int
	MaxWidth        int
	Height          int
	MaxHeight       int
	Align           string
	AlignVertical   string
	HasBorder       bool
	BorderKind      string
	FocusBorder     string
	FocusForeground string
	FocusBackground string
	Gap             int
	HasGap          bool
	WasReset        bool
	Diagnostics     []fyrebridge.Diagnostic
}

// DefaultStyleApplyOptions returns truecolor + Unicode options with no focus.
func DefaultStyleApplyOptions() StyleApplyOptions {
	return StyleApplyOptions{
		ColorDepth: fyrebridge.ColorDepthTrueColor,
		Unicode:    true,
	}
}

// ParseStyleStatements splits raw Lip Gloss / VSS modifier input supporting
// both `.Dot().Chaining()` and `Semicolon; Separated` statement syntax.
func ParseStyleStatements(raw string) []string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return nil
	}

	var out []string
	var cur strings.Builder
	depth := 0
	var quote byte
	escaped := false

	flush := func() {
		s := strings.TrimSpace(cur.String())
		cur.Reset()
		s = strings.TrimPrefix(s, ".")
		s = strings.TrimSpace(s)
		if s != "" {
			out = append(out, s)
		}
	}

	for i := 0; i < len(trimmed); i++ {
		ch := trimmed[i]
		if escaped {
			cur.WriteByte(ch)
			escaped = false
			continue
		}
		if quote != 0 {
			cur.WriteByte(ch)
			if ch == '\\' {
				escaped = true
			} else if ch == quote {
				quote = 0
			}
			continue
		}
		switch ch {
		case '"', '\'':
			quote = ch
			cur.WriteByte(ch)
		case '(':
			depth++
			cur.WriteByte(ch)
		case ')':
			if depth > 0 {
				depth--
			}
			cur.WriteByte(ch)
		case ';':
			if depth == 0 {
				flush()
			} else {
				cur.WriteByte(ch)
			}
		case '.':
			// Split dot-chained calls when at top level and preceded by ')' or at start of chain.
			if depth == 0 {
				soFar := strings.TrimSpace(cur.String())
				if soFar == "" {
					// Leading dot in `.Bold(true)` — skip separator.
					continue
				}
				if strings.HasSuffix(soFar, ")") || strings.EqualFold(soFar, "reset") {
					flush()
					continue
				}
			}
			cur.WriteByte(ch)
		default:
			cur.WriteByte(ch)
		}
	}
	flush()
	return out
}

// ApplyModifiers parses and applies Lip Gloss modifier statements to base,
// returning the updated style and LayoutHints (including any non-fatal warnings
// in LayoutHints.Diagnostics).
func ApplyModifiers(base lipgloss.Style, stmts []string) (lipgloss.Style, LayoutHints) {
	return ApplyModifiersWithOptions(base, stmts, DefaultStyleApplyOptions())
}

// ApplyModifiersWithOptions parses and applies Lip Gloss modifier statements
// with terminal capability, focus, context-specific validation, 32 KB / 128-op
// resource caps, custom ModifierRegistry lookup, and 512-entry LRU caching.
func ApplyModifiersWithOptions(base lipgloss.Style, stmts []string, opts StyleApplyOptions) (lipgloss.Style, LayoutHints) {
	// Fast path: 512-entry generation-invalidated LRU cache when applying onto a
	// fresh lipgloss.NewStyle() base.
	useCache := base.String() == "" && isEmptyLipglossStyle(base) && len(stmts) > 0
	var cacheKey styleCacheKey
	if useCache {
		var regGen uint64
		if opts.Registry != nil {
			regGen = opts.Registry.Generation()
		}
		joined := strings.Join(stmts, "\x1f")
		if len(joined) <= MaxInlineStyleBytes {
			cacheKey = styleCacheKey{
				generation: regGen,
				focused:    opts.Focused,
				colorDepth: opts.ColorDepth,
				unicode:    opts.Unicode,
				tagName:    opts.TagName,
				rawKey:     joined,
			}
			if cachedStyle, cachedHints, ok := globalStyleCache.get(cacheKey); ok {
				for i := range cachedHints.Diagnostics {
					cachedHints.Diagnostics[i].NodeID = opts.NodeID
				}
				return cachedStyle, cachedHints
			}
		}
	}

	style := base
	var hints LayoutHints

	mono := opts.ColorDepth == fyrebridge.ColorDepthMono
	addDiag := func(code, msg string) {
		hints.Diagnostics = append(hints.Diagnostics, fyrebridge.Diagnostic{
			Severity: fyrebridge.DiagnosticWarning,
			Code:     code,
			Message:  msg,
			NodeID:   opts.NodeID,
		})
	}

	// Enforce 32 KB inline style cap (`FYRE-MOD-004`) with UTF-8 rune-boundary safety.
	totalBytes := 0
	cappedRaw := make([]string, 0, len(stmts))
	sizeExceeded := false
	for _, raw := range stmts {
		if totalBytes+len(raw) > MaxInlineStyleBytes {
			sizeExceeded = true
			rem := MaxInlineStyleBytes - totalBytes
			if rem > 0 {
				if rem > len(raw) {
					rem = len(raw)
				}
				for rem > 0 && !utf8.RuneStart(raw[rem]) {
					rem--
				}
				if rem > 0 {
					cappedRaw = append(cappedRaw, raw[:rem])
				}
			}
			break
		}
		totalBytes += len(raw)
		cappedRaw = append(cappedRaw, raw)
	}
	if sizeExceeded {
		addDiag(fyrebridge.DiagModLimitExceeded, fmt.Sprintf("inline style payload exceeded %d-byte cap; truncated", MaxInlineStyleBytes))
	}

	// Flatten any statement that itself contains chained or semicolon-separated calls.
	expanded := make([]string, 0, len(cappedRaw))
	for _, raw := range cappedRaw {
		expanded = append(expanded, ParseStyleStatements(raw)...)
	}

	// Enforce 128-modifier cap per node (`FYRE-MOD-004`).
	if len(expanded) > MaxModifiersPerNode {
		addDiag(fyrebridge.DiagModLimitExceeded, fmt.Sprintf("node modifier count (%d) exceeded %d-modifier cap; remaining modifiers ignored", len(expanded), MaxModifiersPerNode))
		expanded = expanded[:MaxModifiersPerNode]
	}

	for _, stmt := range expanded {
		trimmed := strings.TrimSpace(stmt)
		if trimmed == "" {
			continue
		}
		if strings.EqualFold(trimmed, "reset") || strings.EqualFold(trimmed, "reset()") {
			style = lipgloss.NewStyle()
			diags := hints.Diagnostics
			hints = LayoutHints{WasReset: true, Diagnostics: diags}
			continue
		}

		name, args, ok := parseModifierCall(trimmed)
		if !ok {
			addDiag(fyrebridge.DiagModInvalidArg, fmt.Sprintf("malformed style modifier statement %q", trimmed))
			continue
		}

		// Strictly reject legacy $-prefixed two-way binding syntax per client-spec v1.2.0 §6.3 (`FYRE-MOD-004`).
		if hasDisallowedBindingSyntax(args) {
			addDiag(fyrebridge.DiagModDisallowedSyntax, fmt.Sprintf("modifier %q uses forbidden $-prefixed binding syntax; use one-way attr(...) + CustomEvent", name))
			continue
		}

		lowerName := strings.ToLower(name)
		// Check custom ModifierRegistry first so custom overrides/extensions work.
		if opts.Registry != nil {
			if custom, found := opts.Registry.lookup(lowerName); found {
				if len(custom.allowedTags) > 0 && opts.TagName != "" && !custom.allowedTags[opts.TagName] {
					addDiag(fyrebridge.DiagModContextMismatch, fmt.Sprintf("modifier %q is not applicable to <%s>", custom.name, opts.TagName))
					continue
				}
				nextStyle, err := custom.handler(style, args, &hints, opts)
				if err != nil {
					addDiag(fyrebridge.DiagModInvalidArg, fmt.Sprintf("custom modifier %q failed: %v", custom.name, err))
					continue
				}
				style = nextStyle
				continue
			}
		}

		switch lowerName {
		case "foreground", "fg", "color":
			if len(args) != 1 {
				addDiag(fyrebridge.DiagModInvalidArg, fmt.Sprintf("%s expects 1 color argument, got %d", name, len(args)))
				continue
			}
			c, ok := parseColorValue(args[0])
			if !ok {
				addDiag(fyrebridge.DiagModInvalidArg, fmt.Sprintf("invalid color %q in %s", args[0], name))
				continue
			}
			if !mono {
				style = style.Foreground(c)
			}

		case "background", "bg":
			if len(args) != 1 {
				addDiag(fyrebridge.DiagModInvalidArg, fmt.Sprintf("%s expects 1 color argument, got %d", name, len(args)))
				continue
			}
			c, ok := parseColorValue(args[0])
			if !ok {
				addDiag(fyrebridge.DiagModInvalidArg, fmt.Sprintf("invalid color %q in %s", args[0], name))
				continue
			}
			if !mono {
				style = style.Background(c)
			}

		case "bold":
			v, ok := parseOptionalBoolArg(args, true)
			if !ok {
				addDiag(fyrebridge.DiagModInvalidArg, fmt.Sprintf("invalid bool argument in %s", trimmed))
				continue
			}
			style = style.Bold(v)

		case "italic":
			v, ok := parseOptionalBoolArg(args, true)
			if !ok {
				addDiag(fyrebridge.DiagModInvalidArg, fmt.Sprintf("invalid bool argument in %s", trimmed))
				continue
			}
			style = style.Italic(v)

		case "underline":
			v, ok := parseOptionalBoolArg(args, true)
			if !ok {
				addDiag(fyrebridge.DiagModInvalidArg, fmt.Sprintf("invalid bool argument in %s", trimmed))
				continue
			}
			style = style.Underline(v)

		case "faint", "dim":
			v, ok := parseOptionalBoolArg(args, true)
			if !ok {
				addDiag(fyrebridge.DiagModInvalidArg, fmt.Sprintf("invalid bool argument in %s", trimmed))
				continue
			}
			style = style.Faint(v)

		case "reverse":
			v, ok := parseOptionalBoolArg(args, true)
			if !ok {
				addDiag(fyrebridge.DiagModInvalidArg, fmt.Sprintf("invalid bool argument in %s", trimmed))
				continue
			}
			style = style.Reverse(v)

		case "strikethrough":
			v, ok := parseOptionalBoolArg(args, true)
			if !ok {
				addDiag(fyrebridge.DiagModInvalidArg, fmt.Sprintf("invalid bool argument in %s", trimmed))
				continue
			}
			style = style.Strikethrough(v)

		case "blink":
			v, ok := parseOptionalBoolArg(args, true)
			if !ok {
				addDiag(fyrebridge.DiagModInvalidArg, fmt.Sprintf("invalid bool argument in %s", trimmed))
				continue
			}
			style = style.Blink(v)

		case "border", "borderstyle":
			if len(args) < 1 || len(args) > 5 {
				addDiag(fyrebridge.DiagModInvalidArg, fmt.Sprintf("%s expects 1..5 arguments, got %d", name, len(args)))
				continue
			}
			kind := strings.ToLower(unquoteArg(args[0]))
			border, hasBorder, ok := resolveBorderKind(kind, opts.Unicode)
			if !ok {
				addDiag(fyrebridge.DiagModInvalidArg, fmt.Sprintf("unknown border style %q", kind))
				continue
			}
			hints.BorderKind = kind
			hints.HasBorder = hasBorder
			if !hasBorder {
				style = style.BorderStyle(lipgloss.Border{}).BorderTop(false).BorderRight(false).BorderBottom(false).BorderLeft(false)
			} else if len(args) == 1 {
				style = style.Border(border)
			} else {
				sides := make([]bool, 0, len(args)-1)
				valid := true
				for _, a := range args[1:] {
					b, ok := parseBoolArg(a)
					if !ok {
						valid = false
						break
					}
					sides = append(sides, b)
				}
				if !valid {
					addDiag(fyrebridge.DiagModInvalidArg, fmt.Sprintf("invalid border side flags in %s", trimmed))
					continue
				}
				style = style.Border(border, sides...)
			}

		case "borderforeground":
			if len(args) != 1 {
				addDiag(fyrebridge.DiagModInvalidArg, fmt.Sprintf("%s expects 1 color argument, got %d", name, len(args)))
				continue
			}
			c, ok := parseColorValue(args[0])
			if !ok {
				addDiag(fyrebridge.DiagModInvalidArg, fmt.Sprintf("invalid color %q in %s", args[0], name))
				continue
			}
			if !mono {
				style = style.BorderForeground(c)
			}

		case "borderbackground":
			if len(args) != 1 {
				addDiag(fyrebridge.DiagModInvalidArg, fmt.Sprintf("%s expects 1 color argument, got %d", name, len(args)))
				continue
			}
			c, ok := parseColorValue(args[0])
			if !ok {
				addDiag(fyrebridge.DiagModInvalidArg, fmt.Sprintf("invalid color %q in %s", args[0], name))
				continue
			}
			if !mono {
				style = style.BorderBackground(c)
			}

		case "bordertop":
			v, ok := parseOptionalBoolArg(args, true)
			if !ok {
				addDiag(fyrebridge.DiagModInvalidArg, fmt.Sprintf("invalid bool argument in %s", trimmed))
				continue
			}
			style = style.BorderTop(v)

		case "borderright":
			v, ok := parseOptionalBoolArg(args, true)
			if !ok {
				addDiag(fyrebridge.DiagModInvalidArg, fmt.Sprintf("invalid bool argument in %s", trimmed))
				continue
			}
			style = style.BorderRight(v)

		case "borderbottom":
			v, ok := parseOptionalBoolArg(args, true)
			if !ok {
				addDiag(fyrebridge.DiagModInvalidArg, fmt.Sprintf("invalid bool argument in %s", trimmed))
				continue
			}
			style = style.BorderBottom(v)

		case "borderleft":
			v, ok := parseOptionalBoolArg(args, true)
			if !ok {
				addDiag(fyrebridge.DiagModInvalidArg, fmt.Sprintf("invalid bool argument in %s", trimmed))
				continue
			}
			style = style.BorderLeft(v)

		case "padding":
			nums, ok := parseIntArgs(args, 1, 4)
			if !ok {
				addDiag(fyrebridge.DiagModInvalidArg, fmt.Sprintf("Padding expects 1..4 non-negative integers, got %q", trimmed))
				continue
			}
			style = style.Padding(nums...)

		case "paddingtop":
			nums, ok := parseIntArgs(args, 1, 1)
			if !ok {
				addDiag(fyrebridge.DiagModInvalidArg, fmt.Sprintf("PaddingTop expects 1 integer, got %q", trimmed))
				continue
			}
			style = style.PaddingTop(nums[0])

		case "paddingright":
			nums, ok := parseIntArgs(args, 1, 1)
			if !ok {
				addDiag(fyrebridge.DiagModInvalidArg, fmt.Sprintf("PaddingRight expects 1 integer, got %q", trimmed))
				continue
			}
			style = style.PaddingRight(nums[0])

		case "paddingbottom":
			nums, ok := parseIntArgs(args, 1, 1)
			if !ok {
				addDiag(fyrebridge.DiagModInvalidArg, fmt.Sprintf("PaddingBottom expects 1 integer, got %q", trimmed))
				continue
			}
			style = style.PaddingBottom(nums[0])

		case "paddingleft":
			nums, ok := parseIntArgs(args, 1, 1)
			if !ok {
				addDiag(fyrebridge.DiagModInvalidArg, fmt.Sprintf("PaddingLeft expects 1 integer, got %q", trimmed))
				continue
			}
			style = style.PaddingLeft(nums[0])

		case "margin":
			nums, ok := parseIntArgs(args, 1, 4)
			if !ok {
				addDiag(fyrebridge.DiagModInvalidArg, fmt.Sprintf("Margin expects 1..4 non-negative integers, got %q", trimmed))
				continue
			}
			style = style.Margin(nums...)

		case "margintop":
			nums, ok := parseIntArgs(args, 1, 1)
			if !ok {
				addDiag(fyrebridge.DiagModInvalidArg, fmt.Sprintf("MarginTop expects 1 integer, got %q", trimmed))
				continue
			}
			style = style.MarginTop(nums[0])

		case "marginright":
			nums, ok := parseIntArgs(args, 1, 1)
			if !ok {
				addDiag(fyrebridge.DiagModInvalidArg, fmt.Sprintf("MarginRight expects 1 integer, got %q", trimmed))
				continue
			}
			style = style.MarginRight(nums[0])

		case "marginbottom":
			nums, ok := parseIntArgs(args, 1, 1)
			if !ok {
				addDiag(fyrebridge.DiagModInvalidArg, fmt.Sprintf("MarginBottom expects 1 integer, got %q", trimmed))
				continue
			}
			style = style.MarginBottom(nums[0])

		case "marginleft":
			nums, ok := parseIntArgs(args, 1, 1)
			if !ok {
				addDiag(fyrebridge.DiagModInvalidArg, fmt.Sprintf("MarginLeft expects 1 integer, got %q", trimmed))
				continue
			}
			style = style.MarginLeft(nums[0])

		case "width":
			nums, ok := parseIntArgs(args, 1, 1)
			if !ok {
				addDiag(fyrebridge.DiagModInvalidArg, fmt.Sprintf("Width expects 1 integer, got %q", trimmed))
				continue
			}
			hints.Width = nums[0]
			if nums[0] > 0 {
				style = style.Width(nums[0])
			}

		case "maxwidth":
			nums, ok := parseIntArgs(args, 1, 1)
			if !ok {
				addDiag(fyrebridge.DiagModInvalidArg, fmt.Sprintf("MaxWidth expects 1 integer, got %q", trimmed))
				continue
			}
			hints.MaxWidth = nums[0]
			if nums[0] > 0 {
				style = style.MaxWidth(nums[0])
			}

		case "height":
			nums, ok := parseIntArgs(args, 1, 1)
			if !ok {
				addDiag(fyrebridge.DiagModInvalidArg, fmt.Sprintf("Height expects 1 integer, got %q", trimmed))
				continue
			}
			hints.Height = nums[0]
			if nums[0] > 0 {
				style = style.Height(nums[0])
			}

		case "maxheight":
			nums, ok := parseIntArgs(args, 1, 1)
			if !ok {
				addDiag(fyrebridge.DiagModInvalidArg, fmt.Sprintf("MaxHeight expects 1 integer, got %q", trimmed))
				continue
			}
			hints.MaxHeight = nums[0]
			if nums[0] > 0 {
				style = style.MaxHeight(nums[0])
			}

		case "align", "alignhorizontal":
			if len(args) != 1 {
				addDiag(fyrebridge.DiagModInvalidArg, fmt.Sprintf("%s expects 1 alignment argument", name))
				continue
			}
			val := strings.ToLower(unquoteArg(args[0]))
			switch val {
			case "left", "leading":
				hints.Align = "left"
				style = style.AlignHorizontal(lipgloss.Left)
			case "center", "middle":
				hints.Align = "center"
				style = style.AlignHorizontal(lipgloss.Center)
			case "right", "trailing":
				hints.Align = "right"
				style = style.AlignHorizontal(lipgloss.Right)
			default:
				addDiag(fyrebridge.DiagModInvalidArg, fmt.Sprintf("invalid horizontal alignment %q", val))
			}

		case "alignvertical":
			if len(args) != 1 {
				addDiag(fyrebridge.DiagModInvalidArg, fmt.Sprintf("%s expects 1 alignment argument", name))
				continue
			}
			val := strings.ToLower(unquoteArg(args[0]))
			switch val {
			case "top":
				hints.AlignVertical = "top"
				style = style.AlignVertical(lipgloss.Top)
			case "center", "middle":
				hints.AlignVertical = "center"
				style = style.AlignVertical(lipgloss.Center)
			case "bottom":
				hints.AlignVertical = "bottom"
				style = style.AlignVertical(lipgloss.Bottom)
			default:
				addDiag(fyrebridge.DiagModInvalidArg, fmt.Sprintf("invalid vertical alignment %q", val))
			}

		case "focusborder":
			if len(args) != 1 {
				addDiag(fyrebridge.DiagModInvalidArg, fmt.Sprintf("%s expects 1 color argument", name))
				continue
			}
			c, ok := parseColorValue(args[0])
			if !ok {
				addDiag(fyrebridge.DiagModInvalidArg, fmt.Sprintf("invalid color %q in %s", args[0], name))
				continue
			}
			hints.FocusBorder = unquoteArg(args[0])
			if opts.Focused && !mono {
				style = style.BorderForeground(c)
			}

		case "focusforeground":
			if len(args) != 1 {
				addDiag(fyrebridge.DiagModInvalidArg, fmt.Sprintf("%s expects 1 color argument", name))
				continue
			}
			c, ok := parseColorValue(args[0])
			if !ok {
				addDiag(fyrebridge.DiagModInvalidArg, fmt.Sprintf("invalid color %q in %s", args[0], name))
				continue
			}
			hints.FocusForeground = unquoteArg(args[0])
			if opts.Focused && !mono {
				style = style.Foreground(c)
			}

		case "focusbackground":
			if len(args) != 1 {
				addDiag(fyrebridge.DiagModInvalidArg, fmt.Sprintf("%s expects 1 color argument", name))
				continue
			}
			c, ok := parseColorValue(args[0])
			if !ok {
				addDiag(fyrebridge.DiagModInvalidArg, fmt.Sprintf("invalid color %q in %s", args[0], name))
				continue
			}
			hints.FocusBackground = unquoteArg(args[0])
			if opts.Focused && !mono {
				style = style.Background(c)
			}

		case "gap", "spacing":
			if opts.TagName != "" && !isLayoutContainerTag(opts.TagName) {
				addDiag(fyrebridge.DiagModContextMismatch, fmt.Sprintf("%s() is only applicable to layout containers, not <%s>", name, opts.TagName))
				continue
			}
			nums, ok := parseIntArgs(args, 1, 1)
			if !ok {
				addDiag(fyrebridge.DiagModInvalidArg, fmt.Sprintf("%s expects 1 integer, got %q", name, trimmed))
				continue
			}
			hints.Gap = nums[0]
			hints.HasGap = true

		default:
			addDiag(fyrebridge.DiagModUnknown, fmt.Sprintf("unknown Lip Gloss modifier %q", name))
		}
	}

	if useCache && cacheKey.rawKey != "" {
		globalStyleCache.put(cacheKey, style, hints)
	}
	return style, hints
}

func isNoColor(c color.Color) bool {
	if c == nil {
		return true
	}
	_, ok := c.(lipgloss.NoColor)
	return ok
}

func isEmptyLipglossStyle(s lipgloss.Style) bool {
	return !s.GetBold() && !s.GetItalic() && !s.GetUnderline() &&
		!s.GetFaint() && !s.GetReverse() && !s.GetStrikethrough() && !s.GetBlink() &&
		s.GetWidth() == 0 && s.GetHeight() == 0 &&
		s.GetHorizontalPadding() == 0 && s.GetVerticalPadding() == 0 &&
		s.GetHorizontalMargins() == 0 && s.GetVerticalMargins() == 0 &&
		s.GetHorizontalBorderSize() == 0 && s.GetVerticalBorderSize() == 0 &&
		isNoColor(s.GetForeground()) && isNoColor(s.GetBackground())
}

func isLayoutContainerTag(tag string) bool {
	switch tag {
	case "VStack", "LazyVStack", "Group", "Column", "HStack", "Row", "Box", "Card", "Panel", "Block", "Section", "Grid", "ZStack", "Overlay", "Center", "ScrollView", "Viewport", "body":
		return true
	default:
		return false
	}
}

func hasDisallowedBindingSyntax(args []string) bool {
	for _, raw := range args {
		a := strings.TrimSpace(raw)
		if a == "" {
			continue
		}
		// Ignore quoted string literals (e.g. "$100.00").
		if (a[0] == '"' && a[len(a)-1] == '"') || (a[0] == '\'' && a[len(a)-1] == '\'') {
			continue
		}
		if idx := strings.IndexByte(a, ':'); idx > 0 {
			rhs := strings.TrimSpace(a[idx+1:])
			if strings.HasPrefix(rhs, "$") && len(rhs) > 1 {
				return true
			}
		}
		if strings.HasPrefix(a, "$") && len(a) > 1 {
			return true
		}
	}
	return false
}

func parseModifierCall(stmt string) (name string, args []string, ok bool) {
	openIdx := strings.IndexByte(stmt, '(')
	if openIdx <= 0 || !strings.HasSuffix(stmt, ")") {
		return "", nil, false
	}
	name = strings.TrimSpace(stmt[:openIdx])
	if name == "" {
		return "", nil, false
	}
	inner := strings.TrimSpace(stmt[openIdx+1 : len(stmt)-1])
	if inner == "" {
		return name, nil, true
	}

	var cur strings.Builder
	depth := 0
	var quote byte
	escaped := false

	for i := 0; i < len(inner); i++ {
		ch := inner[i]
		if escaped {
			cur.WriteByte(ch)
			escaped = false
			continue
		}
		if quote != 0 {
			cur.WriteByte(ch)
			if ch == '\\' {
				escaped = true
			} else if ch == quote {
				quote = 0
			}
			continue
		}
		switch ch {
		case '"', '\'':
			quote = ch
			cur.WriteByte(ch)
		case '(':
			depth++
			cur.WriteByte(ch)
		case ')':
			if depth > 0 {
				depth--
			}
			cur.WriteByte(ch)
		case ',':
			if depth == 0 {
				args = append(args, strings.TrimSpace(cur.String()))
				cur.Reset()
			} else {
				cur.WriteByte(ch)
			}
		default:
			cur.WriteByte(ch)
		}
	}
	if depth != 0 || quote != 0 {
		return "", nil, false
	}
	args = append(args, strings.TrimSpace(cur.String()))
	return name, args, true
}

func unquoteArg(raw string) string {
	s := strings.TrimSpace(raw)
	if len(s) >= 2 && ((s[0] == '"' && s[len(s)-1] == '"') || (s[0] == '\'' && s[len(s)-1] == '\'')) {
		return s[1 : len(s)-1]
	}
	return s
}

func parseBoolArg(raw string) (bool, bool) {
	switch strings.ToLower(unquoteArg(raw)) {
	case "true", "1", "yes", "on":
		return true, true
	case "false", "0", "no", "off":
		return false, true
	default:
		return false, false
	}
}

func parseOptionalBoolArg(args []string, defaultVal bool) (bool, bool) {
	if len(args) == 0 {
		return defaultVal, true
	}
	if len(args) != 1 {
		return false, false
	}
	return parseBoolArg(args[0])
}

func parseIntArgs(args []string, minArgs, maxArgs int) ([]int, bool) {
	if len(args) < minArgs || len(args) > maxArgs {
		return nil, false
	}
	out := make([]int, 0, len(args))
	for _, a := range args {
		s := strings.TrimSpace(unquoteArg(a))
		s = strings.TrimSuffix(s, "ch")
		s = strings.TrimSuffix(s, "px")
		n, err := strconv.Atoi(strings.TrimSpace(s))
		if err != nil || n < 0 {
			return nil, false
		}
		out = append(out, n)
	}
	return out, true
}

var namedColors = map[string]string{
	"black":         "#000000",
	"red":           "#EF4444",
	"green":         "#22C55E",
	"yellow":        "#EAB308",
	"blue":          "#3B82F6",
	"magenta":       "#D946EF",
	"cyan":          "#06B6D4",
	"white":         "#F8FAFC",
	"gray":          "#94A3B8",
	"grey":          "#94A3B8",
	"brightred":     "#FB7185",
	"brightgreen":   "#34D399",
	"brightyellow":  "#FBBF24",
	"brightblue":    "#60A5FA",
	"brightmagenta": "#E879F9",
	"brightcyan":    "#38BDF8",
	"brightwhite":   "#FFFFFF",
	"orange":        "#F97316",
	"purple":        "#A855F7",
	"pink":          "#EC4899",
	"teal":          "#14B8A6",
	"indigo":        "#6366F1",
	"amber":         "#F59E0B",
	"emerald":       "#10B981",
	"rose":          "#F43F5E",
	"slate":         "#64748B",
	"zinc":          "#71717A",
	"muted":         "#9CA3AF",
	"accent":        "#7C6EF6",
}

func parseColorValue(raw string) (color.Color, bool) {
	val := strings.TrimSpace(unquoteArg(raw))
	if val == "" {
		return nil, false
	}
	lower := strings.ToLower(val)
	if hex, ok := namedColors[lower]; ok {
		return lipgloss.Color(hex), true
	}
	if strings.HasPrefix(val, "#") {
		hex := val[1:]
		if len(hex) == 3 && isHexString(hex) {
			expanded := fmt.Sprintf("#%c%c%c%c%c%c", hex[0], hex[0], hex[1], hex[1], hex[2], hex[2])
			return lipgloss.Color(expanded), true
		}
		if len(hex) == 6 && isHexString(hex) {
			return lipgloss.Color(val), true
		}
		return nil, false
	}
	if strings.HasPrefix(lower, "rgb(") && strings.HasSuffix(lower, ")") {
		parts := strings.Split(val[4:len(val)-1], ",")
		if len(parts) != 3 {
			return nil, false
		}
		var rgb [3]int
		for i, p := range parts {
			n, err := strconv.Atoi(strings.TrimSpace(p))
			if err != nil || n < 0 || n > 255 {
				return nil, false
			}
			rgb[i] = n
		}
		return lipgloss.Color(fmt.Sprintf("#%02X%02X%02X", rgb[0], rgb[1], rgb[2])), true
	}
	if n, err := strconv.Atoi(val); err == nil && n >= 0 && n <= 255 {
		return lipgloss.Color(val), true
	}
	return nil, false
}

func isHexString(s string) bool {
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')) {
			return false
		}
	}
	return len(s) > 0
}

func resolveBorderKind(kind string, unicode bool) (lipgloss.Border, bool, bool) {
	switch kind {
	case "none":
		return lipgloss.Border{}, false, true
	case "hidden":
		return lipgloss.HiddenBorder(), true, true
	case "ascii":
		return lipgloss.ASCIIBorder(), true, true
	case "rounded":
		if !unicode {
			return lipgloss.ASCIIBorder(), true, true
		}
		return lipgloss.RoundedBorder(), true, true
	case "double":
		if !unicode {
			return lipgloss.ASCIIBorder(), true, true
		}
		return lipgloss.DoubleBorder(), true, true
	case "thick":
		if !unicode {
			return lipgloss.ASCIIBorder(), true, true
		}
		return lipgloss.ThickBorder(), true, true
	case "normal":
		if !unicode {
			return lipgloss.ASCIIBorder(), true, true
		}
		return lipgloss.NormalBorder(), true, true
	case "block":
		if !unicode {
			return lipgloss.ASCIIBorder(), true, true
		}
		return lipgloss.BlockBorder(), true, true
	default:
		return lipgloss.Border{}, false, false
	}
}

// SupportedElements returns the canonical list of VML elements rendered natively
// by Fyre Bubble Tea.
func SupportedElements() []string {
	return []string{
		"vml", "head", "body",
		"VStack", "Column", "HStack", "Row", "ZStack", "Overlay", "Center", "Clear",
		"Box", "Card", "Panel", "Block", "Section",
		"Grid", "Spacer", "Divider", "Rule", "ScrollView", "Viewport", "Modal", "Popup",
		"Text", "Paragraph", "Heading", "Label", "Span", "Markdown", "Badge", "Tag", "Code",
		"Image", "AsyncImage",
		"Button", "TextInput", "TextField", "Input", "TextArea", "SearchBar", "SearchInput",
		"Checkbox", "Toggle", "Switch", "RadioGroup", "RadioItem", "Radio",
		"Slider", "Stepper", "NumberInput", "Select", "Option", "Tabs", "Tab", "Link",
		"List", "LazyVStack", "Group", "ListItem", "Table", "Cell", "Header",
		"Progress", "Gauge", "LineGauge", "Sparkline", "BarChart", "Bar",
		"Canvas", "CanvasLine", "CanvasRect", "CanvasCircle", "CanvasWave", "CanvasOrbit",
		"Spinner", "PhaseAnimator", "AnimatedCounter",
	}
}

// SupportedModifiers returns the canonical list of Lip Gloss modifiers supported
// by Fyre Bubble Tea's VSS engine.
func SupportedModifiers() []string {
	return []string{
		"Foreground", "Background", "Bold", "Italic", "Underline", "Faint",
		"Reverse", "Strikethrough", "Blink",
		"Border", "BorderStyle", "BorderForeground", "BorderBackground",
		"BorderTop", "BorderRight", "BorderBottom", "BorderLeft",
		"Padding", "PaddingTop", "PaddingRight", "PaddingBottom", "PaddingLeft",
		"Margin", "MarginTop", "MarginRight", "MarginBottom", "MarginLeft",
		"Width", "MaxWidth", "Height", "MaxHeight",
		"Align", "AlignHorizontal", "AlignVertical",
		"FocusBorder", "FocusForeground", "FocusBackground",
		"Gap", "Spacing", "reset",
	}
}

// DialectCapabilities returns the fyrebridge.DialectCapabilities advertised by
// this native Bubble Tea renderer for VSS `@supports (...)` evaluation.
func DialectCapabilities() *fyrebridge.DialectCapabilities {
	return fyrebridge.NewDialectCapabilities(
		fyrebridge.Dialect,
		SupportedElements(),
		SupportedModifiers(),
		func(signature string) bool {
			trimmed := strings.TrimSpace(signature)
			if trimmed == "" {
				return false
			}
			_, hints := ApplyModifiers(lipgloss.NewStyle(), []string{trimmed})
			return len(hints.Diagnostics) == 0
		},
	)
}
