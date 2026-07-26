package tui

import (
	"strings"

	"github.com/charmbracelet/lipgloss"
)

// Rose Pine color palette.
var (
	ColorBase     = lipgloss.Color("#191724")
	ColorSurface  = lipgloss.Color("#1f1d2e")
	ColorOverlay  = lipgloss.Color("#6e6a86")
	ColorText     = lipgloss.Color("#e0def4")
	ColorSubtext  = lipgloss.Color("#908caa")
	ColorLavender = lipgloss.Color("#c4a7e7")
	ColorGreen    = lipgloss.Color("#9ccfd8")
	ColorPeach    = lipgloss.Color("#f6c177")
	ColorRed      = lipgloss.Color("#eb6f92")
	ColorBlue     = lipgloss.Color("#31748f")
	ColorMauve    = lipgloss.Color("#ebbcba")
	ColorYellow   = lipgloss.Color("#f1ca93")
	ColorTeal     = lipgloss.Color("#9ccfd8")
)

// dnaLogoLines contains the high-fidelity Braille ASCII art for the DNA double-helix logo.
var dnaLogoLines = []string{
	"              ⣠⣾⠟⠶⣄",
	"            ⣴⡿⠁   ⠈⢿⣦",
	"           ⢹⣿─────────⣿⡏",
	"            ⠻⣷⣄   ⣠⣾⠟",
	"              ⠙⢯⡿⠋",
	"              ⡠⠾⢿⣄",
	"            ⣠⣾⠟  ⠙⣷⣄",
	"           ⢹⣿─────────⣿⡏",
	"            ⠻⣿⣄   ⣠⣾⠟",
	"              ⠉⠛⠛⠉",
}

// gradientColors defines the top-to-bottom gradient for the logo.
var gradientColors = []lipgloss.Color{
	ColorLavender, // band 1
	ColorTeal,     // band 2
	ColorPeach,    // band 3
	ColorRed,      // band 4
	ColorBlue,     // band 5
}

// RenderDnaLogo returns the ASCII DNA logo with a top-to-bottom gradient.
func RenderDnaLogo() string {
	total := len(dnaLogoLines)
	if total == 0 {
		return ""
	}

	bands := len(gradientColors)
	var b strings.Builder

	for i, line := range dnaLogoLines {
		bandIdx := (i * bands) / total
		if bandIdx >= bands {
			bandIdx = bands - 1
		}
		style := lipgloss.NewStyle().Foreground(gradientColors[bandIdx])
		b.WriteString(style.Render(line))
		if i < total-1 {
			b.WriteByte('\n')
		}
	}

	return b.String()
}

// Pre-built reusable styles.
var (
	TitleStyle = lipgloss.NewStyle().
			Foreground(ColorLavender).
			Bold(true)

	HeadingStyle = lipgloss.NewStyle().
			Foreground(ColorMauve).
			Bold(true)

	HelpStyle = lipgloss.NewStyle().
			Foreground(ColorSubtext)

	SubtextStyle = lipgloss.NewStyle().
			Foreground(ColorSubtext)

	SelectedStyle = lipgloss.NewStyle().
			Foreground(ColorLavender).
			Bold(true)

	UnselectedStyle = lipgloss.NewStyle().
			Foreground(ColorText)

	SuccessStyle = lipgloss.NewStyle().
			Foreground(ColorGreen)

	ErrorStyle = lipgloss.NewStyle().
			Foreground(ColorRed)

	WarningStyle = lipgloss.NewStyle().
			Foreground(ColorYellow)

	FrameStyle = lipgloss.NewStyle().
			Border(lipgloss.DoubleBorder()).
			BorderForeground(ColorLavender).
			Padding(1, 2)

	PanelStyle = lipgloss.NewStyle().
			Border(lipgloss.NormalBorder()).
			BorderForeground(ColorOverlay).
			Padding(0, 1)
)
