package tui

import (
	"fmt"
	"slices"
	"strings"

	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"

	"github.com/foobar-beer/agent-bridge/internal/store"
	"github.com/foobar-beer/agent-bridge/internal/text"
)

// reply is the text box under a conversation.
type reply struct {
	to     int64
	editor *editor
}

func replyDraft(thread int64) string { return fmt.Sprintf("t%d", thread) }

func (m *model) startReply() {
	d := m.drafts[replyDraft(m.chat.id)]
	m.reply = &reply{to: m.replyTarget(), editor: newEditor(d.Body)}
}

// replyTarget is 0 while the conversation is still loading.
func (m *model) replyTarget() int64 {
	// A kept text still answers the message it was written for.
	if d := m.drafts[replyDraft(m.chat.id)]; d.ReplyTo != 0 && m.chat.chosen == 0 {
		return d.ReplyTo
	}
	return m.chat.target(m.me.Name)
}

func (m *model) replyTitle() string {
	c := &m.chat
	s := "Write to t" + fmt.Sprint(c.id)
	if i := c.index(m.reply.to); i >= 0 {
		s = fmt.Sprintf("Answer m%d from %s", m.reply.to, c.detail.Messages[i].From)
		if c.detail.Messages[i].From == m.me.Name {
			s = fmt.Sprintf("Answer your own m%d", m.reply.to)
		}
	}
	var others []string
	for _, name := range c.detail.Participants {
		if name != m.me.Name && !store.WasRemoved(name) {
			others = append(others, name)
		}
	}
	if len(others) == 0 {
		return s + ", but nobody else is left here"
	}
	return s + ", goes to " + strings.Join(others, ", ")
}

// isSend knows ctrl+s everywhere. ctrl+enter needs a terminal that can tell it from enter.
func isSend(key string) bool { return key == "ctrl+s" || key == "ctrl+enter" }

func (m *model) replyKey(msg tea.KeyPressMsg) tea.Cmd {
	c, key := &m.chat, msg.String()
	switch {
	case m.sending:
		// The text must not change under a message that is on its way.
		return nil
	case isSend(key):
		thread, body := c.id, m.reply.editor.text()
		return m.send(store.SendRequest{From: m.me, ThreadID: thread, ReplyTo: m.reply.to, Body: body}, replyDraft(thread),
			func(m *model, _ store.SendResult) tea.Cmd {
				if m.chat.id == thread {
					m.reply, m.chat.chosen, m.chat.follow = nil, 0, true
				}
				return nil
			})
	case key == "esc" || key == "ctrl+c":
		m.reply = nil
		if _, ok := m.drafts[replyDraft(c.id)]; ok {
			m.say("Not sent. The text is kept, r continues it.")
		}
		return m.load(true) // the thread may have been deleted while the text kept it open
	case key == "pgup":
		c.scroll(1 - c.height)
	case key == "pgdown":
		c.scroll(c.height - 1)
	default:
		return m.replyEdit(msg)
	}
	return nil
}

func (m *model) replyEdit(msg tea.Msg) tea.Cmd {
	cmd, refused := m.reply.editor.update(msg)
	if refused != "" {
		m.warn("%s", refused)
	}
	if body := m.reply.editor.text(); body != m.drafts[replyDraft(m.chat.id)].Body {
		m.keep(replyDraft(m.chat.id), store.Draft{ReplyTo: m.reply.to, Body: body})
	}
	return cmd
}

type field int

const (
	fieldTo field = iota
	fieldTitle
	fieldBody
)

// The kinds of a form are also the keys of their drafts.
const (
	newThread   = "new"
	toEverybody = "everybody"
)

// form starts a thread.
type form struct {
	kind   string
	field  field
	to     map[string]bool
	at     int // the line in the list of members
	title  textinput.Model
	editor *editor
	back   place
}

// agents lists everybody who can receive a message from the owner.
func (m *model) agents() []store.MemberStatus {
	return slices.DeleteFunc(slices.Clone(m.members), func(v store.MemberStatus) bool { return v.Owner })
}

func (m *model) openForm(kind string) tea.Cmd {
	d, kept := m.drafts[kind]
	f := &form{kind: kind, to: map[string]bool{}, title: textinput.New(), editor: newEditor(d.Body), back: m.at}
	f.title.Prompt = ""
	f.title.SetVirtualCursor(false)
	f.title.SetStyles(textinput.Styles{})
	f.title.SetValue(d.Title)
	for _, name := range d.To {
		f.to[name] = true
	}
	if kind == toEverybody && !kept {
		for _, a := range m.agents() {
			f.to[a.Name] = true
		}
	}
	m.form, m.at = f, inForm
	if kind == toEverybody {
		m.focusField(fieldTitle)
	}
	return m.loadMembers()
}

func (m *model) focusField(to field) {
	f := m.form
	f.field = min(max(to, fieldTo), fieldBody)
	f.title.Blur()
	f.editor.area.Blur()
	switch f.field {
	case fieldTitle:
		f.title.Focus()
	case fieldBody:
		f.editor.area.Focus()
	}
}

func (m *model) recipients() []string {
	var names []string
	for _, a := range m.agents() {
		if m.form.to[a.Name] {
			names = append(names, a.Name)
		}
	}
	return names
}

