package tui

import (
	"strings"

	"charm.land/lipgloss/v2"
)

type style = lipgloss.Style

// Only the 16 colours of the terminal's own palette are used and never white, black or a background.
// So the app looks right on dark and light themes. A colour never carries a meaning alone.
var (
	plain   = lipgloss.NewStyle()
	bold    = lipgloss.NewStyle().Bold(true)
	faint   = lipgloss.NewStyle().Faint(true)
	reverse = lipgloss.NewStyle().Reverse(true)
	alert   = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Red)
	fresh   = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Green)
	sender  = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Magenta)
	code    = lipgloss.NewStyle().Foreground(lipgloss.Cyan)
)

// cut shortens s to a width.
func (m *model) cut(s string, width int) string { return m.cells.Truncate(s, max(0, width), "…") }

// fit makes s exactly as wide as asked.
func (m *model) fit(s string, width int) string {
	s = m.cut(s, width)
	return s + strings.Repeat(" ", max(0, width-m.cells.StringWidth(s)))
}

// sides puts one text to the left and one to the right. The left one gives way.
func (m *model) sides(left, right string, width int) string {
	if right == "" {
		return m.fit(left, width)
	}
	right = m.cut(right, width)
	room := width - m.cells.StringWidth(right) - 1
	if room < 1 {
		return m.fit(right, width)
	}
	return m.fit(left, room) + " " + right
}
