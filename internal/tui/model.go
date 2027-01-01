package tui

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/foobar-beer/agent-bridge/internal/store"
	"github.com/foobar-beer/agent-bridge/internal/text"
)

const (
	// pollEvery is how often the app asks SQLite whether anything changed. A new message has to
	// appear within a second.
	pollEvery = 400 * time.Millisecond
	// wideFrom is the width from which the list and the conversation are side by side.
	wideFrom             = 110
	minWidth, minHeight  = 40, 14
	listWidth, separator = 42, " │ "
)

// place is the part of the app that receives the keys.
type place int

const (
	inList place = iota
	inChat
	inForm
	inMembers
)

// model is the state of the app. Bubble Tea calls Update and View from one goroutine. Everything that
// touches the database runs in a command and comes back as a message.
type model struct {
	ctx   context.Context
	opt   Options
	store *store.Store
	me    store.Member
	// tick returns the command that sends the next tickMsg.
	tick func() tea.Cmd

	width, height int
	// cells measures text the way the renderer does.
	cells ansi.Method
	// blurred is set while another window has the focus. Then nothing counts as shown.
	blurred bool
	// focus is what Look was told last, or nil as long as the terminal has reported nothing. Not every
	// terminal reports it. telling is set while Look runs, so that two calls cannot overtake each other.
	focus   *bool
	telling bool

	threads []store.ThreadStatus
	loaded  bool
	// looked counts the messages of a thread that the owner has seen in the app. It is only for threads
	// the owner takes no part in, where the mailbox keeps no read state for the owner. What was there
	// when the app started counts as seen.
	looked   map[int64]int
	members  []store.MemberStatus
	presence map[string]store.Presence

	// readAgain is when the app may try again to mark messages as read, after the database refused it.
	readAgain time.Time

	revision       int64
	loading, again bool
	membersAt      time.Time
	membersLoading bool

	at     place
	cursor int64 // the thread under the cursor of the list
	chat   chat
	reply  *reply
	form   *form
	roster roster
	help   bool
	guide  help
	ask    *question

	drafts map[string]store.Draft
	dirty  map[string]store.Draft

	// writes counts the changes that are on their way to the database. The app ends after them.
	writes   int
	sending  bool
	quitting bool

	notice   string
	failed   bool
	loadFail string
	fatal    error
}

// question is something the owner confirms with y. more is a larger version of it, behind t.
type question struct {
	lines []string
	top   int
	yes   tea.Cmd
	more  *question
	// after is when y begins to count.
	after time.Time
}

// readFirst is how long y does nothing after a question came back with something new in it. A quick
// second press would confirm what nobody has read.
const readFirst = time.Second

func newModel(ctx context.Context, opt Options, drafts map[string]store.Draft) *model {
	return &model{ctx: ctx, opt: opt, store: opt.Store, me: opt.Owner, cells: ansi.WcWidth, drafts: drafts,
		tick:  func() tea.Cmd { return tea.Tick(pollEvery, func(time.Time) tea.Msg { return tickMsg{} }) },
		dirty: map[string]store.Draft{}, looked: map[int64]int{}, presence: map[string]store.Presence{}}
}

type (
	tickMsg   struct{}
	loadedMsg struct {
		revision int64
		// same says that nothing changed and that the rest is empty.
		same    bool
		threads []store.ThreadStatus
		asked   int64
		detail  *store.ThreadDetail
		// gone says that the open thread was deleted.
		gone bool
		err  error
	}
	lookedMsg  struct{}
	membersMsg struct {
		members []store.MemberStatus
		err     error
	}
	// doneMsg is the end of a change.
	doneMsg struct {
		notice string
		err    error
		after  func(*model) tea.Cmd
	}
)

func (m *model) Init() tea.Cmd { return tea.Batch(m.tick(), m.load(true), m.loadMembers()) }

