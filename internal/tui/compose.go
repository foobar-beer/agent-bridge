package tui

import (
	"cmp"
	"fmt"
	"maps"
	"slices"
	"strings"

	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"

	"github.com/foobar-beer/agent-bridge/internal/app"
	"github.com/foobar-beer/agent-bridge/internal/store"
	"github.com/foobar-beer/agent-bridge/internal/text"
)

// reply is the text box under a conversation.
type reply struct {
	to     int64
	editor *editor
}

func replyDraft(thread int64) string { return fmt.Sprintf("t%d", thread) }

func inviteDraft(thread int64) string { return fmt.Sprintf("invite t%d", thread) }

// draftThread returns the thread that a draft belongs to, or 0 for a new thread.
func draftThread(key string) (id int64) {
	fmt.Sscanf(strings.TrimPrefix(key, "invite "), "t%d", &id)
	return id
}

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
		if name != m.me.Name && !store.OnlyInHistory(name) {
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
					m.reply = nil
					m.showSent()
				}
				return nil
			})
	case key == "esc" || key == "ctrl+c":
		m.reply = nil
		if _, ok := m.drafts[replyDraft(c.id)]; ok {
			m.say("Not sent. The text is kept, r continues it.")
		}
		return m.load(true) // the thread may have been deleted, then the text moves to a new one
	case key == "pgup":
		c.scroll(1 - c.height)
	case key == "pgdown":
		c.scroll(c.height - 1)
	default:
		return m.replyEdit(msg)
	}
	return nil
}

