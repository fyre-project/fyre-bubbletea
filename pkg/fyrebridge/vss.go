package fyrebridge

import (
	"fmt"
	"math"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync"
	"unicode/utf8"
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

// Evaluate evaluates cond against caps, memoizing leaf element and modifier results.
func (c *SupportsCache) Evaluate(cond *VSSSupportsCondition, caps *DialectCapabilities) bool {
	if cond == nil {
		return false
	}
	switch cond.Kind {
	case vssSupportsInvalid:
		return false
	case vssSupportsNot:
		if cond.Child == nil || cond.Child.Kind == vssSupportsInvalid {
			return false
		}
		return !c.Evaluate(cond.Child, caps)
	case vssSupportsAnd:
		if len(cond.Children) == 0 {
			return false
		}
		for _, ch := range cond.Children {
			if !c.Evaluate(ch, caps) {
				return false
			}
		}
		return true
	case vssSupportsOr:
		if len(cond.Children) == 0 {
			return false
		}
		for _, ch := range cond.Children {
			if c.Evaluate(ch, caps) {
				return true
			}
		}
		return false
	case vssSupportsElement:
		if caps == nil {
			return false
		}
		key := "el:" + cond.Name
		if c != nil {
			c.mu.RLock()
			v, ok := c.cache[key]
			c.mu.RUnlock()
			if ok {
				return v
			}
		}
		supported := caps.SupportedElements[cond.Name]
		if c != nil {
			c.mu.Lock()
			c.cache[key] = supported
			c.mu.Unlock()
		}
		return supported
	case vssSupportsModifier:
		if caps == nil {
			return false
		}
		modName := strings.TrimPrefix(cond.Name, ".")
		if !cond.HasArgs {
			key := "mod:" + cond.NormalizedQuery
			if c != nil {
				c.mu.RLock()
				v, ok := c.cache[key]
				c.mu.RUnlock()
				if ok {
					return v
				}
			}
			supported := caps.SupportedModifiers[modName] || caps.SupportedModifiers[cond.Name]
			if c != nil {
				c.mu.Lock()
				c.cache[key] = supported
				c.mu.Unlock()
			}
			return supported
		}
		key := "sig:" + cond.NormalizedQuery
		if c != nil {
			c.mu.RLock()
			v, ok := c.cache[key]
			c.mu.RUnlock()
			if ok {
				return v
			}
		}
		var supported bool
		if caps.SupportsModifierSignature != nil {
			// Invoked completely outside any lock.
			supported = caps.SupportsModifierSignature(cond.NormalizedQuery)
		} else {
			supported = caps.SupportedModifiers[modName] || caps.SupportedModifiers[cond.Name]
		}
		if c != nil {
			c.mu.Lock()
			c.cache[key] = supported
			c.mu.Unlock()
		}
		return supported
	default:
		return false
	}
}

// MARK: - Specificity & Selector AST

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

// Add returns the component-wise sum of two specificities.
func (s VSSSpecificity) Add(other VSSSpecificity) VSSSpecificity {
	return VSSSpecificity{A: s.A + other.A, B: s.B + other.B, C: s.C + other.C}
}

type vssAttrOp uint8

const (
	vssAttrExists vssAttrOp = iota
	vssAttrEquals
	vssAttrIncludes  // ~=
	vssAttrDashMatch // |=
	vssAttrPrefix    // ^=
	vssAttrSuffix    // $=
	vssAttrSubstring // *=
)

type vssNthExpr struct {
	A           int
	B           int
	OfSelectors []VSSComplexSelector
}

func (n vssNthExpr) matches(oneBased int) bool {
	if oneBased < 1 {
		return false
	}
	if n.A == 0 {
		return oneBased == n.B
	}
	diff := int64(oneBased) - int64(n.B)
	a := int64(n.A)
	if diff%a != 0 {
		return false
	}
	return diff/a >= 0
}

type vssPseudoKind uint8

const (
	vssPseudoRoot vssPseudoKind = iota
	vssPseudoFirstChild
	vssPseudoLastChild
	vssPseudoOnlyChild
	vssPseudoNthChild
	vssPseudoNthLastChild
	vssPseudoEmpty
	vssPseudoHover
	vssPseudoActive
	vssPseudoFocus
	vssPseudoFocusVisible
	vssPseudoFocusWithin
	vssPseudoDisabled
	vssPseudoEnabled
	vssPseudoChecked
	vssPseudoIs
	vssPseudoWhere
	vssPseudoNot
	vssPseudoHas
)

type vssPseudoClass struct {
	Kind      vssPseudoKind
	Nth       vssNthExpr
	Selectors []VSSComplexSelector
	Relatives []vssRelativeSelector
}

type vssSimpleKind uint8

const (
	vssSimpleType vssSimpleKind = iota
	vssSimpleUniversal
	vssSimpleClass
	vssSimpleID
	vssSimpleAttr
	vssSimplePseudoClass
	vssSimpleNestingParent
)

type vssSimpleSelector struct {
	Kind            vssSimpleKind
	Name            string
	AttrOp          vssAttrOp
	AttrValue       string
	CaseInsensitive bool
	Pseudo          vssPseudoClass
}

type vssCompoundSelector struct {
	Simples []vssSimpleSelector
}

func (c vssCompoundSelector) specificity() VSSSpecificity {
	var total VSSSpecificity
	for _, s := range c.Simples {
		switch s.Kind {
		case vssSimpleID:
			total.A++
		case vssSimpleClass, vssSimpleAttr:
			total.B++
		case vssSimpleType:
			total.C++
		case vssSimplePseudoClass:
			switch s.Pseudo.Kind {
			case vssPseudoWhere:
				// Zero specificity per Selectors Level 4.
			case vssPseudoIs, vssPseudoNot:
				total = total.Add(maxSelectorListSpecificity(s.Pseudo.Selectors))
			case vssPseudoHas:
				var best VSSSpecificity
				for _, rel := range s.Pseudo.Relatives {
					sp := rel.Selector.Specificity()
					if sp.Compare(best) > 0 {
						best = sp
					}
				}
				total = total.Add(best)
			case vssPseudoNthChild, vssPseudoNthLastChild:
				total.B++
				if len(s.Pseudo.Nth.OfSelectors) > 0 {
					total = total.Add(maxSelectorListSpecificity(s.Pseudo.Nth.OfSelectors))
				}
			default:
				total.B++
			}
		}
	}
	return total
}

func maxSelectorListSpecificity(list []VSSComplexSelector) VSSSpecificity {
	var best VSSSpecificity
	for _, sel := range list {
		sp := sel.Specificity()
		if sp.Compare(best) > 0 {
			best = sp
		}
	}
	return best
}

type vssCombinator uint8

const (
	vssCombDescendant vssCombinator = iota
	vssCombChild
	vssCombNextSibling
	vssCombSubsequentSibling
)

type vssComplexSegment struct {
	Combinator vssCombinator
	Compound   vssCompoundSelector
}

// VSSComplexSelector is a parsed case-sensitive CSS/VSS complex selector.
type VSSComplexSelector struct {
	Head vssCompoundSelector
	Tail []vssComplexSegment
	spec VSSSpecificity
}

func newComplexSelector(head vssCompoundSelector, tail []vssComplexSegment) VSSComplexSelector {
	sp := head.specificity()
	for _, seg := range tail {
		sp = sp.Add(seg.Compound.specificity())
	}
	return VSSComplexSelector{Head: head, Tail: tail, spec: sp}
}

// Specificity returns the CSS Selectors Level 4 specificity (A, B, C) of s.
func (s VSSComplexSelector) Specificity() VSSSpecificity {
	return s.spec
}

func (s VSSComplexSelector) rightmost() vssCompoundSelector {
	if len(s.Tail) > 0 {
		return s.Tail[len(s.Tail)-1].Compound
	}
	return s.Head
}

type vssRelativeSelector struct {
	Leading  vssCombinator
	Selector VSSComplexSelector
}

// MARK: - Media Query & Supports AST

type vssCmpOp uint8

const (
	vssCmpLT vssCmpOp = iota
	vssCmpLE
	vssCmpGT
	vssCmpGE
	vssCmpEQ
)

func parseCmpOp(sym string) (vssCmpOp, bool) {
	switch sym {
	case "<":
		return vssCmpLT, true
	case "<=":
		return vssCmpLE, true
	case ">":
		return vssCmpGT, true
	case ">=":
		return vssCmpGE, true
	case "=":
		return vssCmpEQ, true
	default:
		return 0, false
	}
}

func (op vssCmpOp) flipped() vssCmpOp {
	switch op {
	case vssCmpLT:
		return vssCmpGT
	case vssCmpLE:
		return vssCmpGE
	case vssCmpGT:
		return vssCmpLT
	case vssCmpGE:
		return vssCmpLE
	default:
		return vssCmpEQ
	}
}

type vssMediaRangeCmp struct {
	Op    vssCmpOp
	Value string
}

type vssMediaFeatureKind uint8

const (
	vssMediaFeatureBool vssMediaFeatureKind = iota
	vssMediaFeatureExact
	vssMediaFeatureRange
)

type vssMediaFeature struct {
	Kind        vssMediaFeatureKind
	Name        string
	Value       string
	Comparisons []vssMediaRangeCmp
}

type vssMediaCondKind uint8

const (
	vssMediaCondInvalid vssMediaCondKind = iota
	vssMediaCondFeature
	vssMediaCondNot
	vssMediaCondAnd
	vssMediaCondOr
)

type vssMediaCondition struct {
	Kind     vssMediaCondKind
	Feature  vssMediaFeature
	Child    *vssMediaCondition
	Children []*vssMediaCondition
}

type vssMediaQuery struct {
	Negated   bool
	MediaType string // "", "all", "screen", "terminal", "print", ...
	Condition *vssMediaCondition
	Invalid   bool
}

// VSSMediaQueryList is a comma-separated list of parsed `@media` queries.
type VSSMediaQueryList struct {
	Queries []vssMediaQuery
}

type vssSupportsKind uint8

const (
	vssSupportsInvalid vssSupportsKind = iota
	vssSupportsElement
	vssSupportsModifier
	vssSupportsNot
	vssSupportsAnd
	vssSupportsOr
)

// VSSSupportsCondition is a parsed `@supports (...)` boolean AST.
type VSSSupportsCondition struct {
	Kind            vssSupportsKind
	Name            string
	HasArgs         bool
	NormalizedQuery string
	Child           *VSSSupportsCondition
	Children        []*VSSSupportsCondition
}

// MARK: - Stylesheet AST

type vssLayerTarget struct {
	Anonymous bool
	Path      []string
}

type vssImportRule struct {
	RawURL      string
	ResolvedURL string
	Layer       *vssLayerTarget
	Supports    *VSSSupportsCondition
	Media       *VSSMediaQueryList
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

type vssItemKind uint8

const (
	vssItemImport vssItemKind = iota
	vssItemLayerStatement
	vssItemLayerBlock
	vssItemMediaBlock
	vssItemSupportsBlock
	vssItemStyleRule
)

type vssStylesheetItem struct {
	Kind        vssItemKind
	Import      *vssImportRule
	LayerNames  [][]string
	LayerTarget vssLayerTarget
	Media       VSSMediaQueryList
	Supports    *VSSSupportsCondition
	Rule        *VSSStyleRule
	Items       []vssStylesheetItem
}

// VSSParsedStylesheet is the AST output of LocalVSSParser.Parse.
type VSSParsedStylesheet struct {
	Items       []vssStylesheetItem
	Diagnostics []Diagnostic
}

// VSSInlineStyleResult is the output of LocalVSSParser.ParseInlineStyle.
type VSSInlineStyleResult struct {
	CustomProperties []VSSCustomProperty
	Statements       []VSSRuleStatement
	Diagnostics      []Diagnostic
}

// MARK: - Public Utilities

// StripVSSCommentsAndBOM strips an optional UTF-8 BOM and all `/* ... */`
// block comments outside quoted strings while preserving `//` URLs intact.
func StripVSSCommentsAndBOM(source string) string {
	input := strings.TrimPrefix(source, "\uFEFF")
	if !strings.Contains(input, "/*") {
		return input
	}
	var out strings.Builder
	out.Grow(len(input))
	n := len(input)
	i := 0
	var quote byte

	for i < n {
		ch := input[i]
		if quote != 0 {
			out.WriteByte(ch)
			if ch == '\\' && i+1 < n {
				i++
				out.WriteByte(input[i])
			} else if ch == quote {
				quote = 0
			}
			i++
			continue
		}
		if ch == '"' || ch == '\'' {
			quote = ch
			out.WriteByte(ch)
			i++
			continue
		}
		if ch == '/' && i+1 < n && input[i+1] == '*' {
			i += 2
			for i < n {
				if input[i] == '*' && i+1 < n && input[i+1] == '/' {
					i += 2
					break
				}
				i++
			}
			out.WriteByte(' ')
			continue
		}
		out.WriteByte(ch)
		i++
	}
	return out.String()
}

// IsVSSContentTypeCompatible checks whether a stylesheet Content-Type or
// `<link type>` / `<style type>` matches the active dialect (`text/bubbletea+vss`,
// `application/bubbletea+vss`), generic `text/vss` / `text/css`, or is omitted.
func IsVSSContentTypeCompatible(rawContentType, activeDialect string) bool {
	trimmed := strings.TrimSpace(rawContentType)
	if trimmed == "" {
		return true
	}
	if semi := strings.IndexByte(trimmed, ';'); semi >= 0 {
		trimmed = trimmed[:semi]
	}
	mediaType := strings.ToLower(strings.TrimSpace(trimmed))
	if mediaType == "" || mediaType == GenericVSSMediaType || mediaType == "text/css" {
		return true
	}
	dialect := strings.ToLower(strings.TrimSpace(activeDialect))
	if dialect == "" {
		dialect = Dialect
	}
	return mediaType == "text/"+dialect+"+vss" || mediaType == "application/"+dialect+"+vss"
}

// SanitizeVSSURL resolves rawURL against baseURL and enforces VSS §2.3 URL
// scheme sanitization, rejecting `javascript:`, `vbscript:`, `file:`, and
// control characters.
func SanitizeVSSURL(rawURL, baseURL string) (string, bool) {
	trimmed := strings.TrimSpace(rawURL)
	if trimmed == "" {
		return "", false
	}
	for i := 0; i < len(trimmed); i++ {
		if trimmed[i] < 0x20 || trimmed[i] == 0x7F {
			return "", false
		}
	}

	if scheme, hasScheme := extractURLScheme(trimmed); hasScheme {
		switch scheme {
		case "javascript", "vbscript", "file":
			return "", false
		case "http", "https":
			u, err := url.Parse(trimmed)
			if err != nil || u.Host == "" {
				return "", false
			}
			u.Scheme = strings.ToLower(u.Scheme)
			u.Path = cleanDotSegments(u.Path)
			return u.String(), true
		default:
			return "", false
		}
	}

	// Protocol-relative URL (`//host/path`).
	if strings.HasPrefix(trimmed, "//") {
		if base := parseHTTPBase(baseURL); base != nil {
			return SanitizeVSSURL(base.Scheme+":"+trimmed, "")
		}
		return "", false
	}

	// Relative URL against http/https base.
	if base := parseHTTPBase(baseURL); base != nil {
		ref, err := url.Parse(trimmed)
		if err != nil {
			return "", false
		}
		resolved := base.ResolveReference(ref)
		s := strings.ToLower(resolved.Scheme)
		if s != "http" && s != "https" {
			return "", false
		}
		resolved.Scheme = s
		resolved.Path = cleanDotSegments(resolved.Path)
		return resolved.String(), true
	}

	// Path-only relative URL resolution.
	var basePath string
	if bu, err := url.Parse(strings.TrimSpace(baseURL)); err == nil && bu.Scheme != "about" {
		basePath = bu.Path
	}
	resolvedPath := resolveRelativePath(trimmed, basePath)
	if _, err := url.Parse(resolvedPath); err != nil {
		return "", false
	}
	return resolvedPath, true
}

func parseHTTPBase(raw string) *url.URL {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return nil
	}
	u, err := url.Parse(trimmed)
	if err != nil {
		return nil
	}
	s := strings.ToLower(u.Scheme)
	if (s != "http" && s != "https") || u.Host == "" {
		return nil
	}
	if u.Path == "" {
		u.Path = "/"
	}
	return u
}

func extractURLScheme(value string) (string, bool) {
	colon := strings.IndexByte(value, ':')
	if colon <= 0 {
		return "", false
	}
	prefix := value[:colon]
	for i := 0; i < len(prefix); i++ {
		if prefix[i] == '/' || prefix[i] == '?' || prefix[i] == '#' {
			return "", false
		}
	}
	var out strings.Builder
	for i := 0; i < len(prefix); i++ {
		c := prefix[i]
		if c == ' ' || c == '\t' {
			continue
		}
		isAlpha := (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')
		isDigit := c >= '0' && c <= '9'
		isExtra := c == '+' || c == '-' || c == '.'
		if out.Len() == 0 {
			if !isAlpha {
				return "", false
			}
		} else if !isAlpha && !isDigit && !isExtra {
			return "", false
		}
		if c >= 'A' && c <= 'Z' {
			c += 0x20
		}
		out.WriteByte(c)
	}
	if out.Len() == 0 {
		return "", false
	}
	return out.String(), true
}

func resolveRelativePath(raw, basePath string) string {
	splitIdx := strings.IndexAny(raw, "?#")
	pathPart := raw
	suffix := ""
	if splitIdx >= 0 {
		pathPart = raw[:splitIdx]
		suffix = raw[splitIdx:]
	}
	var combined string
	switch {
	case strings.HasPrefix(pathPart, "/"):
		combined = pathPart
	case basePath != "":
		if slash := strings.LastIndexByte(basePath, '/'); slash >= 0 {
			combined = basePath[:slash+1] + pathPart
		} else {
			combined = "/" + pathPart
		}
	default:
		combined = "/" + pathPart
	}
	cleaned := cleanDotSegments(combined)
	if cleaned == "" {
		cleaned = "/"
	}
	return cleaned + suffix
}

func cleanDotSegments(p string) string {
	if p == "" {
		return ""
	}
	hadLeading := strings.HasPrefix(p, "/")
	hadTrailing := len(p) > 1 && (strings.HasSuffix(p, "/") || strings.HasSuffix(p, "/.") || strings.HasSuffix(p, "/.."))
	var segs []string
	for _, part := range strings.Split(p, "/") {
		switch part {
		case "", ".":
		case "..":
			if len(segs) > 0 {
				segs = segs[:len(segs)-1]
			}
		default:
			segs = append(segs, part)
		}
	}
	joined := strings.Join(segs, "/")
	if hadLeading {
		joined = "/" + joined
	}
	if hadTrailing && joined != "" && !strings.HasSuffix(joined, "/") {
		joined += "/"
	}
	return joined
}

// MARK: - LocalVSSParser

// LocalVSSParser is a framework-agnostic VSS 1.0 Core stylesheet and inline-style parser.
type LocalVSSParser struct{}

// NewLocalVSSParser returns a new LocalVSSParser instance.
func NewLocalVSSParser() *LocalVSSParser {
	return &LocalVSSParser{}
}

// Parse parses a complete VSS 1.0 stylesheet source relative to baseURL.
func (p *LocalVSSParser) Parse(source, baseURL string) *VSSParsedStylesheet {
	if len(source) > MaxStylesheetBytes {
		return &VSSParsedStylesheet{
			Diagnostics: []Diagnostic{{
				Severity: DiagnosticWarning,
				Code:     "VSS_STYLESHEET_TOO_LARGE",
				Message:  fmt.Sprintf("VSS stylesheet exceeded maximum size limit of %d bytes (%d bytes)", MaxStylesheetBytes, len(source)),
			}},
		}
	}
	cleaned := StripVSSCommentsAndBOM(source)
	sc := &vssScanner{src: cleaned, baseURL: baseURL}
	items := sc.parseBody(false, true, 0)
	return &VSSParsedStylesheet{
		Items:       items,
		Diagnostics: sc.diags,
	}
}

// ParseInlineStyle parses an element's inline `style="..."` attribute, supporting
// custom properties (`--var: val;`), `reset;`, semicolon-separated modifier calls
// (`Bold(true); Padding(1, 2)`), and chained dot calls (`.Bold(true).Padding(1, 2)`).
func (p *LocalVSSParser) ParseInlineStyle(raw string) *VSSInlineStyleResult {
	cleaned := StripVSSCommentsAndBOM(raw)
	sc := &vssScanner{src: cleaned}
	return sc.parseInline()
}

// ParseSelectorList parses a comma-separated list of case-sensitive VSS selectors.
func (p *LocalVSSParser) ParseSelectorList(source string) ([]VSSComplexSelector, bool) {
	sp := &selectorParser{src: source, allowNesting: false, allowHas: true}
	list := sp.parseComplexList(false)
	if len(list) == 0 {
		return nil, false
	}
	return list, true
}

// ParseMediaQueryList parses a comma-separated CSS/VSS `@media` query list.
func (p *LocalVSSParser) ParseMediaQueryList(source string) VSSMediaQueryList {
	return parseMediaQueryList(source)
}

// ParseSupportsCondition parses a VSS `@supports` condition expression.
func (p *LocalVSSParser) ParseSupportsCondition(source string) *VSSSupportsCondition {
	return parseSupportsCondition(source, false, 0)
}

// MARK: - Core Stylesheet Scanner

type vssScanner struct {
	src     string
	baseURL string
	pos     int
	diags   []Diagnostic
}

func (s *vssScanner) eof() bool { return s.pos >= len(s.src) }

func (s *vssScanner) peek() byte {
	if s.pos < len(s.src) {
		return s.src[s.pos]
	}
	return 0
}

func (s *vssScanner) skipWS() {
	for s.pos < len(s.src) && isASCIIWS(s.src[s.pos]) {
		s.pos++
	}
}

func (s *vssScanner) warn(code, msg string) {
	s.diags = append(s.diags, Diagnostic{Severity: DiagnosticWarning, Code: code, Message: msg})
}

func (s *vssScanner) parseBody(stopAtCloseBrace, allowImport bool, depth int) []vssStylesheetItem {
	var items []vssStylesheetItem
	canImport := allowImport

	for !s.eof() {
		s.skipWS()
		if s.eof() {
			break
		}
		ch := s.peek()
		if ch == '}' {
			if stopAtCloseBrace {
				s.pos++
				break
			}
			s.warn("VSS_UNEXPECTED_BRACE", "unexpected '}' at stylesheet top level")
			s.pos++
			continue
		}
		if ch == ';' {
			s.pos++
			continue
		}
		if ch == '@' {
			item, nextAllow := s.parseAtRule(nil, canImport, depth)
			canImport = nextAllow
			if item != nil {
				items = append(items, *item)
			}
			continue
		}
		canImport = false
		if ruleItems := s.parseQualifiedRule(depth); len(ruleItems) > 0 {
			items = append(items, ruleItems...)
		}
	}
	return items
}

func (s *vssScanner) parseAtRule(parentSelectors []VSSComplexSelector, canAcceptImport bool, depth int) (*vssStylesheetItem, bool) {
	if s.peek() != '@' {
		return nil, canAcceptImport
	}
	s.pos++ // '@'
	start := s.pos
	for s.pos < len(s.src) && isIdentChar(s.src[s.pos]) {
		s.pos++
	}
	name := strings.ToLower(s.src[start:s.pos])

	switch name {
	case "charset":
		s.skipUntilStmtEnd()
		return nil, canAcceptImport

	case "import":
		prelude := s.readBalancedUntil(true, true)
		if s.peek() == '{' {
			s.skipBalancedBlock()
			s.warn("VSS_INVALID_IMPORT", "@import rule cannot contain a block")
			return nil, canAcceptImport
		}
		if s.peek() == ';' {
			s.pos++
		}
		if parentSelectors != nil {
			s.warn("VSS_INVALID_IMPORT", "@import is not allowed inside a style rule")
			return nil, canAcceptImport
		}
		if !canAcceptImport {
			s.warn("VSS_MISPLACED_IMPORT", "@import must precede all rules except @charset and empty @layer statements")
			return nil, canAcceptImport
		}
		return s.parseImportPrelude(prelude), canAcceptImport

	case "layer":
		prelude := s.readBalancedUntil(true, true)
		trimmed := strings.TrimSpace(prelude)
		if s.peek() == ';' {
			s.pos++
			if trimmed == "" {
				s.warn("VSS_INVALID_LAYER", "empty @layer statement missing layer name")
				return nil, canAcceptImport
			}
			names := parseLayerNameList(trimmed)
			if len(names) == 0 {
				s.warn("VSS_INVALID_LAYER", fmt.Sprintf("invalid layer name list in '@layer %s;'", trimmed))
				return nil, canAcceptImport
			}
			return &vssStylesheetItem{Kind: vssItemLayerStatement, LayerNames: names}, canAcceptImport
		}
		if s.peek() == '{' {
			if depth >= MaxNestingDepth {
				s.warn("VSS_MAX_NESTING", fmt.Sprintf("maximum VSS nesting depth (%d) exceeded in @layer", MaxNestingDepth))
				s.skipBalancedBlock()
				return nil, false
			}
			var target vssLayerTarget
			if trimmed == "" {
				target = vssLayerTarget{Anonymous: true}
			} else {
				path := parseSingleLayerName(trimmed)
				if len(path) == 0 {
					s.warn("VSS_INVALID_LAYER", fmt.Sprintf("invalid @layer block name '%s'", trimmed))
					s.skipBalancedBlock()
					return nil, false
				}
				target = vssLayerTarget{Path: path}
			}
			s.pos++ // '{'
			var body []vssStylesheetItem
			if parentSelectors != nil {
				body = s.parseRuleBody(parentSelectors, depth+1)
			} else {
				body = s.parseBody(true, false, depth+1)
			}
			return &vssStylesheetItem{
				Kind:        vssItemLayerBlock,
				LayerTarget: target,
				Items:       body,
			}, false
		}
		s.warn("VSS_UNTERMINATED_LAYER", "unterminated @layer rule")
		return nil, canAcceptImport

	case "media":
		prelude := s.readBalancedUntil(true, true)
		if s.peek() != '{' {
			if s.peek() == ';' {
				s.pos++
			}
			s.warn("VSS_INVALID_MEDIA", "@media rule missing block")
			return nil, false
		}
		if depth >= MaxNestingDepth {
			s.warn("VSS_MAX_NESTING", fmt.Sprintf("maximum VSS nesting depth (%d) exceeded in @media", MaxNestingDepth))
			s.skipBalancedBlock()
			return nil, false
		}
		mq := parseMediaQueryList(prelude)
		s.pos++ // '{'
		var body []vssStylesheetItem
		if parentSelectors != nil {
			body = s.parseRuleBody(parentSelectors, depth+1)
		} else {
			body = s.parseBody(true, false, depth+1)
		}
		return &vssStylesheetItem{
			Kind:  vssItemMediaBlock,
			Media: mq,
			Items: body,
		}, false

	case "supports":
		prelude := s.readBalancedUntil(true, true)
		if s.peek() != '{' {
			if s.peek() == ';' {
				s.pos++
			}
			s.warn("VSS_INVALID_SUPPORTS", "@supports rule missing block")
			return nil, false
		}
		if depth >= MaxNestingDepth {
			s.warn("VSS_MAX_NESTING", fmt.Sprintf("maximum VSS nesting depth (%d) exceeded in @supports", MaxNestingDepth))
			s.skipBalancedBlock()
			return nil, false
		}
		cond := parseSupportsCondition(prelude, false, 0)
		s.pos++ // '{'
		var body []vssStylesheetItem
		if parentSelectors != nil {
			body = s.parseRuleBody(parentSelectors, depth+1)
		} else {
			body = s.parseBody(true, false, depth+1)
		}
		return &vssStylesheetItem{
			Kind:     vssItemSupportsBlock,
			Supports: cond,
			Items:    body,
		}, false

	default:
		// Unknown at-rule: skip cleanly.
		s.skipUntilStmtEnd()
		return nil, false
	}
}

func (s *vssScanner) parseQualifiedRule(depth int) []vssStylesheetItem {
	prelude := s.readSelectorPrelude()
	if s.peek() != '{' {
		if s.peek() == ';' {
			s.pos++
		}
		if trimmed := strings.TrimSpace(prelude); trimmed != "" {
			s.warn("VSS_EXPECTED_BRACE", fmt.Sprintf("expected '{' after selector prelude '%s'", trimmed))
		}
		return nil
	}
	if depth >= MaxNestingDepth {
		s.warn("VSS_MAX_NESTING", fmt.Sprintf("maximum VSS nesting depth (%d) exceeded", MaxNestingDepth))
		s.skipBalancedBlock()
		return nil
	}
	sp := &selectorParser{src: prelude, allowNesting: false, allowHas: true}
	selectors := sp.parseComplexList(false)
	if len(selectors) == 0 {
		s.warn("VSS_INVALID_SELECTOR", fmt.Sprintf("invalid selector list '%s'; skipping rule block", strings.TrimSpace(prelude)))
		s.skipBalancedBlock()
		return nil
	}
	s.pos++ // '{'
	return s.parseRuleBody(selectors, depth+1)
}

func (s *vssScanner) readSelectorPrelude() string {
	start := s.pos
	paren := 0
	bracket := 0
	var quote byte
	for s.pos < len(s.src) {
		c := s.src[s.pos]
		if quote != 0 {
			if c == '\\' && s.pos+1 < len(s.src) {
				s.pos += 2
				continue
			}
			if c == quote {
				quote = 0
			}
			s.pos++
			continue
		}
		if c == '"' || c == '\'' {
			quote = c
			s.pos++
			continue
		}
		if c == '{' {
			break
		}
		switch c {
		case '(':
			paren++
		case '[':
			bracket++
		case ')':
			if paren > 0 {
				paren--
			}
		case ']':
			if bracket > 0 {
				bracket--
			}
		case ';', '}':
			if paren == 0 && bracket == 0 {
				return s.src[start:s.pos]
			}
		}
		s.pos++
	}
	return s.src[start:s.pos]
}

type ruleTerm uint8

const (
	ruleTermSemi ruleTerm = iota
	ruleTermOpenBrace
	ruleTermCloseBrace
	ruleTermEOF
)

func (s *vssScanner) parseRuleBody(parentSelectors []VSSComplexSelector, depth int) []vssStylesheetItem {
	var emitted []vssStylesheetItem
	var pendingProps []VSSCustomProperty
	var pendingStmts []VSSRuleStatement

	flush := func() {
		if len(pendingProps) == 0 && len(pendingStmts) == 0 {
			return
		}
		propsCopy := append([]VSSCustomProperty(nil), pendingProps...)
		stmtsCopy := append([]VSSRuleStatement(nil), pendingStmts...)
		emitted = append(emitted, vssStylesheetItem{
			Kind: vssItemStyleRule,
			Rule: &VSSStyleRule{
				Selectors:        parentSelectors,
				CustomProperties: propsCopy,
				Statements:       stmtsCopy,
			},
		})
		pendingProps = pendingProps[:0]
		pendingStmts = pendingStmts[:0]
	}

	for !s.eof() {
		s.skipWS()
		if s.eof() {
			break
		}
		ch := s.peek()
		if ch == '}' {
			s.pos++
			break
		}
		if ch == ';' {
			s.pos++
			continue
		}
		if ch == '@' {
			flush()
			item, _ := s.parseAtRule(parentSelectors, false, depth)
			if item != nil {
				emitted = append(emitted, *item)
			}
			continue
		}
		if prop, ok := s.tryParseCustomProp(); ok {
			pendingProps = append(pendingProps, prop)
			continue
		}
		if s.tryParseReset() {
			pendingStmts = append(pendingStmts, VSSRuleStatement{IsReset: true})
			continue
		}

		text, term, balanced := s.scanRuleBodyItem()
		trimmed := strings.TrimSpace(text)

		switch term {
		case ruleTermOpenBrace:
			flush()
			if depth >= MaxNestingDepth {
				s.warn("VSS_MAX_NESTING", fmt.Sprintf("maximum VSS nesting depth (%d) exceeded", MaxNestingDepth))
				s.skipBalancedBlock()
				continue
			}
			desugared := desugarNestedSelectors(trimmed, parentSelectors)
			if len(desugared) == 0 {
				s.warn("VSS_INVALID_NESTED_SELECTOR", fmt.Sprintf("invalid nested selector '%s'; skipping block", trimmed))
				s.skipBalancedBlock()
				continue
			}
			s.pos++ // '{'
			emitted = append(emitted, s.parseRuleBody(desugared, depth+1)...)

		case ruleTermSemi:
			s.pos++ // ';'
			if trimmed != "" {
				if balanced {
					pendingStmts = append(pendingStmts, VSSRuleStatement{Statement: trimmed})
				} else {
					s.warn("VSS_UNBALANCED_STATEMENT", fmt.Sprintf("unbalanced tokens in modifier statement '%s'", trimmed))
				}
			}

		case ruleTermCloseBrace, ruleTermEOF:
			if trimmed != "" {
				if balanced {
					pendingStmts = append(pendingStmts, VSSRuleStatement{Statement: trimmed})
				} else {
					s.warn("VSS_UNBALANCED_STATEMENT", fmt.Sprintf("unbalanced tokens in modifier statement '%s'", trimmed))
				}
			}
			if term == ruleTermCloseBrace {
				s.pos++
			}
			flush()
			return emitted
		}
	}

	flush()
	return emitted
}

func (s *vssScanner) parseInline() *VSSInlineStyleResult {
	res := &VSSInlineStyleResult{}
	for !s.eof() {
		s.skipWS()
		if s.eof() {
			break
		}
		if s.peek() == ';' {
			s.pos++
			continue
		}
		if prop, ok := s.tryParseCustomProp(); ok {
			res.CustomProperties = append(res.CustomProperties, prop)
			continue
		}
		if s.tryParseReset() {
			res.Statements = append(res.Statements, VSSRuleStatement{IsReset: true})
			continue
		}

		start := s.pos
		paren, bracket, brace := 0, 0, 0
		var quote byte
		balanced := true

		for s.pos < len(s.src) {
			c := s.src[s.pos]
			if quote != 0 {
				if c == '\\' && s.pos+1 < len(s.src) {
					s.pos += 2
					continue
				}
				if c == quote {
					quote = 0
				}
				s.pos++
				continue
			}
			if c == '"' || c == '\'' {
				quote = c
				s.pos++
				continue
			}
			switch c {
			case '(':
				paren++
			case '[':
				bracket++
			case '{':
				brace++
			case ')':
				if paren == 0 {
					balanced = false
				} else {
					paren--
				}
			case ']':
				if bracket == 0 {
					balanced = false
				} else {
					bracket--
				}
			case '}':
				if brace == 0 {
					balanced = false
				} else {
					brace--
				}
			case ';':
				if paren == 0 && bracket == 0 && brace == 0 {
					goto doneSeg
				}
			}
			s.pos++
		}
	doneSeg:
		if paren != 0 || bracket != 0 || brace != 0 || quote != 0 {
			balanced = false
		}
		seg := strings.TrimSpace(s.src[start:s.pos])
		if s.peek() == ';' {
			s.pos++
		}
		if seg == "" {
			continue
		}
		if !balanced {
			s.warn("VSS_UNBALANCED_INLINE", fmt.Sprintf("unbalanced tokens in inline style '%s'", seg))
			continue
		}
		for _, call := range splitInlineDotChain(seg) {
			if call == "reset" {
				res.Statements = append(res.Statements, VSSRuleStatement{IsReset: true})
			} else if call != "" {
				res.Statements = append(res.Statements, VSSRuleStatement{Statement: call})
			}
		}
	}
	res.Diagnostics = s.diags
	return res
}

// splitInlineDotChain splits `.Bold(true).Foreground("#ff00ff").Padding(1, 2)`
// and `Bold(true).Padding(1, 2)` into individual ordered modifier statements,
// while leaving dots inside parentheses, strings, and receiver prefixes intact.
func splitInlineDotChain(seg string) []string {
	var parts []string
	var cur strings.Builder
	paren, bracket, brace := 0, 0, 0
	var quote byte
	var lastNonWS byte

	for i := 0; i < len(seg); i++ {
		c := seg[i]
		if quote != 0 {
			cur.WriteByte(c)
			if c == '\\' && i+1 < len(seg) {
				i++
				cur.WriteByte(seg[i])
			} else if c == quote {
				quote = 0
			}
			continue
		}
		if c == '"' || c == '\'' {
			quote = c
			cur.WriteByte(c)
			lastNonWS = c
			continue
		}
		if paren == 0 && bracket == 0 && brace == 0 && c == '.' {
			if lastNonWS == ')' {
				if trimmed := strings.TrimSpace(cur.String()); trimmed != "" {
					parts = append(parts, trimmed)
				}
				cur.Reset()
				lastNonWS = 0
				continue
			}
			if strings.TrimSpace(cur.String()) == "" {
				// Strip leading '.' on fluent chain like `.Bold(true)`.
				continue
			}
		}
		switch c {
		case '(':
			paren++
		case ')':
			if paren > 0 {
				paren--
			}
		case '[':
			bracket++
		case ']':
			if bracket > 0 {
				bracket--
			}
		case '{':
			brace++
		case '}':
			if brace > 0 {
				brace--
			}
		}
		cur.WriteByte(c)
		if paren == 0 && bracket == 0 && brace == 0 && !isASCIIWS(c) {
			lastNonWS = c
		}
	}
	if trimmed := strings.TrimSpace(cur.String()); trimmed != "" {
		parts = append(parts, trimmed)
	}
	return parts
}

func (s *vssScanner) scanRuleBodyItem() (string, ruleTerm, bool) {
	start := s.pos
	paren, bracket, innerBrace := 0, 0, 0
	var quote byte
	balanced := true

	for s.pos < len(s.src) {
		c := s.src[s.pos]
		if quote != 0 {
			if c == '\\' && s.pos+1 < len(s.src) {
				s.pos += 2
				continue
			}
			if c == quote {
				quote = 0
			}
			s.pos++
			continue
		}
		if c == '"' || c == '\'' {
			quote = c
			s.pos++
			continue
		}
		switch c {
		case '(':
			paren++
			s.pos++
			continue
		case '[':
			bracket++
			s.pos++
			continue
		case ')':
			if paren == 0 {
				balanced = false
			} else {
				paren--
			}
			s.pos++
			continue
		case ']':
			if bracket == 0 {
				balanced = false
			} else {
				bracket--
			}
			s.pos++
			continue
		}

		if paren == 0 && bracket == 0 && innerBrace == 0 {
			switch c {
			case '{':
				return s.src[start:s.pos], ruleTermOpenBrace, balanced
			case ';':
				return s.src[start:s.pos], ruleTermSemi, balanced
			case '}':
				return s.src[start:s.pos], ruleTermCloseBrace, balanced
			}
		} else {
			if c == '{' {
				innerBrace++
				s.pos++
				continue
			}
			if c == '}' {
				if innerBrace > 0 {
					innerBrace--
					s.pos++
					continue
				}
				return s.src[start:s.pos], ruleTermCloseBrace, false
			}
		}
		s.pos++
	}
	if paren != 0 || bracket != 0 || innerBrace != 0 || quote != 0 {
		balanced = false
	}
	return s.src[start:s.pos], ruleTermEOF, balanced
}

func (s *vssScanner) tryParseCustomProp() (VSSCustomProperty, bool) {
	if s.pos+2 >= len(s.src) || s.src[s.pos] != '-' || s.src[s.pos+1] != '-' {
		return VSSCustomProperty{}, false
	}
	j := s.pos + 2
	for j < len(s.src) && isIdentChar(s.src[j]) {
		j++
	}
	if j <= s.pos+2 {
		return VSSCustomProperty{}, false
	}
	name := s.src[s.pos:j]
	for j < len(s.src) && isASCIIWS(s.src[j]) {
		j++
	}
	if j >= len(s.src) || s.src[j] != ':' {
		return VSSCustomProperty{}, false
	}

	s.pos = j + 1
	valStart := s.pos
	paren, bracket, brace := 0, 0, 0
	var quote byte
	for s.pos < len(s.src) {
		c := s.src[s.pos]
		if quote != 0 {
			if c == '\\' && s.pos+1 < len(s.src) {
				s.pos += 2
				continue
			}
			if c == quote {
				quote = 0
			}
			s.pos++
			continue
		}
		if c == '"' || c == '\'' {
			quote = c
			s.pos++
			continue
		}
		switch c {
		case '(':
			paren++
		case '[':
			bracket++
		case '{':
			brace++
		case ')':
			if paren > 0 {
				paren--
			}
		case ']':
			if bracket > 0 {
				bracket--
			}
		case '}':
			if brace > 0 {
				brace--
			} else if paren == 0 && bracket == 0 {
				goto doneVal
			}
		case ';':
			if paren == 0 && bracket == 0 && brace == 0 {
				goto doneVal
			}
		}
		s.pos++
	}
doneVal:
	val := strings.TrimSpace(s.src[valStart:s.pos])
	if s.peek() == ';' {
		s.pos++
	}
	return VSSCustomProperty{Name: name, Value: val}, true
}

func (s *vssScanner) tryParseReset() bool {
	if !strings.HasPrefix(s.src[s.pos:], "reset") {
		return false
	}
	j := s.pos + 5
	for j < len(s.src) && isASCIIWS(s.src[j]) {
		j++
	}
	if j == len(s.src) || s.src[j] == ';' || s.src[j] == '}' {
		s.pos = j
		if s.peek() == ';' {
			s.pos++
		}
		return true
	}
	return false
}

func (s *vssScanner) readBalancedUntil(stopSemi, stopOpenBrace bool) string {
	start := s.pos
	paren, bracket := 0, 0
	var quote byte
	for s.pos < len(s.src) {
		c := s.src[s.pos]
		if quote != 0 {
			if c == '\\' && s.pos+1 < len(s.src) {
				s.pos += 2
				continue
			}
			if c == quote {
				quote = 0
			}
			s.pos++
			continue
		}
		if c == '"' || c == '\'' {
			quote = c
			s.pos++
			continue
		}
		switch c {
		case '(':
			paren++
		case '[':
			bracket++
		case ')':
			if paren > 0 {
				paren--
			}
		case ']':
			if bracket > 0 {
				bracket--
			}
		default:
			if paren == 0 && bracket == 0 {
				if (stopSemi && c == ';') || (stopOpenBrace && c == '{') || c == '}' {
					return s.src[start:s.pos]
				}
			}
		}
		s.pos++
	}
	return s.src[start:s.pos]
}

func (s *vssScanner) skipUntilStmtEnd() {
	s.readBalancedUntil(true, true)
	if s.peek() == '{' {
		s.skipBalancedBlock()
	} else if s.peek() == ';' {
		s.pos++
	}
}

func (s *vssScanner) skipBalancedBlock() {
	if s.peek() != '{' {
		return
	}
	s.pos++
	depth := 1
	var quote byte
	for s.pos < len(s.src) && depth > 0 {
		c := s.src[s.pos]
		if quote != 0 {
			if c == '\\' && s.pos+1 < len(s.src) {
				s.pos += 2
				continue
			}
			if c == quote {
				quote = 0
			}
			s.pos++
			continue
		}
		if c == '"' || c == '\'' {
			quote = c
			s.pos++
			continue
		}
		if c == '{' {
			depth++
		} else if c == '}' {
			depth--
		}
		s.pos++
	}
}

func (s *vssScanner) parseImportPrelude(raw string) *vssStylesheetItem {
	ms := &miniScan{src: raw}
	ms.skipWS()
	rawURL, ok := ms.readStringOrURL()
	if !ok {
		s.warn("VSS_INVALID_IMPORT", fmt.Sprintf("invalid @import URL in '%s'", strings.TrimSpace(raw)))
		return nil
	}
	resolved, safe := SanitizeVSSURL(rawURL, s.baseURL)
	if !safe {
		s.warn("VSS_UNSAFE_IMPORT_URL", fmt.Sprintf("rejected unsafe or invalid @import URL '%s'", rawURL))
		return nil
	}

	var layer *vssLayerTarget
	var supports *VSSSupportsCondition
	var media *VSSMediaQueryList

	ms.skipWS()
	if ms.consumeKeywordCI("layer") {
		if ms.peek() == '(' {
			inner, ok := ms.readParenContent()
			if !ok {
				s.warn("VSS_INVALID_IMPORT", "malformed layer(...) clause in @import")
				return nil
			}
			path := parseSingleLayerName(strings.TrimSpace(inner))
			if len(path) == 0 {
				s.warn("VSS_INVALID_IMPORT", fmt.Sprintf("invalid layer name '%s' in @import", strings.TrimSpace(inner)))
				return nil
			}
			layer = &vssLayerTarget{Path: path}
		} else if ms.eof() || isASCIIWS(ms.peek()) {
			layer = &vssLayerTarget{Anonymous: true}
		} else {
			s.warn("VSS_INVALID_IMPORT", "invalid layer clause in @import")
			return nil
		}
	}

	ms.skipWS()
	if ms.consumeKeywordCI("supports") {
		inner, ok := ms.readParenContent()
		if !ok {
			s.warn("VSS_INVALID_IMPORT", "malformed supports(...) clause in @import")
			return nil
		}
		supports = parseSupportsCondition(inner, true, 0)
	}

	ms.skipWS()
	if rem := strings.TrimSpace(ms.remaining()); rem != "" {
		mq := parseMediaQueryList(rem)
		media = &mq
	}

	return &vssStylesheetItem{
		Kind: vssItemImport,
		Import: &vssImportRule{
			RawURL:      rawURL,
			ResolvedURL: resolved,
			Layer:       layer,
			Supports:    supports,
			Media:       media,
		},
	}
}

func parseLayerNameList(raw string) [][]string {
	parts := strings.Split(raw, ",")
	out := make([][]string, 0, len(parts))
	for _, p := range parts {
		path := parseSingleLayerName(strings.TrimSpace(p))
		if len(path) == 0 {
			return nil
		}
		out = append(out, path)
	}
	return out
}

func parseSingleLayerName(raw string) []string {
	if raw == "" {
		return nil
	}
	parts := strings.Split(raw, ".")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if p == "" {
			return nil
		}
		for i := 0; i < len(p); i++ {
			if i == 0 {
				if !isIdentStart(p[i]) && p[i] != '-' {
					return nil
				}
			} else if !isIdentChar(p[i]) {
				return nil
			}
		}
		out = append(out, p)
	}
	return out
}

// MARK: - CSS Nesting Desugaring

func desugarNestedSelectors(raw string, parentSelectors []VSSComplexSelector) []VSSComplexSelector {
	sp := &selectorParser{src: raw, allowNesting: true, allowHas: true}
	parsed := sp.parseNestedList()
	if len(parsed) == 0 {
		return nil
	}
	out := make([]VSSComplexSelector, 0, len(parsed))
	for _, item := range parsed {
		if item.hasLeading {
			parentComp := vssCompoundSelector{
				Simples: []vssSimpleSelector{{
					Kind:   vssSimplePseudoClass,
					Pseudo: vssPseudoClass{Kind: vssPseudoIs, Selectors: parentSelectors},
				}},
			}
			replaced := replaceNestingParent(item.selector, parentSelectors)
			tail := make([]vssComplexSegment, 0, len(replaced.Tail)+1)
			tail = append(tail, vssComplexSegment{Combinator: item.leading, Compound: replaced.Head})
			tail = append(tail, replaced.Tail...)
			out = append(out, newComplexSelector(parentComp, tail))
		} else if containsNestingParent(item.selector) {
			out = append(out, replaceNestingParent(item.selector, parentSelectors))
		} else {
			parentComp := vssCompoundSelector{
				Simples: []vssSimpleSelector{{
					Kind:   vssSimplePseudoClass,
					Pseudo: vssPseudoClass{Kind: vssPseudoIs, Selectors: parentSelectors},
				}},
			}
			tail := make([]vssComplexSegment, 0, len(item.selector.Tail)+1)
			tail = append(tail, vssComplexSegment{Combinator: vssCombDescendant, Compound: item.selector.Head})
			tail = append(tail, item.selector.Tail...)
			out = append(out, newComplexSelector(parentComp, tail))
		}
	}
	return out
}

func containsNestingParent(sel VSSComplexSelector) bool {
	if compoundContainsNesting(sel.Head) {
		return true
	}
	for _, seg := range sel.Tail {
		if compoundContainsNesting(seg.Compound) {
			return true
		}
	}
	return false
}

func compoundContainsNesting(c vssCompoundSelector) bool {
	for _, s := range c.Simples {
		if s.Kind == vssSimpleNestingParent {
			return true
		}
		if s.Kind == vssSimplePseudoClass {
			for _, sub := range s.Pseudo.Selectors {
				if containsNestingParent(sub) {
					return true
				}
			}
			for _, rel := range s.Pseudo.Relatives {
				if containsNestingParent(rel.Selector) {
					return true
				}
			}
		}
	}
	return false
}

func replaceNestingParent(sel VSSComplexSelector, parents []VSSComplexSelector) VSSComplexSelector {
	head := replaceCompoundNesting(sel.Head, parents)
	tail := make([]vssComplexSegment, len(sel.Tail))
	for i, seg := range sel.Tail {
		tail[i] = vssComplexSegment{
			Combinator: seg.Combinator,
			Compound:   replaceCompoundNesting(seg.Compound, parents),
		}
	}
	return newComplexSelector(head, tail)
}

func replaceCompoundNesting(c vssCompoundSelector, parents []VSSComplexSelector) vssCompoundSelector {
	out := make([]vssSimpleSelector, len(c.Simples))
	for i, s := range c.Simples {
		switch s.Kind {
		case vssSimpleNestingParent:
			out[i] = vssSimpleSelector{
				Kind:   vssSimplePseudoClass,
				Pseudo: vssPseudoClass{Kind: vssPseudoIs, Selectors: parents},
			}
		case vssSimplePseudoClass:
			cp := s
			if len(s.Pseudo.Selectors) > 0 {
				repl := make([]VSSComplexSelector, len(s.Pseudo.Selectors))
				for j, sub := range s.Pseudo.Selectors {
					repl[j] = replaceNestingParent(sub, parents)
				}
				cp.Pseudo.Selectors = repl
			}
			if len(s.Pseudo.Relatives) > 0 {
				repl := make([]vssRelativeSelector, len(s.Pseudo.Relatives))
				for j, rel := range s.Pseudo.Relatives {
					repl[j] = vssRelativeSelector{
						Leading:  rel.Leading,
						Selector: replaceNestingParent(rel.Selector, parents),
					}
				}
				cp.Pseudo.Relatives = repl
			}
			out[i] = cp
		default:
			out[i] = s
		}
	}
	return vssCompoundSelector{Simples: out}
}

// MARK: - Selector Parser

type parsedNestedSel struct {
	hasLeading bool
	leading    vssCombinator
	selector   VSSComplexSelector
}

type selectorParser struct {
	src          string
	pos          int
	allowNesting bool
	allowHas     bool
	depth        int
}

func (p *selectorParser) eof() bool { return p.pos >= len(p.src) }

func (p *selectorParser) peek(off int) byte {
	idx := p.pos + off
	if idx >= 0 && idx < len(p.src) {
		return p.src[idx]
	}
	return 0
}

func (p *selectorParser) skipWS() bool {
	start := p.pos
	for p.pos < len(p.src) && isASCIIWS(p.src[p.pos]) {
		p.pos++
	}
	return p.pos > start
}

func (p *selectorParser) parseComplexList(forgiving bool) []VSSComplexSelector {
	if p.depth > MaxNestingDepth {
		return nil
	}
	parts := splitTopLevel(p.src, ',')
	var out []VSSComplexSelector
	for _, raw := range parts {
		trimmed := strings.TrimSpace(raw)
		if trimmed == "" {
			if forgiving {
				continue
			}
			return nil
		}
		sub := &selectorParser{src: trimmed, allowNesting: p.allowNesting, allowHas: p.allowHas, depth: p.depth}
		sel, ok := sub.parseComplex()
		if ok && sub.eof() {
			out = append(out, sel)
		} else if !forgiving {
			return nil
		}
	}
	if !forgiving && len(out) == 0 {
		return nil
	}
	return out
}

func (p *selectorParser) parseNestedList() []parsedNestedSel {
	if p.depth > MaxNestingDepth {
		return nil
	}
	parts := splitTopLevel(p.src, ',')
	var out []parsedNestedSel
	for _, raw := range parts {
		trimmed := strings.TrimSpace(raw)
		if trimmed == "" {
			return nil
		}
		sub := &selectorParser{src: trimmed, allowNesting: true, allowHas: p.allowHas, depth: p.depth}
		sub.skipWS()
		var hasLead bool
		var lead vssCombinator
		switch sub.peek(0) {
		case '>':
			sub.pos++
			sub.skipWS()
			hasLead, lead = true, vssCombChild
		case '+':
			sub.pos++
			sub.skipWS()
			hasLead, lead = true, vssCombNextSibling
		case '~':
			sub.pos++
			sub.skipWS()
			hasLead, lead = true, vssCombSubsequentSibling
		}
		sel, ok := sub.parseComplex()
		if !ok || !sub.eof() {
			return nil
		}
		out = append(out, parsedNestedSel{hasLeading: hasLead, leading: lead, selector: sel})
	}
	return out
}

func (p *selectorParser) parseRelativeList() []vssRelativeSelector {
	if p.depth > MaxNestingDepth {
		return nil
	}
	parts := splitTopLevel(p.src, ',')
	var out []vssRelativeSelector
	for _, raw := range parts {
		trimmed := strings.TrimSpace(raw)
		if trimmed == "" {
			return nil
		}
		sub := &selectorParser{src: trimmed, allowNesting: p.allowNesting, allowHas: false, depth: p.depth}
		sub.skipWS()
		lead := vssCombDescendant
		switch sub.peek(0) {
		case '>':
			sub.pos++
			sub.skipWS()
			lead = vssCombChild
		case '+':
			sub.pos++
			sub.skipWS()
			lead = vssCombNextSibling
		case '~':
			sub.pos++
			sub.skipWS()
			lead = vssCombSubsequentSibling
		}
		sel, ok := sub.parseComplex()
		if !ok || !sub.eof() {
			return nil
		}
		out = append(out, vssRelativeSelector{Leading: lead, Selector: sel})
	}
	return out
}

func (p *selectorParser) parseComplex() (VSSComplexSelector, bool) {
	p.skipWS()
	head, ok := p.parseCompound()
	if !ok {
		return VSSComplexSelector{}, false
	}
	var tail []vssComplexSegment
	for !p.eof() {
		hadWS := p.skipWS()
		if p.eof() {
			break
		}
		var comb vssCombinator
		switch p.peek(0) {
		case '>':
			p.pos++
			p.skipWS()
			comb = vssCombChild
		case '+':
			p.pos++
			p.skipWS()
			comb = vssCombNextSibling
		case '~':
			p.pos++
			p.skipWS()
			comb = vssCombSubsequentSibling
		default:
			if !hadWS {
				return VSSComplexSelector{}, false
			}
			comb = vssCombDescendant
		}
		comp, ok := p.parseCompound()
		if !ok {
			return VSSComplexSelector{}, false
		}
		tail = append(tail, vssComplexSegment{Combinator: comb, Compound: comp})
	}
	return newComplexSelector(head, tail), true
}

func (p *selectorParser) parseCompound() (vssCompoundSelector, bool) {
	var simples []vssSimpleSelector
	if !p.eof() {
		ch := p.peek(0)
		switch {
		case ch == '*':
			p.pos++
			simples = append(simples, vssSimpleSelector{Kind: vssSimpleUniversal})
		case ch == '&' && p.allowNesting:
			p.pos++
			simples = append(simples, vssSimpleSelector{Kind: vssSimpleNestingParent})
		case p.canStartIdent(p.pos):
			tag, ok := p.readIdent()
			if !ok {
				return vssCompoundSelector{}, false
			}
			simples = append(simples, vssSimpleSelector{Kind: vssSimpleType, Name: tag})
		}
	}

	for !p.eof() {
		ch := p.peek(0)
		switch ch {
		case '.':
			p.pos++
			cls, ok := p.readIdent()
			if !ok {
				return vssCompoundSelector{}, false
			}
			simples = append(simples, vssSimpleSelector{Kind: vssSimpleClass, Name: cls})
		case '#':
			p.pos++
			id, ok := p.readIdent()
			if !ok {
				return vssCompoundSelector{}, false
			}
			simples = append(simples, vssSimpleSelector{Kind: vssSimpleID, Name: id})
		case '[':
			attr, ok := p.parseAttr()
			if !ok {
				return vssCompoundSelector{}, false
			}
			simples = append(simples, attr)
		case '&':
			if !p.allowNesting {
				return vssCompoundSelector{}, false
			}
			p.pos++
			simples = append(simples, vssSimpleSelector{Kind: vssSimpleNestingParent})
		case ':':
			if p.peek(1) == ':' {
				return vssCompoundSelector{}, false
			}
			p.pos++
			pc, ok := p.parsePseudo()
			if !ok {
				return vssCompoundSelector{}, false
			}
			simples = append(simples, vssSimpleSelector{Kind: vssSimplePseudoClass, Pseudo: pc})
		default:
			goto done
		}
	}
done:
	if len(simples) == 0 {
		return vssCompoundSelector{}, false
	}
	return vssCompoundSelector{Simples: simples}, true
}

func (p *selectorParser) canStartIdent(pos int) bool {
	if pos >= len(p.src) {
		return false
	}
	c := p.src[pos]
	if c == '\\' || isIdentStart(c) {
		return true
	}
	if c == '-' && pos+1 < len(p.src) {
		n := p.src[pos+1]
		return isIdentStart(n) || n == '-' || n == '\\'
	}
	return false
}

func (p *selectorParser) readIdent() (string, bool) {
	if p.eof() {
		return "", false
	}
	var out strings.Builder
	c := p.src[p.pos]
	switch c {
	case '-':
		out.WriteByte('-')
		p.pos++
		if p.eof() {
			return "", false
		}
		n := p.src[p.pos]
		switch {
		case n == '-':
			out.WriteByte('-')
			p.pos++
		case n == '\\':
			esc, ok := p.readEscape()
			if !ok {
				return "", false
			}
			out.WriteString(esc)
		case isIdentStart(n):
			out.WriteByte(n)
			p.pos++
		default:
			return "", false
		}
	case '\\':
		esc, ok := p.readEscape()
		if !ok {
			return "", false
		}
		out.WriteString(esc)
	default:
		if !isIdentStart(c) {
			return "", false
		}
		out.WriteByte(c)
		p.pos++
	}

	for !p.eof() {
		ch := p.src[p.pos]
		if ch == '\\' {
			esc, ok := p.readEscape()
			if !ok {
				return "", false
			}
			out.WriteString(esc)
		} else if isIdentChar(ch) {
			out.WriteByte(ch)
			p.pos++
		} else {
			break
		}
	}
	if out.Len() == 0 {
		return "", false
	}
	return out.String(), true
}

func (p *selectorParser) readEscape() (string, bool) {
	if p.peek(0) != '\\' {
		return "", false
	}
	p.pos++
	if p.eof() {
		return "", false
	}
	ch := p.src[p.pos]
	if isHexDigit(ch) {
		start := p.pos
		for p.pos < len(p.src) && p.pos-start < 6 && isHexDigit(p.src[p.pos]) {
			p.pos++
		}
		hexStr := p.src[start:p.pos]
		if !p.eof() && isASCIIWS(p.src[p.pos]) {
			p.pos++
		}
		cp, err := strconv.ParseInt(hexStr, 16, 32)
		if err != nil || cp <= 0 || cp > 0x10FFFF || !utf8.ValidRune(rune(cp)) {
			return "\uFFFD", true
		}
		return string(rune(cp)), true
	}
	p.pos++
	return string(ch), true
}

func (p *selectorParser) parseAttr() (vssSimpleSelector, bool) {
	if p.peek(0) != '[' {
		return vssSimpleSelector{}, false
	}
	p.pos++
	p.skipWS()
	name, ok := p.readIdent()
	if !ok {
		return vssSimpleSelector{}, false
	}
	p.skipWS()
	if p.peek(0) == ']' {
		p.pos++
		return vssSimpleSelector{Kind: vssSimpleAttr, Name: name, AttrOp: vssAttrExists}, true
	}
	var op vssAttrOp
	c := p.peek(0)
	if c == '=' {
		p.pos++
		op = vssAttrEquals
	} else if p.peek(1) == '=' {
		switch c {
		case '~':
			op = vssAttrIncludes
		case '|':
			op = vssAttrDashMatch
		case '^':
			op = vssAttrPrefix
		case '$':
			op = vssAttrSuffix
		case '*':
			op = vssAttrSubstring
		default:
			return vssSimpleSelector{}, false
		}
		p.pos += 2
	} else {
		return vssSimpleSelector{}, false
	}
	p.skipWS()
	var val string
	if p.peek(0) == '"' || p.peek(0) == '\'' {
		val, ok = p.readQuoted()
		if !ok {
			return vssSimpleSelector{}, false
		}
	} else {
		val, ok = p.readIdent()
		if !ok {
			return vssSimpleSelector{}, false
		}
	}
	p.skipWS()
	ci := false
	if flag := p.peek(0); flag == 'i' || flag == 'I' || flag == 's' || flag == 'S' {
		ci = flag == 'i' || flag == 'I'
		p.pos++
		p.skipWS()
	}
	if p.peek(0) != ']' {
		return vssSimpleSelector{}, false
	}
	p.pos++
	return vssSimpleSelector{
		Kind:            vssSimpleAttr,
		Name:            name,
		AttrOp:          op,
		AttrValue:       val,
		CaseInsensitive: ci,
	}, true
}

func (p *selectorParser) readQuoted() (string, bool) {
	q := p.peek(0)
	if q != '"' && q != '\'' {
		return "", false
	}
	p.pos++
	var out strings.Builder
	for !p.eof() {
		c := p.src[p.pos]
		if c == '\\' {
			esc, ok := p.readEscape()
			if !ok {
				return "", false
			}
			out.WriteString(esc)
			continue
		}
		if c == q {
			p.pos++
			return out.String(), true
		}
		out.WriteByte(c)
		p.pos++
	}
	return "", false
}

func (p *selectorParser) readBalancedParen() (string, bool) {
	if p.peek(0) != '(' {
		return "", false
	}
	p.pos++
	start := p.pos
	depth := 1
	var quote byte
	for !p.eof() && depth > 0 {
		c := p.src[p.pos]
		if quote != 0 {
			if c == '\\' && p.pos+1 < len(p.src) {
				p.pos += 2
				continue
			}
			if c == quote {
				quote = 0
			}
			p.pos++
			continue
		}
		if c == '"' || c == '\'' {
			quote = c
			p.pos++
			continue
		}
		if c == '(' {
			depth++
		} else if c == ')' {
			depth--
			if depth == 0 {
				content := p.src[start:p.pos]
				p.pos++
				return content, true
			}
		}
		p.pos++
	}
	return "", false
}

func (p *selectorParser) parsePseudo() (vssPseudoClass, bool) {
	rawName, ok := p.readIdent()
	if !ok {
		return vssPseudoClass{}, false
	}
	name := strings.ToLower(rawName)
	if p.peek(0) == '(' {
		arg, ok := p.readBalancedParen()
		if !ok || p.depth >= MaxNestingDepth {
			return vssPseudoClass{}, false
		}
		switch name {
		case "is":
			sub := &selectorParser{src: arg, allowNesting: p.allowNesting, allowHas: p.allowHas, depth: p.depth + 1}
			list := sub.parseComplexList(true)
			return vssPseudoClass{Kind: vssPseudoIs, Selectors: list}, true
		case "where":
			sub := &selectorParser{src: arg, allowNesting: p.allowNesting, allowHas: p.allowHas, depth: p.depth + 1}
			list := sub.parseComplexList(true)
			return vssPseudoClass{Kind: vssPseudoWhere, Selectors: list}, true
		case "not":
			sub := &selectorParser{src: arg, allowNesting: p.allowNesting, allowHas: p.allowHas, depth: p.depth + 1}
			list := sub.parseComplexList(false)
			if len(list) == 0 {
				return vssPseudoClass{}, false
			}
			return vssPseudoClass{Kind: vssPseudoNot, Selectors: list}, true
		case "has":
			if !p.allowHas {
				return vssPseudoClass{}, false
			}
			sub := &selectorParser{src: arg, allowNesting: p.allowNesting, allowHas: false, depth: p.depth + 1}
			list := sub.parseRelativeList()
			if len(list) == 0 {
				return vssPseudoClass{}, false
			}
			return vssPseudoClass{Kind: vssPseudoHas, Relatives: list}, true
		case "nth-child":
			expr, ok := p.parseNthExpr(arg)
			if !ok {
				return vssPseudoClass{}, false
			}
			return vssPseudoClass{Kind: vssPseudoNthChild, Nth: expr}, true
		case "nth-last-child":
			expr, ok := p.parseNthExpr(arg)
			if !ok {
				return vssPseudoClass{}, false
			}
			return vssPseudoClass{Kind: vssPseudoNthLastChild, Nth: expr}, true
		default:
			return vssPseudoClass{}, false
		}
	}

	switch name {
	case "root":
		return vssPseudoClass{Kind: vssPseudoRoot}, true
	case "first-child":
		return vssPseudoClass{Kind: vssPseudoFirstChild}, true
	case "last-child":
		return vssPseudoClass{Kind: vssPseudoLastChild}, true
	case "only-child":
		return vssPseudoClass{Kind: vssPseudoOnlyChild}, true
	case "empty":
		return vssPseudoClass{Kind: vssPseudoEmpty}, true
	case "hover":
		return vssPseudoClass{Kind: vssPseudoHover}, true
	case "active":
		return vssPseudoClass{Kind: vssPseudoActive}, true
	case "focus":
		return vssPseudoClass{Kind: vssPseudoFocus}, true
	case "focus-visible":
		return vssPseudoClass{Kind: vssPseudoFocusVisible}, true
	case "focus-within":
		return vssPseudoClass{Kind: vssPseudoFocusWithin}, true
	case "disabled":
		return vssPseudoClass{Kind: vssPseudoDisabled}, true
	case "enabled":
		return vssPseudoClass{Kind: vssPseudoEnabled}, true
	case "checked":
		return vssPseudoClass{Kind: vssPseudoChecked}, true
	default:
		return vssPseudoClass{}, false
	}
}

func (p *selectorParser) parseNthExpr(raw string) (vssNthExpr, bool) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return vssNthExpr{}, false
	}
	anbPart := trimmed
	var ofSels []VSSComplexSelector
	if ofIdx := findTopLevelOfClause(trimmed); ofIdx >= 0 {
		anbPart = strings.TrimSpace(trimmed[:ofIdx])
		selPart := strings.TrimSpace(trimmed[ofIdx+2:])
		sub := &selectorParser{src: selPart, allowNesting: p.allowNesting, allowHas: p.allowHas, depth: p.depth + 1}
		ofSels = sub.parseComplexList(false)
		if len(ofSels) == 0 {
			return vssNthExpr{}, false
		}
	}

	lower := strings.ToLower(anbPart)
	switch lower {
	case "odd":
		return vssNthExpr{A: 2, B: 1, OfSelectors: ofSels}, true
	case "even":
		return vssNthExpr{A: 2, B: 0, OfSelectors: ofSels}, true
	}

	nIdx := strings.IndexByte(lower, 'n')
	if nIdx < 0 {
		b, ok := parseSignedInt(lower)
		if !ok {
			return vssNthExpr{}, false
		}
		return vssNthExpr{A: 0, B: b, OfSelectors: ofSels}, true
	}

	aRaw := strings.TrimSpace(lower[:nIdx])
	afterN := strings.TrimSpace(lower[nIdx+1:])
	var a int
	switch aRaw {
	case "", "+":
		a = 1
	case "-":
		a = -1
	default:
		v, ok := parseSignedInt(aRaw)
		if !ok {
			return vssNthExpr{}, false
		}
		a = v
	}
	if afterN == "" {
		return vssNthExpr{A: a, B: 0, OfSelectors: ofSels}, true
	}
	sign := afterN[0]
	if sign != '+' && sign != '-' {
		return vssNthExpr{}, false
	}
	digits := strings.TrimSpace(afterN[1:])
	if digits == "" || !allDigits(digits) {
		return vssNthExpr{}, false
	}
	mag, err := strconv.Atoi(digits)
	if err != nil {
		return vssNthExpr{}, false
	}
	b := mag
	if sign == '-' {
		b = -mag
	}
	return vssNthExpr{A: a, B: b, OfSelectors: ofSels}, true
}

