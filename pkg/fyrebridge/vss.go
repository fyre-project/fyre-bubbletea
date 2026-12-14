package fyrebridge

import (
	"fmt"
	"sort"
	"strconv"
	"strings"
	"sync"
)

// VSS 1.0 Core resource and security bounds.
const (
	MaxStylesheetBytes   = 512_000
	MaxNestingDepth      = 64
	MaxImportDepth       = 8
	MaxVarExpansionDepth = 32
	MaxVarExpandedBytes  = 4_096
)

// DialectCapabilities publishes the active renderer's supported VML elements
// and Lip Gloss / Bubble Tea modifier capabilities for O(1) `@supports (...)`
// evaluation.
type DialectCapabilities struct {
	Dialect                   string
	SupportedElements         map[string]bool
	SupportedModifiers        map[string]bool
	SupportsModifierSignature func(signature string) bool
}

// NewDialectCapabilities constructs a DialectCapabilities manifest from slices
// of supported element and modifier names plus an optional signature probe.
func NewDialectCapabilities(
	dialect string,
	elements []string,
	modifiers []string,
	sigProbe func(string) bool,
) *DialectCapabilities {
	if strings.TrimSpace(dialect) == "" {
		dialect = Dialect
	}
	elemMap := make(map[string]bool, len(elements))
	for _, el := range elements {
		elemMap[el] = true
	}
	modMap := make(map[string]bool, len(modifiers))
	for _, m := range modifiers {
		modMap[m] = true
	}
	return &DialectCapabilities{
		Dialect:                   strings.ToLower(strings.TrimSpace(dialect)),
		SupportedElements:         elemMap,
		SupportedModifiers:        modMap,
		SupportsModifierSignature: sigProbe,
	}
}

func (d *DialectCapabilities) toWire(fallbackDialect string) wireDialectCapabilities {
	dialect := fallbackDialect
	if dialect == "" {
		dialect = Dialect
	}
	if d == nil {
		return wireDialectCapabilities{Dialect: dialect}
	}
	if strings.TrimSpace(d.Dialect) != "" {
		dialect = strings.ToLower(strings.TrimSpace(d.Dialect))
	}
	elems := make([]string, 0, len(d.SupportedElements))
	for k, ok := range d.SupportedElements {
		if ok {
			elems = append(elems, k)
		}
	}
	sort.Strings(elems)

	mods := make([]string, 0, len(d.SupportedModifiers))
	for k, ok := range d.SupportedModifiers {
		if ok {
			mods = append(mods, k)
		}
	}
	sort.Strings(mods)

	return wireDialectCapabilities{
		Dialect:            dialect,
		SupportedElements:  elems,
		SupportedModifiers: mods,
		HasSignatureProbe:  d.SupportsModifierSignature != nil,
	}
}

// SupportsCache memoizes `@supports (...)` probes per session without ever
// holding its internal lock while invoking user-provided signature callbacks.
type SupportsCache struct {
	mu    sync.RWMutex
	cache map[string]bool
}

// NewSupportsCache creates an empty thread-safe SupportsCache.
func NewSupportsCache() *SupportsCache {
	return &SupportsCache{cache: make(map[string]bool)}
}

// Clear removes all cached `@supports` query results.
func (c *SupportsCache) Clear() {
	c.mu.Lock()
	c.cache = make(map[string]bool)
	c.mu.Unlock()
}

func (c *SupportsCache) wrapProbe(caps *DialectCapabilities) cgoSupportsProbeFunc {
	if caps == nil || caps.SupportsModifierSignature == nil {
		return nil
	}
	probe := caps.SupportsModifierSignature
	if c == nil {
		return probe
	}
	return func(normalizedQuery string) bool {
		// Bare zero-argument presence checks like `Border()` resolve directly
		// from SupportedModifiers when present (matching VSS 1.1.0 @supports
		// modifier presence checks without invoking the signature probe).
		if strings.HasSuffix(normalizedQuery, ")") {
			if open := strings.IndexByte(normalizedQuery, '('); open > 0 {
				args := strings.TrimSpace(normalizedQuery[open+1 : len(normalizedQuery)-1])
				if args == "" && len(caps.SupportedModifiers) > 0 {
					modName := strings.TrimSpace(normalizedQuery[:open])
					return caps.SupportedModifiers[modName]
				}
			}
		}
		key := "sig:" + normalizedQuery
		c.mu.RLock()
		v, ok := c.cache[key]
		c.mu.RUnlock()
		if ok {
			return v
		}
		supported := probe(normalizedQuery)
		c.mu.Lock()
		c.cache[key] = supported
		c.mu.Unlock()
		return supported
	}
}

