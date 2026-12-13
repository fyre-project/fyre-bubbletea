package fyrebridge

import (
	"os"
	"runtime"
	"strconv"
	"strings"
)

// TerminalTarget classifies the terminal host environment for VML 2.0 RFC 9110
// `Accept: text/bubbletea+vml; target=...` negotiation and VSS `@media (target: ...)`.
type TerminalTarget string

const (
	TargetDesktop TerminalTarget = "desktop"
	TargetNarrow  TerminalTarget = "narrow"
	TargetTmux    TerminalTarget = "tmux"
	TargetSSH     TerminalTarget = "ssh"
	TargetDumb    TerminalTarget = "dumb"
)

// ParseTerminalTarget parses a case-insensitive terminal target token.
func ParseTerminalTarget(raw string) (TerminalTarget, bool) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case string(TargetDesktop):
		return TargetDesktop, true
	case string(TargetNarrow):
		return TargetNarrow, true
	case string(TargetTmux):
		return TargetTmux, true
	case string(TargetSSH):
		return TargetSSH, true
	case string(TargetDumb):
		return TargetDumb, true
	default:
		return "", false
	}
}

// ColorDepth describes the color palette capability of the terminal.
type ColorDepth string

const (
	ColorDepthTrueColor ColorDepth = "truecolor"
	ColorDepth256       ColorDepth = "256"
	ColorDepth16        ColorDepth = "16"
	ColorDepthMono      ColorDepth = "mono"
)

// ParseColorDepth parses a case-insensitive color depth token.
func ParseColorDepth(raw string) (ColorDepth, bool) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case string(ColorDepthTrueColor), "24bit", "true-color":
		return ColorDepthTrueColor, true
	case string(ColorDepth256), "ansi256":
		return ColorDepth256, true
	case string(ColorDepth16), "ansi", "ansi16":
		return ColorDepth16, true
	case string(ColorDepthMono), "ascii", "none", "1":
		return ColorDepthMono, true
	default:
		return "", false
	}
}

// Rank returns a monotonic capability rank (mono=0 < 16=1 < 256=2 < truecolor=3).
func (d ColorDepth) Rank() int {
	switch d {
	case ColorDepthTrueColor:
		return 3
	case ColorDepth256:
		return 2
	case ColorDepth16:
		return 1
	default:
		return 0
	}
}

// ColorScheme indicates whether the terminal background is dark or light.
type ColorScheme string

const (
	ColorSchemeDark  ColorScheme = "dark"
	ColorSchemeLight ColorScheme = "light"
)

// ParseColorScheme parses a case-insensitive color scheme token.
func ParseColorScheme(raw string) (ColorScheme, bool) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case string(ColorSchemeDark):
		return ColorSchemeDark, true
	case string(ColorSchemeLight):
		return ColorSchemeLight, true
	default:
		return "", false
	}
}

// ClientProfile captures the live terminal capabilities and environment
// negotiated via RFC 9110 `Accept: text/bubbletea+vml; ...` and queried by
// VSS `@media (...)` rules.
type ClientProfile struct {
	Dialect       string
	Target        TerminalTarget
	ColorDepth    ColorDepth
	ColorScheme   ColorScheme
	Cols          int
	Rows          int
	Unicode       bool
	Mouse         bool
	Locale        string
	OS            string
	Term          string
	ReducedMotion bool
}

// DefaultClientProfile returns a sensible default Bubble Tea desktop terminal profile.
func DefaultClientProfile() ClientProfile {
	return ClientProfile{
		Dialect:       Dialect,
		Target:        TargetDesktop,
		ColorDepth:    ColorDepthTrueColor,
		ColorScheme:   ColorSchemeDark,
		Cols:          80,
		Rows:          24,
		Unicode:       true,
		Mouse:         true,
		Locale:        "en-US",
		OS:            runtime.GOOS,
		Term:          "xterm-256color",
		ReducedMotion: false,
	}
}