func findTopLevelOfClause(s string) int {
	lower := strings.ToLower(s)
	paren, bracket := 0, 0
	var quote byte
	for i := 0; i < len(lower); i++ {
		c := lower[i]
		if quote != 0 {
			if c == '\\' && i+1 < len(lower) {
				i++
				continue
			}
			if c == quote {
				quote = 0
			}
			continue
		}
		if c == '"' || c == '\'' {
			quote = c
			continue
		}
		switch c {
		case '(':
			paren++
		case ')':
			if paren > 0 {
				paren--
			}
		case '[':
			bracket++
		case ']':
			if bracket > 0 {
				bracket--
			}
		}
		if paren == 0 && bracket == 0 && c == 'o' && i > 0 && isASCIIWS(lower[i-1]) && i+2 < len(lower) && lower[i+1] == 'f' && isASCIIWS(lower[i+2]) {
			return i
		}
	}
	return -1
}

// MARK: - Media Query Parser & Evaluator

func parseMediaQueryList(source string) VSSMediaQueryList {
	parts := splitTopLevel(source, ',')
	queries := make([]vssMediaQuery, 0, len(parts))
	for _, part := range parts {
		trimmed := strings.TrimSpace(part)
		if trimmed == "" {
			queries = append(queries, vssMediaQuery{Invalid: true})
		} else {
			queries = append(queries, parseSingleMediaQuery(trimmed))
		}
	}
	if len(queries) == 0 {
		queries = append(queries, vssMediaQuery{MediaType: "all"})
	}
	return VSSMediaQueryList{Queries: queries}
}

