package fyrebridge

import (
	"strings"
	"testing"
)

func TestClientProfileAcceptHeaderAndRoundTrip(t *testing.T) {
	p := ClientProfile{
		Dialect:       Dialect,
		Target:        TargetTmux,
		ColorDepth:    ColorDepth256,
		ColorScheme:   ColorSchemeLight,
		Cols:          132,
		Rows:          42,
		Unicode:       true,
		Mouse:         false,
		Locale:        "ja-JP",
		OS:            "linux",
		Term:          "tmux-256color",
		ReducedMotion: true,
	}

	header := p.AcceptHeader()
	wantPrefix := "text/bubbletea+vml; target=tmux; color-depth=256; color-scheme=light; cols=132; rows=42; unicode=true; mouse=false; locale=ja-JP; os=linux"
	if !strings.HasPrefix(header, wantPrefix) {
		t.Fatalf("AcceptHeader() = %q, want prefix %q", header, wantPrefix)
	}

	parsed, ok := ParseAcceptHeader(header)
	if !ok {
		t.Fatalf("ParseAcceptHeader(%q) returned ok=false", header)
	}
	if parsed != p {
		t.Fatalf("round-trip mismatch:\n got: %+v\nwant: %+v", parsed, p)
	}
}

func TestParseAcceptHeaderLegacyAndQuotedParams(t *testing.T) {
	header := `text/html; q=0.5, application/bubbletea+vml; target=ssh; color-depth=16; color-scheme=dark; cols=90; rows=30; unicode=false; mouse=true; locale="en US"; os="darwin/arm64"; term="xterm \"custom\""; reduced-motion=true; q=1.0`
	parsed, ok := ParseAcceptHeader(header)
	if !ok {
		t.Fatalf("expected legacy application/bubbletea+vml to be accepted")
	}
	if parsed.Dialect != Dialect {
		t.Errorf("Dialect = %q, want %q", parsed.Dialect, Dialect)
	}
	if parsed.Target != TargetSSH || parsed.ColorDepth != ColorDepth16 || parsed.ColorScheme != ColorSchemeDark {
		t.Errorf("unexpected target/depth/scheme: %+v", parsed)
	}
	if parsed.Cols != 90 || parsed.Rows != 30 || parsed.Unicode || !parsed.Mouse || !parsed.ReducedMotion {
		t.Errorf("unexpected numeric/bool fields: %+v", parsed)
	}
	if parsed.Locale != "en US" || parsed.OS != "darwin/arm64" || parsed.Term != `xterm "custom"` {
		t.Errorf("quoted unescaping mismatch: locale=%q os=%q term=%q", parsed.Locale, parsed.OS, parsed.Term)
	}

	// Re-emitting quoted values must round-trip cleanly as RFC 9110 quoted-strings.
	reHeader := parsed.AcceptHeader()
	reparsed, ok := ParseAcceptHeader(reHeader)
	if !ok || reparsed != parsed {
		t.Fatalf("quoted re-roundtrip mismatch:\nheader: %s\ngot:  %+v\nwant: %+v", reHeader, reparsed, parsed)
	}
}

func TestParseAcceptHeaderRejectsForeignDialects(t *testing.T) {
	for _, hdr := range []string{
		"text/swiftui+vml; target=ios",
		"text/jetpack+vml; target=android",
		"application/json",
		"",
	} {
		if _, ok := ParseAcceptHeader(hdr); ok {
			t.Errorf("ParseAcceptHeader(%q) unexpectedly succeeded", hdr)
		}
	}
}

func TestDetectClientProfileEnvironment(t *testing.T) {
	t.Setenv("TERM", "dumb")
	t.Setenv("TMUX", "")
	t.Setenv("SSH_CONNECTION", "")
	t.Setenv("SSH_TTY", "")
	t.Setenv("COLORTERM", "")
	t.Setenv("NO_COLOR", "")
	t.Setenv("LANG", "C")
	t.Setenv("LC_ALL", "")
	t.Setenv("COLUMNS", "80")
	t.Setenv("LINES", "24")
	t.Setenv("REDUCED_MOTION", "1")

	dumb := DetectClientProfile()
	if dumb.Target != TargetDumb || dumb.ColorDepth != ColorDepthMono || dumb.Unicode || dumb.Mouse || !dumb.ReducedMotion {
		t.Fatalf("unexpected dumb terminal detection: %+v", dumb)
	}

	t.Setenv("TERM", "xterm-256color")
	t.Setenv("COLORTERM", "truecolor")
	t.Setenv("LANG", "en_US.UTF-8")
	t.Setenv("COLUMNS", "48")
	t.Setenv("REDUCED_MOTION", "0")

	narrow := DetectClientProfile()
	if narrow.Target != TargetNarrow || narrow.ColorDepth != ColorDepthTrueColor || !narrow.Unicode || narrow.Cols != 48 {
		t.Fatalf("unexpected narrow truecolor detection: %+v", narrow)
	}

	if !(ColorDepthMono.Rank() < ColorDepth16.Rank() && ColorDepth16.Rank() < ColorDepth256.Rank() && ColorDepth256.Rank() < ColorDepthTrueColor.Rank()) {
		t.Fatalf("ColorDepth.Rank() is not strictly monotonic")
	}
}