// load reads the threads and the open conversation when something changed, or always with force. Only
// one load runs at a time, so an older result never replaces a newer one.
func (m *model) load(force bool) tea.Cmd {
	if m.loading {
		m.again = m.again || force
		return nil
	}
	m.loading = true
	last, open := m.revision, m.chat.id
	return func() tea.Msg {
		// The number is read first. A change that arrives during the load changes it again.
		r := loadedMsg{asked: open}
		if r.revision, r.err = m.store.Revision(m.ctx); r.err != nil {
			return r
		}
		if r.same = !force && r.revision == last; r.same {
			return r
		}
		if r.threads, r.err = m.store.Overview(m.ctx, m.me); r.err != nil || open == 0 {
			return r
		}
		d, err := m.store.Thread(m.ctx, open)
		if r.gone = isGone(err); !r.gone {
			r.detail, r.err = &d, err
		}
		return r
	}
}

// look records whether the app has the focus.
func (m *model) look() tea.Cmd {
	looks := !m.blurred
	if m.telling || m.focus != nil && *m.focus == looks {
		return nil
	}
	m.telling, m.focus = true, &looks
	return func() tea.Msg {
		// After an error the owner gets a notification too many or misses one that the app shows.
		_ = m.opt.Look(m.ctx, looks)
		return lookedMsg{}
	}
}

func isGone(err error) bool {
	var e *store.Error
	return errors.As(err, &e) && e.Kind == store.KindNotFound
}

func (m *model) loadMembers() tea.Cmd {
	if m.membersLoading {
		return nil
	}
	m.membersLoading = true
	return func() tea.Msg {
		list, err := m.store.Members(m.ctx)
		m.opt.CatchUp(m.ctx)
		return membersMsg{list, err}
	}
}

// change runs something that writes to the database.
func (m *model) change(fn func() doneMsg) tea.Cmd {
	return func() tea.Msg { return fn() }
}

// start counts a change that begins now. A question holds its command until the answer.
func (m *model) start(cmd tea.Cmd) tea.Cmd {
	m.writes++
	return cmd
}

func (m *model) say(format string, args ...any) {
	m.notice, m.failed = fmt.Sprintf(format, args...), false
}
func (m *model) warn(format string, args ...any) {
	m.notice, m.failed = fmt.Sprintf(format, args...), true
}

func (m *model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	cmd := m.handle(msg)
	m.arrange()
	return m, tea.Batch(cmd, m.markShown())
}

func (m *model) handle(msg tea.Msg) tea.Cmd {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
	case tea.ModeReportMsg:
		// The renderer changes its way of measuring on the same answer.
		if msg.Mode == ansi.ModeUnicodeCore && (msg.Value == ansi.ModeReset || msg.Value == ansi.ModeSet || msg.Value == ansi.ModePermanentlySet) {
			m.cells = ansi.GraphemeWidth
		}
	case tea.FocusMsg:
		m.blurred = false
		return m.look()
	case tea.BlurMsg:
		m.blurred = true
		return m.look()
	case lookedMsg:
		m.telling = false
		return m.look()
	case tickMsg:
		if err := m.saveDrafts(); err != nil {
			m.warn("The unsent text cannot be saved: %v", err)
		}
		cmds := []tea.Cmd{m.tick(), m.load(false)}
		if m.opt.Now().Sub(m.membersAt) >= m.opt.MembersEvery {
			cmds = append(cmds, m.loadMembers())
		}
		return tea.Batch(cmds...)
	case loadedMsg:
		return m.onLoaded(msg)
	case membersMsg:
		m.membersLoading, m.membersAt = false, m.opt.Now()
		if msg.err != nil {
			m.loadFail = msg.err.Error()
			return nil
		}
		m.members = msg.members
		clear(m.presence)
		for _, v := range msg.members {
			m.presence[v.Name] = v.Presence
		}
		if m.at == inMembers {
			m.membersKey("") // the cursor finds its line again
		}
	case copyFailedMsg:
		m.warn("The text could not be copied: %v", msg.err)
	case removalMsg:
		m.onRemoval(msg)
	case doneMsg:
		m.writes--
		if msg.err != nil {
			m.warn("%v", msg.err)
			m.quitting = false
		} else if msg.notice != "" {
			m.say("%s", msg.notice)
		}
		var after tea.Cmd
		if msg.after != nil {
			after = msg.after(m)
		}
		if m.quitting {
			// What follows can be a change too, such as the ping after a message.
			return tea.Batch(after, m.quit())
		}
		return tea.Batch(after, m.load(true))
	case tea.KeyPressMsg:
		return m.onKey(msg)
	default:
		// A paste, also the answer of the text area to ctrl+v.
		return m.toEditor(msg)
	}
	return nil
}