func parseSingleMediaQuery(raw string) vssMediaQuery {
	ms := &miniScan{src: raw}
	ms.skipWS()
	if ms.eof() {
		return vssMediaQuery{Invalid: true}
	}
	if ms.peek() == '(' {
		cond := parseMediaCondition(raw, 0)
		return vssMediaQuery{Condition: cond, Invalid: cond.Kind == vssMediaCondInvalid}
	}
	lead := ""
	if ms.consumeKeywordCI("not") {
		lead = "not"
	} else if ms.consumeKeywordCI("only") {
		lead = "only"
	}
	ms.skipWS()
	if lead == "not" && ms.peek() == '(' {
		cond := parseMediaCondition(raw, 0)
		return vssMediaQuery{Condition: cond, Invalid: cond.Kind == vssMediaCondInvalid}
	}
	start := ms.pos
	for !ms.eof() && isIdentChar(ms.peek()) {
		ms.pos++
	}
	mediaType := strings.ToLower(ms.src[start:ms.pos])
	if mediaType == "" || mediaType == "and" || mediaType == "or" || mediaType == "not" || mediaType == "only" {
		return vssMediaQuery{Invalid: true}
	}
	ms.skipWS()
	if ms.eof() {
		return vssMediaQuery{Negated: lead == "not", MediaType: mediaType}
	}
	if !ms.consumeKeywordCI("and") {
		return vssMediaQuery{Invalid: true}
	}
	ms.skipWS()
	cond := parseMediaCondition(ms.remaining(), 0)
	return vssMediaQuery{
		Negated:   lead == "not",
		MediaType: mediaType,
		Condition: cond,
		Invalid:   cond.Kind == vssMediaCondInvalid,
	}
}

