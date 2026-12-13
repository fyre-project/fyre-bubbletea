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
	Dialect              string
	Target               TerminalTarget
	ColorDepth           ColorDepth
	ColorScheme          ColorScheme
	Cols                 int
	Rows                 int
	Unicode              bool
	Mouse                bool
	Locale               string
	OS                   string
	Term                 string
	ReducedMotion        bool
	HighContrast         bool
	KeyboardEnhancements int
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

	if hc := strings.ToLower(strings.TrimSpace(os.Getenv("HIGH_CONTRAST"))); hc == "1" || hc == "true" {
		p.HighContrast = true
	}

	// Detect dark/light color scheme fallback from COLORFGBG (e.g. "0;15" -> light, "15;0" -> dark).
	if scheme, ok := detectColorSchemeFromCOLORFGBG(os.Getenv("COLORFGBG")); ok {
		p.ColorScheme = scheme
	}

	return p
}

func detectColorSchemeFromCOLORFGBG(raw string) (ColorScheme, bool) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", false
	}
	parts := strings.Split(trimmed, ";")
	bgStr := strings.TrimSpace(parts[len(parts)-1])
	bg, err := strconv.Atoi(bgStr)
	if err != nil || bg < 0 {
		return "", false
	}
	// ANSI color 7 (light gray/white) and 9..15 (bright colors, especially 15 white)
	// indicate a light terminal background; 0..6 and 8 indicate dark.
	if bg == 7 || (bg >= 9 && bg <= 15) {
		return ColorSchemeLight, true
	}
	return ColorSchemeDark, true
}

// AcceptHeader formats p as an RFC 9110 `Accept` header value for `text/bubbletea+vml`
// via the shared Zig `crane-mock` engine (`crane_accept_format`).
func (p ClientProfile) AcceptHeader() string {
	hdr, ok := craneAcceptFormat(clientProfileToWire(p))
	if !ok {
		return VMLMediaType
	}
	return hdr
}

// ParseAcceptHeader parses an RFC 9110 `Accept` header carrying either
// `text/bubbletea+vml` or legacy `application/bubbletea+vml` via the shared
// Zig `crane-mock` engine (`crane_accept_parse_detailed`).
func ParseAcceptHeader(header string) (ClientProfile, bool) {
	wp, _, ok := craneAcceptParseDetailed(header, Dialect)
	if !ok {
		return ClientProfile{}, false
	}
	return clientProfileFromWire(wp), true
}

func clientProfileToWire(p ClientProfile) wireClientProfile {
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

	params := make([]wireKV, 0, 11)
	params = append(params,
		wireKV{Key: "target", Value: stripHeaderCtl(string(target))},
		wireKV{Key: "color-depth", Value: stripHeaderCtl(string(depth))},
		wireKV{Key: "color-scheme", Value: stripHeaderCtl(string(scheme))},
		wireKV{Key: "cols", Value: strconv.Itoa(cols)},
		wireKV{Key: "rows", Value: strconv.Itoa(rows)},
		wireKV{Key: "unicode", Value: strconv.FormatBool(p.Unicode)},
		wireKV{Key: "mouse", Value: strconv.FormatBool(p.Mouse)},
		wireKV{Key: "locale", Value: stripHeaderCtl(locale)},
		wireKV{Key: "os", Value: stripHeaderCtl(osName)},
	)
	if term := strings.TrimSpace(p.Term); term != "" {
		params = append(params, wireKV{Key: "term", Value: stripHeaderCtl(term)})
	}
	params = append(params, wireKV{Key: "reduced-motion", Value: strconv.FormatBool(p.ReducedMotion)})
	if p.HighContrast {
		params = append(params, wireKV{Key: "high-contrast", Value: "true"})
	}
	if p.KeyboardEnhancements > 0 {
		params = append(params, wireKV{Key: "kbd-enhancements", Value: strconv.Itoa(p.KeyboardEnhancements)})
	}

	return wireClientProfile{
		Dialect:   Dialect,
		MediaType: VMLMediaType,
		Params:    params,
	}
}

func clientProfileFromWire(wp wireClientProfile) ClientProfile {
	p := DefaultClientProfile()
	p.Dialect = Dialect

	for _, kv := range wp.Params {
		v := kv.Value
		switch strings.ToLower(kv.Key) {
		case "target":
			if t, valid := ParseTerminalTarget(v); valid {
				p.Target = t
			}
		case "color-depth":
			if d, valid := ParseColorDepth(v); valid {
				p.ColorDepth = d
			}
		case "color-scheme":
			if s, valid := ParseColorScheme(v); valid {
				p.ColorScheme = s
			}
		case "cols":
			if n, err := strconv.Atoi(strings.TrimSpace(v)); err == nil && n > 0 {
				p.Cols = n
			}
		case "rows":
			if n, err := strconv.Atoi(strings.TrimSpace(v)); err == nil && n > 0 {
				p.Rows = n
			}
		case "unicode":
			if b, valid := parseStrictBoolParam(v); valid {
				p.Unicode = b
			}
		case "mouse":
			if b, valid := parseStrictBoolParam(v); valid {
				p.Mouse = b
			}
		case "locale":
			if trimmed := strings.TrimSpace(v); trimmed != "" {
				p.Locale = trimmed
			}
		case "os":
			if trimmed := strings.TrimSpace(v); trimmed != "" {
				p.OS = trimmed
			}
		case "term":
			if trimmed := strings.TrimSpace(v); trimmed != "" {
				p.Term = trimmed
			}
		case "reduced-motion":
			if b, valid := parseStrictBoolParam(v); valid {
				p.ReducedMotion = b
			}
		case "high-contrast":
			if b, valid := parseStrictBoolParam(v); valid {
				p.HighContrast = b
			}
		case "kbd-enhancements":
			if n, err := strconv.Atoi(strings.TrimSpace(v)); err == nil && n >= 0 {
				p.KeyboardEnhancements = n
			}
		}
	}
	return p
}

func stripHeaderCtl(raw string) string {
	hasCtl := false
	for i := 0; i < len(raw); i++ {
		if raw[i] < 0x20 || raw[i] == 0x7F {
			hasCtl = true
			break
		}
	}
	if !hasCtl {
		return raw
	}
	var b strings.Builder
	b.Grow(len(raw))
	for i := 0; i < len(raw); i++ {
		if raw[i] >= 0x20 && raw[i] != 0x7F {
			b.WriteByte(raw[i])
		}
	}
	return b.String()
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
