package tui

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/foobar-beer/agent-bridge/internal/app"
	"github.com/foobar-beer/agent-bridge/internal/store"
	"github.com/foobar-beer/agent-bridge/internal/text"
)

// roster is the list of members. It covers the whole window.
type roster struct {
	at   string // the name under the cursor
	last int    // its line, for the time after it is gone
	back place
}

func (m *model) openMembers() tea.Cmd {
	m.roster, m.at = roster{back: m.at}, inMembers
	return m.loadMembers()
}

// memberAt finds the line of the cursor. When the member is gone the next one takes its place.
func (m *model) memberAt(agents []store.MemberStatus) int {
	i := slices.IndexFunc(agents, func(v store.MemberStatus) bool { return v.Name == m.roster.at })
	if i < 0 {
		i = min(m.roster.last, len(agents)-1)
	}
	return max(0, i)
}

func (m *model) membersKey(key string) tea.Cmd {
	agents := m.agents()
	i := m.memberAt(agents)
	switch key {
	case "esc", "left", "h", "q", "m":
		m.at = m.roster.back
		return nil
	case "ctrl+c":
		return m.quit()
	case "up", "k":
		i--
	case "down", "j":
		i++
	case "home", "g":
		i = 0
	case "end", "G":
		i = len(agents) - 1
	case "ctrl+x":
		if len(agents) > 0 {
			return m.askRemove(store.RemoveRequest{Name: agents[i].Name})
		}
	case "ctrl+a":
		return m.askRemove(store.RemoveRequest{})
	}
	if len(agents) > 0 {
		i = min(max(0, i), len(agents)-1)
		m.roster.at, m.roster.last = agents[i].Name, i
	}
	return nil
}

type removalMsg struct {
	req store.RemoveRequest
	res store.Removal
	err error
}

// askRemove finds out what would go and then asks.
func (m *model) askRemove(req store.RemoveRequest) tea.Cmd {
	req.Dry = true
	return func() tea.Msg {
		res, err := m.store.Remove(m.ctx, m.me, req)
		return removalMsg{req, res, err}
	}
}

func (m *model) onRemoval(msg removalMsg) {
	if m.at != inMembers || m.ask != nil {
		return
	}
	if msg.err != nil {
		m.warn("%v", msg.err)
		return
	}
	m.confirmRemoval(msg.req, msg.res, "")
}

// confirmRemoval asks for exactly what res names. why explains a question that comes back.
func (m *model) confirmRemoval(req store.RemoveRequest, res store.Removal, why string) {
	if len(res.Members) == 0 {
		m.say("%s", cmp.Or(text.KeptWithPing(res.Pinged), "No session is away."))
		return
	}
	withThreads := req.WithThreads && len(res.Threads) > 0
	req.Dry, req.Confirmed, req.WithThreads, req.Shown = false, true, false, &res

	gone := map[string]bool{}
	var lines []string
	var after time.Time
	if why != "" {
		after = m.opt.Now().Add(readFirst)
		lines = append(lines, "Nothing was removed, because "+why+".")
	}
	lines = append(lines, "Remove from the mailbox?")
	for _, v := range res.Members {
		gone[v.Name] = true
		lines = append(lines, "  "+text.Leaving(v))
	}
	if kept := text.KeptWithPing(res.Pinged); kept != "" {
		lines = append(lines, kept)
	}
	first := &question{lines: slices.Clone(lines), after: after, yes: m.removal(req)}
	if n := len(res.Threads); n > 0 {
		first.lines = append(first.lines, fmt.Sprintf("Conversations that stay readable: %d", n))
		lines = append(lines, "Delete these conversations for everybody? This cannot be undone.")
		for _, t := range res.Threads {
			lines = append(lines, "  "+text.Conversation(t, gone))
		}
		req.WithThreads = true
		first.more = &question{lines: lines, after: after, yes: m.removal(req)}
	}
	if m.ask = first; withThreads {
		m.ask = first.more
	}
}

func (m *model) removal(req store.RemoveRequest) tea.Cmd {
	return m.change(func() doneMsg {
		res, err := m.store.Remove(m.ctx, m.me, req)
		if err != nil {
			return doneMsg{err: err}
		}
		if !res.Removed {
			return doneMsg{after: func(m *model) tea.Cmd {
				m.quitting = false
				why := text.Meanwhile(*req.Shown, res)
				m.warn("Nothing was removed, because %s.", why)
				if m.at == inMembers && m.ask == nil && len(res.Members) > 0 {
					m.confirmRemoval(req, res, why)
				}
				return m.loadMembers()
			}}
		}
		var names []string
		for _, v := range res.Members {
			names = append(names, v.Name)
		}
		notice := "Removed " + strings.Join(names, ", ")
		if req.WithThreads {
			notice = fmt.Sprintf("Deleted %s. %s", text.Count(len(res.Threads), "conversation"), notice)
		}
		return doneMsg{notice: notice, after: func(m *model) tea.Cmd {
			if req.WithThreads {
				for _, t := range res.Threads {
					m.forget(t.ID)
				}
			}
			return m.loadMembers()
		}}
	})
}

func (m *model) viewMembers(width, height int) []string {
	agents := m.agents()
	lines := []string{bold.Render("Members"), ""}
	owner := ""
	for _, v := range m.members {
		if v.Owner {
			owner = text.Owner(v, m.me.Name)
		}
	}
	if len(agents) == 0 {
		return append(lines, "No session has joined yet.", "", faint.Render(owner))
	}
	name, client := len("NAME"), len("CLIENT")
	for _, v := range agents {
		name, client = min(max(name, len(v.Name)), max(12, width-58)), min(max(client, len(v.Client)), 12)
	}
	columns := func(a, b, c, d, e, f string) string {
		return m.fit(fmt.Sprintf("  %s  %s  %s  %s  %s  %s", m.fit(a, name), m.fit(b, client), m.fit(c, 10), m.fit(d, 7), m.fit(e, 6), f), width)
	}
	lines = append(lines, faint.Render(columns("NAME", "CLIENT", "SESSION", "WATCHER", "UNREAD", "LAST SEEN")))
	var notices []string
	for _, v := range agents {
		notice, todo := text.PingNotice(v)
		if notice != "" {
			notices = append(notices, m.fit(notice, width))
		}
		if todo {
			notices = append(notices, m.fit(fmt.Sprintf("  In a terminal: %s wake set %s --as %s", app.Name, v.Name, m.me.Name), width))
		}
	}
	at, room := m.memberAt(agents), max(1, height-len(lines)-2-len(notices))
	top := min(max(0, at-room/2), max(0, len(agents)-room))
	for i := top; i < min(len(agents), top+room); i++ {
		v, seen := agents[i], ""
		if v.LastSeen != nil {
			seen = v.LastSeen.Local().Format("2006-01-02 15:04")
		}
		line := columns(v.Name, text.Client(v.Client), text.Presence(v.Presence), text.Watcher(v), fmt.Sprint(v.Unread), seen)
		if i == at {
			line = reverse.Render("▌" + line[1:])
		}
		lines = append(lines, line)
	}
	return append(append(lines, "", faint.Render(owner)), notices...)
}
