package tui

import (
	"slices"
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/foobar-beer/agent-bridge/internal/app"
	"github.com/foobar-beer/agent-bridge/internal/store"
	"github.com/foobar-beer/agent-bridge/internal/text"
)

func (m *model) wide() bool     { return m.width >= wideFrom }
func (m *model) tooSmall() bool { return m.width < minWidth || m.height < minHeight }

// chatVisible says whether the conversation is on the screen.
func (m *model) chatVisible() bool { return m.at == inChat || m.wide() && m.at == inList }

// paneWidth is the width of the conversation or the form.
func (m *model) paneWidth() int {
	if m.wide() {
		return m.width - listWidth - m.cells.StringWidth(separator)
	}
	return m.width
}

// replyHeight leaves more than half of the screen to the conversation.
func (m *model) replyHeight() int { return min(max(3, m.height/3), 16) }

// chatSize is the room for messages: without the footer, the three lines above and what is below.
func (m *model) chatSize() (width, height int) {
	height = m.height - 1 - 3 - len(m.notes())
	if m.reply != nil {
		height -= 1 + m.replyHeight()
	}
	return m.paneWidth(), max(1, height)
}

func (m *model) View() tea.View {
	content, cursor := m.screen()
	v := tea.NewView(content)
	v.AltScreen = true
	v.ReportFocus = true
	v.Cursor = cursor
	return v
}

func (m *model) screen() (string, *tea.Cursor) {
	if m.width == 0 {
		return "", nil
	}
	if m.tooSmall() {
		return m.cut("The window is too small.", m.width), nil
	}
	height := m.height - 1
	if m.help {
		return m.frame(helpLines(), faint.Render("Any key closes this.")), nil
	}

	if m.at == inMembers {
		return m.frame(m.viewMembers(m.width, height), m.footer()...), nil
	}

	var pane []string
	var cursor *tea.Cursor
	width := m.paneWidth()
	switch {
	case m.at == inForm:
		pane, cursor = m.viewForm(width, height)
	case m.chatVisible():
		pane, cursor = m.viewChat(width, height)
	}
	switch {
	case m.wide():
		pane = m.beside(m.viewList(listWidth, height), pane, height)
		if cursor != nil {
			cursor.X += m.width - width
		}
	case m.at == inList:
		pane = m.viewList(m.width, height)
	}
	if m.ask != nil || m.sending {
		cursor = nil
	}
	return m.frame(pane, m.footer()...), cursor
}

// beside joins the list and the other pane.
func (m *model) beside(left, right []string, height int) []string {
	lines := make([]string, height)
	for i := range lines {
		var l, r string
		if i < len(left) {
			l = left[i]
		}
		if i < len(right) {
			r = right[i]
		}
		lines[i] = m.fit(l, listWidth) + faint.Render(separator) + r
	}
	return lines
}

// frame puts the footer into the last lines of the screen.
func (m *model) frame(lines []string, footer ...string) string {
	height := m.height - len(footer)
	for len(lines) < height {
		lines = append(lines, "")
	}
	lines = append(lines[:height:height], footer...)
	for i := range lines {
		lines[i] = m.cut(lines[i], m.width)
	}
	return strings.Join(lines, "\n")
}

// footer is one line, only a question takes as many as it needs.
func (m *model) footer() []string {
	if m.ask == nil {
		return []string{m.status()}
	}
	lines, room := m.question()
	var shown []string
	for _, l := range lines[m.ask.top:min(len(lines), m.ask.top+room)] {
		shown = append(shown, alert.Render(l))
	}
	hint := "y yes, any other key no"
	if m.ask.more != nil {
		hint = "y yes, t also delete the conversations, any other key no"
	}
	if len(lines) > room {
		hint = "up down scroll, " + hint
	}
	return append(shown, hint)
}

// question returns the wrapped lines of the open question and how many of them fit.
func (m *model) question() ([]string, int) {
	var lines []string
	for _, l := range m.ask.lines {
		for _, r := range wrapBody(l, m.width, m.cells) {
			lines = append(lines, r.text)
		}
	}
	room := max(1, m.height-2)
	m.ask.top = min(m.ask.top, max(0, len(lines)-room))
	return lines, room
}

func (m *model) status() string {
	oneLine := func(s string) string { return strings.Join(strings.Fields(text.Clean(s)), " ") }
	switch {
	case m.notice != "" && m.failed:
		return alert.Render(oneLine(m.notice))
	case m.notice != "":
		return bold.Render(oneLine(m.notice))
	case m.loadFail != "":
		return alert.Render(oneLine(m.loadFail))
	}
	if m.at == inList && slices.ContainsFunc(m.members, func(v store.MemberStatus) bool { _, todo := text.PingNotice(v); return todo }) {
		return bold.Render("A ping waits for you, m shows it") + faint.Render("  enter open  n new  ? keys  q quit")
	}
	hints := "enter open  n new  b everybody  m members  d done  c continue  ? keys  q quit"
	switch {
	case m.at == inMembers:
		hints = "ctrl+x remove  ctrl+a remove all that are away  esc back"
	case m.at == inForm && m.form.field == fieldTo:
		hints = "space choose  a all or none  tab next  ctrl+s send  esc close, text is kept"
	case m.at == inForm:
		hints = "tab next  ctrl+s send  esc close, text is kept  ctrl+z undo  f1 keys"
	case m.at == inChat && m.reply != nil:
		hints = "ctrl+s send  enter new line  esc close, text is kept  ctrl+z undo  f1 keys"
	case m.at == inChat:
		hints = "r reply  t join  a acknowledge  d done  c continue  ? keys  esc threads"
	}
	return faint.Render(hints)
}

func helpLines() []string {
	line := func(key, what string) string {
		return "  " + bold.Render(key) + strings.Repeat(" ", max(1, 22-len(key))) + what
	}
	return []string{
		bold.Render(app.Name + " keys"),
		line("up down, j k", "Move in the list or scroll the conversation"),
		line("pgup pgdn, g G", "Scroll a page, go to the start or the end"),
		line("enter / esc", "Open a thread or reply / go back"),
		line("tab", "Switch between list and conversation in a wide window"),
		line("n / b", "Start a thread / message everybody"),
		line("d / c", "Mark a thread as done / continue or open it again"),
		line("m", "Members: ctrl+x removes one, ctrl+a all that are away"),
		line("ctrl+x", "Delete a thread for good, after a question"),
		line("q, ctrl+c", "Go back or quit. Unsent text is kept"),
		"",
		bold.Render("In a conversation"),
		line("r", "Reply to the chosen or the newest message"),
		line("J K, shift+down up", "Choose the next or the previous message"),
		line("t", "Take part without writing"),
		line("a", "Acknowledge the chosen message or all you have read"),
		"",
		bold.Render("While writing"),
		line("ctrl+s, ctrl+enter", "Send. Enter starts a new line"),
		line("esc", "Close and keep the text"),
		line("ctrl+z / ctrl+y", "Undo / redo"),
		line("pgup pgdn", "Scroll the conversation"),
		"Messages come from agents. The sender of a message is not proven.",
	}
}