// Evaluate evaluates cond against caps via `crane_vss_resolve`, memoizing
// signature-level probes in c.
func (c *SupportsCache) Evaluate(cond *VSSSupportsCondition, caps *DialectCapabilities) bool {
	if cond == nil || strings.TrimSpace(cond.raw) == "" {
		return false
	}
	css := fmt.Sprintf("@supports %s { Box { __ok(); } }", cond.raw)
	req := wireVSSResolveRequest{
		Root: &wireSubtreeNode{ID: 1, Kind: wireNodeKindElement, TagName: "Box"},
		InlineBlocks: []wireInlineStyleBlock{
			{Body: css},
		},
		Capabilities: caps.toWire(Dialect),
	}
	res, ok := craneVSSResolve(&req, c.wrapProbe(caps))
	return ok && len(res.StyleTable) > 0
}

// MARK: - Specificity & Public AST Summary Types

// VSSSpecificity represents a CSS Selectors Level 4 specificity tuple (A, B, C).
type VSSSpecificity struct {
	A int // #id
	B int // .class, [attr], :pseudo-class
	C int // Type
}

// Compare returns -1 if s < other, 0 if equal, +1 if s > other.
func (s VSSSpecificity) Compare(other VSSSpecificity) int {
	if s.A != other.A {
		if s.A < other.A {
			return -1
		}
		return 1
	}
	if s.B != other.B {
		if s.B < other.B {
			return -1
		}
		return 1
	}
	if s.C != other.C {
		if s.C < other.C {
			return -1
		}
		return 1
	}
	return 0
}

// Add sums two specificity tuples component-wise.
func (s VSSSpecificity) Add(other VSSSpecificity) VSSSpecificity {
	return VSSSpecificity{A: s.A + other.A, B: s.B + other.B, C: s.C + other.C}
}

// VSSComplexSelector represents a validated CSS selector.
type VSSComplexSelector struct {
	raw  string
	spec VSSSpecificity
}

// Specificity returns the computed specificity of s.
func (s VSSComplexSelector) Specificity() VSSSpecificity { return s.spec }

// VSSMediaQueryList represents a parsed CSS Media Queries Level 4/5 query list.
type VSSMediaQueryList struct {
	raw string
}

// VSSSupportsCondition represents a parsed VSS `@supports` condition expression.
type VSSSupportsCondition struct {
	raw string
}

// VSSCustomProperty represents a `--token: value;` declaration.
type VSSCustomProperty struct {
	Name  string
	Value string
}

// VSSRuleStatement is either a `reset;` directive or an opaque modifier call statement.
type VSSRuleStatement struct {
	IsReset   bool
	Statement string
}

// VSSStyleRule is a parsed style rule with selectors, custom properties, and ordered modifier statements.
type VSSStyleRule struct {
	Selectors        []VSSComplexSelector
	CustomProperties []VSSCustomProperty
	Statements       []VSSRuleStatement
}

// VSSParsedStylesheet is the output of LocalVSSParser.Parse (`crane_vss_parse`).
type VSSParsedStylesheet struct {
	ItemCount   int
	RuleCount   int
	Diagnostics []Diagnostic
}

// VSSInlineStyleResult is the output of LocalVSSParser.ParseInlineStyle (`crane_vss_parse_inline_style`).
type VSSInlineStyleResult struct {
	CustomProperties []VSSCustomProperty
	Statements       []VSSRuleStatement
	Diagnostics      []Diagnostic
}

// MARK: - Public Utilities (Delegated to Zig `crane-mock`)

// StripVSSCommentsAndBOM strips an optional UTF-8 BOM and all `/* ... */`
// block comments outside quoted strings while preserving `//` URLs intact
// via `crane_vss_strip_comments`.
func StripVSSCommentsAndBOM(source string) string {
	return craneVSSStripComments(source)
}