func parseMediaCondition(raw string, depth int) *vssMediaCondition {
	if depth > MaxNestingDepth {
		return &vssMediaCondition{Kind: vssMediaCondInvalid}
	}
	ms := &miniScan{src: raw}
	ms.skipWS()
	if ms.eof() {
		return &vssMediaCondition{Kind: vssMediaCondInvalid}
	}
	if ms.consumeKeywordCI("not") {
		ms.skipWS()
		inner, ok := ms.readParenContent()
		if !ok {
			return &vssMediaCondition{Kind: vssMediaCondInvalid}
		}
		ms.skipWS()
		if !ms.eof() {
			return &vssMediaCondition{Kind: vssMediaCondInvalid}
		}
		child := parseMediaInParens(inner, depth+1)
		if child.Kind == vssMediaCondInvalid {
			return child
		}
		return &vssMediaCondition{Kind: vssMediaCondNot, Child: child}
	}

	first, ok := ms.readParenContent()
	if !ok {
		return &vssMediaCondition{Kind: vssMediaCondInvalid}
	}
	items := []*vssMediaCondition{parseMediaInParens(first, depth+1)}
	comb := ""

	for {
		ms.skipWS()
		if ms.eof() {
			break
		}
		var op string
		if ms.consumeKeywordCI("and") {
			op = "and"
		} else if ms.consumeKeywordCI("or") {
			op = "or"
		} else {
			return &vssMediaCondition{Kind: vssMediaCondInvalid}
		}
		if comb != "" && comb != op {
			return &vssMediaCondition{Kind: vssMediaCondInvalid}
		}
		comb = op
		ms.skipWS()
		next, ok := ms.readParenContent()
		if !ok {
			return &vssMediaCondition{Kind: vssMediaCondInvalid}
		}
		items = append(items, parseMediaInParens(next, depth+1))
	}
	if len(items) == 1 {
		return items[0]
	}
	if comb == "or" {
		return &vssMediaCondition{Kind: vssMediaCondOr, Children: items}
	}
	return &vssMediaCondition{Kind: vssMediaCondAnd, Children: items}
}