// DetectClientProfile builds a ClientProfile from standard POSIX/terminal
// environment variables (`TERM`, `COLORTERM`, `TMUX`, `SSH_*`, `NO_COLOR`, `LANG`).
func DetectClientProfile() ClientProfile {
	p := DefaultClientProfile()

	term := strings.TrimSpace(os.Getenv("TERM"))
	if term != "" {
		p.Term = term
	}
	lowerTerm := strings.ToLower(p.Term)
	colorTerm := strings.ToLower(strings.TrimSpace(os.Getenv("COLORTERM")))

	switch {
	case lowerTerm == "dumb":
		p.Target = TargetDumb
		p.ColorDepth = ColorDepthMono
		p.Unicode = false
		p.Mouse = false
	case os.Getenv("TMUX") != "":
		p.Target = TargetTmux
	case os.Getenv("SSH_CONNECTION") != "" || os.Getenv("SSH_TTY") != "":
		p.Target = TargetSSH
	default:
		p.Target = TargetDesktop
	}

	if p.Target != TargetDumb {
		switch {
		case os.Getenv("NO_COLOR") != "":
			p.ColorDepth = ColorDepthMono
		case colorTerm == "truecolor" || colorTerm == "24bit":
			p.ColorDepth = ColorDepthTrueColor
		case strings.Contains(lowerTerm, "256color"):
			p.ColorDepth = ColorDepth256
		case strings.Contains(lowerTerm, "color") || strings.Contains(lowerTerm, "xterm") || strings.Contains(lowerTerm, "vt100"):
			p.ColorDepth = ColorDepth16
		default:
			p.ColorDepth = ColorDepth256
		}
	}

	if cols, err := strconv.Atoi(strings.TrimSpace(os.Getenv("COLUMNS"))); err == nil && cols > 0 {
		p.Cols = cols
	}
	if rows, err := strconv.Atoi(strings.TrimSpace(os.Getenv("LINES"))); err == nil && rows > 0 {
		p.Rows = rows
	}
	if p.Target == TargetDesktop && p.Cols > 0 && p.Cols < 60 {
		p.Target = TargetNarrow
	}

	rawLang := os.Getenv("LC_ALL")
	if rawLang == "" {
		rawLang = os.Getenv("LANG")
	}
	if rawLang != "" {
		p.Locale = normalizeLocaleEnv(rawLang)
		upper := strings.ToUpper(rawLang)
		if !strings.Contains(upper, "UTF-8") && !strings.Contains(upper, "UTF8") && (upper == "C" || upper == "POSIX") {
			p.Unicode = false
		}
	}

	if rm := strings.ToLower(strings.TrimSpace(os.Getenv("REDUCED_MOTION"))); rm == "1" || rm == "true" {
		p.ReducedMotion = true
	}

	return p
}

// AcceptHeader formats p as an RFC 9110 `Accept` header value for `text/bubbletea+vml`.
func (p ClientProfile) AcceptHeader() string {
	target := p.Target
	if target == "" {
		target = TargetDesktop
	}
	depth := p.ColorDepth
	if depth == "" {
		depth = ColorDepthTrueColor
	}
	scheme := p.ColorScheme
	if scheme == "" {
		scheme = ColorSchemeDark
	}
	cols := p.Cols
	if cols <= 0 {
		cols = 80
	}
	rows := p.Rows
	if rows <= 0 {
		rows = 24
	}
	locale := strings.TrimSpace(p.Locale)
	if locale == "" {
		locale = "en-US"
	}
	osName := strings.TrimSpace(p.OS)
	if osName == "" {
		osName = runtime.GOOS
	}

	parts := []string{
		VMLMediaType,
		"target=" + formatRFC9110TokenOrQuoted(string(target)),
		"color-depth=" + formatRFC9110TokenOrQuoted(string(depth)),
		"color-scheme=" + formatRFC9110TokenOrQuoted(string(scheme)),
		"cols=" + strconv.Itoa(cols),
		"rows=" + strconv.Itoa(rows),
		"unicode=" + strconv.FormatBool(p.Unicode),
		"mouse=" + strconv.FormatBool(p.Mouse),
		"locale=" + formatRFC9110TokenOrQuoted(locale),
		"os=" + formatRFC9110TokenOrQuoted(osName),
	}
	if term := strings.TrimSpace(p.Term); term != "" {
		parts = append(parts, "term="+formatRFC9110TokenOrQuoted(term))
	}
	parts = append(parts, "reduced-motion="+strconv.FormatBool(p.ReducedMotion))
	return strings.Join(parts, "; ")
}