// IsVSSContentTypeCompatible reports whether rawContentType is compatible with activeDialect.
// Empty, `text/vss`, `text/css`, `text/<dialect>+vss`, and legacy `application/<dialect>+vss` match.
func IsVSSContentTypeCompatible(rawContentType, activeDialect string) bool {
	raw := rawContentType
	if idx := strings.IndexByte(raw, ';'); idx >= 0 {
		raw = raw[:idx]
	}
	mt := strings.ToLower(strings.TrimSpace(raw))
	if mt == "" || mt == GenericVSSMediaType || mt == "text/css" {
		return true
	}
	dialect := strings.ToLower(strings.TrimSpace(activeDialect))
	if dialect == "" {
		dialect = Dialect
	}
	return mt == "text/"+dialect+"+vss" || mt == "application/"+dialect+"+vss"
}

// SanitizeVSSURL resolves rawURL against baseURL and enforces VSS 1.0 §2.3
// URL scheme safety via `crane_vss_resolve_url_ex`.
func SanitizeVSSURL(rawURL, baseURL string) (string, bool) {
	return craneVSSResolveURLEx(rawURL, baseURL, false)
}

// MARK: - LocalVSSParser (Delegated to Zig `crane-mock`)

// LocalVSSParser delegates VSS 1.0 stylesheet & inline style parsing to `crane-mock`.
type LocalVSSParser struct{}

// NewLocalVSSParser constructs a LocalVSSParser.
func NewLocalVSSParser() *LocalVSSParser { return &LocalVSSParser{} }

// Parse parses a VSS 1.0 stylesheet via `crane_vss_parse`.
func (p *LocalVSSParser) Parse(source, baseURL string) *VSSParsedStylesheet {
	res, ok := craneVSSParse(source, baseURL)
	if !ok {
		return &VSSParsedStylesheet{}
	}
	return &VSSParsedStylesheet{
		ItemCount:   int(res.ItemCount),
		RuleCount:   int(res.TotalRules),
		Diagnostics: classifyVSSDiagnostics(res.Diagnostics),
	}
}

// ParseInlineStyle parses an inline `style="..."` string via `crane_vss_parse_inline_style`.
func (p *LocalVSSParser) ParseInlineStyle(raw string) *VSSInlineStyleResult {
	res, ok := craneVSSParseInlineStyle(raw)
	if !ok {
		return &VSSInlineStyleResult{}
	}
	return &VSSInlineStyleResult{
		CustomProperties: res.CustomProperties,
		Statements:       res.Statements,
		Diagnostics:      classifyVSSDiagnostics(res.Diagnostics),
	}
}

// ParseSelectorList validates a CSS selector list via `crane_vss_parse`.
func (p *LocalVSSParser) ParseSelectorList(source string) ([]VSSComplexSelector, bool) {
	trimmed := strings.TrimSpace(source)
	if trimmed == "" {
		return nil, false
	}
	res, ok := craneVSSParse(trimmed+" { __probe(); }", "")
	if !ok || res.TotalRules == 0 || len(res.Diagnostics) > 0 {
		return nil, false
	}
	return []VSSComplexSelector{{raw: trimmed}}, true
}

// ParseMediaQueryList parses a CSS Media Queries Level 4/5 query list.
func (p *LocalVSSParser) ParseMediaQueryList(source string) VSSMediaQueryList {
	return VSSMediaQueryList{raw: strings.TrimSpace(source)}
}

// ParseSupportsCondition parses a VSS `@supports` condition expression.
func (p *LocalVSSParser) ParseSupportsCondition(source string) *VSSSupportsCondition {
	return &VSSSupportsCondition{raw: strings.TrimSpace(source)}
}