func (m *model) onLoaded(msg loadedMsg) tea.Cmd {
	m.loading = false
	if msg.err != nil {
		var e *store.Error
		if errors.As(msg.err, &e) && e.Kind == store.KindNewer {
			m.fatal = msg.err
			return tea.Quit
		}
		m.loadFail = msg.err.Error()
	} else {
		m.loadFail, m.revision = "", msg.revision
		if !msg.same {
			if !m.loaded {
				for _, t := range msg.threads {
					m.looked[t.ID] = t.MessageCount
				}
			}
			before := slices.IndexFunc(m.threads, func(t store.ThreadStatus) bool { return t.ID == m.cursor })
			m.threads, m.loaded = msg.threads, true
			slices.SortStableFunc(m.threads, func(a, b store.ThreadStatus) int { return cmp.Compare(rank(a), rank(b)) })
			if len(m.threads) > 0 && !slices.ContainsFunc(m.threads, func(t store.ThreadStatus) bool { return t.ID == m.cursor }) {
				// The thread under the cursor was deleted. The next one takes its place.
				m.cursor = m.threads[min(max(0, before), len(m.threads)-1)].ID
			}
			if msg.gone && msg.asked == m.chat.id {
				m.vanished()
			}
			if msg.detail != nil && msg.asked == m.chat.id {
				first := !m.chat.loaded
				m.chat.update(*msg.detail, m.me.Name, m.looked[m.chat.id])
				if first && m.reply != nil {
					m.reply.to = m.replyTarget()
				}
			}
		}
	}
	if msg.err == nil && !m.again {
		m.rescue()
	}
	if m.again || m.chat.id != 0 && m.chat.id != msg.asked {
		m.again = false
		return m.load(true)
	}
	return nil
}

// vanished closes a conversation that was deleted elsewhere. Text that is being written stays on the
// screen until the owner closes it. Then rescue keeps it.
func (m *model) vanished() {
	if m.reply != nil {
		m.warn("t%d was deleted. Esc keeps your text for a new thread.", m.chat.id)
		return
	}
	m.warn("t%d was deleted.", m.chat.id)
	m.chat = chat{}
	m.leaveChat()
}

// quit ends the app after the changes that are still running. A message that is being sent would
// otherwise come back as a draft although it was sent.
func (m *model) quit() tea.Cmd {
	if m.writes > 0 {
		m.quitting = true
		m.say("Finishing …")
		return nil
	}
	return tea.Quit
}

func (m *model) onKey(msg tea.KeyPressMsg) tea.Cmd {
	key := msg.String()
	m.notice, m.failed = "", false
	if m.help {
		return m.helpKey(msg)
	}
	if m.ask != nil {
		return m.answer(key)
	}
	if key == "f1" || key == "?" && !m.writing() {
		m.help, m.guide.open = true, false
		return nil
	}
	switch {
	case m.at == inForm:
		return m.formKey(msg)
	case m.at == inMembers:
		return m.membersKey(key)
	case m.at == inChat && m.reply != nil:
		return m.replyKey(msg)
	case m.at == inChat:
		return m.chatKey(key)
	}
	return m.listKey(key)
}

