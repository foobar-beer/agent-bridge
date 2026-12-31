package tui

import (
	"fmt"
	"slices"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/foobar-beer/agent-bridge/internal/store"
	"github.com/foobar-beer/agent-bridge/internal/text"
)

// rank orders the list. A paused thread needs the owner too, because nobody else can continue it.
func rank(t store.ThreadStatus) int {
	switch {
	case t.NeedsOwner:
		return 0
	case t.State == store.ThreadPaused:
		return 1
	case t.Unread > 0:
		return 2
	}
	return 3
}

// unseen counts what agents wrote among themselves since the owner looked. It is weaker than unread,
// because nobody wrote to the owner. An imported conversation is no news.
func (m *model) unseen(t store.ThreadStatus) int {
	if t.Joined || t.Unread > 0 || !slices.ContainsFunc(t.Participants, func(name string) bool { return !store.Imported(name) }) {
		return 0
	}
	return max(0, t.MessageCount-m.looked[t.ID])
}

var headings = []string{"NEEDS YOU", "NEEDS YOU", "UNREAD", "OTHER THREADS"}

func (m *model) listKey(key string) tea.Cmd {
	i := slices.IndexFunc(m.threads, func(t store.ThreadStatus) bool { return t.ID == m.cursor })
	page := max(1, m.height/3)
	switch key {
	case "q":
		return m.quit()
	case "up", "k":
		i--
	case "down", "j":
		i++
	case "pgup", "ctrl+u":
		i -= page
	case "pgdown", "ctrl+d", "space":
		i += page
	case "home", "g":
		i = 0
	case "end", "G":
		i = len(m.threads) - 1
	case "enter", "right", "l":
		if len(m.threads) > 0 {
			return m.open(m.cursor)
		}
	default:
		return m.common(key, m.cursor)
	}
	if len(m.threads) > 0 {
		m.cursor = m.threads[min(max(i, 0), len(m.threads)-1)].ID
	}
	return nil
}

// people says who takes part, with the words of the who command.
func (m *model) people(names []string) string {
	var parts []string
	for _, name := range names {
		if name == m.me.Name {
			parts = append([]string{"you"}, parts...)
		} else if p, ok := m.presence[name]; ok {
			parts = append(parts, fmt.Sprintf("%s (%s)", name, text.Presence(p)))
		} else {
			parts = append(parts, name)
		}
	}
	return strings.Join(parts, ", ")
}

// when is short for today.
func (m *model) when(t time.Time) string {
	t, now := t.Local(), m.opt.Now().Local()
	if t.YearDay() == now.YearDay() && t.Year() == now.Year() {
		return t.Format("15:04")
	}
	return t.Format("2006-01-02")
}

// counts says how many threads wait for the owner, without the open one.
func (m *model) counts(except int64) string {
	var needs, unread int
	for _, t := range m.threads {
		if t.ID == except {
			continue
		}
		switch rank(t) {
		case 0, 1:
			needs++
		case 2:
			unread++
		}
	}
	var parts []string
	if needs > 0 {
		verb := "need"
		if needs == 1 {
			verb = "needs"
		}
		parts = append(parts, fmt.Sprintf("%d %s you", needs, verb))
	}
	if unread > 0 {
		parts = append(parts, fmt.Sprintf("%d unread", unread))
	}
	return strings.Join(parts, ", ")
}

func (m *model) viewList(width, height int) []string {
	lines := []string{m.sides(bold.Render("Threads"), m.counts(0), width), ""}
	room := height - len(lines)
	if len(m.threads) == 0 {
		hint := "Loading …"
		if m.loaded {
			hint = "There are no threads yet. n starts one."
		}
		return append(lines, m.fit(hint, width))
	}

	var body []string
	from, to, last := 0, 0, ""
	for _, t := range m.threads {
		start := len(body)
		if h := headings[rank(t)]; h != last {
			if last != "" {
				body = append(body, "")
			}
			body, last = append(body, faint.Render(h)), h
		}
		chosen := t.ID == m.cursor
		paint := func(st style, s string) string {
			if chosen && m.at == inList {
				return s
			}
			return st.Render(s)
		}
		var badges []string
		if _, ok := m.drafts[replyDraft(t.ID)]; ok {
			badges = append(badges, paint(bold, "not sent"))
		}
		if t.NeedsOwner {
			badges = append(badges, paint(alert, "needs you"))
		}
		if t.State != store.ThreadOpen {
			st := faint
			if t.State == store.ThreadPaused {
				st = alert
			}
			badges = append(badges, paint(st, string(t.State)))
		}
		if t.Unread > 0 {
			badges = append(badges, paint(fresh, fmt.Sprintf("%d new", t.Unread)))
		}
		if n := m.unseen(t); n > 0 {
			badges = append(badges, paint(plain, fmt.Sprintf("%d not seen", n)))
		}
		badges = append(badges, paint(faint, m.people(t.Participants)))
		title := fmt.Sprintf("t%d %s", t.ID, text.Clean(t.Title))
		if rank(t) < 3 {
			title = paint(bold, title)
		}
		first := m.sides(title, paint(faint, m.when(t.LastAt)), width-3) + " "
		second := m.fit("  "+strings.Join(badges, "  "), width-2)
		switch {
		case chosen && m.at == inList:
			first, second = reverse.Render("▌ "+first), reverse.Render("▌ "+second)
		case chosen:
			first, second = "▌ "+first, "▌ "+second
		default:
			first, second = "  "+first, "  "+second
		}
		body = append(body, first, second)
		if chosen {
			from, to = start, len(body)
		}
	}
	// The cursor stays in the middle where possible.
	top := min(max(0, (from+to-room)/2), max(0, len(body)-room))
	return append(lines, body[top:min(len(body), top+room)]...)
}