func parseMediaInParens(inner string, depth int) *vssMediaCondition {
	if depth > MaxNestingDepth {
		return &vssMediaCondition{Kind: vssMediaCondInvalid}
	}
	trimmed := strings.TrimSpace(inner)
	if trimmed == "" {
		return &vssMediaCondition{Kind: vssMediaCondInvalid}
	}
	if trimmed[0] == '(' {
		return parseMediaCondition(trimmed, depth+1)
	}
	checkNot := &miniScan{src: trimmed}
	if checkNot.consumeKeywordCI("not") {
		checkNot.skipWS()
		if checkNot.peek() == '(' {
			return parseMediaCondition(trimmed, depth+1)
		}
	}
	feat, ok := parseMediaFeature(trimmed)
	if !ok {
		return &vssMediaCondition{Kind: vssMediaCondInvalid}
	}
	return &vssMediaCondition{Kind: vssMediaCondFeature, Feature: feat}
}

func parseMediaFeature(raw string) (vssMediaFeature, bool) {
	if colon := strings.IndexByte(raw, ':'); colon >= 0 {
		name := strings.ToLower(strings.TrimSpace(raw[:colon]))
		val := strings.TrimSpace(raw[colon+1:])
		if !isSimpleFeatureName(name) || val == "" {
			return vssMediaFeature{}, false
		}
		return vssMediaFeature{Kind: vssMediaFeatureExact, Name: name, Value: val}, true
	}

	toks := splitRangeTokens(raw)
	switch len(toks) {
	case 1:
		name := strings.ToLower(strings.TrimSpace(toks[0]))
		if !isSimpleFeatureName(name) {
			return vssMediaFeature{}, false
		}
		return vssMediaFeature{Kind: vssMediaFeatureBool, Name: name}, true
	case 3:
		op, ok := parseCmpOp(toks[1])
		if !ok {
			return vssMediaFeature{}, false
		}
		left := strings.TrimSpace(toks[0])
		right := strings.TrimSpace(toks[2])
		if left == "" || right == "" {
			return vssMediaFeature{}, false
		}
		if isSimpleFeatureName(strings.ToLower(left)) {
			return vssMediaFeature{
				Kind:        vssMediaFeatureRange,
				Name:        strings.ToLower(left),
				Comparisons: []vssMediaRangeCmp{{Op: op, Value: right}},
			}, true
		}
		if isSimpleFeatureName(strings.ToLower(right)) {
			return vssMediaFeature{
				Kind:        vssMediaFeatureRange,
				Name:        strings.ToLower(right),
				Comparisons: []vssMediaRangeCmp{{Op: op.flipped(), Value: left}},
			}, true
		}
	case 5:
		op1, ok1 := parseCmpOp(toks[1])
		op2, ok2 := parseCmpOp(toks[3])
		if !ok1 || !ok2 {
			return vssMediaFeature{}, false
		}
		v1 := strings.TrimSpace(toks[0])
		mid := strings.ToLower(strings.TrimSpace(toks[2]))
		v2 := strings.TrimSpace(toks[4])
		if v1 == "" || v2 == "" || !isSimpleFeatureName(mid) {
			return vssMediaFeature{}, false
		}
		asc := (op1 == vssCmpLT || op1 == vssCmpLE) && (op2 == vssCmpLT || op2 == vssCmpLE)
		desc := (op1 == vssCmpGT || op1 == vssCmpGE) && (op2 == vssCmpGT || op2 == vssCmpGE)
		if !asc && !desc {
			return vssMediaFeature{}, false
		}
		return vssMediaFeature{
			Kind: vssMediaFeatureRange,
			Name: mid,
			Comparisons: []vssMediaRangeCmp{
				{Op: op1.flipped(), Value: v1},
				{Op: op2, Value: v2},
			},
		}, true
	}
	return vssMediaFeature{}, false
}

func isSimpleFeatureName(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if i == 0 {
			if (c < 'a' || c > 'z') && c != '-' {
				return false
			}
		} else if (c < 'a' || c > 'z') && (c < '0' || c > '9') && c != '-' {
			return false
		}
	}
	return true
}

func splitRangeTokens(raw string) []string {
	var out []string
	var cur strings.Builder
	for i := 0; i < len(raw); i++ {
		c := raw[i]
		if c == '<' || c == '>' || c == '=' {
			if cur.Len() > 0 {
				out = append(out, cur.String())
				cur.Reset()
			}
			if (c == '<' || c == '>') && i+1 < len(raw) && raw[i+1] == '=' {
				out = append(out, string(c)+"=")
				i++
			} else {
				out = append(out, string(c))
			}
			continue
		}
		cur.WriteByte(c)
	}
	if cur.Len() > 0 {
		out = append(out, cur.String())
	}
	return out
}

type kleene uint8

const (
	kleeneYes kleene = iota
	kleeneNo
	kleeneUnknown
)

func (k kleene) neg() kleene {
	switch k {
	case kleeneYes:
		return kleeneNo
	case kleeneNo:
		return kleeneYes
	default:
		return kleeneUnknown
	}
}

func kleeneAnd(a, b kleene) kleene {
	if a == kleeneNo || b == kleeneNo {
		return kleeneNo
	}
	if a == kleeneYes && b == kleeneYes {
		return kleeneYes
	}
	return kleeneUnknown
}

func kleeneOr(a, b kleene) kleene {
	if a == kleeneYes || b == kleeneYes {
		return kleeneYes
	}
	if a == kleeneNo && b == kleeneNo {
		return kleeneNo
	}
	return kleeneUnknown
}

// EvaluateMediaQueryList evaluates a parsed `@media` query list against profile.
func EvaluateMediaQueryList(list VSSMediaQueryList, profile ClientProfile) bool {
	for _, q := range list.Queries {
		if evalSingleMediaQuery(q, profile) {
			return true
		}
	}
	return false
}

func evalSingleMediaQuery(q vssMediaQuery, p ClientProfile) bool {
	if q.Invalid {
		return false
	}
	res := kleeneYes
	if q.MediaType != "" {
		switch q.MediaType {
		case "all", "screen", "terminal":
			res = kleeneYes
		default:
			res = kleeneNo
		}
	}
	if q.Condition != nil {
		res = kleeneAnd(res, evalMediaCond(q.Condition, p))
	}
	if q.Negated {
		res = res.neg()
	}
	return res == kleeneYes
}

func evalMediaCond(c *vssMediaCondition, p ClientProfile) kleene {
	if c == nil {
		return kleeneUnknown
	}
	switch c.Kind {
	case vssMediaCondInvalid:
		return kleeneUnknown
	case vssMediaCondNot:
		return evalMediaCond(c.Child, p).neg()
	case vssMediaCondAnd:
		acc := kleeneYes
		for _, ch := range c.Children {
			acc = kleeneAnd(acc, evalMediaCond(ch, p))
			if acc == kleeneNo {
				break
			}
		}
		return acc
	case vssMediaCondOr:
		acc := kleeneNo
		for _, ch := range c.Children {
			acc = kleeneOr(acc, evalMediaCond(ch, p))
			if acc == kleeneYes {
				break
			}
		}
		return acc
	case vssMediaCondFeature:
		return evalMediaFeature(c.Feature, p)
	default:
		return kleeneUnknown
	}
}

func evalMediaFeature(f vssMediaFeature, p ClientProfile) kleene {
	switch f.Kind {
	case vssMediaFeatureBool:
		switch f.Name {
		case "color-scheme", "prefers-color-scheme", "color-depth", "target", "os", "term":
			return kleeneYes
		case "prefers-reduced-motion", "reduced-motion":
			return boolKleene(p.ReducedMotion)
		case "unicode":
			return boolKleene(p.Unicode)
		case "mouse":
			return boolKleene(p.Mouse)
		case "cols":
			return boolKleene(p.Cols > 0)
		case "rows":
			return boolKleene(p.Rows > 0)
		default:
			return kleeneUnknown
		}

	case vssMediaFeatureExact:
		val := strings.ToLower(strings.TrimSpace(f.Value))
		switch f.Name {
		case "color-scheme", "prefers-color-scheme":
			s, ok := ParseColorScheme(val)
			if !ok {
				return kleeneNo
			}
			return boolKleene(p.ColorScheme == s)
		case "color-depth":
			d, ok := ParseColorDepth(val)
			if !ok {
				return kleeneNo
			}
			return boolKleene(p.ColorDepth == d)
		case "min-color-depth":
			d, ok := ParseColorDepth(val)
			if !ok {
				return kleeneNo
			}
			return boolKleene(p.ColorDepth.Rank() >= d.Rank())
		case "max-color-depth":
			d, ok := ParseColorDepth(val)
			if !ok {
				return kleeneNo
			}
			return boolKleene(p.ColorDepth.Rank() <= d.Rank())
		case "target":
			t, ok := ParseTerminalTarget(val)
			if !ok {
				return kleeneNo
			}
			return boolKleene(p.Target == t)
		case "cols":
			return compareIntFeature(p.Cols, vssCmpEQ, val)
		case "min-cols":
			return compareIntFeature(p.Cols, vssCmpGE, val)
		case "max-cols":
			return compareIntFeature(p.Cols, vssCmpLE, val)
		case "rows":
			return compareIntFeature(p.Rows, vssCmpEQ, val)
		case "min-rows":
			return compareIntFeature(p.Rows, vssCmpGE, val)
		case "max-rows":
			return compareIntFeature(p.Rows, vssCmpLE, val)
		case "prefers-reduced-motion", "reduced-motion":
			switch val {
			case "reduce", "true", "1":
				return boolKleene(p.ReducedMotion)
			case "no-preference", "false", "0":
				return boolKleene(!p.ReducedMotion)
			default:
				return kleeneNo
			}
		case "unicode":
			b, ok := parseStrictBoolParam(val)
			if !ok {
				return kleeneNo
			}
			return boolKleene(p.Unicode == b)
		case "mouse":
			b, ok := parseStrictBoolParam(val)
			if !ok {
				return kleeneNo
			}
			return boolKleene(p.Mouse == b)
		case "os":
			return boolKleene(strings.EqualFold(p.OS, val))
		case "term":
			return boolKleene(strings.EqualFold(p.Term, val))
		default:
			return kleeneUnknown
		}

	case vssMediaFeatureRange:
		if len(f.Comparisons) == 0 {
			return kleeneUnknown
		}
		for _, cmp := range f.Comparisons {
			var r kleene
			switch f.Name {
			case "cols":
				r = compareIntFeature(p.Cols, cmp.Op, cmp.Value)
			case "rows":
				r = compareIntFeature(p.Rows, cmp.Op, cmp.Value)
			case "color-depth":
				d, ok := ParseColorDepth(cmp.Value)
				if !ok {
					r = kleeneUnknown
				} else {
					r = compareInts(p.ColorDepth.Rank(), cmp.Op, d.Rank())
				}
			default:
				r = kleeneUnknown
			}
			if r != kleeneYes {
				return r
			}
		}
		return kleeneYes
	}
	return kleeneUnknown
}

func boolKleene(b bool) kleene {
	if b {
		return kleeneYes
	}
	return kleeneNo
}

func compareIntFeature(actual int, op vssCmpOp, rawTarget string) kleene {
	s := strings.ToLower(strings.TrimSpace(rawTarget))
	s = strings.TrimSuffix(s, "ch")
	s = strings.TrimSuffix(s, "cols")
	s = strings.TrimSuffix(s, "rows")
	target, err := strconv.Atoi(strings.TrimSpace(s))
	if err != nil {
		return kleeneUnknown
	}
	return compareInts(actual, op, target)
}

func compareInts(actual int, op vssCmpOp, target int) kleene {
	var ok bool
	switch op {
	case vssCmpLT:
		ok = actual < target
	case vssCmpLE:
		ok = actual <= target
	case vssCmpGT:
		ok = actual > target
	case vssCmpGE:
		ok = actual >= target
	case vssCmpEQ:
		ok = actual == target
	}
	return boolKleene(ok)
}

// MARK: - Supports Condition Parser

func parseSupportsCondition(raw string, allowBare bool, depth int) *VSSSupportsCondition {
	if depth > MaxNestingDepth {
		return &VSSSupportsCondition{Kind: vssSupportsInvalid}
	}
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return &VSSSupportsCondition{Kind: vssSupportsInvalid}
	}
	ms := &miniScan{src: trimmed}
	ms.skipWS()

	if ms.consumeKeywordCI("not") {
		ms.skipWS()
		inner, ok := ms.readParenContent()
		if !ok {
			return &VSSSupportsCondition{Kind: vssSupportsInvalid}
		}
		ms.skipWS()
		if !ms.eof() {
			return &VSSSupportsCondition{Kind: vssSupportsInvalid}
		}
		child := parseSupportsInParens(inner, depth+1)
		if child.Kind == vssSupportsInvalid {
			return child
		}
		return &VSSSupportsCondition{Kind: vssSupportsNot, Child: child}
	}

	if ms.peek() == '(' {
		first, ok := ms.readParenContent()
		if !ok {
			return &VSSSupportsCondition{Kind: vssSupportsInvalid}
		}
		items := []*VSSSupportsCondition{parseSupportsInParens(first, depth+1)}
		comb := ""
		for {
			ms.skipWS()
			if ms.eof() {
				break
			}
			var op string
			if ms.consumeKeywordCI("and") {
				op = "and"
			} else if ms.consumeKeywordCI("or") {
				op = "or"
			} else {
				return &VSSSupportsCondition{Kind: vssSupportsInvalid}
			}
			if comb != "" && comb != op {
				return &VSSSupportsCondition{Kind: vssSupportsInvalid}
			}
			comb = op
			ms.skipWS()
			next, ok := ms.readParenContent()
			if !ok {
				return &VSSSupportsCondition{Kind: vssSupportsInvalid}
			}
			items = append(items, parseSupportsInParens(next, depth+1))
		}
		if len(items) == 1 {
			return items[0]
		}
		if comb == "or" {
			return &VSSSupportsCondition{Kind: vssSupportsOr, Children: items}
		}
		return &VSSSupportsCondition{Kind: vssSupportsAnd, Children: items}
	}

	if allowBare {
		return parseSupportsLeaf(trimmed)
	}
	return &VSSSupportsCondition{Kind: vssSupportsInvalid}
}

func parseSupportsInParens(inner string, depth int) *VSSSupportsCondition {
	if depth > MaxNestingDepth {
		return &VSSSupportsCondition{Kind: vssSupportsInvalid}
	}
	trimmed := strings.TrimSpace(inner)
	if trimmed == "" {
		return &VSSSupportsCondition{Kind: vssSupportsInvalid}
	}
	if trimmed[0] == '(' {
		return parseSupportsCondition(trimmed, false, depth+1)
	}
	checkNot := &miniScan{src: trimmed}
	if checkNot.consumeKeywordCI("not") {
		checkNot.skipWS()
		if checkNot.peek() == '(' {
			return parseSupportsCondition(trimmed, false, depth+1)
		}
	}
	return parseSupportsLeaf(trimmed)
}

func parseSupportsLeaf(trimmed string) *VSSSupportsCondition {
	ms := &miniScan{src: trimmed}
	ms.skipWS()
	start := ms.pos
	if ms.peek() == '.' {
		ms.pos++
	}
	for !ms.eof() && isIdentChar(ms.peek()) {
		ms.pos++
	}
	ident := ms.src[start:ms.pos]
	if ident == "" || ident == "." {
		return &VSSSupportsCondition{Kind: vssSupportsInvalid}
	}
	rawArgs, ok := ms.readParenContent()
	if !ok {
		return &VSSSupportsCondition{Kind: vssSupportsInvalid}
	}
	ms.skipWS()
	if !ms.eof() {
		return &VSSSupportsCondition{Kind: vssSupportsInvalid}
	}
	if strings.EqualFold(ident, "element") {
		tag := strings.TrimSpace(rawArgs)
		if tag == "" {
			return &VSSSupportsCondition{Kind: vssSupportsInvalid}
		}
		for i := 0; i < len(tag); i++ {
			if !isIdentChar(tag[i]) {
				return &VSSSupportsCondition{Kind: vssSupportsInvalid}
			}
		}
		return &VSSSupportsCondition{Kind: vssSupportsElement, Name: tag, NormalizedQuery: "element(" + tag + ")"}
	}
	normIdent := strings.TrimPrefix(ident, ".")
	normArgs := normalizeArgWhitespace(strings.TrimSpace(rawArgs))
	if normArgs == "" {
		return &VSSSupportsCondition{
			Kind:            vssSupportsModifier,
			Name:            normIdent,
			HasArgs:         false,
			NormalizedQuery: normIdent + "()",
		}
	}
	return &VSSSupportsCondition{
		Kind:            vssSupportsModifier,
		Name:            normIdent,
		HasArgs:         true,
		NormalizedQuery: normIdent + "(" + normArgs + ")",
	}
}

func normalizeArgWhitespace(s string) string {
	var out strings.Builder
	var quote byte
	prevWS := false
	for i := 0; i < len(s); i++ {
		c := s[i]
		if quote != 0 {
			out.WriteByte(c)
			if c == '\\' && i+1 < len(s) {
				i++
				out.WriteByte(s[i])
			} else if c == quote {
				quote = 0
			}
			prevWS = false
			continue
		}
		if c == '"' || c == '\'' {
			quote = c
			out.WriteByte(c)
			prevWS = false
			continue
		}
		if isASCIIWS(c) {
			if !prevWS && out.Len() > 0 {
				out.WriteByte(' ')
				prevWS = true
			}
			continue
		}
		out.WriteByte(c)
		prevWS = false
	}
	return strings.TrimSpace(out.String())
}

// MARK: - Compiled Stylesheets & LocalVSSEngine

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

// VSSCompiledRule is a cascade-layer-ranked style rule with its active `@media`
// and `@supports` guards.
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

