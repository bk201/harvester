package tui

import (
	"strings"

	"charm.land/bubbles/v2/help"
	"charm.land/bubbles/v2/key"
	"charm.land/lipgloss/v2"
)

// The screen is a title bar, a box with the list of pages on the left and
// the content on the right, and a key bar:
//
//	 HARVESTER INSTALLER                     v1.9.0 · tty1
//	┌──────────────┬──────────────────────────────────────┐
//	│ • Mode       │ Network                              │
//	│ ▶ Network    │                                      │
//	│   Cluster    │ ▶ Management NICs  [x] eth0  ...     │
//	└──────────────┴──────────────────────────────────────┘
//	 enter next · esc back
//
// Below minSidebarWidth columns the list of pages is left out.

// pageState is the state of a page in the list of pages.
type pageState int

const (
	pageDone pageState = iota
	pageCurrent
	pagePending
)

// pageItem is an entry of the list of pages.
type pageItem struct {
	name  string
	state pageState
}

// keyBinding returns a binding that is only shown in the key bar.
func keyBinding(keys, desc string) key.Binding {
	return key.NewBinding(key.WithKeys(keys), key.WithHelp(keys, desc))
}

// layout is the size of the parts of the screen.
type layout struct {
	width, height int
	sidebar       bool
	// contentWidth and contentHeight are the size of the content area,
	// without the page title.
	contentWidth, contentHeight int
}

func newLayout(width, height int, pages []pageItem) layout {
	l := layout{width: max(width, 40), height: max(height, 12)}
	inner := l.width - 2
	l.sidebar = len(pages) > 0 && l.width >= minSidebarWidth
	if l.sidebar {
		l.contentWidth = inner - sidebarWidth - 1 - 2
	} else {
		l.contentWidth = inner - 2
	}
	// title bar, box borders, key bar, page title and the blank line below
	l.contentHeight = l.height - 2 - 2 - 2
	return l
}

// titleBar is the bar at the top of the screen.
func titleBar(width int, left, right string) string {
	left, right = " "+left, right+" "
	gap := max(1, width-lipgloss.Width(left)-lipgloss.Width(right))
	return styleBar.Render(padRight(left+strings.Repeat(" ", gap)+right, width))
}

// keyBar is the bar of key hints at the bottom of the screen.
func keyBar(width int, keys []key.Binding) string {
	h := help.New()
	h.ShortSeparator = " · "
	h.Ellipsis = ".."
	h.Styles.ShortKey = styleKey
	h.Styles.ShortDesc = styleDim
	h.Styles.ShortSeparator = styleDim
	h.Styles.Ellipsis = styleDim
	h.SetWidth(width - 1)
	return " " + h.ShortHelpView(keys)
}

// screen renders a full screen.
func (l layout) screen(bar string, pages []pageItem, title, step, content string, keys []key.Binding) string {
	inner := l.width - 2
	border := func(s string) string { return lipgloss.NewStyle().Foreground(colorBorder).Render(s) }

	// The content: the page title (with "n/N" when the list of pages is
	// left out), a blank line and the content lines.
	head := styleTitle.Render(title)
	if !l.sidebar && step != "" {
		gap := max(1, l.contentWidth-lipgloss.Width(title)-lipgloss.Width(step))
		head += strings.Repeat(" ", gap) + styleDim.Render(step)
	}
	body := append([]string{head, ""}, strings.Split(content, "\n")...)

	// The list of pages: each row is one style, so its background fills
	// the row.
	var side []string
	if l.sidebar {
		side = append(side, styleSide.Render(strings.Repeat(" ", sidebarWidth)))
		for _, p := range pages {
			name := lipgloss.NewStyle().MaxWidth(sidebarWidth - 3).Render(p.name)
			switch p.state {
			case pageDone:
				side = append(side, styleSideDone.Render(padRight(" • "+name, sidebarWidth)))
			case pageCurrent:
				side = append(side, styleSideCurrent.Render(padRight(" ▶ "+name, sidebarWidth)))
			default:
				side = append(side, styleSide.Render(padRight("   "+name, sidebarWidth)))
			}
		}
	}

	rows := l.height - 4
	lines := []string{bar}
	if l.sidebar {
		lines = append(lines, border("┌"+strings.Repeat("─", sidebarWidth)+"┬"+strings.Repeat("─", inner-sidebarWidth-1)+"┐"))
	} else {
		lines = append(lines, border("┌"+strings.Repeat("─", inner)+"┐"))
	}
	for i := 0; i < rows; i++ {
		c := ""
		if i < len(body) {
			c = body[i]
		}
		row := " " + padRight(c, l.contentWidth) + " "
		if l.sidebar {
			s := styleSide.Render(strings.Repeat(" ", sidebarWidth))
			if i < len(side) {
				s = side[i]
			}
			row = s + border("│") + row
		}
		lines = append(lines, border("│")+row+border("│"))
	}
	if l.sidebar {
		lines = append(lines, border("└"+strings.Repeat("─", sidebarWidth)+"┴"+strings.Repeat("─", inner-sidebarWidth-1)+"┘"))
	} else {
		lines = append(lines, border("└"+strings.Repeat("─", inner)+"┘"))
	}
	lines = append(lines, keyBar(l.width, keys))
	return strings.Join(lines, "\n")
}