// answer handles a key while a question is open. Only y confirms. A question that does not fit on the
// screen scrolls and every other key cancels.
func (m *model) answer(key string) tea.Cmd {
	q := m.ask
	lines, room := m.question()
	scroll := map[string]int{"up": -1, "k": -1, "down": 1, "j": 1, "pgup": -room, "pgdown": room}[key]
	switch {
	case key == "y" && m.opt.Now().Before(q.after):
	case key == "y":
		m.ask = nil
		return m.start(q.yes)
	case key == "t" && q.more != nil:
		m.ask = q.more
	case scroll != 0 && len(lines) > room:
		q.top = min(max(0, q.top+scroll), len(lines)-room)
	default:
		m.ask = nil
		m.say("Nothing was changed.")
	}
	return nil
}

// writing says that keys are text.
func (m *model) writing() bool {
	return m.at == inForm && m.form.field != fieldTo || m.at == inChat && m.reply != nil
}

func (m *model) toEditor(msg tea.Msg) tea.Cmd {
	if m.help && m.guide.asking != nil {
		return m.nameEdit(msg)
	}
	if m.help || m.ask != nil || m.sending {
		return nil
	}
	switch {
	case m.at == inForm:
		return m.formEdit(msg)
	case m.at == inChat && m.reply != nil:
		return m.replyEdit(msg)
	}
	return nil
}

// common handles the keys that work in the list and in a conversation. id is the thread they are for.
func (m *model) common(key string, id int64) tea.Cmd {
	switch key {
	case "ctrl+c":
		return m.quit()
	case "n":
		return m.openForm(newThread)
	case "b":
		return m.openForm(toEverybody)
	case "i":
		return m.invite(id)
	case "m":
		return m.openMembers()
	case "tab":
		if m.wide() && m.chat.id != 0 {
			if m.at == inList {
				m.at = inChat
			} else {
				m.at = inList
			}
		}
	case "ctrl+x":
		if t, ok := m.thread(id); ok {
			m.askDelete(t.Thread, "")
		}
	case "d", "c":
		t, ok := m.thread(id)
		if !ok {
			return nil
		}
		return m.askState(t, key == "d")
	}
	return nil
}

func (m *model) thread(id int64) (store.ThreadStatus, bool) {
	i := slices.IndexFunc(m.threads, func(t store.ThreadStatus) bool { return t.ID == id })
	if i < 0 {
		return store.ThreadStatus{}, false
	}
	return m.threads[i], true
}

// askState asks before a thread is closed or continued, because a stray key would silence or wake
// agents.
func (m *model) askState(t store.ThreadStatus, done bool) tea.Cmd {
	switch {
	case done && t.State == store.ThreadDone:
		m.say("t%d is done already.", t.ID)
	case !done && t.State == store.ThreadOpen:
		m.say("t%d is open already.", t.ID)
	case done:
		m.ask = &question{lines: []string{fmt.Sprintf("Mark t%d as done? Nobody but you can write in it then.", t.ID)}, yes: m.change(func() doneMsg {
			return doneMsg{notice: fmt.Sprintf("t%d is done. c opens it again.", t.ID), err: m.store.Finish(m.ctx, m.me, t.ID)}
		})}
	default:
		what := fmt.Sprintf("Continue t%d? The held back messages wake the agents.", t.ID)
		if t.State == store.ThreadDone {
			what = fmt.Sprintf("Open t%d again?", t.ID)
		}
		m.ask = &question{lines: []string{what}, yes: m.change(func() doneMsg {
			since := m.opt.Now()
			if err := m.store.Continue(m.ctx, m.me, t.ID); err != nil {
				return doneMsg{err: err}
			}
			return doneMsg{notice: fmt.Sprintf("t%d is open.", t.ID), after: func(m *model) tea.Cmd { return m.wakeUp(t.Participants, since) }}
		})}
	}
	return nil
}