func (m *model) formKey(msg tea.KeyPressMsg) tea.Cmd {
	f, key := m.form, msg.String()
	switch {
	case m.sending:
		return nil
	case isSend(key):
		to := m.recipients()
		switch {
		case len(to) == 0:
			m.warn("Choose who receives the message.")
			m.focusField(fieldTo)
			return nil
		case strings.TrimSpace(f.title.Value()) == "":
			m.warn("A new thread needs a title.")
			m.focusField(fieldTitle)
			return nil
		}
		return m.send(store.SendRequest{From: m.me, To: to, Title: f.title.Value(), Body: f.editor.text()}, f.kind,
			func(m *model, res store.SendResult) tea.Cmd {
				m.form = nil
				return m.open(res.ThreadID)
			})
	case key == "esc" || key == "ctrl+c":
		m.at, m.form = f.back, nil
		if _, ok := m.drafts[f.kind]; ok {
			m.say("Not sent. The text is kept, %s continues it.", map[string]string{newThread: "n", toEverybody: "b"}[f.kind])
		}
		return nil
	case key == "tab":
		m.focusField(f.field + 1)
		return nil
	case key == "shift+tab":
		m.focusField(f.field - 1)
		return nil
	case f.field == fieldTo:
		m.chooseKey(key)
		return nil
	case f.field == fieldTitle && (key == "enter" || key == "down"):
		m.focusField(fieldBody)
		return nil
	case f.field == fieldTitle && key == "up":
		m.focusField(fieldTo)
		return nil
	}
	return m.formEdit(msg)
}

func (m *model) chooseKey(key string) {
	f, agents := m.form, m.agents()
	switch key {
	case "up", "k":
		f.at--
	case "down", "j":
		f.at++
	case "enter":
		m.focusField(fieldTitle)
	case "space":
		if f.at < len(agents) {
			f.to[agents[f.at].Name] = !f.to[agents[f.at].Name]
		}
	case "a":
		all := len(m.recipients()) < len(agents)
		for _, a := range agents {
			f.to[a.Name] = all
		}
	}
	f.at = min(max(0, f.at), max(0, len(agents)-1))
	m.keepForm()
}

func (m *model) formEdit(msg tea.Msg) tea.Cmd {
	f := m.form
	var cmd tea.Cmd
	switch f.field {
	case fieldTitle:
		f.title, cmd = f.title.Update(msg)
	case fieldBody:
		var refused string
		if cmd, refused = f.editor.update(msg); refused != "" {
			m.warn("%s", refused)
		}
	}
	m.keepForm()
	return cmd
}

func (m *model) keepForm() {
	d := store.Draft{To: m.recipients(), Title: m.form.title.Value(), Body: m.form.editor.text()}
	if old := m.drafts[m.form.kind]; old.Title != d.Title || old.Body != d.Body || !slices.Equal(old.To, d.To) {
		m.keep(m.form.kind, d)
	}
}

func (m *model) viewForm(width, height int) ([]string, *tea.Cursor) {
	f, agents := m.form, m.agents()
	f.at = min(max(0, f.at), max(0, len(agents)-1))
	heading := "New thread"
	if f.kind == toEverybody {
		heading = "Message everybody"
	}
	label := func(which field, s string) string {
		if f.field == which {
			return bold.Render("› " + s)
		}
		return "  " + s
	}
	lines := []string{m.fit(bold.Render(heading), width), "",
		label(fieldTo, fmt.Sprintf("To %d of %d", len(m.recipients()), len(agents)))}

	room := min(len(agents), max(1, min(height/3, height-12)))
	top := min(max(0, f.at-room/2), max(0, len(agents)-room))
	nameWidth := len("NAME")
	for _, a := range agents {
		nameWidth = min(max(nameWidth, len(a.Name)), 28)
	}
	columns := func(box, name, client, session, watcher string) string {
		return fmt.Sprintf("    %s %s  %s  %s  %s", box, m.fit(name, nameWidth), m.fit(client, 9), m.fit(session, 10), watcher)
	}
	if len(agents) == 0 {
		lines = append(lines, "    No session has joined yet.")
	} else {
		lines = append(lines, faint.Render(columns("   ", "NAME", "CLIENT", "SESSION", "WATCHER")))
	}
	for i := top; i < min(len(agents), top+room); i++ {
		a, box := agents[i], "[ ]"
		if f.to[a.Name] {
			box = "[x]"
		}
		line := m.fit(columns(box, a.Name, text.Client(a.Client), text.Presence(a.Presence), text.Watcher(a.Watcher)), width)
		if f.field == fieldTo && i == f.at {
			line = reverse.Render(line)
		}
		lines = append(lines, line)
	}

	var cursor *tea.Cursor
	lines = append(lines, "", label(fieldTitle, "Title"))
	f.title.SetWidth(width - 5)
	if f.field == fieldTitle {
		if cursor = f.title.Cursor(); cursor != nil {
			cursor.X += 4
			cursor.Y += len(lines)
		}
	}
	lines = append(lines, "    "+f.title.View(), "", label(fieldBody, "Message"))
	y := len(lines)
	for _, l := range f.editor.view(width-4, max(1, height-y)) {
		lines = append(lines, "    "+l)
	}
	if f.field == fieldBody {
		cursor = f.editor.cursor(4, y)
	}
	return lines, cursor
}
