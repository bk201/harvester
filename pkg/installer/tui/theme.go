package tui

import (
	"charm.land/lipgloss/v2"
)

// The theme follows the limits of the Linux console (see the HEP): only the
// 16 ANSI colors, backgrounds from colors 0-7 only, no bold (the console
// renders bright colors as bold, and ending a bold span darkens them), no
// underline or italic (shown as colors), and only glyphs of the default
// console font.
var (
	colorTitle  = lipgloss.BrightCyan
	colorBorder = lipgloss.Cyan
	colorDim    = lipgloss.BrightBlack
	colorError  = lipgloss.BrightRed
	colorOK     = lipgloss.BrightGreen
	colorWarn   = lipgloss.BrightYellow
	colorSelBg  = lipgloss.Blue
	colorSelFg  = lipgloss.BrightWhite

	styleTitle    = lipgloss.NewStyle().Foreground(colorTitle)
	styleLabel    = lipgloss.NewStyle().Width(labelWidth)
	styleFocus    = lipgloss.NewStyle().Width(labelWidth).Foreground(colorTitle)
	styleSelected = lipgloss.NewStyle().Background(colorSelBg).Foreground(colorSelFg)
	styleDim      = lipgloss.NewStyle().Foreground(colorDim)
	styleError    = lipgloss.NewStyle().Foreground(colorError)
	styleOK       = lipgloss.NewStyle().Foreground(colorOK)
	styleWarn     = lipgloss.NewStyle().Foreground(colorWarn)
	styleKey      = lipgloss.NewStyle().Foreground(colorWarn)
	styleFrame    = lipgloss.NewStyle().Border(lipgloss.NormalBorder()).BorderForeground(colorBorder).Padding(0, 1)

	// themeStyles are checked by the theme test.
	themeStyles = []lipgloss.Style{
		styleTitle, styleLabel, styleFocus, styleSelected, styleDim, styleError, styleOK, styleWarn, styleKey, styleFrame,
	}
)

const labelWidth = 22

// clearScreen resets the attributes and clears the screen. The Linux
// console has no alternate screen, so the last frame stays visible after
// the program exits otherwise.
const clearScreen = "\x1b[m\x1b[H\x1b[2J"