// EvaluateMediaQueryList evaluates list against profile via `crane_vss_resolve`.
func EvaluateMediaQueryList(list VSSMediaQueryList, profile ClientProfile) bool {
	if strings.TrimSpace(list.raw) == "" {
		return true
	}
	css := fmt.Sprintf("@media %s { Box { __ok(); } }", list.raw)
	wp := clientProfileToWire(profile)
	req := wireVSSResolveRequest{
		Root: &wireSubtreeNode{ID: 1, Kind: wireNodeKindElement, TagName: "Box"},
		InlineBlocks: []wireInlineStyleBlock{
			{Body: css},
		},
		Env: wireVSSMediaEnv{
			ScaleFactor:   1,
			ColorScheme:   wireColorSchemeSystem,
			ReducedMotion: profile.ReducedMotion,
			HighContrast:  profile.HighContrast,
			Profile:       &wp,
		},
		Capabilities: wireDialectCapabilities{Dialect: Dialect},
	}
	res, ok := craneVSSResolve(&req, nil)
	return ok && len(res.StyleTable) > 0
}

// MARK: - Compiled Stylesheets & LocalVSSEngine (Delegated to Zig `crane-mock`)

// VSSStylesheetSource describes one input stylesheet passed to LocalVSSEngine.Compile.
type VSSStylesheetSource struct {
	VSS         string
	URL         string
	ContentType string
	Media       string
}

// VSSImportResult is returned by a VSSImportLoader when resolving `@import`.
type VSSImportResult struct {
	VSS         string
	ContentType string
	Found       bool
	Err         error
}

// VSSImportLoader resolves external `@import` URLs during stylesheet compilation.
type VSSImportLoader func(resolvedURL string) VSSImportResult

// VSSCompiledRule is retained for API compatibility.
type VSSCompiledRule struct {
	RuleID           int
	Selectors        []VSSComplexSelector
	CustomProperties []VSSCustomProperty
	Statements       []VSSRuleStatement
	LayerRank        int
	SourceOrder      int
	MediaGuards      []VSSMediaQueryList
	SupportsGuards   []*VSSSupportsCondition
}

// VSSCompiledStylesheetSet is an immutable bundle of VSS stylesheet sources and
// pre-loaded `@import` targets ready for repeated evaluation via `crane_vss_resolve`.
type VSSCompiledStylesheetSet struct {
	Rules         []VSSCompiledRule
	Diagnostics   []Diagnostic
	ActiveDialect string

	sources  []VSSStylesheetSource
	registry []wireVSSRegistryEntry
}

// ResolvedNodeStyle pairs a NodeID with its final resolved VSS modifier statements.
type ResolvedNodeStyle struct {
	NodeID     NodeID
	Statements []string
}

// VSSResolutionResult holds the complete result of a VSS cascade pass.
type VSSResolutionResult struct {
	ResolvedStyles []ResolvedNodeStyle
	ByNodeID       map[NodeID][]string
	Diagnostics    []Diagnostic
}

// InternedStyleDiff is the minimal diff payload ready for an atomic RenderCommit.
type InternedStyleDiff struct {
	StyleTable []string
	Ops        []RenderOp
}

// LocalVSSEngine delegates VSS 1.0 compilation and cascade resolution to `crane-mock`.
type LocalVSSEngine struct {
	parser *LocalVSSParser
}

// NewLocalVSSEngine returns a new LocalVSSEngine instance.
func NewLocalVSSEngine() *LocalVSSEngine {
	return &LocalVSSEngine{parser: NewLocalVSSParser()}
}

// Compile gathers external `@import` sheets from loader and runs compile-time
// validation via `crane_vss_resolve`, returning dialect/import/syntax diagnostics.
func (e *LocalVSSEngine) Compile(
	sources []VSSStylesheetSource,
	activeDialect string,
	loader VSSImportLoader,
) *VSSCompiledStylesheetSet {
	dialect := strings.ToLower(strings.TrimSpace(activeDialect))
	if dialect == "" {
		dialect = Dialect
	}

	copiedSources := make([]VSSStylesheetSource, len(sources))
	copy(copiedSources, sources)

	var diags []Diagnostic
	regMap := make(map[string]wireVSSStylesheetSource)
	if loader != nil {
		visited := make(map[string]bool)
		for _, src := range copiedSources {
			collectImportsForRegistry(src.VSS, src.URL, 0, visited, loader, regMap, &diags)
		}
	}

	regKeys := make([]string, 0, len(regMap))
	for k := range regMap {
		regKeys = append(regKeys, k)
	}
	sort.Strings(regKeys)
	registry := make([]wireVSSRegistryEntry, len(regKeys))
	for i, k := range regKeys {
		registry[i] = wireVSSRegistryEntry{Key: k, Source: regMap[k]}
	}

	// Run compile-time validation directly in Zig `crane-mock` using an inert `.text`
	// dummy root (which matches zero selectors, so only compile-time diagnostics fire).
	wireSheets := toWireStylesheetSources(copiedSources)
	probeReq := wireVSSResolveRequest{
		Root:         &wireSubtreeNode{ID: 1, Kind: wireNodeKindText},
		Stylesheets:  wireSheets,
		Registry:     registry,
		Env:          wireVSSMediaEnv{ScaleFactor: 1, ColorScheme: wireColorSchemeSystem},
		Capabilities: wireDialectCapabilities{Dialect: dialect},
	}
	if res, ok := craneVSSResolve(&probeReq, nil); ok {
		diags = append(diags, classifyVSSDiagnostics(res.Diagnostics)...)
	}

	return &VSSCompiledStylesheetSet{
		Diagnostics:   diags,
		ActiveDialect: dialect,
		sources:       copiedSources,
		registry:      registry,
	}
}

