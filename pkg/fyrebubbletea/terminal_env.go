package fyrebubbletea

import (
	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/colorprofile"

	"github.com/fyre-project/fyre-bubbletea/pkg/fyrebridge"
)

// ApplyTerminalMessage updates profile from Bubble Tea v2 live terminal query
// messages (`tea.BackgroundColorMsg` for OSC-11 dark/light detection,
// `tea.ColorProfileMsg`, and `tea.KeyboardEnhancementsMsg`). Returns the updated
// profile and whether any field changed.
func ApplyTerminalMessage(profile fyrebridge.ClientProfile, msg tea.Msg) (fyrebridge.ClientProfile, bool) {
	next := profile
	switch m := msg.(type) {
	case tea.BackgroundColorMsg:
		if m.IsDark() {
			next.ColorScheme = fyrebridge.ColorSchemeDark
		} else {
			next.ColorScheme = fyrebridge.ColorSchemeLight
		}
	case tea.ColorProfileMsg:
		switch m.Profile {
		case colorprofile.TrueColor:
			next.ColorDepth = fyrebridge.ColorDepthTrueColor
		case colorprofile.ANSI256:
			next.ColorDepth = fyrebridge.ColorDepth256
		case colorprofile.ANSI:
			next.ColorDepth = fyrebridge.ColorDepth16
		case colorprofile.Ascii, colorprofile.NoTTY:
			next.ColorDepth = fyrebridge.ColorDepthMono
		}
	case tea.KeyboardEnhancementsMsg:
		next.KeyboardEnhancements = m.Flags
	default:
		return profile, false
	}
	return next, next != profile
}