// showSent goes to the message that the owner just sent, or to what came before it and was not seen yet.
func (m *model) showSent() {
	c := &m.chat
	c.chosen, c.follow, c.hold = 0, true, c.waiting(m.me.Name, m.looked[c.id])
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

// rescue moves the unsent answers to threads that are gone into the draft of a new thread. The owner
// could not reach them any more.
func (m *model) rescue() {
	if m.writes > 0 || m.at == inForm && m.form.kind == newThread {
		return // a later load gets here again, also after the owner deleted a thread with its draft here
	}
	for _, key := range slices.Sorted(maps.Keys(m.drafts)) {
		id := draftThread(key)
		if id == 0 || m.reply != nil && m.chat.id == id || m.at == inForm && m.form.kind == key {
			continue
		}
		if _, ok := m.thread(id); ok {
			continue
		}
		d := m.drafts[newThread]
		body := m.drafts[key].Body
		if strings.TrimSpace(d.Body) != "" {
			body = d.Body + "\n\n" + body
		}
		if strings.Count(body, "\n") >= maxEditorLines {
			continue // the editor cannot hold both, this one waits until the other is sent
		}
		d.Body = body
		m.keep(newThread, d)
		m.keep(key, store.Draft{})
		m.warn("t%d was deleted. Your unsent text is in the draft of a new thread, n opens it.", id)
	}
}

type field int

const (
	fieldTo field = iota
	fieldTitle
	fieldBody
)

// The kinds of a form are also the keys of their drafts. An invitation has the one of its thread.
const (
	newThread   = "new"
	toEverybody = "everybody"
)

// form starts a thread or invites agents into one.
type form struct {
	kind  string
	field field
	// thread is the one that an invitation is for, otherwise 0. preset is the text that the app wrote for it.
	thread int64
	preset string
	// picked are the names that the owner ticked. In a message to everybody they are those that the owner
	// unticked, so that a session that joins later belongs to everybody too.
	picked map[string]bool
	at     int // the line in the list of members
	title  textinput.Model
	editor *editor
	back   place
}

// agents lists everybody who can receive a message from the owner.
func (m *model) agents() []store.MemberStatus {
	return slices.DeleteFunc(slices.Clone(m.members), func(v store.MemberStatus) bool { return v.Owner })
}

// candidates lists who can be chosen in the form.
func (m *model) candidates() []store.MemberStatus {
	if m.form.thread == 0 {
		return m.agents()
	}
	return m.outside(m.form.thread)
}

// outside lists the agents that do not take part in a thread.
func (m *model) outside(id int64) []store.MemberStatus {
	t, _ := m.thread(id)
	return slices.DeleteFunc(m.agents(), func(v store.MemberStatus) bool { return slices.Contains(t.Participants, v.Name) })
}

// invite opens the form that brings more agents into a thread.
func (m *model) invite(id int64) tea.Cmd {
	if _, ok := m.thread(id); !ok {
		return nil
	}
	if len(m.outside(id)) == 0 {
		m.say("Nobody is left to invite, every agent takes part in t%d already.", id)
		if len(m.agents()) == 0 {
			m.say("No session has joined yet.")
		}
		return m.loadMembers()
	}
	cmd := m.openForm(inviteDraft(id))
	m.form.thread = id
	m.form.preset = m.invitation()
	if m.form.editor.text() == "" {
		m.form.editor = newEditor(m.form.preset)
	}
	m.focusField(fieldTo)
	return cmd
}

// invitation is the text for those who are chosen. Everybody in the thread gets it, so it says whom it means.
func (m *model) invitation() string {
	names := m.recipients(true)
	who := strings.Join(names, ", ")
	if n := len(names); n > 1 {
		who = strings.Join(names[:n-1], ", ") + " and " + names[n-1]
	}
	if who != "" {
		who += ": "
	}
	return fmt.Sprintf("%sI added you to this thread. Read the earlier messages with `%s thread show t%d` and then join in here.", who, app.Name, m.form.thread)
}

func (m *model) openForm(kind string) tea.Cmd {
	d := m.drafts[kind]
	f := &form{kind: kind, picked: map[string]bool{}, title: textinput.New(), editor: newEditor(d.Body), back: m.at}
	f.title.Prompt = ""
	f.title.SetVirtualCursor(false)
	f.title.SetStyles(textinput.Styles{})
	f.title.SetValue(d.Title)
	for _, name := range slices.Concat(d.To, d.Except) {
		f.picked[name] = true
	}
	m.form, m.at = f, inForm
	if kind == toEverybody {
		m.focusField(fieldTitle)
	}
	return m.loadMembers()
}

func (m *model) focusField(to field) {
	f := m.form
	if f.thread != 0 && to == fieldTitle {
		// The thread has its title already.
		if to = fieldBody; f.field == fieldBody {
			to = fieldTo
		}
	}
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

func (f *form) receives(name string) bool { return f.picked[name] != (f.kind == toEverybody) }

func (f *form) choose(name string, receives bool) {
	f.picked[name] = receives != (f.kind == toEverybody)
}

// recipients lists the members that receive the message, or with false those that do not.
func (m *model) recipients(receive bool) []string {
	var names []string
	for _, a := range m.candidates() {
		if m.form.receives(a.Name) == receive {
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
		req := store.SendRequest{From: m.me, ThreadID: f.thread, Title: f.title.Value(), Body: f.editor.text()}
		if f.kind == toEverybody {
			// The store decides who that is when it stores the message.
			req.Everybody, req.Except = true, m.recipients(false)
		} else {
			req.To = m.recipients(true)
		}
		switch {
		case len(m.recipients(true)) == 0:
			m.warn("Choose who receives the message.")
			m.focusField(fieldTo)
			return nil
		case f.thread == 0 && strings.TrimSpace(f.title.Value()) == "":
			m.warn("A new thread needs a title.")
			m.focusField(fieldTitle)
			return nil
		}
		return m.send(req, f.kind,
			func(m *model, res store.SendResult) tea.Cmd {
				m.form = nil
				cmd := m.open(res.ThreadID)
				m.showSent()
				return cmd
			})
	case key == "esc" || key == "ctrl+c":
		m.at, m.form = f.back, nil
		if _, ok := m.drafts[f.kind]; ok {
			m.say("Not sent. The text is kept, %s continues it.", cmp.Or(map[string]string{newThread: "n", toEverybody: "b"}[f.kind], "i"))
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
	f, agents := m.form, m.candidates()
	switch key {
	case "up", "k":
		f.at--
	case "down", "j":
		f.at++
	case "enter":
		m.focusField(fieldTitle)
	case "space":
		if f.at < len(agents) {
			name := agents[f.at].Name
			f.choose(name, !f.receives(name))
		}
	case "a":
		all := len(m.recipients(true)) < len(agents)
		for _, a := range agents {
			f.choose(a.Name, all)
		}
	}
	f.at = min(max(0, f.at), max(0, len(agents)-1))
	if f.thread != 0 && f.editor.text() == f.preset {
		// As long as the owner did not change the text, it names those who are chosen.
		if f.preset = m.invitation(); f.preset != f.editor.text() {
			f.editor = newEditor(f.preset)
		}
	}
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
	d := store.Draft{Title: m.form.title.Value(), Body: m.form.editor.text()}
	switch {
	case m.form.kind == toEverybody:
		d.Except = m.recipients(false)
	case m.form.thread != 0 && d.Body == m.form.preset:
		d = store.Draft{} // the app can write this text again
	default:
		d.To = m.recipients(true)
	}
	if old := m.drafts[m.form.kind]; old.Title != d.Title || old.Body != d.Body || !slices.Equal(old.To, d.To) || !slices.Equal(old.Except, d.Except) {
		m.keep(m.form.kind, d)
	}
}

// inviteNote says what an invitation does besides adding an agent, because it is a message of the owner.
func (m *model) inviteNote() string {
	t, ok := m.thread(m.form.thread)
	if !ok {
		return ""
	}
	var parts []string
	switch t.State {
	case store.ThreadPaused:
		parts = append(parts, "It is paused, sending continues it.")
	case store.ThreadDone:
		parts = append(parts, "It is done, sending opens it again.")
	}
	if !t.Joined {
		parts = append(parts, "You join it too.")
	}
	parts = append(parts, "Everybody in it gets the message.")
	return strings.Join(parts, " ")
}

func (m *model) viewForm(width, height int) ([]string, *tea.Cursor) {
	f, agents := m.form, m.candidates()
	f.at = min(max(0, f.at), max(0, len(agents)-1))
	heading, nobody := "New thread", "No session has joined yet."
	switch {
	case f.kind == toEverybody:
		heading = "Message everybody"
	case f.thread != 0:
		t, _ := m.thread(f.thread)
		heading, nobody = fmt.Sprintf("Invite into t%d %s", f.thread, text.Clean(t.Title)), "Every agent takes part already."
	}
	label := func(which field, s string) string {
		if f.field == which {
			return bold.Render("› " + s)
		}
		return "  " + s
	}
	lines := []string{m.fit(bold.Render(heading), width), m.fit(faint.Render(m.inviteNote()), width),
		label(fieldTo, fmt.Sprintf("To %d of %d", len(m.recipients(true)), len(agents)))}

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
		lines = append(lines, "    "+nobody)
	} else {
		lines = append(lines, faint.Render(columns("   ", "NAME", "CLIENT", "SESSION", "WATCHER")))
	}
	for i := top; i < min(len(agents), top+room); i++ {
		a, box := agents[i], "[ ]"
		if f.receives(a.Name) {
			box = "[x]"
		}
		line := m.fit(columns(box, a.Name, text.Client(a.Client), text.Presence(a.Presence), text.Watcher(a)), width)
		if f.field == fieldTo && i == f.at {
			line = reverse.Render(line)
		}
		lines = append(lines, line)
	}

	var cursor *tea.Cursor
	if f.thread == 0 {
		lines = append(lines, "", label(fieldTitle, "Title"))
		f.title.SetWidth(width - 5)
		if f.field == fieldTitle {
			if cursor = f.title.Cursor(); cursor != nil {
				cursor.X += 4
				cursor.Y += len(lines)
			}
		}
		lines = append(lines, "    "+f.title.View())
	}
	lines = append(lines, "", label(fieldBody, "Message"))
	y := len(lines)
	for _, l := range f.editor.view(width-4, max(1, height-y)) {
		lines = append(lines, "    "+l)
	}
	if f.field == fieldBody {
		cursor = f.editor.cursor(4, y)
	}
	return lines, cursor
}