// VSSCompiledStylesheetSet is an immutable bundle of layer-ranked VSS rules
// ready for repeated evaluation against live DOM trees.
type VSSCompiledStylesheetSet struct {
	Rules         []VSSCompiledRule
	Diagnostics   []Diagnostic
	ActiveDialect string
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

// LocalVSSEngine compiles VSS stylesheets and iteratively resolves styles across
// live DOM trees.
type LocalVSSEngine struct {
	parser *LocalVSSParser
}

// NewLocalVSSEngine returns a new LocalVSSEngine instance.
func NewLocalVSSEngine() *LocalVSSEngine {
	return &LocalVSSEngine{parser: NewLocalVSSParser()}
}

// Compile compiles ordered stylesheet sources, expanding `@import` chains up to
// MaxImportDepth with cycle detection, filtering foreign `+vss` dialects with
// info diagnostics, and computing exact CSS Cascade 5 `@layer` ranks.
func (e *LocalVSSEngine) Compile(
	sources []VSSStylesheetSource,
	activeDialect string,
	loader VSSImportLoader,
) *VSSCompiledStylesheetSet {
	dialect := strings.ToLower(strings.TrimSpace(activeDialect))
	if dialect == "" {
		dialect = Dialect
	}
	c := &vssCompiler{
		parser:        e.parser,
		activeDialect: dialect,
		loader:        loader,
		layerNodes:    []layerTreeNode{{childByName: make(map[string]int)}},
	}

	for _, src := range sources {
		var initialMedia []VSSMediaQueryList
		if strings.TrimSpace(src.Media) != "" {
			initialMedia = []VSSMediaQueryList{parseMediaQueryList(src.Media)}
		}
		stack := make(map[string]bool)
		if src.URL != "" {
			stack[normalizedImportKey(src.URL)] = true
		}
		c.processSource(src.VSS, src.URL, src.ContentType, 0, initialMedia, nil, 0, stack)
	}
	return c.finalize()
}

func normalizedImportKey(raw string) string {
	if norm, ok := SanitizeVSSURL(raw, ""); ok {
		return norm
	}
	return strings.TrimSpace(raw)
}

type layerTreeNode struct {
	childIndices []int
	childByName  map[string]int
}

type pendingCompiledRule struct {
	selectors      []VSSComplexSelector
	customProps    []VSSCustomProperty
	statements     []VSSRuleStatement
	layerNodeIdx   int
	sourceOrder    int
	mediaGuards    []VSSMediaQueryList
	supportsGuards []*VSSSupportsCondition
}

type vssCompiler struct {
	parser        *LocalVSSParser
	activeDialect string
	loader        VSSImportLoader
	layerNodes    []layerTreeNode
	anonCounter   int
	sourceOrder   int
	pending       []pendingCompiledRule
	diags         []Diagnostic
}

func (c *vssCompiler) registerLayerPath(path []string, parent int) int {
	cur := parent
	for _, seg := range path {
		if idx, exists := c.layerNodes[cur].childByName[seg]; exists {
			cur = idx
			continue
		}
		nextIdx := len(c.layerNodes)
		c.layerNodes = append(c.layerNodes, layerTreeNode{childByName: make(map[string]int)})
		c.layerNodes[cur].childByName[seg] = nextIdx
		c.layerNodes[cur].childIndices = append(c.layerNodes[cur].childIndices, nextIdx)
		cur = nextIdx
	}
	return cur
}

func (c *vssCompiler) registerAnonLayer(parent int) int {
	c.anonCounter++
	name := fmt.Sprintf("$anon#%d", c.anonCounter)
	nextIdx := len(c.layerNodes)
	c.layerNodes = append(c.layerNodes, layerTreeNode{childByName: make(map[string]int)})
	c.layerNodes[parent].childByName[name] = nextIdx
	c.layerNodes[parent].childIndices = append(c.layerNodes[parent].childIndices, nextIdx)
	return nextIdx
}

func (c *vssCompiler) processSource(
	vss string,
	rawURL string,
	contentType string,
	layerIdx int,
	mediaGuards []VSSMediaQueryList,
	supportsGuards []*VSSSupportsCondition,
	importDepth int,
	activeStack map[string]bool,
) {
	if !IsVSSContentTypeCompatible(contentType, c.activeDialect) {
		c.diags = append(c.diags, Diagnostic{
			Severity: DiagnosticInfo,
			Code:     "VSS_DIALECT_MISMATCH",
			Message:  fmt.Sprintf("skipped VSS stylesheet with foreign dialect Content-Type '%s' (active dialect: '%s')", contentType, c.activeDialect),
		})
		return
	}
	parsed := c.parser.Parse(vss, rawURL)
	c.diags = append(c.diags, parsed.Diagnostics...)
	c.processItems(parsed.Items, layerIdx, mediaGuards, supportsGuards, importDepth, activeStack)
}

func (c *vssCompiler) processItems(
	items []vssStylesheetItem,
	layerIdx int,
	mediaGuards []VSSMediaQueryList,
	supportsGuards []*VSSSupportsCondition,
	importDepth int,
	activeStack map[string]bool,
) {
	type frame struct {
		items    []vssStylesheetItem
		cursor   int
		layer    int
		media    []VSSMediaQueryList
		supports []*VSSSupportsCondition
	}
	stack := []frame{{
		items:    items,
		layer:    layerIdx,
		media:    mediaGuards,
		supports: supportsGuards,
	}}

	for len(stack) > 0 {
		top := &stack[len(stack)-1]
		if top.cursor >= len(top.items) {
			stack = stack[:len(stack)-1]
			continue
		}
		item := top.items[top.cursor]
		top.cursor++
		curLayer := top.layer
		curMedia := top.media
		curSupports := top.supports

		switch item.Kind {
		case vssItemLayerStatement:
			for _, path := range item.LayerNames {
				c.registerLayerPath(path, curLayer)
			}
		case vssItemLayerBlock:
			var nextLayer int
			if item.LayerTarget.Anonymous {
				nextLayer = c.registerAnonLayer(curLayer)
			} else {
				nextLayer = c.registerLayerPath(item.LayerTarget.Path, curLayer)
			}
			stack = append(stack, frame{
				items:    item.Items,
				layer:    nextLayer,
				media:    curMedia,
				supports: curSupports,
			})
		case vssItemMediaBlock:
			nextMedia := make([]VSSMediaQueryList, len(curMedia)+1)
			copy(nextMedia, curMedia)
			nextMedia[len(curMedia)] = item.Media
			stack = append(stack, frame{
				items:    item.Items,
				layer:    curLayer,
				media:    nextMedia,
				supports: curSupports,
			})
		case vssItemSupportsBlock:
			nextSup := make([]*VSSSupportsCondition, len(curSupports)+1)
			copy(nextSup, curSupports)
			nextSup[len(curSupports)] = item.Supports
			stack = append(stack, frame{
				items:    item.Items,
				layer:    curLayer,
				media:    curMedia,
				supports: nextSup,
			})
		case vssItemStyleRule:
			order := c.sourceOrder
			c.sourceOrder++
			c.pending = append(c.pending, pendingCompiledRule{
				selectors:      item.Rule.Selectors,
				customProps:    item.Rule.CustomProperties,
				statements:     item.Rule.Statements,
				layerNodeIdx:   curLayer,
				sourceOrder:    order,
				mediaGuards:    curMedia,
				supportsGuards: curSupports,
			})
		case vssItemImport:
			imp := item.Import
			if imp == nil || imp.ResolvedURL == "" {
				continue
			}
			impLayer := curLayer
			if imp.Layer != nil {
				if imp.Layer.Anonymous {
					impLayer = c.registerAnonLayer(curLayer)
				} else {
					impLayer = c.registerLayerPath(imp.Layer.Path, curLayer)
				}
			}
			if importDepth >= MaxImportDepth {
				c.diags = append(c.diags, Diagnostic{
					Severity: DiagnosticWarning,
					Code:     "VSS_IMPORT_MAX_DEPTH",
					Message:  fmt.Sprintf("exceeded maximum @import depth (%d) importing '%s'", MaxImportDepth, imp.ResolvedURL),
				})
				continue
			}
			key := normalizedImportKey(imp.ResolvedURL)
			if activeStack[key] {
				c.diags = append(c.diags, Diagnostic{
					Severity: DiagnosticWarning,
					Code:     "VSS_IMPORT_CYCLE",
					Message:  fmt.Sprintf("detected @import cycle involving '%s'; skipping", imp.ResolvedURL),
				})
				continue
			}
			if c.loader == nil {
				continue
			}
			res := c.loader(imp.ResolvedURL)
			if res.Err != nil {
				c.diags = append(c.diags, Diagnostic{
					Severity: DiagnosticWarning,
					Code:     "VSS_IMPORT_FAILED",
					Message:  fmt.Sprintf("failed to load @import '%s': %v", imp.ResolvedURL, res.Err),
				})
				continue
			}
			if !res.Found {
				continue
			}
			nextMedia := curMedia
			if imp.Media != nil {
				nextMedia = append(append([]VSSMediaQueryList(nil), curMedia...), *imp.Media)
			}
			nextSup := curSupports
			if imp.Supports != nil {
				nextSup = append(append([]*VSSSupportsCondition(nil), curSupports...), imp.Supports)
			}
			nextStack := make(map[string]bool, len(activeStack)+1)
			for k, v := range activeStack {
				nextStack[k] = v
			}
			nextStack[key] = true
			c.processSource(res.VSS, imp.ResolvedURL, res.ContentType, impLayer, nextMedia, nextSup, importDepth+1, nextStack)
		}
	}
}

func (c *vssCompiler) finalize() *VSSCompiledStylesheetSet {
	// Iterative post-order traversal assigns CSS Cascade 5 layer ranks:
	// sublayers rank below their parent layer, and root (unlayered, index 0) ranks highest.
	rankByNode := make([]int, len(c.layerNodes))
	nextRank := 0
	type rankFrame struct {
		idx      int
		expanded bool
	}
	stack := []rankFrame{{idx: 0, expanded: false}}
	for len(stack) > 0 {
		top := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if top.expanded {
			rankByNode[top.idx] = nextRank
			nextRank++
		} else {
			stack = append(stack, rankFrame{idx: top.idx, expanded: true})
			children := c.layerNodes[top.idx].childIndices
			for i := len(children) - 1; i >= 0; i-- {
				stack = append(stack, rankFrame{idx: children[i], expanded: false})
			}
		}
	}

	rules := make([]VSSCompiledRule, len(c.pending))
	for i, p := range c.pending {
		rules[i] = VSSCompiledRule{
			RuleID:           i,
			Selectors:        p.selectors,
			CustomProperties: p.customProps,
			Statements:       p.statements,
			LayerRank:        rankByNode[p.layerNodeIdx],
			SourceOrder:      p.sourceOrder,
			MediaGuards:      p.mediaGuards,
			SupportsGuards:   p.supportsGuards,
		}
	}
	return &VSSCompiledStylesheetSet{
		Rules:         rules,
		Diagnostics:   c.diags,
		ActiveDialect: c.activeDialect,
	}
}

// MARK: - Iterative Two-Phase Cascade Resolution

// Resolve iteratively resolves VSS styles across root without recursion.
func (e *LocalVSSEngine) Resolve(
	root *SubtreeNode,
	compiled *VSSCompiledStylesheetSet,
	profile ClientProfile,
	caps *DialectCapabilities,
	supportsCache *SupportsCache,
) *VSSResolutionResult {
	res := &VSSResolutionResult{
		ByNodeID: make(map[NodeID][]string),
	}
	if root == nil {
		return res
	}
	if supportsCache == nil {
		supportsCache = NewSupportsCache()
	}

	var activeRules []VSSCompiledRule
	if compiled != nil {
		activeRules = make([]VSSCompiledRule, 0, len(compiled.Rules))
		for _, rule := range compiled.Rules {
			ok := true
			for _, mq := range rule.MediaGuards {
				if !EvaluateMediaQueryList(mq, profile) {
					ok = false
					break
				}
			}
			if !ok {
				continue
			}
			for _, sc := range rule.SupportsGuards {
				if !supportsCache.Evaluate(sc, caps) {
					ok = false
					break
				}
			}
			if ok {
				activeRules = append(activeRules, rule)
			}
		}
	}

	idx := buildRuleIndex(activeRules)
	flat := flattenTree(root)

	// Bottom-up `:focus-within` propagation in O(N).
	for i := len(flat) - 1; i >= 0; i-- {
		fn := &flat[i]
		if fn.inert {
			continue
		}
		if fn.interaction.Has(InteractionFocus) || fn.hasFocusedDescendant {
			if fn.parentIdx >= 0 {
				flat[fn.parentIdx].hasFocusedDescendant = true
			}
		}
	}

	customPropsByIdx := make([]map[string]string, len(flat))
	res.ResolvedStyles = make([]ResolvedNodeStyle, 0, len(flat))

	type matchedRule struct {
		ruleIdx int
		spec    VSSSpecificity
	}

	for i := range flat {
		fn := &flat[i]
		var inherited map[string]string
		if fn.parentIdx >= 0 {
			inherited = customPropsByIdx[fn.parentIdx]
		}
		if fn.kind != NodeKindElement || fn.inert {
			customPropsByIdx[i] = inherited
			res.ResolvedStyles = append(res.ResolvedStyles, ResolvedNodeStyle{NodeID: fn.id})
			continue
		}

		bestSpec := make(map[int]VSSSpecificity)
		tryRef := func(ref indexedSelRef) {
			sel := activeRules[ref.ruleIdx].Selectors[ref.selIdx]
			if prev, exists := bestSpec[ref.ruleIdx]; exists && prev.Compare(sel.Specificity()) >= 0 {
				return
			}
			if matchesComplexSelector(sel, i, flat) {
				bestSpec[ref.ruleIdx] = sel.Specificity()
			}
		}

		if fn.idAttr != "" {
			for _, ref := range idx.byID[fn.idAttr] {
				tryRef(ref)
			}
		}
		for _, cls := range fn.classes {
			for _, ref := range idx.byClass[cls] {
				tryRef(ref)
			}
		}
		for _, ref := range idx.byTag[fn.tag] {
			tryRef(ref)
		}
		for _, ref := range idx.universal {
			tryRef(ref)
		}

		matched := make([]matchedRule, 0, len(bestSpec))
		for rIdx, sp := range bestSpec {
			matched = append(matched, matchedRule{ruleIdx: rIdx, spec: sp})
		}
		sort.Slice(matched, func(a, b int) bool {
			r1 := activeRules[matched[a].ruleIdx]
			r2 := activeRules[matched[b].ruleIdx]
			if r1.LayerRank != r2.LayerRank {
				return r1.LayerRank < r2.LayerRank
			}
			if cmp := matched[a].spec.Compare(matched[b].spec); cmp != 0 {
				return cmp < 0
			}
			return r1.SourceOrder < r2.SourceOrder
		})

		var inlineParsed *VSSInlineStyleResult
		if rawInline := fn.attrs["style"]; rawInline != "" {
			inlineParsed = e.parser.ParseInlineStyle(rawInline)
			for _, d := range inlineParsed.Diagnostics {
				d.NodeID = fn.id
				res.Diagnostics = append(res.Diagnostics, d)
			}
		}

		// Phase 1: custom properties (inherited + ascending cascade + inline last-writer-wins).
		hasNewProps := inlineParsed != nil && len(inlineParsed.CustomProperties) > 0
		if !hasNewProps {
			for _, m := range matched {
				if len(activeRules[m.ruleIdx].CustomProperties) > 0 {
					hasNewProps = true
					break
				}
			}
		}
		var customProps map[string]string
		if !hasNewProps {
			customProps = inherited
		} else {
			customProps = make(map[string]string, len(inherited)+4)
			for k, v := range inherited {
				customProps[k] = v
			}
			for _, m := range matched {
				for _, decl := range activeRules[m.ruleIdx].CustomProperties {
					customProps[decl.Name] = decl.Value
				}
			}
			if inlineParsed != nil {
				for _, decl := range inlineParsed.CustomProperties {
					customProps[decl.Name] = decl.Value
				}
			}
		}
		customPropsByIdx[i] = customProps

		// Phase 2: ordered modifier statements + reset + var()/attr() + inline folding.
		var resolved []string
		for _, m := range matched {
			for _, stmt := range activeRules[m.ruleIdx].Statements {
				if stmt.IsReset {
					resolved = resolved[:0]
					continue
				}
				if expanded, ok := expandModifierStatement(stmt.Statement, customProps, fn, &res.Diagnostics); ok {
					resolved = append(resolved, expanded)
				}
			}
		}
		if inlineParsed != nil {
			for _, stmt := range inlineParsed.Statements {
				if stmt.IsReset {
					resolved = resolved[:0]
					continue
				}
				if expanded, ok := expandModifierStatement(stmt.Statement, customProps, fn, &res.Diagnostics); ok {
					resolved = append(resolved, expanded)
				}
			}
		}

		if len(resolved) == 0 {
			resolved = nil
		}
		res.ResolvedStyles = append(res.ResolvedStyles, ResolvedNodeStyle{NodeID: fn.id, Statements: resolved})
		res.ByNodeID[fn.id] = resolved
	}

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

// MARK: - Flat DOM Arena & Rule Indexing

type flatNode struct {
	id                   NodeID
	kind                 NodeKind
	tag                  string
	attrs                map[string]string
	ctrl                 *ControlState
	interaction          InteractionStates
	parentIdx            int
	elementChildren      []int
	prevElemSib          int
	nextElemSib          int
	elemPos              int
	parentElemCount      int
	classes              []string
	idAttr               string
	isEmpty              bool
	inert                bool
	hasFocusedDescendant bool
}

func isInertMetadataTag(tag string) bool {
	switch strings.ToLower(tag) {
	case "head", "link", "meta", "title", "script", "style", "template":
		return true
	default:
		return false
	}
}

func flattenTree(root *SubtreeNode) []flatNode {
	type frame struct {
		node        *SubtreeNode
		parentIdx   int
		parentInert bool
	}
	var flat []flatNode
	seen := make(map[NodeID]bool)
	stack := []frame{{node: root, parentIdx: -1, parentInert: false}}

	for len(stack) > 0 {
		f := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		n := f.node
		if n == nil || seen[n.ID] {
			continue
		}
		seen[n.ID] = true

		myIdx := len(flat)
		inert := f.parentInert || (n.Kind == NodeKindElement && isInertMetadataTag(n.Tag))
		var classes []string
		var idAttr string
		if n.Attributes != nil {
			if rawCls := n.Attributes["class"]; rawCls != "" {
				classes = strings.Fields(rawCls)
			}
			idAttr = n.Attributes["id"]
		}

		isEmpty := false
		if n.Kind == NodeKindElement {
			isEmpty = true
			for _, ch := range n.Children {
				if ch == nil {
					continue
				}
				if ch.Kind != NodeKindText || ch.Text != "" {
					isEmpty = false
					break
				}
			}
		}

		flat = append(flat, flatNode{
			id:          n.ID,
			kind:        n.Kind,
			tag:         n.Tag,
			attrs:       n.Attributes,
			ctrl:        n.ControlState,
			interaction: n.InteractionStates,
			parentIdx:   f.parentIdx,
			prevElemSib: -1,
			nextElemSib: -1,
			classes:     classes,
			idAttr:      idAttr,
			isEmpty:     isEmpty,
			inert:       inert,
		})

		if f.parentIdx >= 0 && n.Kind == NodeKindElement {
			p := &flat[f.parentIdx]
			if len(p.elementChildren) > 0 {
				last := p.elementChildren[len(p.elementChildren)-1]
				flat[last].nextElemSib = myIdx
				flat[myIdx].prevElemSib = last
			}
			p.elementChildren = append(p.elementChildren, myIdx)
		}

		for i := len(n.Children) - 1; i >= 0; i-- {
			if n.Children[i] != nil {
				stack = append(stack, frame{node: n.Children[i], parentIdx: myIdx, parentInert: inert})
			}
		}
	}

	for i := range flat {
		if len(flat[i].elementChildren) == 0 {
			continue
		}
		total := len(flat[i].elementChildren)
		for pos, childIdx := range flat[i].elementChildren {
			flat[childIdx].elemPos = pos + 1
			flat[childIdx].parentElemCount = total
		}
	}
	return flat
}

type indexedSelRef struct {
	ruleIdx int
	selIdx  int
}

type activeRuleIndex struct {
	byID      map[string][]indexedSelRef
	byClass   map[string][]indexedSelRef
	byTag     map[string][]indexedSelRef
	universal []indexedSelRef
}

func buildRuleIndex(rules []VSSCompiledRule) activeRuleIndex {
	idx := activeRuleIndex{
		byID:    make(map[string][]indexedSelRef),
		byClass: make(map[string][]indexedSelRef),
		byTag:   make(map[string][]indexedSelRef),
	}
	for rIdx, rule := range rules {
		for sIdx, sel := range rule.Selectors {
			ref := indexedSelRef{ruleIdx: rIdx, selIdx: sIdx}
			addCompoundToIndex(&idx, sel.rightmost(), ref, 0)
		}
	}
	return idx
}

func addCompoundToIndex(idx *activeRuleIndex, comp vssCompoundSelector, ref indexedSelRef, depth int) {
	for _, s := range comp.Simples {
		if s.Kind == vssSimpleID {
			idx.byID[s.Name] = append(idx.byID[s.Name], ref)
			return
		}
	}
	for _, s := range comp.Simples {
		if s.Kind == vssSimpleClass {
			idx.byClass[s.Name] = append(idx.byClass[s.Name], ref)
			return
		}
	}
	for _, s := range comp.Simples {
		if s.Kind == vssSimpleType {
			idx.byTag[s.Name] = append(idx.byTag[s.Name], ref)
			return
		}
	}
	if depth < 4 {
		for _, s := range comp.Simples {
			if s.Kind == vssSimplePseudoClass && (s.Pseudo.Kind == vssPseudoIs || s.Pseudo.Kind == vssPseudoWhere) && len(s.Pseudo.Selectors) > 0 && len(s.Pseudo.Selectors) <= 8 {
				for _, branch := range s.Pseudo.Selectors {
					addCompoundToIndex(idx, branch.rightmost(), ref, depth+1)
				}
				return
			}
		}
	}
	idx.universal = append(idx.universal, ref)
}

// MARK: - Iterative Selector Matching

func matchesComplexSelector(sel VSSComplexSelector, targetIdx int, flat []flatNode) bool {
	if flat[targetIdx].kind != NodeKindElement {
		return false
	}
	partCount := len(sel.Tail) + 1
	compoundAt := func(p int) vssCompoundSelector {
		if p == 0 {
			return sel.Head
		}
		return sel.Tail[p-1].Compound
	}
	combBefore := func(p int) vssCombinator {
		return sel.Tail[p-1].Combinator
	}

	if partCount == 1 {
		return matchesCompound(sel.Head, targetIdx, flat)
	}
	if !matchesCompound(compoundAt(partCount-1), targetIdx, flat) {
		return false
	}

	type state struct {
		nodeIdx int
		partIdx int
	}
	stack := []state{{nodeIdx: targetIdx, partIdx: partCount - 1}}
	visited := make(map[uint64]bool)

	for len(stack) > 0 {
		cur := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if cur.partIdx == 0 {
			return true
		}
		prevPart := cur.partIdx - 1
		prevComp := compoundAt(prevPart)
		comb := combBefore(cur.partIdx)

		push := func(nIdx int) bool {
			if prevPart == 0 {
				return true
			}
			key := (uint64(nIdx) << 16) | uint64(prevPart&0xFFFF)
			if !visited[key] {
				visited[key] = true
				stack = append(stack, state{nodeIdx: nIdx, partIdx: prevPart})
			}
			return false
		}

		switch comb {
		case vssCombChild:
			pIdx := flat[cur.nodeIdx].parentIdx
			if pIdx >= 0 && flat[pIdx].kind == NodeKindElement && matchesCompound(prevComp, pIdx, flat) {
				if push(pIdx) {
					return true
				}
			}
		case vssCombDescendant:
			for anc := flat[cur.nodeIdx].parentIdx; anc >= 0; anc = flat[anc].parentIdx {
				if flat[anc].kind == NodeKindElement && matchesCompound(prevComp, anc, flat) {
					if push(anc) {
						return true
					}
				}
			}
		case vssCombNextSibling:
			sib := flat[cur.nodeIdx].prevElemSib
			if sib >= 0 && matchesCompound(prevComp, sib, flat) {
				if push(sib) {
					return true
				}
			}
		case vssCombSubsequentSibling:
			for sib := flat[cur.nodeIdx].prevElemSib; sib >= 0; sib = flat[sib].prevElemSib {
				if matchesCompound(prevComp, sib, flat) {
					if push(sib) {
						return true
					}
				}
			}
		}
	}
	return false
}

func matchesCompound(c vssCompoundSelector, idx int, flat []flatNode) bool {
	n := &flat[idx]
	if n.kind != NodeKindElement {
		return false
	}
	for _, s := range c.Simples {
		switch s.Kind {
		case vssSimpleUniversal:
		case vssSimpleNestingParent:
			return false
		case vssSimpleType:
			if n.tag != s.Name {
				return false
			}
		case vssSimpleClass:
			found := false
			for _, cls := range n.classes {
				if cls == s.Name {
					found = true
					break
				}
			}
			if !found {
				return false
			}
		case vssSimpleID:
			if n.idAttr != s.Name {
				return false
			}
		case vssSimpleAttr:
			if !matchesAttr(n.attrs, s) {
				return false
			}
		case vssSimplePseudoClass:
			if !matchesPseudo(s.Pseudo, idx, flat) {
				return false
			}
		}
	}
	return true
}

func matchesAttr(attrs map[string]string, s vssSimpleSelector) bool {
	if attrs == nil {
		return false
	}
	actual, ok := attrs[s.Name]
	if !ok {
		return false
	}
	if s.AttrOp == vssAttrExists {
		return true
	}
	target := s.AttrValue
	if s.CaseInsensitive {
		actual = strings.ToLower(actual)
		target = strings.ToLower(target)
	}
	switch s.AttrOp {
	case vssAttrEquals:
		return actual == target
	case vssAttrIncludes:
		if target == "" || strings.ContainsAny(target, " \t\n\r\f") {
			return false
		}
		for _, tok := range strings.Fields(actual) {
			if tok == target {
				return true
			}
		}
		return false
	case vssAttrDashMatch:
		return actual == target || strings.HasPrefix(actual, target+"-")
	case vssAttrPrefix:
		return target != "" && strings.HasPrefix(actual, target)
	case vssAttrSuffix:
		return target != "" && strings.HasSuffix(actual, target)
	case vssAttrSubstring:
		return target != "" && strings.Contains(actual, target)
	default:
		return false
	}
}

func matchesPseudo(pc vssPseudoClass, idx int, flat []flatNode) bool {
	n := &flat[idx]
	switch pc.Kind {
	case vssPseudoRoot:
		if n.parentIdx < 0 {
			return true
		}
		pk := flat[n.parentIdx].kind
		return pk == NodeKindFragment
	case vssPseudoFirstChild:
		return n.elemPos == 1
	case vssPseudoLastChild:
		return n.elemPos > 0 && n.elemPos == n.parentElemCount
	case vssPseudoOnlyChild:
		return n.elemPos == 1 && n.parentElemCount == 1
	case vssPseudoEmpty:
		return n.isEmpty
	case vssPseudoHover:
		return n.interaction.Has(InteractionHover)
	case vssPseudoActive:
		return n.interaction.Has(InteractionActive)
	case vssPseudoFocus:
		return n.interaction.Has(InteractionFocus)
	case vssPseudoFocusVisible:
		return n.interaction.Has(InteractionFocusVisible)
	case vssPseudoFocusWithin:
		return n.interaction.Has(InteractionFocus) || n.hasFocusedDescendant
	case vssPseudoDisabled:
		return isFlatNodeDisabled(n)
	case vssPseudoEnabled:
		return !isFlatNodeDisabled(n)
	case vssPseudoChecked:
		if n.interaction.Has(InteractionChecked) {
			return true
		}
		if n.ctrl != nil && n.ctrl.Kind == ControlStateBool {
			return n.ctrl.Bool
		}
		if n.attrs != nil {
			if v, ok := n.attrs["checked"]; ok {
				return parseBoolAttr(v)
			}
			if v, ok := n.attrs["selected"]; ok {
				return parseBoolAttr(v)
			}
		}
		return false
	case vssPseudoNthChild:
		if len(pc.Nth.OfSelectors) > 0 {
			if !matchesAnyComplex(pc.Nth.OfSelectors, idx, flat) {
				return false
			}
			pos := 1
			for sib := n.prevElemSib; sib >= 0; sib = flat[sib].prevElemSib {
				if matchesAnyComplex(pc.Nth.OfSelectors, sib, flat) {
					pos++
				}
			}
			return pc.Nth.matches(pos)
		}
		return pc.Nth.matches(n.elemPos)
	case vssPseudoNthLastChild:
		if len(pc.Nth.OfSelectors) > 0 {
			if !matchesAnyComplex(pc.Nth.OfSelectors, idx, flat) {
				return false
			}
			pos := 1
			for sib := n.nextElemSib; sib >= 0; sib = flat[sib].nextElemSib {
				if matchesAnyComplex(pc.Nth.OfSelectors, sib, flat) {
					pos++
				}
			}
			return pc.Nth.matches(pos)
		}
		if n.elemPos <= 0 {
			return false
		}
		return pc.Nth.matches(n.parentElemCount - n.elemPos + 1)
	case vssPseudoIs, vssPseudoWhere:
		return matchesAnyComplex(pc.Selectors, idx, flat)
	case vssPseudoNot:
		return !matchesAnyComplex(pc.Selectors, idx, flat)
	case vssPseudoHas:
		for _, rel := range pc.Relatives {
			if matchesHasRelative(rel, idx, flat) {
				return true
			}
		}
		return false
	default:
		return false
	}
}

func matchesAnyComplex(sels []VSSComplexSelector, idx int, flat []flatNode) bool {
	for _, s := range sels {
		if matchesComplexSelector(s, idx, flat) {
			return true
		}
	}
	return false
}

func matchesHasRelative(rel vssRelativeSelector, anchorIdx int, flat []flatNode) bool {
	type step struct {
		comb vssCombinator
		comp vssCompoundSelector
	}
	steps := make([]step, 0, len(rel.Selector.Tail)+1)
	steps = append(steps, step{comb: rel.Leading, comp: rel.Selector.Head})
	for _, seg := range rel.Selector.Tail {
		steps = append(steps, step{comb: seg.Combinator, comp: seg.Compound})
	}

	type work struct {
		nodeIdx int
		stepIdx int
	}
	worklist := []work{{nodeIdx: anchorIdx, stepIdx: 0}}
	visited := make(map[uint64]bool)

	for len(worklist) > 0 {
		w := worklist[len(worklist)-1]
		worklist = worklist[:len(worklist)-1]
		st := steps[w.stepIdx]
		isLast := w.stepIdx == len(steps)-1

		handle := func(cand int) bool {
			if flat[cand].kind != NodeKindElement || flat[cand].inert {
				return false
			}
			if !matchesCompound(st.comp, cand, flat) {
				return false
			}
			if isLast {
				return true
			}
			next := w.stepIdx + 1
			key := (uint64(cand) << 16) | uint64(next&0xFFFF)
			if !visited[key] {
				visited[key] = true
				worklist = append(worklist, work{nodeIdx: cand, stepIdx: next})
			}
			return false
		}

		switch st.comb {
		case vssCombChild:
			for _, ch := range flat[w.nodeIdx].elementChildren {
				if handle(ch) {
					return true
				}
			}
		case vssCombDescendant:
			desc := append([]int(nil), flat[w.nodeIdx].elementChildren...)
			for len(desc) > 0 {
				d := desc[len(desc)-1]
				desc = desc[:len(desc)-1]
				if handle(d) {
					return true
				}
				desc = append(desc, flat[d].elementChildren...)
			}
		case vssCombNextSibling:
			if sib := flat[w.nodeIdx].nextElemSib; sib >= 0 && handle(sib) {
				return true
			}
		case vssCombSubsequentSibling:
			for sib := flat[w.nodeIdx].nextElemSib; sib >= 0; sib = flat[sib].nextElemSib {
				if handle(sib) {
					return true
				}
			}
		}
	}
	return false
}

func isFlatNodeDisabled(n *flatNode) bool {
	if n.interaction.Has(InteractionDisabled) {
		return true
	}
	if n.attrs != nil {
		if v, ok := n.attrs["disabled"]; ok && parseBoolAttr(v) {
			return true
		}
		if v, ok := n.attrs["enabled"]; ok && !parseBoolAttr(v) {
			return true
		}
	}
	return false
}

// MARK: - Phase 2 var() and attr() Substitution

type expansionStatus uint8

const (
	expandOK expansionStatus = iota
	expandInvalid
	expandBudgetExceeded
)

type expansionBudget struct {
	bytes int
}

func expandModifierStatement(
	raw string,
	customProps map[string]string,
	node *flatNode,
	diags *[]Diagnostic,
) (string, bool) {
	lower := strings.ToLower(raw)
	if !strings.Contains(lower, "var(") && !strings.Contains(lower, "attr(") {
		if len(raw) > MaxVarExpandedBytes {
			*diags = append(*diags, Diagnostic{
				Severity: DiagnosticWarning,
				Code:     "VSS_VAR_BUDGET_EXCEEDED",
				Message:  fmt.Sprintf("VSS modifier statement exceeded %d bytes; skipping", MaxVarExpandedBytes),
				NodeID:   node.id,
			})
			return "", false
		}
		return raw, true
	}

	budget := &expansionBudget{}
	activeVars := make(map[string]bool)
	out, status, reason := expandText(raw, customProps, node, activeVars, 0, budget)
	switch status {
	case expandOK:
		trimmed := strings.TrimSpace(out)
		return trimmed, trimmed != ""
	case expandBudgetExceeded:
		*diags = append(*diags, Diagnostic{
			Severity: DiagnosticWarning,
			Code:     "VSS_VAR_BUDGET_EXCEEDED",
			Message:  reason,
			NodeID:   node.id,
		})
		return "", false
	default:
		*diags = append(*diags, Diagnostic{
			Severity: DiagnosticWarning,
			Code:     "VSS_SUBSTITUTION_INVALID",
			Message:  reason,
			NodeID:   node.id,
		})
		return "", false
	}
}

func expandText(
	input string,
	customProps map[string]string,
	node *flatNode,
	activeVars map[string]bool,
	depth int,
	budget *expansionBudget,
) (string, expansionStatus, string) {
	if depth > MaxVarExpansionDepth {
		return "", expandBudgetExceeded, fmt.Sprintf("exceeded maximum var()/attr() substitution depth (%d)", MaxVarExpansionDepth)
	}
	var out strings.Builder
	var quote byte
	n := len(input)
	i := 0

	appendByte := func(b byte) bool {
		budget.bytes++
		if budget.bytes > MaxVarExpandedBytes {
			return false
		}
		out.WriteByte(b)
		return true
	}

	for i < n {
		c := input[i]
		if quote != 0 {
			if !appendByte(c) {
				return "", expandBudgetExceeded, fmt.Sprintf("exceeded maximum expanded modifier length (%d bytes)", MaxVarExpandedBytes)
			}
			if c == '\\' && i+1 < n {
				i++
				if !appendByte(input[i]) {
					return "", expandBudgetExceeded, fmt.Sprintf("exceeded maximum expanded modifier length (%d bytes)", MaxVarExpandedBytes)
				}
			} else if c == quote {
				quote = 0
			}
			i++
			continue
		}
		if c == '"' || c == '\'' {
			quote = c
			if !appendByte(c) {
				return "", expandBudgetExceeded, fmt.Sprintf("exceeded maximum expanded modifier length (%d bytes)", MaxVarExpandedBytes)
			}
			i++
			continue
		}

		prevIdent := i > 0 && isIdentChar(input[i-1])
		if !prevIdent {
			if hasPrefixFold(input[i:], "var(") {
				inner, nextPos, ok := extractBalancedParenSpan(input, i+3)
				if !ok {
					return "", expandInvalid, "unclosed var(...) call in VSS modifier statement"
				}
				sub, st, reason := resolveVarCall(inner, customProps, node, activeVars, depth+1, budget)
				if st != expandOK {
					return "", st, reason
				}
				out.WriteString(sub)
				i = nextPos
				continue
			}
			if hasPrefixFold(input[i:], "attr(") {
				inner, nextPos, ok := extractBalancedParenSpan(input, i+4)
				if !ok {
					return "", expandInvalid, "unclosed attr(...) call in VSS modifier statement"
				}
				sub, st, reason := resolveAttrCall(inner, customProps, node, activeVars, depth+1, budget)
				if st != expandOK {
					return "", st, reason
				}
				out.WriteString(sub)
				i = nextPos
				continue
			}
		}

		if !appendByte(c) {
			return "", expandBudgetExceeded, fmt.Sprintf("exceeded maximum expanded modifier length (%d bytes)", MaxVarExpandedBytes)
		}
		i++
	}
	return out.String(), expandOK, ""
}

func resolveVarCall(
	inner string,
	customProps map[string]string,
	node *flatNode,
	activeVars map[string]bool,
	depth int,
	budget *expansionBudget,
) (string, expansionStatus, string) {
	if depth > MaxVarExpansionDepth {
		return "", expandBudgetExceeded, fmt.Sprintf("exceeded maximum var() substitution depth (%d)", MaxVarExpansionDepth)
	}
	rawName, fallback, hasFallback := splitFirstTopLevelComma(inner)
	propName := strings.TrimSpace(rawName)
	if !isValidCustomPropName(propName) {
		return "", expandInvalid, fmt.Sprintf("invalid custom property name '%s' in var()", propName)
	}

	if rawVal, exists := customProps[propName]; exists && !activeVars[propName] {
		activeVars[propName] = true
		savedBytes := budget.bytes
		sub, st, reason := expandText(rawVal, customProps, node, activeVars, depth, budget)
		delete(activeVars, propName)

		if st == expandOK || st == expandBudgetExceeded {
			return sub, st, reason
		}
		if hasFallback {
			budget.bytes = savedBytes
			return expandText(strings.TrimSpace(fallback), customProps, node, activeVars, depth, budget)
		}
		return "", st, reason
	}

	if hasFallback {
		return expandText(strings.TrimSpace(fallback), customProps, node, activeVars, depth, budget)
	}
	if activeVars[propName] {
		return "", expandInvalid, fmt.Sprintf("detected cyclic custom property reference 'var(%s)' without fallback", propName)
	}
	return "", expandInvalid, fmt.Sprintf("unresolved custom property 'var(%s)' without fallback", propName)
}

func resolveAttrCall(
	inner string,
	customProps map[string]string,
	node *flatNode,
	activeVars map[string]bool,
	depth int,
	budget *expansionBudget,
) (string, expansionStatus, string) {
	if depth > MaxVarExpansionDepth {
		return "", expandBudgetExceeded, fmt.Sprintf("exceeded maximum attr() substitution depth (%d)", MaxVarExpansionDepth)
	}
	headPart, fallback, hasFallback := splitFirstTopLevelComma(inner)
	attrName, attrType, ok := parseAttrHeader(strings.TrimSpace(headPart))
	if !ok {
		return "", expandInvalid, fmt.Sprintf("invalid attr(%s) syntax", strings.TrimSpace(headPart))
	}
	if node.attrs != nil {
		if rawVal, exists := node.attrs[attrName]; exists {
			if serialized, valid := serializeAttrValue(rawVal, attrType); valid {
				budget.bytes += len(serialized)
				if budget.bytes > MaxVarExpandedBytes {
					return "", expandBudgetExceeded, fmt.Sprintf("exceeded maximum expanded modifier length (%d bytes)", MaxVarExpandedBytes)
				}
				return serialized, expandOK, ""
			}
		}
	}
	if hasFallback {
		return expandText(strings.TrimSpace(fallback), customProps, node, activeVars, depth, budget)
	}
	return "", expandInvalid, fmt.Sprintf("missing or invalid DOM attribute '%s' for attr() without fallback", attrName)
}

func parseAttrHeader(head string) (string, string, bool) {
	if head == "" {
		return "", "", false
	}
	i := 0
	for i < len(head) && !isASCIIWS(head[i]) && head[i] != '(' && head[i] != ')' {
		i++
	}
	if i == 0 {
		return "", "", false
	}
	attrName := head[:i]
	for j := 0; j < len(attrName); j++ {
		if !isIdentChar(attrName[j]) && attrName[j] != ':' {
			return "", "", false
		}
	}
	for i < len(head) && isASCIIWS(head[i]) {
		i++
	}
	if i == len(head) {
		return attrName, "<string>", true
	}
	rem := head[i:]
	if !hasPrefixFold(rem, "type(") || !strings.HasSuffix(rem, ")") {
		return "", "", false
	}
	tok := strings.ToLower(strings.TrimSpace(rem[5 : len(rem)-1]))
	switch tok {
	case "<string>", "<number>", "<integer>", "<length>", "<color>", "<angle>", "<url>", "<boolean>", "<ident>", "*":
		return attrName, tok, true
	default:
		return "", "", false
	}
}

func serializeAttrValue(raw, attrType string) (string, bool) {
	switch attrType {
	case "<string>":
		return quoteEscapedString(raw), true
	case "<number>":
		t := strings.TrimSpace(raw)
		if isStrictFiniteDecimal(t) {
			return t, true
		}
		return "", false
	case "<integer>":
		t := strings.TrimSpace(raw)
		if _, ok := parseSignedInt(t); ok {
			return t, true
		}
		return "", false
	case "<length>":
		t := strings.TrimSpace(raw)
		if t == "0" || t == "+0" || t == "-0" {
			return t, true
		}
		lower := strings.ToLower(t)
		for _, unit := range []string{"vmin", "vmax", "rem", "px", "pt", "dp", "sp", "em", "vw", "vh", "ch", "cm", "mm", "in", "pc", "ex", "q"} {
			if strings.HasSuffix(lower, unit) {
				if isStrictFiniteDecimal(t[:len(t)-len(unit)]) {
					return t, true
				}
				return "", false
			}
		}
		return "", false
	case "<angle>":
		t := strings.TrimSpace(raw)
		if t == "0" || t == "+0" || t == "-0" {
			return t, true
		}
		lower := strings.ToLower(t)
		for _, unit := range []string{"grad", "turn", "deg", "rad"} {
			if strings.HasSuffix(lower, unit) {
				if isStrictFiniteDecimal(t[:len(t)-len(unit)]) {
					return t, true
				}
				return "", false
			}
		}
		return "", false
	case "<color>":
		t := strings.TrimSpace(raw)
		if isValidColorToken(t) {
			return t, true
		}
		return "", false
	case "<url>":
		cand := strings.TrimSpace(raw)
		if hasPrefixFold(cand, "url(") && strings.HasSuffix(cand, ")") {
			cand = strings.TrimSpace(cand[4 : len(cand)-1])
			if len(cand) >= 2 && (cand[0] == '"' || cand[0] == '\'') && cand[0] == cand[len(cand)-1] {
				cand = cand[1 : len(cand)-1]
			}
		}
		if cand == "" || strings.ContainsAny(cand, " \t\n\r") {
			return "", false
		}
		if _, ok := SanitizeVSSURL(cand, ""); !ok {
			return "", false
		}
		return "url(" + quoteEscapedString(cand) + ")", true
	case "<boolean>":
		switch strings.ToLower(strings.TrimSpace(raw)) {
		case "true":
			return "true", true
		case "false":
			return "false", true
		default:
			return "", false
		}
	case "<ident>":
		t := strings.TrimSpace(raw)
		if isSingleIdent(t) {
			return t, true
		}
		return "", false
	case "*":
		t := strings.TrimSpace(raw)
		if t != "" && isBalancedInjectionSafe(t) {
			return t, true
		}
		return "", false
	default:
		return "", false
	}
}

func quoteEscapedString(v string) string {
	var out strings.Builder
	out.Grow(len(v) + 2)
	out.WriteByte('"')
	for i := 0; i < len(v); i++ {
		switch v[i] {
		case '\\':
			out.WriteString(`\\`)
		case '"':
			out.WriteString(`\"`)
		case '\n':
			out.WriteString(`\n`)
		case '\r':
			out.WriteString(`\r`)
		case '\t':
			out.WriteString(`\t`)
		default:
			out.WriteByte(v[i])
		}
	}
	out.WriteByte('"')
	return out.String()
}

func isValidColorToken(s string) bool {
	if s == "" || !isBalancedInjectionSafe(s) {
		return false
	}
	// Hex color (#RGB, #RGBA, #RRGGBB, #RRGGBBAA).
	if strings.HasPrefix(s, "#") {
		hexPart := s[1:]
		if len(hexPart) != 3 && len(hexPart) != 4 && len(hexPart) != 6 && len(hexPart) != 8 {
			return false
		}
		for i := 0; i < len(hexPart); i++ {
			if !isHexDigit(hexPart[i]) {
				return false
			}
		}
		return true
	}
	// ANSI 256 color index (0..255), common in Lip Gloss stylesheets.
	if allDigits(s) {
		if n, err := strconv.Atoi(s); err == nil && n >= 0 && n <= 255 {
			return true
		}
		return false
	}
	lower := strings.ToLower(s)
	for _, fn := range []string{"rgb(", "rgba(", "hsl(", "hsla(", "hwb(", "lab(", "lch(", "oklab(", "oklch(", "color(", "light-dark("} {
		if strings.HasPrefix(lower, fn) && strings.HasSuffix(lower, ")") && len(s) > len(fn)+1 {
			return true
		}
	}
	return cssNamedColors[lower]
}

var cssNamedColors = map[string]bool{
	"black": true, "silver": true, "gray": true, "grey": true, "white": true,
	"maroon": true, "red": true, "purple": true, "fuchsia": true, "green": true,
	"lime": true, "olive": true, "yellow": true, "navy": true, "blue": true,
	"teal": true, "aqua": true, "cyan": true, "magenta": true, "orange": true,
	"pink": true, "brown": true, "coral": true, "crimson": true, "gold": true,
	"indigo": true, "ivory": true, "khaki": true, "lavender": true, "mint": true,
	"orchid": true, "plum": true, "salmon": true, "sienna": true, "skyblue": true,
	"slateblue": true, "tan": true, "tomato": true, "turquoise": true, "violet": true,
	"wheat": true, "rebeccapurple": true, "transparent": true, "currentcolor": true,
}

func isStrictFiniteDecimal(s string) bool {
	if s == "" {
		return false
	}
	i := 0
	if s[i] == '+' || s[i] == '-' {
		i++
	}
	digits := 0
	for i < len(s) && s[i] >= '0' && s[i] <= '9' {
		i++
		digits++
	}
	if i < len(s) && s[i] == '.' {
		i++
		for i < len(s) && s[i] >= '0' && s[i] <= '9' {
			i++
			digits++
		}
	}
	if digits == 0 {
		return false
	}
	if i < len(s) && (s[i] == 'e' || s[i] == 'E') {
		i++
		if i < len(s) && (s[i] == '+' || s[i] == '-') {
			i++
		}
		expDigits := 0
		for i < len(s) && s[i] >= '0' && s[i] <= '9' {
			i++
			expDigits++
		}
		if expDigits == 0 {
			return false
		}
	}
	if i != len(s) {
		return false
	}
	v, err := strconv.ParseFloat(s, 64)
	return err == nil && !math.IsNaN(v) && !math.IsInf(v, 0)
}

func isSingleIdent(s string) bool {
	if s == "" {
		return false
	}
	i := 0
	if s[0] == '-' {
		if len(s) < 2 {
			return false
		}
		i = 1
	}
	if !isIdentStart(s[i]) {
		return false
	}
	for i++; i < len(s); i++ {
		if !isIdentChar(s[i]) {
			return false
		}
	}
	return true
}

func isBalancedInjectionSafe(s string) bool {
	paren, bracket, brace := 0, 0, 0
	var quote byte
	for i := 0; i < len(s); i++ {
		c := s[i]
		if quote != 0 {
			if c == '\\' && i+1 < len(s) {
				i++
				continue
			}
			if c == quote {
				quote = 0
			}
			continue
		}
		if c == '"' || c == '\'' {
			quote = c
			continue
		}
		switch c {
		case '(':
			paren++
		case ')':
			if paren == 0 {
				return false
			}
			paren--
		case '[':
			bracket++
		case ']':
			if bracket == 0 {
				return false
			}
			bracket--
		case '{':
			brace++
		case '}':
			if brace == 0 {
				return false
			}
			brace--
		case ';':
			if paren == 0 && bracket == 0 && brace == 0 {
				return false
			}
		}
	}
	return paren == 0 && bracket == 0 && brace == 0 && quote == 0
}

func isValidCustomPropName(name string) bool {
	if !strings.HasPrefix(name, "--") || len(name) < 3 {
		return false
	}
	for i := 2; i < len(name); i++ {
		if !isIdentChar(name[i]) {
			return false
		}
	}
	return true
}

func extractBalancedParenSpan(input string, openIdx int) (string, int, bool) {
	if openIdx >= len(input) || input[openIdx] != '(' {
		return "", 0, false
	}
	i := openIdx + 1
	start := i
	depth := 1
	var quote byte
	for i < len(input) && depth > 0 {
		c := input[i]
		if quote != 0 {
			if c == '\\' && i+1 < len(input) {
				i += 2
				continue
			}
			if c == quote {
				quote = 0
			}
			i++
			continue
		}
		if c == '"' || c == '\'' {
			quote = c
			i++
			continue
		}
		if c == '(' {
			depth++
		} else if c == ')' {
			depth--
			if depth == 0 {
				return input[start:i], i + 1, true
			}
		}
		i++
	}
	return "", 0, false
}

func splitFirstTopLevelComma(input string) (string, string, bool) {
	paren, bracket, brace := 0, 0, 0
	var quote byte
	for i := 0; i < len(input); i++ {
		c := input[i]
		if quote != 0 {
			if c == '\\' && i+1 < len(input) {
				i++
				continue
			}
			if c == quote {
				quote = 0
			}
			continue
		}
		if c == '"' || c == '\'' {
			quote = c
			continue
		}
		switch c {
		case '(':
			paren++
		case ')':
			if paren > 0 {
				paren--
			}
		case '[':
			bracket++
		case ']':
			if bracket > 0 {
				bracket--
			}
		case '{':
			brace++
		case '}':
			if brace > 0 {
				brace--
			}
		case ',':
			if paren == 0 && bracket == 0 && brace == 0 {
				return input[:i], input[i+1:], true
			}
		}
	}
	return input, "", false
}

// MARK: - Shared Lexical Helpers

type miniScan struct {
	src string
	pos int
}

func (m *miniScan) eof() bool { return m.pos >= len(m.src) }

func (m *miniScan) peek() byte {
	if m.pos < len(m.src) {
		return m.src[m.pos]
	}
	return 0
}

func (m *miniScan) skipWS() {
	for m.pos < len(m.src) && isASCIIWS(m.src[m.pos]) {
		m.pos++
	}
}

func (m *miniScan) remaining() string {
	if m.pos < len(m.src) {
		return m.src[m.pos:]
	}
	return ""
}

func (m *miniScan) consumeKeywordCI(kw string) bool {
	if m.pos+len(kw) > len(m.src) {
		return false
	}
	if !strings.EqualFold(m.src[m.pos:m.pos+len(kw)], kw) {
		return false
	}
	after := m.pos + len(kw)
	if after < len(m.src) && isIdentChar(m.src[after]) {
		return false
	}
	m.pos = after
	return true
}

func (m *miniScan) readQuotedString() (string, bool) {
	q := m.peek()
	if q != '"' && q != '\'' {
		return "", false
	}
	m.pos++
	var out strings.Builder
	for !m.eof() {
		c := m.src[m.pos]
		if c == '\\' && m.pos+1 < len(m.src) {
			m.pos++
			out.WriteByte(m.src[m.pos])
			m.pos++
			continue
		}
		if c == q {
			m.pos++
			return out.String(), true
		}
		out.WriteByte(c)
		m.pos++
	}
	return "", false
}

func (m *miniScan) readParenContent() (string, bool) {
	if m.peek() != '(' {
		return "", false
	}
	m.pos++
	start := m.pos
	depth := 1
	var quote byte
	for !m.eof() && depth > 0 {
		c := m.src[m.pos]
		if quote != 0 {
			if c == '\\' && m.pos+1 < len(m.src) {
				m.pos += 2
				continue
			}
			if c == quote {
				quote = 0
			}
			m.pos++
			continue
		}
		if c == '"' || c == '\'' {
			quote = c
			m.pos++
			continue
		}
		if c == '(' {
			depth++
		} else if c == ')' {
			depth--
			if depth == 0 {
				content := m.src[start:m.pos]
				m.pos++
				return content, true
			}
		}
		m.pos++
	}
	return "", false
}

func (m *miniScan) readURLFunction() (string, bool) {
	saved := m.pos
	if !m.consumeKeywordCI("url") || m.peek() != '(' {
		m.pos = saved
		return "", false
	}
	inner, ok := m.readParenContent()
	if !ok {
		m.pos = saved
		return "", false
	}
	trimmed := strings.TrimSpace(inner)
	if trimmed == "" {
		m.pos = saved
		return "", false
	}
	if trimmed[0] == '"' || trimmed[0] == '\'' {
		sub := &miniScan{src: trimmed}
		val, ok := sub.readQuotedString()
		sub.skipWS()
		if !ok || !sub.eof() {
			m.pos = saved
			return "", false
		}
		return val, true
	}
	for i := 0; i < len(trimmed); i++ {
		c := trimmed[i]
		if isASCIIWS(c) || c == '"' || c == '\'' || c == '(' || c == ')' {
			m.pos = saved
			return "", false
		}
	}
	return trimmed, true
}

func (m *miniScan) readStringOrURL() (string, bool) {
	if s, ok := m.readQuotedString(); ok {
		return s, true
	}
	return m.readURLFunction()
}

func splitTopLevel(input string, sep byte) []string {
	var out []string
	var cur strings.Builder
	paren, bracket, brace := 0, 0, 0
	var quote byte
	for i := 0; i < len(input); i++ {
		c := input[i]
		if quote != 0 {
			cur.WriteByte(c)
			if c == '\\' && i+1 < len(input) {
				i++
				cur.WriteByte(input[i])
			} else if c == quote {
				quote = 0
			}
			continue
		}
		if c == '"' || c == '\'' {
			quote = c
			cur.WriteByte(c)
			continue
		}
		switch c {
		case '(':
			paren++
		case ')':
			if paren > 0 {
				paren--
			}
		case '[':
			bracket++
		case ']':
			if bracket > 0 {
				bracket--
			}
		case '{':
			brace++
		case '}':
			if brace > 0 {
				brace--
			}
		}
		if c == sep && paren == 0 && bracket == 0 && brace == 0 {
			out = append(out, cur.String())
			cur.Reset()
		} else {
			cur.WriteByte(c)
		}
	}
	out = append(out, cur.String())
	return out
}

func isASCIIWS(c byte) bool {
	return c == ' ' || c == '\t' || c == '\n' || c == '\r' || c == '\f'
}

func isIdentStart(c byte) bool {
	return c == '_' || (c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z') || c >= 0x80
}

func isIdentChar(c byte) bool {
	return isIdentStart(c) || c == '-' || (c >= '0' && c <= '9')
}

func isHexDigit(c byte) bool {
	return (c >= '0' && c <= '9') || (c >= 'A' && c <= 'F') || (c >= 'a' && c <= 'f')
}

func allDigits(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

func parseSignedInt(raw string) (int, bool) {
	if raw == "" {
		return 0, false
	}
	digits := raw
	if raw[0] == '+' || raw[0] == '-' {
		digits = raw[1:]
	}
	if !allDigits(digits) {
		return 0, false
	}
	v, err := strconv.Atoi(raw)
	if err != nil {
		return 0, false
	}
	return v, true
}

func hasPrefixFold(s, prefix string) bool {
	return len(s) >= len(prefix) && strings.EqualFold(s[:len(prefix)], prefix)
}