// Resolve runs the complete VSS 1.0 two-pass cascade engine via `crane_vss_resolve`.
func (e *LocalVSSEngine) Resolve(
	root *SubtreeNode,
	compiled *VSSCompiledStylesheetSet,
	profile ClientProfile,
	caps *DialectCapabilities,
	cache *SupportsCache,
) *VSSResolutionResult {
	res := &VSSResolutionResult{
		ByNodeID: make(map[NodeID][]string),
	}
	if root == nil {
		return res
	}

	activeDialect := Dialect
	if compiled != nil && compiled.ActiveDialect != "" {
		activeDialect = compiled.ActiveDialect
	}
	if caps != nil && strings.TrimSpace(caps.Dialect) != "" {
		activeDialect = strings.ToLower(strings.TrimSpace(caps.Dialect))
	}

	wroot := subtreeToWire(root)
	var wireSheets []wireVSSStylesheetSource
	var registry []wireVSSRegistryEntry
	if compiled != nil {
		wireSheets = toWireStylesheetSources(compiled.sources)
		registry = compiled.registry
	}

	// Support Bubble Tea ANSI-256 integer colors (0..255) in `attr(<name> type(<color>))`
	// without altering original DOM attributes or bypassing `crane-mock` validation.
	ansiWrapped := bridgeBubbleTeaANSIColors(wroot, wireSheets, registry)

	wp := clientProfileToWire(profile)
	req := wireVSSResolveRequest{
		Root:        wroot,
		Stylesheets: wireSheets,
		Registry:    registry,
		Env: wireVSSMediaEnv{
			ScaleFactor:   1,
			ColorScheme:   wireColorSchemeSystem,
			ReducedMotion: profile.ReducedMotion,
			HighContrast:  profile.HighContrast,
			Profile:       &wp,
		},
		Capabilities: caps.toWire(activeDialect),
	}

	wireRes, ok := craneVSSResolve(&req, cache.wrapProbe(caps))
	if !ok {
		return res
	}

	if ansiWrapped {
		unwrapBubbleTeaANSIColors(wireRes.StyleTable)
	}

	byID := make(map[NodeID][]string, len(wireRes.NodeStyles))
	for _, entry := range wireRes.NodeStyles {
		if len(entry.Indices) == 0 {
			continue
		}
		stmts := make([]string, 0, len(entry.Indices))
		for _, idx := range entry.Indices {
			if int(idx) < len(wireRes.StyleTable) {
				stmts = append(stmts, wireRes.StyleTable[idx])
			}
		}
		if len(stmts) > 0 {
			byID[entry.NodeID] = stmts
		}
	}

	// Emit ResolvedStyles in deterministic pre-order DOM traversal order.
	stack := []*SubtreeNode{root}
	for len(stack) > 0 {
		cur := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if cur == nil {
			continue
		}
		if cur.Kind == NodeKindElement {
			stmts := byID[cur.ID]
			res.ResolvedStyles = append(res.ResolvedStyles, ResolvedNodeStyle{
				NodeID:     cur.ID,
				Statements: stmts,
			})
			if len(stmts) > 0 {
				res.ByNodeID[cur.ID] = stmts
			}
		}
		for i := len(cur.Children) - 1; i >= 0; i-- {
			if cur.Children[i] != nil {
				stack = append(stack, cur.Children[i])
			}
		}
	}

	res.Diagnostics = classifyVSSDiagnostics(wireRes.Diagnostics)
	return res
}