// askDelete asks for a thread as it is shown. why explains a question that comes back.
func (m *model) askDelete(t store.Thread, why string) {
	var lines []string
	var after time.Time
	if why != "" {
		after = m.opt.Now().Add(readFirst)
		lines = append(lines, "Nothing was deleted, because "+why+".")
	}
	what := fmt.Sprintf("Delete t%d %q with %s for everybody? This cannot be undone.", t.ID, text.Clean(t.Title), text.Count(t.MessageCount, "message"))
	m.ask = &question{lines: append(lines, what), after: after, yes: m.change(func() doneMsg {
		now, deleted, err := m.store.DeleteShown(m.ctx, m.me, t)
		if err != nil {
			return doneMsg{err: err}
		}
		if !deleted {
			return doneMsg{after: func(m *model) tea.Cmd {
				m.quitting = false
				why := text.MeanwhileIn(t, now)
				m.warn("Nothing was deleted, because %s.", why)
				if m.ask == nil && (m.at == inList || m.at == inChat && m.reply == nil) {
					m.askDelete(now, why)
				}
				return nil
			}}
		}
		return doneMsg{notice: fmt.Sprintf("t%d is deleted.", t.ID), after: func(m *model) tea.Cmd {
			m.forget(t.ID)
			return nil
		}}
	})}
}

// forget drops what the app holds of a thread that the owner deleted here.
func (m *model) forget(id int64) {
	m.keep(replyDraft(id), store.Draft{})
	m.keep(inviteDraft(id), store.Draft{})
	if m.chat.id == id {
		m.chat, m.reply = chat{}, nil
		m.leaveChat()
	}
}

// leaveChat makes sure that nothing leads back to a conversation that is gone.
func (m *model) leaveChat() {
	if m.at == inChat {
		m.at = inList
	}
	if m.form != nil && m.form.back == inChat {
		m.form.back = inList
	}
	if m.roster.back == inChat {
		m.roster.back = inList
	}
}

// wakeUp pings the members that need it and adds to the notice what became of that.
func (m *model) wakeUp(members []string, since time.Time) tea.Cmd {
	said := m.notice
	return m.start(m.change(func() doneMsg {
		pings := m.opt.Ping(m.ctx, members, since)
		return doneMsg{after: func(m *model) tea.Cmd {
			// Something else may have been said meanwhile.
			if len(pings) > 0 && m.notice == said {
				lines := []string{said}
				for _, p := range pings {
					lines = append(lines, text.Ping(p))
				}
				m.say("%s", strings.Join(lines, " "))
			}
			return nil
		}}
	}))
}

// send stores a message. The draft is removed only after that, so a failure keeps the text.
func (m *model) send(req store.SendRequest, draft string, after func(*model, store.SendResult) tea.Cmd) tea.Cmd {
	m.sending = true
	m.say("Sending …")
	return m.start(m.change(func() doneMsg {
		since := m.opt.Now()
		res, err := m.store.Send(m.ctx, req)
		if err != nil {
			return doneMsg{err: err, after: func(m *model) tea.Cmd { m.sending = false; return nil }}
		}
		return doneMsg{after: func(m *model) tea.Cmd {
			m.sending = false
			m.keep(draft, store.Draft{})
			var asleep []string
			for _, v := range m.members {
				if v.Watcher == store.NoSession && v.Ping != store.PingActive && !v.Owner && slices.Contains(res.To, v.Name) {
					asleep = append(asleep, v.Name)
				}
			}
			m.say("Sent m%d.", res.ID)
			if len(asleep) > 0 {
				m.say("Sent m%d. No watcher, so not woken: %s", res.ID, strings.Join(asleep, ", "))
			}
			return tea.Batch(m.wakeUp(res.To, since), after(m, res))
		}}
	}))
}

// keep remembers unsent text. The next tick writes it to the disk.
func (m *model) keep(key string, d store.Draft) {
	if d.Empty() {
		delete(m.drafts, key)
	} else {
		m.drafts[key] = d
	}
	m.dirty[key] = d
}

func (m *model) saveDrafts() error {
	if len(m.dirty) == 0 {
		return nil
	}
	if err := m.store.SaveDrafts(maps.Clone(m.dirty)); err != nil {
		return err
	}
	clear(m.dirty)
	return nil
}
