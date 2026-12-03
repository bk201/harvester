package tui

import (
	"time"

	"charm.land/bubbles/v2/spinner"
	"charm.land/bubbles/v2/textinput"
	"charm.land/lipgloss/v2"
)

// The theme follows the limits of the Linux console (see the HEP): only the
// 16 ANSI colors, backgrounds from colors 0-7 only, no bold (the console
// renders bright colors as bold, and ending a bold span darkens them), no
// underline or italic (shown as colors), and only glyphs of the default
// console font.
var (
	colorAccent  = lipgloss.Green
	colorHeading = lipgloss.BrightGreen
	colorBright  = lipgloss.BrightWhite
	colorBorder  = lipgloss.BrightBlack
	// colorDim is secondary text: labels, details, help and key
	// descriptions. Bright black is hard to read on the console, so it is
	// normal white; values are bright white.
	colorDim   = lipgloss.White
	colorError = lipgloss.BrightRed
	colorOK    = lipgloss.BrightGreen
	colorWarn  = lipgloss.BrightYellow
	colorSelBg = colorAccent
	colorSelFg = lipgloss.BrightWhite

	// styleBar is the title bar.
	styleBar = lipgloss.NewStyle().Background(colorAccent).Foreground(colorBright)
	// styleTitle is the title of a page.
	styleTitle = lipgloss.NewStyle().Foreground(colorBright)
	// styleHeading is a heading within a page.
	styleHeading  = lipgloss.NewStyle().Foreground(colorHeading)
	styleLabel    = lipgloss.NewStyle().Width(labelWidth)
	styleFocus    = lipgloss.NewStyle().Width(labelWidth).Foreground(colorBright)
	styleBright   = lipgloss.NewStyle().Foreground(colorBright)
	styleSelected = lipgloss.NewStyle().Background(colorSelBg).Foreground(colorSelFg)
	styleDim      = lipgloss.NewStyle().Foreground(colorDim)
	styleError    = lipgloss.NewStyle().Foreground(colorError)
	styleOK       = lipgloss.NewStyle().Foreground(colorOK)
	styleWarn     = lipgloss.NewStyle().Foreground(colorWarn)
	styleKey      = lipgloss.NewStyle().Foreground(colorBright)
	styleBox      = lipgloss.NewStyle().Border(lipgloss.NormalBorder()).BorderForeground(colorBorder)
	styleLogo     = lipgloss.NewStyle().Foreground(colorAccent)
	// styleRule is a line, such as the rule after a section heading.
	styleRule = lipgloss.NewStyle().Foreground(colorBorder)
	// styleChip is the chosen option of a field without the focus.
	styleChip = lipgloss.NewStyle().Background(lipgloss.White).Foreground(lipgloss.Black)
	// The list of pages is on the content's black, set off by the box
	// border; the current page is a bar in the accent color, like the
	// title bar.
	styleSide        = lipgloss.NewStyle().Foreground(lipgloss.White)
	styleSideDone    = lipgloss.NewStyle().Foreground(colorAccent)
	styleSideCurrent = lipgloss.NewStyle().Background(colorAccent).Foreground(colorBright)

	// themeStyles are checked by the theme test.
	themeStyles = []lipgloss.Style{
		styleBar, styleTitle, styleHeading, styleLabel, styleFocus, styleBright, styleSelected, styleDim,
		styleError, styleOK, styleWarn, styleKey, styleBox, styleLogo, styleRule, styleChip,
		styleSide, styleSideDone, styleSideCurrent,
	}
)

const (
	// labelWidth is the width of the label column of a form.
	labelWidth = 18
	// sidebarWidth is the width of the list of pages.
	sidebarWidth = 14
	// minSidebarWidth is the narrowest screen with the list of pages.
	minSidebarWidth = 72
)

// pulse is a spinner drawn with console glyphs.
var pulse = spinner.Spinner{Frames: []string{"░", "▒", "▓", "█", "▓", "▒"}, FPS: time.Second / 8}

// inputStyles are the styles of text fields.
func inputStyles() textinput.Styles {
	s := textinput.DefaultDarkStyles()
	s.Focused = textinput.StyleState{Text: styleBright, Placeholder: styleDim, Prompt: styleBright}
	s.Blurred = textinput.StyleState{Text: lipgloss.NewStyle(), Placeholder: styleDim, Prompt: lipgloss.NewStyle()}
	return s
}

// clearScreen resets the attributes and clears the screen. The Linux
// console has no alternate screen, so the last frame stays visible after
// the program exits otherwise.
const clearScreen = "\x1b[m\x1b[H\x1b[2J"
