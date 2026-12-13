package fyrebubbletea

import (
	"fmt"
	"math"
	"strconv"
	"strings"

	"dev.fyre.bubbletea/pkg/fyrebridge"
)

// SafeAttributes provides centralized NaN/Inf/negative/range/URL sanitization
// over a SubtreeNode's attributes, recording structured `FYRE-ATTR-001`
// diagnostics whenever an invalid attribute value is sanitized or rejected.
type SafeAttributes struct {
	node   *fyrebridge.SubtreeNode
	record func(fyrebridge.Diagnostic)
}

// NewSafeAttributes creates a SafeAttributes accessor that records `FYRE-ATTR-001`
// diagnostics into ctx (when non-nil).
func NewSafeAttributes(node *fyrebridge.SubtreeNode, ctx *RenderContext) SafeAttributes {
	var rec func(fyrebridge.Diagnostic)
	if ctx != nil {
		rec = func(d fyrebridge.Diagnostic) {
			ctx.Diagnostics = append(ctx.Diagnostics, d)
		}
	}
	return SafeAttributes{node: node, record: rec}
}

// NewSafeAttributesWithSink creates a SafeAttributes accessor writing to a custom recorder.
func NewSafeAttributesWithSink(node *fyrebridge.SubtreeNode, record func(fyrebridge.Diagnostic)) SafeAttributes {
	return SafeAttributes{node: node, record: record}
}

func (s SafeAttributes) emit(attrName, raw, reason string) {
	if s.record == nil {
		return
	}
	var nid fyrebridge.NodeID
	tag := ""
	if s.node != nil {
		nid = s.node.ID
		tag = s.node.Tag
	}
	s.record(fyrebridge.Diagnostic{
		Severity: fyrebridge.DiagnosticWarning,
		Code:     fyrebridge.DiagAttrSanitized,
		Message:  fmt.Sprintf("<%s> attribute %s=%q sanitized: %s", tag, attrName, raw, reason),
		NodeID:   nid,
	})
}

// Float parses attribute name as a finite float64 clamped to [minVal, maxVal].
// Rejects NaN, +/-Inf, unparseable numbers, and out-of-range values with `FYRE-ATTR-001`.
func (s SafeAttributes) Float(name string, defaultVal, minVal, maxVal float64) float64 {
	if s.node == nil {
		return defaultVal
	}
	raw, ok := s.node.Attr(name)
	if !ok {
		return defaultVal
	}
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return defaultVal
	}
	v, err := strconv.ParseFloat(trimmed, 64)
	if err != nil || math.IsNaN(v) || math.IsInf(v, 0) {
		s.emit(name, raw, "non-finite or invalid float")
		return defaultVal
	}
	if !math.IsNaN(minVal) && v < minVal {
		s.emit(name, raw, fmt.Sprintf("clamped to minimum %g", minVal))
		return minVal
	}
	if !math.IsNaN(maxVal) && v > maxVal {
		s.emit(name, raw, fmt.Sprintf("clamped to maximum %g", maxVal))
		return maxVal
	}
	return v
}

// NonNegativeFloat parses attribute name as a finite float64 >= 0.
func (s SafeAttributes) NonNegativeFloat(name string, defaultVal float64) float64 {
	return s.Float(name, defaultVal, 0, math.NaN())
}

// Int parses attribute name as an integer clamped to [minVal, maxVal].
// Rejects NaN, Inf, non-integers, and out-of-range values with `FYRE-ATTR-001`.
func (s SafeAttributes) Int(name string, defaultVal, minVal, maxVal int) int {
	if s.node == nil {
		return defaultVal
	}
	raw, ok := s.node.Attr(name)
	if !ok {
		return defaultVal
	}
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return defaultVal
	}
	v, err := strconv.Atoi(trimmed)
	if err != nil {
		// Check float-formatted integers or reject NaN/Inf cleanly.
		fv, ferr := strconv.ParseFloat(trimmed, 64)
		if ferr != nil || math.IsNaN(fv) || math.IsInf(fv, 0) {
			s.emit(name, raw, "invalid integer")
			return defaultVal
		}
		v = int(math.Round(fv))
	}
	if v < minVal {
		s.emit(name, raw, fmt.Sprintf("clamped to minimum %d", minVal))
		return minVal
	}
	if v > maxVal {
		s.emit(name, raw, fmt.Sprintf("clamped to maximum %d", maxVal))
		return maxVal
	}
	return v
}

// URL validates and resolves a URL attribute against baseURL, blocking dangerous
// schemes (`javascript:`, `vbscript:`, remote `file:`) and emitting `FYRE-ATTR-001`.
// When allowData is true, `data:` URLs are permitted (e.g. inline `<AsyncImage>`).
func (s SafeAttributes) URL(name, baseURL string, allowData bool) (string, bool) {
	if s.node == nil {
		return "", false
	}
	raw, ok := s.node.Attr(name)
	if !ok {
		return "", false
	}
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", false
	}
	lower := strings.ToLower(trimmed)
	if allowData && strings.HasPrefix(lower, "data:") {
		if strings.HasPrefix(lower, "data:image/") {
			return trimmed, true
		}
		s.emit(name, raw, "unsupported data: media type")
		return "", false
	}
	// Allow local relative route paths like `/docs` or `#section` directly.
	if strings.HasPrefix(trimmed, "/") || strings.HasPrefix(trimmed, "#") {
		if strings.HasPrefix(trimmed, "//") {
			s.emit(name, raw, "protocol-relative URL disallowed")
			return "", false
		}
		return trimmed, true
	}
	if strings.HasPrefix(lower, "javascript:") || strings.HasPrefix(lower, "vbscript:") || strings.HasPrefix(lower, "file:") {
		s.emit(name, raw, "unsafe URL scheme rejected")
		return "", false
	}
	resolved, safe := fyrebridge.SanitizeVSSURL(trimmed, baseURL)
	if !safe {
		s.emit(name, raw, "URL rejected by scheme sanitizer")
		return "", false
	}
	return resolved, true
}