// BuildInternedStyleDiff compares previous per-node resolved styles with current
// resolution results, interning unique modifier strings into StyleTable and
// emitting SetInternedStylesOp / ClearStylesOp only for changed nodes.
func BuildInternedStyleDiff(previous map[NodeID][]string, current []ResolvedNodeStyle) InternedStyleDiff {
	var diff InternedStyleDiff
	indexByStmt := make(map[string]int)

	for _, entry := range current {
		prev := previous[entry.NodeID]
		if stringSlicesEqual(prev, entry.Statements) {
			continue
		}
		if len(entry.Statements) == 0 {
			if len(prev) > 0 {
				diff.Ops = append(diff.Ops, ClearStylesOp{NodeID: entry.NodeID})
			}
			continue
		}
		indices := make([]int, len(entry.Statements))
		for i, stmt := range entry.Statements {
			idx, exists := indexByStmt[stmt]
			if !exists {
				idx = len(diff.StyleTable)
				diff.StyleTable = append(diff.StyleTable, stmt)
				indexByStmt[stmt] = idx
			}
			indices[i] = idx
		}
		diff.Ops = append(diff.Ops, SetInternedStylesOp{
			NodeID:  entry.NodeID,
			Indices: indices,
		})
	}
	return diff
}

// AttachResolvedStyles iteratively applies byNodeID resolved style slices onto root.
func AttachResolvedStyles(root *SubtreeNode, byNodeID map[NodeID][]string) {
	if root == nil {
		return
	}
	stack := []*SubtreeNode{root}
	for len(stack) > 0 {
		cur := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if stmts, ok := byNodeID[cur.ID]; ok && len(stmts) > 0 {
			cp := make([]string, len(stmts))
			copy(cp, stmts)
			cur.ResolvedStyles = cp
		} else {
			cur.ResolvedStyles = nil
		}
		for i := len(cur.Children) - 1; i >= 0; i-- {
			if cur.Children[i] != nil {
				stack = append(stack, cur.Children[i])
			}
		}
	}
}

// MARK: - Internal Helpers

