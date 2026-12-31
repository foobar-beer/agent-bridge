package tui

import (
	"fmt"
	"strings"

	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"

	"github.com/foobar-beer/agent-bridge/internal/app"
	"github.com/foobar-beer/agent-bridge/internal/guide"
	"github.com/foobar-beer/agent-bridge/internal/store"
	"github.com/foobar-beer/agent-bridge/internal/text"
)

// helpWidth is the longest line of a page. A longer one is hard to read in a wide window.
const helpWidth = 100

// help is the state of the help. Its list ends with the keys of the app.
type help struct {
	at   int // the line under the cursor of the list
	open bool
	top  int
	// agent goes into the texts in place of NAME. asking is the field that takes it.
	agent  string
	asking *textinput.Model
}

func (m *model) topics() []guide.Topic { return guide.Topics(m.guide.agent, m.me.Name, m.opt.Home) }

func (m *model) helpKey(msg tea.KeyPressMsg) tea.Cmd {
	h, key := &m.guide, msg.String()
	if h.asking != nil {
		return m.nameKey(msg)
	}
	topics := m.topics()
	switch key {
	case "esc", "left", "h", "q", "ctrl+c":
		if h.open {
			h.open = false
		} else {
			m.help = false
		}
		return nil
	case "?", "f1":
		h.at, h.open, h.top = len(topics), true, 0
		return nil
	case "n":
		field := textinput.New()
		field.Prompt = ""
		field.SetVirtualCursor(false)
		field.SetStyles(textinput.Styles{})
		field.SetValue(h.agent)
		field.Focus()
		h.asking = &field
		return nil
	}
	_, page := m.helpPage()
	by, ok := map[string]int{"up": -1, "k": -1, "down": 1, "j": 1, "home": -1 << 20, "g": -1 << 20, "end": 1 << 20, "G": 1 << 20,
		"pgup": -page, "ctrl+b": -page, "ctrl+u": -page / 2, "pgdown": page, "ctrl+f": page, "space": page, "ctrl+d": page / 2}[key]
	switch {
	case !h.open && ok:
		h.at = min(max(0, h.at+by), len(topics))
	case !h.open && (key == "enter" || key == "right" || key == "l"):
		h.open, h.top = true, 0
	case ok:
		h.top += by // helpPage keeps it on the page
	case h.open && h.at < len(topics) && len(key) == 1 && key >= "1" && key <= "9":
		return m.copyText(topics[h.at], int(key[0]-'0'))
	}
	return nil
}

func (m *model) nameKey(msg tea.KeyPressMsg) tea.Cmd {
	h := &m.guide
	switch msg.String() {
	case "esc", "ctrl+c":
		h.asking = nil
	case "enter":
		name := strings.TrimSpace(h.asking.Value())
		if name != "" {
			if err := store.CheckName(name); err != nil {
				m.warn("%v", err)
				return nil
			}
		}
		h.agent, h.asking = name, nil
	default:
		return m.nameEdit(msg)
	}
	return nil
}

func (m *model) nameEdit(msg tea.Msg) tea.Cmd {
	field, cmd := m.guide.asking.Update(msg)
	m.guide.asking = &field
	return cmd
}

// copyText puts a text into the clipboard. The terminal does that when it understands OSC 52, also from
// another machine. Copy is for the places where it does not. No terminal answers, so the notice says what
// to do when it did not work.
func (m *model) copyText(t guide.Topic, number int) tea.Cmd {
	copies := t.Copies()
	if number > len(copies) {
		return nil
	}
	body := copies[number-1].Text
	command := fmt.Sprintf("%s guide %s --text %d", app.Name, t.ID, number)
	if m.guide.agent != "" {
		command += " --name " + m.guide.agent
	}
	m.say("Copied. Not there?\n%s", command)
	return tea.Batch(tea.SetClipboard(body), func() tea.Msg {
		if m.opt.Copy == nil {
			return nil
		}
		if err := m.opt.Copy(m.ctx, body); err != nil {
			return copyFailedMsg{err}
		}
		return nil
	})
}

type copyFailedMsg struct{ err error }