// ParseAcceptHeader parses an RFC 9110 `Accept` header carrying either
// `text/bubbletea+vml` or legacy `application/bubbletea+vml`.
func ParseAcceptHeader(header string) (ClientProfile, bool) {
	ranges := splitOutsideQuotes(header, ',')
	for _, r := range ranges {
		segments := splitOutsideQuotes(r, ';')
		if len(segments) == 0 {
			continue
		}
		mediaType := strings.ToLower(strings.TrimSpace(segments[0]))
		if mediaType != VMLMediaType && mediaType != LegacyVMLMediaType {
			continue
		}

		params := make(map[string]string, len(segments)-1)
		for _, seg := range segments[1:] {
			seg = strings.TrimSpace(seg)
			eq := strings.IndexByte(seg, '=')
			if eq <= 0 {
				continue
			}
			key := strings.ToLower(strings.TrimSpace(seg[:eq]))
			val := unquoteRFC9110(strings.TrimSpace(seg[eq+1:]))
			params[key] = val
		}

		p := DefaultClientProfile()
		p.Dialect = Dialect

		if v, ok := params["target"]; ok {
			if t, valid := ParseTerminalTarget(v); valid {
				p.Target = t
			}
		}
		if v, ok := params["color-depth"]; ok {
			if d, valid := ParseColorDepth(v); valid {
				p.ColorDepth = d
			}
		}
		if v, ok := params["color-scheme"]; ok {
			if s, valid := ParseColorScheme(v); valid {
				p.ColorScheme = s
			}
		}
		if v, ok := params["cols"]; ok {
			if n, err := strconv.Atoi(strings.TrimSpace(v)); err == nil && n > 0 {
				p.Cols = n
			}
		}
		if v, ok := params["rows"]; ok {
			if n, err := strconv.Atoi(strings.TrimSpace(v)); err == nil && n > 0 {
				p.Rows = n
			}
		}
		if v, ok := params["unicode"]; ok {
			if b, valid := parseStrictBoolParam(v); valid {
				p.Unicode = b
			}
		}
		if v, ok := params["mouse"]; ok {
			if b, valid := parseStrictBoolParam(v); valid {
				p.Mouse = b
			}
		}
		if v, ok := params["locale"]; ok && strings.TrimSpace(v) != "" {
			p.Locale = strings.TrimSpace(v)
		}
		if v, ok := params["os"]; ok && strings.TrimSpace(v) != "" {
			p.OS = strings.TrimSpace(v)
		}
		if v, ok := params["term"]; ok && strings.TrimSpace(v) != "" {
			p.Term = strings.TrimSpace(v)
		}
		if v, ok := params["reduced-motion"]; ok {
			if b, valid := parseStrictBoolParam(v); valid {
				p.ReducedMotion = b
			}
		}
		return p, true
	}
	return ClientProfile{}, false
}

func parseStrictBoolParam(raw string) (bool, bool) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "true", "1", "yes":
		return true, true
	case "false", "0", "no":
		return false, true
	default:
		return false, false
	}
}

func normalizeLocaleEnv(raw string) string {
	// e.g. "en_US.UTF-8" -> "en-US"
	base := raw
	if idx := strings.IndexAny(base, ".@"); idx >= 0 {
		base = base[:idx]
	}
	base = strings.TrimSpace(base)
	if base == "" || strings.EqualFold(base, "C") || strings.EqualFold(base, "POSIX") {
		return "en-US"
	}
	return strings.ReplaceAll(base, "_", "-")
}

func isRFC9110Token(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		ok := (c >= 'a' && c <= 'z') ||
			(c >= 'A' && c <= 'Z') ||
			(c >= '0' && c <= '9') ||
			strings.IndexByte("!#$%&'*+-.^_`|~", c) >= 0
		if !ok {
			return false
		}
	}
	return true
}

func formatRFC9110TokenOrQuoted(raw string) string {
	var clean strings.Builder
	clean.Grow(len(raw))
	for i := 0; i < len(raw); i++ {
		c := raw[i]
		if c >= 0x20 && c != 0x7F {
			clean.WriteByte(c)
		}
	}
	cleaned := clean.String()
	if isRFC9110Token(cleaned) {
		return cleaned
	}
	var quoted strings.Builder
	quoted.Grow(len(cleaned) + 2)
	quoted.WriteByte('"')
	for i := 0; i < len(cleaned); i++ {
		c := cleaned[i]
		if c == '"' || c == '\\' {
			quoted.WriteByte('\\')
		}
		quoted.WriteByte(c)
	}
	quoted.WriteByte('"')
	return quoted.String()
}

func unquoteRFC9110(raw string) string {
	if len(raw) >= 2 && raw[0] == '"' && raw[len(raw)-1] == '"' {
		inner := raw[1 : len(raw)-1]
		var out strings.Builder
		out.Grow(len(inner))
		for i := 0; i < len(inner); i++ {
			if inner[i] == '\\' && i+1 < len(inner) {
				i++
				out.WriteByte(inner[i])
			} else {
				out.WriteByte(inner[i])
			}
		}
		return out.String()
	}
	return raw
}

func splitOutsideQuotes(input string, sep byte) []string {
	var out []string
	var cur strings.Builder
	inQuotes := false
	escaped := false

	for i := 0; i < len(input); i++ {
		c := input[i]
		if escaped {
			cur.WriteByte(c)
			escaped = false
			continue
		}
		if inQuotes && c == '\\' {
			cur.WriteByte(c)
			escaped = true
			continue
		}
		if c == '"' {
			inQuotes = !inQuotes
			cur.WriteByte(c)
			continue
		}
		if !inQuotes && c == sep {
			out = append(out, cur.String())
			cur.Reset()
			continue
		}
		cur.WriteByte(c)
	}
	out = append(out, cur.String())
	return out
}
