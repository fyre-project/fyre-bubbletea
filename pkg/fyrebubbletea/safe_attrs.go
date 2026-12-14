package fyrebubbletea

import (
	"fmt"
	"math"
	"net/url"
	"path"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/fyre-project/fyre-bubbletea/pkg/fyrebridge"
)

// URLContext classifies the security policy applied by SanitizeURL (client-spec v1.2.0).
type URLContext string

const (
	URLContextNavigation URLContext = "navigation"
	URLContextLink       URLContext = "link"
	URLContextShare      URLContext = "share"
	URLContextImage      URLContext = "image"
	URLContextFont       URLContext = "font"
	URLContextDeepLink   URLContext = "deep_link"
)

// SanitizeURL validates rawURL against the client-spec v1.2.0 allow/deny matrix
// for ctx, rejecting control characters, percent-encoded CRLF/NUL, protocol-relative
// URLs, path traversal (`..`, `%2e%2e`, `\`), malformed leading-colon schemes,
// dangerous schemes (`javascript:`, `vbscript:`, `file:`, `intent:`, `content:`),
// `data:text/html` / `data:image/svg+xml`, and `userinfo` in deep links.
func SanitizeURL(rawURL, baseURL string, ctx URLContext) (string, bool) {
	if rawURL == "" {
		return "", false
	}
	// Reject ANY raw ASCII control byte (< 0x20 or 0x7F) anywhere in the raw input
	// (including \r, \n, \0, \t) BEFORE trimming whitespace.
	for i := 0; i < len(rawURL); i++ {
		c := rawURL[i]
		if c < 0x20 || c == 0x7f {
			return "", false
		}
	}
	trimmed := strings.TrimSpace(rawURL)
	if trimmed == "" {
		return "", false
	}
	// Reject leading colon malformed schemes like `:javascript:alert(1)`.
	if strings.HasPrefix(trimmed, ":") {
		return "", false
	}
	// Reject protocol-relative bypasses (`//evil.example/phish`).
	if strings.HasPrefix(trimmed, "//") {
		return "", false
	}
	lower := strings.ToLower(trimmed)
	// Reject percent-encoded NUL, CR, LF, and backslash everywhere.
	if strings.Contains(lower, "%00") ||
		strings.Contains(lower, "%0d") ||
		strings.Contains(lower, "%0a") ||
		strings.Contains(lower, "%5c") ||
		strings.Contains(trimmed, "\\") {
		return "", false
	}
	// Reject dot-dot traversal in raw or percent-encoded forms.
	if hasPathTraversal(trimmed) {
		return "", false
	}

	// Relative paths (`/route`, `#anchor`):
	if strings.HasPrefix(trimmed, "/") || strings.HasPrefix(trimmed, "#") {
		switch ctx {
		case URLContextNavigation, URLContextLink, URLContextImage, URLContextFont:
			return trimmed, true
		default:
			// Denied in `share` and `deep_link`.
			return "", false
		}
	}

	u, err := url.Parse(trimmed)
	if err != nil {
		return "", false
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme == "" {
		return "", false
	}
	// Verify parsed path (including unescaped segments) has no traversal.
	if hasPathTraversal(u.Path) || hasPathTraversal(u.RawPath) || hasPathTraversal(u.Opaque) {
		return "", false
	}
	if ctx == URLContextDeepLink && u.User != nil {
		return "", false
	}

	switch scheme {
	case "http", "https":
		if u.Hostname() == "" {
			return "", false
		}
		return trimmed, true

	case "fyre":
		if ctx == URLContextNavigation || ctx == URLContextDeepLink {
			return trimmed, true
		}
		return "", false

	case "mailto", "tel":
		if ctx == URLContextLink {
			return trimmed, true
		}
		return "", false

	case "data":
		switch ctx {
		case URLContextImage:
			// Explicitly allow raster image data URLs only; deny SVG and HTML.
			if strings.HasPrefix(lower, "data:image/png") ||
				strings.HasPrefix(lower, "data:image/jpeg") ||
				strings.HasPrefix(lower, "data:image/jpg") ||
				strings.HasPrefix(lower, "data:image/gif") ||
				strings.HasPrefix(lower, "data:image/webp") {
				return trimmed, true
			}
			return "", false
		case URLContextFont:
			if strings.HasPrefix(lower, "data:font/ttf") ||
				strings.HasPrefix(lower, "data:font/otf") ||
				strings.HasPrefix(lower, "data:font/woff") ||
				strings.HasPrefix(lower, "data:font/woff2") ||
				strings.HasPrefix(lower, "data:font/collection") ||
				strings.HasPrefix(lower, "data:application/font-woff") ||
				strings.HasPrefix(lower, "data:application/font-woff2") ||
				strings.HasPrefix(lower, "data:application/x-font-ttf") ||
				strings.HasPrefix(lower, "data:application/x-font-otf") {
				return trimmed, true
			}
			return "", false
		default:
			return "", false
		}

	default:
		// Blocks javascript:, vbscript:, file:, intent:, content:, and all unknown schemes.
		return "", false
	}
}

func hasPathTraversal(raw string) bool {
	if raw == "" {
		return false
	}
	lower := strings.ToLower(raw)
	if strings.Contains(lower, "%2e%2e") ||
		strings.Contains(lower, "%2e.") ||
		strings.Contains(lower, ".%2e") {
		return true
	}
	// Strip query/fragment when inspecting path segments.
	p := raw
	if q := strings.IndexAny(p, "?#"); q >= 0 {
		p = p[:q]
	}
	for _, seg := range strings.Split(p, "/") {
		if seg == ".." {
			return true
		}
		if unesc, err := url.PathUnescape(seg); err == nil && unesc == ".." {
			return true
		}
	}
	return false
}

// ValidateFontExtension verifies that ext is strictly one of the canonical
// allowed font extensions (`ttf`, `otf`, `woff2`, `ttc`) with zero path
// traversal, null bytes, or compound suffixes.
func ValidateFontExtension(ext string) bool {
	if ext == "" {
		return false
	}
	for i := 0; i < len(ext); i++ {
		c := ext[i]
		if c < 0x20 || c == 0x7f || c == '/' || c == '\\' || c == '.' {
			return false
		}
	}
	switch strings.ToLower(ext) {
	case "ttf", "otf", "woff2", "ttc":
		return true
	default:
		return false
	}
}

// FontExtensionFromURL extracts and validates the file extension from a font URL.
func FontExtensionFromURL(rawURL string) (string, bool) {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil {
		return "", false
	}
	base := path.Base(u.Path)
	dot := strings.LastIndexByte(base, '.')
	if dot <= 0 || dot+1 >= len(base) {
		return "", false
	}
	ext := base[dot+1:]
	if !ValidateFontExtension(ext) {
		return "", false
	}
	return strings.ToLower(ext), true
}

// SanitizeTerminalText strips C0/C1 control characters and ANSI CSI/OSC escape
// sequences (`\x1b[...`, `\x1b]...`, `\x9b...`, `\x9d...`, BEL `\x07`, NUL, DEL)
// from untrusted VML text, links, window titles, and notifications so malicious
// server text cannot inject terminal commands, overwrite clipboard, or spoof titles.
// When singleLine is true, `\r`, `\n`, and `\t` are also replaced with spaces.
func SanitizeTerminalText(s string, singleLine bool) string {
	if s == "" {
		return ""
	}
	// Fast path: check if string contains any byte needing sanitization.
	needsClean := false
	for i := 0; i < len(s); i++ {
		b := s[i]
		if b < 0x20 || b == 0x7f || b >= 0x80 {
			needsClean = true
			break
		}
	}
	if !needsClean {
		return s
	}

	var sb strings.Builder
	sb.Grow(len(s))
	i := 0
	for i < len(s) {
		b := s[i]
		// ESC (0x1B) sequences: CSI `\x1b[`, OSC `\x1b]`, DCS/APC/PM/SOS, or 2-byte ESC.
		if b == 0x1b {
			if i+1 < len(s) {
				next := s[i+1]
				switch next {
				case '[': // CSI: ESC [ <param/interm> <final 0x40..0x7E>
					i += 2
					for i < len(s) {
						c := s[i]
						i++
						if c >= 0x40 && c <= 0x7e {
							break
						}
					}
					continue
				case ']', 'P', 'X', '^', '_': // OSC / DCS / SOS / PM / APC terminated by BEL or ST (ESC \)
					i += 2
					for i < len(s) {
						if s[i] == 0x07 {
							i++
							break
						}
						if s[i] == 0x1b && i+1 < len(s) && s[i+1] == '\\' {
							i += 2
							break
						}
						if s[i] == 0xc2 && i+1 < len(s) && s[i+1] == 0x9c { // UTF-8 C1 ST U+009C
							i += 2
							break
						}
						i++
					}
					continue
				default:
					i += 2
					continue
				}
			}
			i++
			continue
		}

		if b < 0x20 || b == 0x7f {
			if !singleLine && (b == '\n' || b == '\t') {
				sb.WriteByte(b)
			} else if singleLine && (b == '\n' || b == '\r' || b == '\t') {
				sb.WriteByte(' ')
			}
			i++
			continue
		}

		if b < 0x80 {
			sb.WriteByte(b)
			i++
			continue
		}

		r, sz := utf8.DecodeRuneInString(s[i:])
		if r == utf8.RuneError && sz == 1 {
			// Handle raw single-byte 8-bit C1 controls (0x80..0x9F) such as raw 0x9B CSI / 0x9D OSC.
			rawByte := s[i]
			i++
			switch rawByte {
			case 0x9b: // 8-bit C1 CSI
				for i < len(s) {
					c := s[i]
					i++
					if c >= 0x40 && c <= 0x7e {
						break
					}
				}
			case 0x9d, 0x90, 0x98, 0x9e, 0x9f: // 8-bit C1 OSC/DCS/SOS/PM/APC
				for i < len(s) {
					if s[i] == 0x07 || s[i] == 0x9c {
						i++
						break
					}
					if s[i] == 0x1b && i+1 < len(s) && s[i+1] == '\\' {
						i += 2
						break
					}
					if s[i] == 0xc2 && i+1 < len(s) && s[i+1] == 0x9c {
						i += 2
						break
					}
					i++
				}
			}
			continue
		}
		// UTF-8 C1 control characters U+0080..U+009F (including CSI U+009B, ST U+009C, OSC U+009D).
		if r >= 0x80 && r <= 0x9f {
			i += sz
			switch r {
			case 0x9b: // C1 CSI
				for i < len(s) {
					c := s[i]
					i++
					if c >= 0x40 && c <= 0x7e {
						break
					}
				}
			case 0x9d, 0x90, 0x98, 0x9e, 0x9f: // C1 OSC/DCS/SOS/PM/APC
				for i < len(s) {
					if s[i] == 0x07 || s[i] == 0x9c {
						i++
						break
					}
					if s[i] == 0x1b && i+1 < len(s) && s[i+1] == '\\' {
						i += 2
						break
					}
					rr, rsz := utf8.DecodeRuneInString(s[i:])
					i += rsz
					if rr == 0x9c {
						break
					}
				}
			}
			continue
		}

		sb.WriteString(s[i : i+sz])
		i += sz
	}
	return sb.String()
}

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
		fv, ferr := strconv.ParseFloat(trimmed, 64)
		if ferr != nil || math.IsNaN(fv) || math.IsInf(fv, 0) {
			s.emit(name, raw, "invalid integer")
			return defaultVal
		}
		if fv > float64(maxVal) {
			s.emit(name, raw, fmt.Sprintf("clamped to maximum %d", maxVal))
			return maxVal
		}
		if fv < float64(minVal) {
			s.emit(name, raw, fmt.Sprintf("clamped to minimum %d", minVal))
			return minVal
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
// schemes (`javascript:`, `vbscript:`, `file:`, `intent:`, `content:`, `data:image/svg+xml`)
// and emitting `FYRE-ATTR-001`.
// When allowData is true, raster `data:image/*` URLs are permitted (e.g. `<AsyncImage>`).
func (s SafeAttributes) URL(name, baseURL string, allowData bool) (string, bool) {
	ctx := URLContextLink
	if allowData {
		ctx = URLContextImage
	}
	return s.URLForContext(name, baseURL, ctx)
}

// URLForContext validates a URL attribute using an explicit client-spec v1.2.0 URLContext.
func (s SafeAttributes) URLForContext(name, baseURL string, ctx URLContext) (string, bool) {
	if s.node == nil {
		return "", false
	}
	raw, ok := s.node.Attr(name)
	if !ok {
		return "", false
	}
	if raw == "" {
		return "", false
	}
	resolved, safe := SanitizeURL(raw, baseURL, ctx)
	if !safe {
		s.emit(name, raw, fmt.Sprintf("URL rejected for %s context", ctx))
		return "", false
	}
	return resolved, true
}