func stringSlicesEqual(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func toWireStylesheetSources(sources []VSSStylesheetSource) []wireVSSStylesheetSource {
	if len(sources) == 0 {
		return nil
	}
	out := make([]wireVSSStylesheetSource, len(sources))
	for i, s := range sources {
		var ct *string
		if trimmed := strings.TrimSpace(s.ContentType); trimmed != "" {
			v := trimmed
			ct = &v
		}
		body := s.VSS
		if m := strings.TrimSpace(s.Media); m != "" && !strings.Contains(strings.ToLower(body), "@import") {
			body = fmt.Sprintf("@media %s {\n%s\n}", m, body)
		}
		out[i] = wireVSSStylesheetSource{
			URL:         s.URL,
			ContentType: ct,
			Body:        body,
		}
	}
	return out
}

func classifyVSSDiagnostics(raw []wireVSSDiagnostic) []Diagnostic {
	if len(raw) == 0 {
		return nil
	}
	out := make([]Diagnostic, len(raw))
	for i, d := range raw {
		out[i] = classifySingleVSSDiagnostic(d.Severity, d.Message)
	}
	return out
}

func classifySingleVSSDiagnostic(severity uint8, msg string) Diagnostic {
	sev := DiagnosticWarning
	if severity == 1 {
		sev = DiagnosticError
	}
	code := "VSS_DIAGNOSTIC"
	switch {
	case strings.Contains(msg, "foreign dialect Content-Type"):
		sev = DiagnosticInfo
		code = "VSS_DIALECT_MISMATCH"
	case strings.Contains(msg, "unsafe or invalid @import URL") || strings.Contains(msg, "Skipped @import with invalid URL"):
		code = "VSS_UNSAFE_IMPORT_URL"
	case strings.Contains(msg, "@import cycle"):
		code = "VSS_IMPORT_CYCLE"
	case strings.Contains(msg, "maximum @import depth"):
		code = "VSS_IMPORT_MAX_DEPTH"
	case strings.Contains(msg, "Maximum VSS nesting depth"):
		code = "VSS_MAX_NESTING"
	case strings.Contains(msg, "maximum expanded modifier length") ||
		strings.Contains(msg, "exceeded maximum length") ||
		strings.Contains(msg, "expansion step budget") ||
		strings.Contains(msg, "substitution depth"):
		code = "VSS_VAR_BUDGET_EXCEEDED"
	case strings.Contains(msg, "unsafe or invalid VSS stylesheet href"):
		code = "VSS_UNSAFE_STYLESHEET_URL"
	case strings.Contains(msg, "Failed to load VSS stylesheet"):
		code = "VSS_STYLESHEET_FETCH_FAILED"
	}
	return Diagnostic{
		Severity: sev,
		Code:     code,
		Message:  msg,
	}
}

// collectImportsForRegistry scans stripped VSS source for `@import` URLs and
// pre-populates the Zig `crane_vss_resolve` stylesheet registry via `loader`.
// Actual `@import` parsing, cycle detection, depth limits, and conditional guards
// are executed inside Zig `crane-mock`.
func collectImportsForRegistry(
	vss string,
	baseURL string,
	depth int,
	visited map[string]bool,
	loader VSSImportLoader,
	reg map[string]wireVSSStylesheetSource,
	diags *[]Diagnostic,
) {
	if depth > MaxImportDepth || loader == nil {
		return
	}
	cleaned := StripVSSCommentsAndBOM(vss)
	urls := scanImportURLs(cleaned)
	for _, rawURL := range urls {
		resolved, ok := SanitizeVSSURL(rawURL, baseURL)
		if !ok {
			continue
		}
		if visited[resolved] {
			continue
		}
		visited[resolved] = true
		res := loader(resolved)
		if res.Err != nil {
			*diags = append(*diags, Diagnostic{
				Severity: DiagnosticWarning,
				Code:     "VSS_IMPORT_FETCH_FAILED",
				Message:  fmt.Sprintf("failed to load @import '%s': %v", resolved, res.Err),
			})
			continue
		}
		if !res.Found {
			continue
		}
		var ct *string
		if trimmed := strings.TrimSpace(res.ContentType); trimmed != "" {
			v := trimmed
			ct = &v
		}
		reg[resolved] = wireVSSStylesheetSource{
			URL:         resolved,
			ContentType: ct,
			Body:        res.VSS,
		}
		collectImportsForRegistry(res.VSS, resolved, depth+1, visited, loader, reg, diags)
	}
}

func scanImportURLs(cleaned string) []string {
	var out []string
	lower := strings.ToLower(cleaned)
	pos := 0
	for {
		idx := strings.Index(lower[pos:], "@import")
		if idx < 0 {
			break
		}
		i := pos + idx + len("@import")
		if i < len(cleaned) && (cleaned[i] == '-' || cleaned[i] == '_' || (cleaned[i] >= 'a' && cleaned[i] <= 'z') || (cleaned[i] >= 'A' && cleaned[i] <= 'Z')) {
			pos = i
			continue
		}
		for i < len(cleaned) && (cleaned[i] == ' ' || cleaned[i] == '\t' || cleaned[i] == '\n' || cleaned[i] == '\r') {
			i++
		}
		if i >= len(cleaned) {
			break
		}
		var rawURL string
		if strings.HasPrefix(lower[i:], "url(") {
			i += 4
			for i < len(cleaned) && (cleaned[i] == ' ' || cleaned[i] == '\t') {
				i++
			}
			end := strings.IndexByte(cleaned[i:], ')')
			if end < 0 {
				break
			}
			rawURL = strings.TrimSpace(cleaned[i : i+end])
			rawURL = unquoteSimpleCSSString(rawURL)
			pos = i + end + 1
		} else if cleaned[i] == '"' || cleaned[i] == '\'' {
			q := cleaned[i]
			i++
			start := i
			for i < len(cleaned) && cleaned[i] != q {
				if cleaned[i] == '\\' && i+1 < len(cleaned) {
					i += 2
					continue
				}
				i++
			}
			rawURL = cleaned[start:i]
			if i < len(cleaned) {
				i++
			}
			pos = i
		} else {
			pos = i
			continue
		}
		if rawURL != "" {
			out = append(out, rawURL)
		}
	}
	return out
}

func unquoteSimpleCSSString(s string) string {
	if len(s) >= 2 && (s[0] == '"' || s[0] == '\'') && s[len(s)-1] == s[0] {
		return s[1 : len(s)-1]
	}
	return s
}

const (
	ansiAttrPrefix  = "__fyre_ansi_attr_"
	ansiColorPrefix = "color(__fyre_ansi_"
	ansiColorSuffix = ")"
)

func isANSI256Index(raw string) (string, bool) {
	t := strings.TrimSpace(raw)
	if len(t) == 0 || len(t) > 3 {
		return "", false
	}
	for i := 0; i < len(t); i++ {
		if t[i] < '0' || t[i] > '9' {
			return "", false
		}
	}
	n, err := strconv.Atoi(t)
	if err != nil || n < 0 || n > 255 {
		return "", false
	}
	return t, true
}

// bridgeBubbleTeaANSIColors allows Lip Gloss ANSI 256 color indices (`0..255`)
// in `attr(<name> type(<color>))` while keeping original DOM attributes intact.
func bridgeBubbleTeaANSIColors(
	wroot *wireSubtreeNode,
	sheets []wireVSSStylesheetSource,
	registry []wireVSSRegistryEntry,
) bool {
	hasColorAttr := false
	for _, s := range sheets {
		if strings.Contains(s.Body, "type(<color>)") {
			hasColorAttr = true
			break
		}
	}
	if !hasColorAttr {
		for _, r := range registry {
			if strings.Contains(r.Source.Body, "type(<color>)") {
				hasColorAttr = true
				break
			}
		}
	}
	if !hasColorAttr {
		return false
	}

	ansiAttrNames := make(map[string]bool)
	stack := []*wireSubtreeNode{wroot}
	for len(stack) > 0 {
		cur := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if cur == nil {
			continue
		}
		for _, kv := range cur.Attributes {
			if _, ok := isANSI256Index(kv.Value); ok {
				ansiAttrNames[kv.Key] = true
			}
		}
		stack = append(stack, cur.Children...)
	}
	if len(ansiAttrNames) == 0 {
		return false
	}

	rewritten := false
	rewriteBody := func(body string) string {
		for name := range ansiAttrNames {
			needle := "attr(" + name + " type(<color>)"
			if strings.Contains(body, needle) {
				body = strings.ReplaceAll(body, needle, "attr("+ansiAttrPrefix+name+" type(<color>)")
				rewritten = true
			}
		}
		return body
	}
	for i := range sheets {
		sheets[i].Body = rewriteBody(sheets[i].Body)
	}
	for i := range registry {
		registry[i].Source.Body = rewriteBody(registry[i].Source.Body)
	}
	if !rewritten {
		return false
	}

	stack = []*wireSubtreeNode{wroot}
	for len(stack) > 0 {
		cur := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if cur == nil {
			continue
		}
		for _, kv := range cur.Attributes {
			if !ansiAttrNames[kv.Key] {
				continue
			}
			val := kv.Value
			if digits, ok := isANSI256Index(kv.Value); ok {
				val = ansiColorPrefix + digits + ansiColorSuffix
			}
			cur.Attributes = append(cur.Attributes, wireKV{
				Key:   ansiAttrPrefix + kv.Key,
				Value: val,
			})
		}
		stack = append(stack, cur.Children...)
	}
	return true
}

func unwrapBubbleTeaANSIColors(styleTable []string) {
	for i, stmt := range styleTable {
		if !strings.Contains(stmt, ansiColorPrefix) {
			continue
		}
		var out strings.Builder
		s := stmt
		for {
			idx := strings.Index(s, ansiColorPrefix)
			if idx < 0 {
				out.WriteString(s)
				break
			}
			out.WriteString(s[:idx])
			rest := s[idx+len(ansiColorPrefix):]
			end := strings.Index(rest, ansiColorSuffix)
			if end < 0 {
				out.WriteString(s[idx:])
				break
			}
			out.WriteString(rest[:end])
			s = rest[end+len(ansiColorSuffix):]
		}
		styleTable[i] = out.String()
	}
}