// helpPage returns the lines of the open page and how many of them fit.
func (m *model) helpPage() ([]string, int) {
	h, topics := &m.guide, m.topics()
	var lines []string
	if h.at < len(topics) {
		for _, l := range topics[h.at].Lines(min(m.width, helpWidth), m.cells) {
			switch {
			case l.Heading:
				lines = append(lines, bold.Render(l.Text))
			case l.Copy:
				lines = append(lines, bold.Render(l.Label)+code.Render(l.Text))
			default:
				lines = append(lines, l.Text)
			}
		}
	} else {
		lines = helpLines()
	}
	room := max(1, m.height-2-len(m.helpStatus()))
	h.top = min(max(0, h.top), max(0, len(lines)-room))
	return lines, room
}

func (m *model) viewHelp() (string, *tea.Cursor) {
	h, topics := &m.guide, m.topics()
	var cursor *tea.Cursor
	name := faint.Render("n fills in the name")
	switch {
	case h.asking != nil:
		const label = "Name: "
		h.asking.SetWidth(max(1, min(m.width/2, 34)-len(label)-1))
		name = m.fit(label+h.asking.View(), min(m.width/2, 34))
		if cursor = h.asking.Cursor(); cursor != nil {
			cursor.X += m.width - min(m.width/2, 34) + len(label)
			cursor.Y = 0
		}
	case h.agent != "":
		name = faint.Render("Name: ") + h.agent
	}
	if !h.open {
		return m.frame(append([]string{m.sides(bold.Render("Help"), name, m.width)}, m.helpList(topics)...), m.helpStatus()...), cursor
	}
	title := app.Name + " keys"
	if h.at < len(topics) {
		title = topics[h.at].Title
	}
	lines, room := m.helpPage()
	more := ""
	if n := len(lines) - h.top - room; n > 0 {
		more = fmt.Sprintf("%d more lines below", n)
	}
	page := []string{m.sides(bold.Render(title), name, m.width), m.rule(more, m.width)}
	return m.frame(append(page, lines[h.top:min(len(lines), h.top+room)]...), m.helpStatus()...), cursor
}

func (m *model) helpList(topics []guide.Topic) []string {
	var lines []string
	group, at := "", 0
	add := func(i int, of, title string) {
		if of != group {
			if group != "" {
				lines = append(lines, "")
			}
			group = of
			lines = append(lines, faint.Render(of))
		}
		line := "  " + title
		if i == m.guide.at {
			line, at = reverse.Render(m.fit("▌ "+title, min(m.width, 44))), len(lines)
		}
		lines = append(lines, line)
	}
	for i, t := range topics {
		add(i, t.Group, t.Title)
	}
	add(len(topics), "THIS APP", "Keys")
	room := max(1, m.height-2)
	top := min(max(0, at-room/2), max(0, len(lines)-room))
	return lines[top:min(len(lines), top+room)]
}

// helpStatus is one line. Only a notice that is longer takes more, because it can hold a command that has
// to stay complete.
func (m *model) helpStatus() []string {
	h := &m.guide
	switch {
	case m.notice != "" && m.cells.StringWidth(strings.ReplaceAll(m.notice, "\n", " ")) > m.width:
		st := bold
		if m.failed {
			st = alert
		}
		var lines []string
		for _, r := range text.Wrap(m.notice, m.width, m.cells) {
			lines = append(lines, st.Render(r.Text))
		}
		return lines[:min(len(lines), 4)]
	case m.notice != "":
		return []string{m.status()}
	case h.asking != nil:
		return []string{faint.Render("enter use this name  esc cancel")}
	case !h.open:
		return []string{faint.Render("enter open  n name of the agent  ? keys  esc close")}
	case h.at == len(m.topics()):
		return []string{faint.Render("up down scroll  esc all topics")}
	}
	hint := "1 copies the text"
	if n := len(m.topics()[h.at].Copies()); n > 1 {
		hint = fmt.Sprintf("1 to %d copy a text", n)
	}
	return []string{faint.Render(hint + "  n name of the agent  up down scroll  esc all topics")}
}
