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

// margin is the space to the left of a message. It holds the mark of the chosen one.
const margin = 2

// readRetry is the time between two tries to mark messages as read when the database refuses it.
const readRetry = 5 * time.Second

// chat is the open conversation and what of it is on the screen.
type chat struct {
	id     int64
	loaded bool
	detail store.ThreadDetail

	// unread holds the messages for the owner that are not read. fresh also keeps those that were
	// read since the thread was opened, so that "new" does not vanish while it is being read.
	unread, fresh map[int64]bool
	// shown counts the lines of an unread message that were on the screen, from its first line and
	// without a gap. seen holds the messages that were on it completely, marking those that are being
	// marked as read.
	shown         map[int64]int
	seen, marking map[int64]bool

	// The drawn messages. blocks[i] is where message i begins and ends in lines.
	lines   []string
	blocks  []span
	bodies  map[int64][]text.Row
	width   int
	changed bool

	top, height int
	// follow keeps the end in view when something is added, but it never moves past the message hold.
	// That is where the messages begin that the owner has not seen. skipped is the last message that
	// was there when the owner went to the end or had seen everything.
	follow        bool
	hold, skipped int64
	chosen        int64
}

// span is where a message begins, where its text begins and where it ends.
type span struct{ from, body, to int }

func newChat(id int64) chat {
	return chat{id: id, unread: map[int64]bool{}, fresh: map[int64]bool{}, shown: map[int64]int{}, seen: map[int64]bool{}, marking: map[int64]bool{},
		bodies: map[int64][]text.Row{}, follow: true}
}

func (m *model) open(id int64) tea.Cmd {
	m.at, m.cursor = inChat, id
	if m.chat.id == id {
		return nil
	}
	m.chat, m.reply = newChat(id), nil
	return m.load(true)
}

func (m *model) closeChat() {
	m.at = inList
	if !m.wide() {
		m.chat, m.reply = chat{}, nil
	}
}

// update takes over what was loaded. looked is how many messages the owner has looked at. It counts for
// those that were not sent to the owner.
func (c *chat) update(d store.ThreadDetail, me string, looked int) {
	last, waiting := c.last(), c.waiting(me, looked)
	c.detail, c.loaded, c.changed = d, true, true
	clear(c.unread)
	for _, v := range d.Messages {
		for _, r := range v.Deliveries {
			if r.To == me && r.ReadAt == nil {
				c.unread[v.ID], c.fresh[v.ID] = true, true
			}
		}
	}
	// What the owner has not seen yet keeps its place. Only when there is no such message the first new
	// one gets it.
	if waiting == 0 && c.last() > last {
		c.skipped = last
		c.hold = c.waiting(me, looked)
	}
}

func (c *chat) last() int64 {
	if n := len(c.detail.Messages); n > 0 {
		return c.detail.Messages[n-1].ID
	}
	return 0
}

// waiting is the first message after skipped that the owner has not seen completely, or 0.
func (c *chat) waiting(me string, looked int) int64 {
	for i, v := range c.detail.Messages {
		sent := slices.ContainsFunc(v.Deliveries, func(r store.Delivery) bool { return r.To == me })
		if v.ID > c.skipped && v.From != me && (sent && c.unread[v.ID] && !c.seen[v.ID] || !sent && i >= looked) {
			return v.ID
		}
	}
	return 0
}

func (c *chat) index(id int64) int {
	return slices.IndexFunc(c.detail.Messages, func(v store.Message) bool { return v.ID == id })
}

func (c *chat) end() int { return max(0, len(c.lines)-c.height) }

// scroll moves by lines and stops at both ends.
func (c *chat) scroll(by int) {
	c.top = min(max(0, c.top+by), c.end())
	if c.follow = c.top == c.end(); c.follow {
		c.hold, c.skipped = 0, c.last()
	}
}

// step chooses the next or the previous message and brings its first line to the top.
func (c *chat) step(by int) {
	if len(c.blocks) == 0 {
		return
	}
	i := c.index(c.chosen)
	switch {
	case i >= 0:
		i += by
	case by > 0:
		if i = slices.IndexFunc(c.blocks, func(b span) bool { return b.from > c.top }); i < 0 {
			i = len(c.blocks)
		}
	default:
		for i = len(c.blocks) - 1; i > 0 && c.blocks[i].from >= c.top; i-- {
		}
	}
	if i >= len(c.blocks) {
		c.chosen = 0
		c.scroll(len(c.lines))
		return
	}
	i = max(i, 0)
	c.chosen = c.detail.Messages[i].ID
	c.scroll(c.blocks[i].from - c.top)
}

// target is the message that a reply answers: the chosen one, otherwise the newest from somebody else.
func (c *chat) target(me string) int64 {
	if c.chosen != 0 {
		return c.chosen
	}
	for _, v := range slices.Backward(c.detail.Messages) {
		if v.From != me {
			return v.ID
		}
	}
	return 0
}

// arrange draws the conversation again when it or its size changed and keeps the place.
func (m *model) arrange() {
	c := &m.chat
	if c.id == 0 || !c.loaded || m.tooSmall() {
		return
	}
	width, height := m.chatSize()
	if c.changed || width != c.width {
		message, offset := 0, c.top
		for i, b := range c.blocks {
			if b.from <= c.top {
				message, offset = i, c.top-b.from
			}
		}
		old, bodies, resized := c.blocks, c.bodies, width != c.width
		if resized {
			c.bodies = map[int64][]text.Row{}
		}
		c.width, c.changed = width, false
		m.draw(c)
		if resized {
			// Another width breaks the text at other places. The first line on the screen and how far a
			// long message was shown keep their place in the text.
			moved := func(i, lines int) int {
				id, head := c.detail.Messages[i].ID, old[i].body-old[i].from
				if lines < head {
					return lines
				}
				return c.blocks[i].body - c.blocks[i].from + rowsWithin(c.bodies[id], letters(bodies[id][:lines-head]))
			}
			for i := range old {
				if id := c.detail.Messages[i].ID; c.shown[id] > 0 {
					c.shown[id] = moved(i, c.shown[id])
				}
			}
			if message < len(old) {
				offset = moved(message, min(offset, old[message].to-old[message].from))
			}
		}
		if message < len(c.blocks) {
			b := c.blocks[message]
			c.top = b.from + min(offset, b.to-b.from)
		}
	}
	c.height = height
	if c.follow {
		c.top = c.end()
		if i := c.index(c.hold); i >= 0 {
			c.top = min(c.top, c.blocks[i].from)
		}
	}
	c.top = min(c.top, c.end())
}

// letters counts what a body shows apart from spaces. No width changes that number.
func letters(rows []text.Row) int {
	n := 0
	for _, r := range rows {
		for _, v := range r.Text {
			if v != ' ' {
				n++
			}
		}
	}
	return n
}

// rowsWithin counts the rows that lie completely within the first n letters.
func rowsWithin(rows []text.Row, n int) int {
	for i := range rows {
		if n -= letters(rows[i : i+1]); n < 0 {
			return i
		}
	}
	return len(rows)
}

func (m *model) draw(c *chat) {
	c.lines, c.blocks = nil, nil
	room := c.width - margin
	for _, v := range c.detail.Messages {
		from := len(c.lines)
		name := sender.Render(v.From)
		if v.From == m.me.Name {
			name = bold.Render("you")
		}
		info := []string{fmt.Sprintf("m%d", v.ID), m.when(v.SentAt)}
		if v.ReplyTo != 0 {
			info = append(info, fmt.Sprintf("answers m%d", v.ReplyTo))
		}
		head := name + "  " + faint.Render(strings.Join(info, "  "))
		if v.NeedsOwner {
			head += "  " + alert.Render("needs you")
		}
		for _, r := range v.Deliveries {
			if r.To == m.me.Name && r.AckedAt != nil {
				head += "  " + faint.Render("acknowledged")
			}
		}
		if c.fresh[v.ID] {
			head += "  " + fresh.Render("new")
		}
		c.lines = append(c.lines, m.cut(head, room))
		if v.From == m.me.Name {
			for _, l := range text.BreakLine(text.Receipts(v.Deliveries), room, m.cells, true) {
				c.lines = append(c.lines, faint.Render(l))
			}
		}
		body, ok := c.bodies[v.ID]
		if !ok {
			body = text.Wrap(v.Body, room, m.cells)
			c.bodies[v.ID] = body
		}
		start := len(c.lines)
		for _, r := range body {
			if r.Code {
				r.Text = code.Render(r.Text)
			}
			c.lines = append(c.lines, r.Text)
		}
		c.blocks = append(c.blocks, span{from, start, len(c.lines)})
		c.lines = append(c.lines, "")
	}
	// The empty line after the last message is not worth scrolling to.
	c.lines = c.lines[:max(0, len(c.lines)-1)]
}

// markShown marks the messages as read whose every line was on the screen. A long message counts
// after the owner scrolled through it, a jump over it does not count.
func (m *model) markShown() tea.Cmd {
	c := &m.chat
	if c.id == 0 || !c.loaded || m.blurred || m.help || m.ask != nil || m.tooSmall() || !m.chatVisible() {
		return nil
	}
	var ids []int64
	for i, v := range c.detail.Messages {
		if c.blocks[i].to <= c.top+c.height {
			m.looked[c.id] = max(m.looked[c.id], i+1)
		}
		if !c.unread[v.ID] || c.marking[v.ID] {
			continue
		}
		b := c.blocks[i]
		if from, to := max(c.top, b.from)-b.from, min(c.top+c.height, b.to)-b.from; from <= c.shown[v.ID] && to > c.shown[v.ID] {
			c.shown[v.ID] = to
		}
		if c.seen[v.ID] = c.seen[v.ID] || c.shown[v.ID] >= b.to-b.from; c.seen[v.ID] {
			ids = append(ids, v.ID)
		}
	}
	if len(ids) == 0 || m.opt.Now().Before(m.readAgain) {
		return nil
	}
	for _, id := range ids {
		c.marking[id] = true
	}
	marking := c.marking // the owner may open another thread meanwhile
	return m.start(m.change(func() doneMsg {
		_, err := m.store.Read(m.ctx, m.me, ids)
		if isGone(err) {
			err = nil // deleted meanwhile, the next load notices it
		}
		return doneMsg{after: func(m *model) tea.Cmd {
			if err == nil {
				m.readAgain = time.Time{}
				return nil
			}
			if m.readAgain.IsZero() {
				m.warn("Cannot mark as read, trying again: %v", err)
			}
			m.readAgain = m.opt.Now().Add(readRetry)
			for _, id := range ids {
				delete(marking, id)
			}
			return nil
		}}
	}))
}

func (m *model) chatKey(key string) tea.Cmd {
	c := &m.chat
	switch key {
	case "esc", "left", "h", "q":
		m.closeChat()
	case "up", "k":
		c.scroll(-1)
	case "down", "j":
		c.scroll(1)
	case "pgup", "ctrl+b":
		c.scroll(1 - c.height)
	case "pgdown", "ctrl+f", "space":
		c.scroll(c.height - 1)
	case "ctrl+u":
		c.scroll(-c.height / 2)
	case "ctrl+d":
		c.scroll(c.height / 2)
	case "home", "g":
		c.scroll(-c.top)
	case "end", "G":
		c.chosen = 0
		c.scroll(len(c.lines))
	case "J", "shift+down":
		c.step(1)
	case "K", "shift+up":
		c.step(-1)
	case "enter", "r":
		m.startReply()
	case "t":
		return m.take(c)
	case "a":
		return m.acknowledge(c)
	default:
		return m.common(key, c.id)
	}
	return nil
}

func (m *model) take(c *chat) tea.Cmd {
	id := c.id
	if t, ok := m.thread(id); ok && t.Joined {
		m.say("You take part in t%d already.", id)
		return nil
	}
	return m.start(m.change(func() doneMsg {
		return doneMsg{notice: fmt.Sprintf("You take part in t%d now and get its new messages.", id), err: m.store.Enter(m.ctx, m.me, id)}
	}))
}

// acknowledge is for the chosen message or for everything the owner read in this thread.
func (m *model) acknowledge(c *chat) tea.Cmd {
	var ids []int64
	for _, v := range c.detail.Messages {
		for _, r := range v.Deliveries {
			if r.To == m.me.Name && r.AckedAt == nil && (v.ID == c.chosen || c.chosen == 0 && r.ReadAt != nil) {
				ids = append(ids, v.ID)
			}
		}
	}
	if len(ids) == 0 {
		m.say("There is nothing to acknowledge here.")
		return nil
	}
	return m.start(m.change(func() doneMsg {
		what := fmt.Sprintf("Acknowledged %d messages.", len(ids))
		if len(ids) == 1 {
			what = fmt.Sprintf("Acknowledged m%d.", ids[0])
		}
		return doneMsg{notice: what, err: m.store.Ack(m.ctx, m.me, ids)}
	}))
}

// notes are the lines under the conversation that explain its state.
func (m *model) notes() []string {
	c := &m.chat
	if !c.loaded {
		return nil
	}
	var notes []string
	switch c.detail.State {
	case store.ThreadPaused:
		notes = append(notes, alert.Render("Paused")+" after too many messages without you. c or a reply continues it.")
	case store.ThreadDone:
		notes = append(notes, faint.Render("Done. c or a reply opens it again."))
	}
	if !slices.Contains(c.detail.Participants, m.me.Name) {
		notes = append(notes, faint.Render("You do not take part. t joins, a reply joins too."))
	}
	if d, ok := m.drafts[replyDraft(c.id)]; ok && m.reply == nil {
		first, _, _ := strings.Cut(strings.TrimSpace(d.Body), "\n")
		notes = append(notes, bold.Render("Not sent: ")+first)
	}
	return notes
}

func (m *model) viewChat(width, height int) ([]string, *tea.Cursor) {
	c := &m.chat
	if c.id == 0 {
		return []string{"", m.fit(faint.Render("Choose a thread and press enter."), width)}, nil
	}
	if !c.loaded {
		return []string{m.fit(fmt.Sprintf("t%d", c.id), width), "", "Loading …"}, nil
	}
	below := 0
	for i, v := range c.detail.Messages {
		if c.unread[v.ID] && c.blocks[i].from >= c.top+c.height {
			below++
		}
	}
	right := ""
	if !m.wide() {
		if right = m.counts(c.id); right != "" {
			right = "elsewhere: " + right
		}
	}
	lines := []string{
		m.sides(bold.Render(fmt.Sprintf("t%d %s", c.id, text.Clean(c.detail.Title))), faint.Render(right), width),
		m.fit(faint.Render(m.people(c.detail.Participants)), width),
		m.position(below, width),
	}
	for i := range c.height {
		n := c.top + i
		if n >= len(c.lines) {
			lines = append(lines, "")
			continue
		}
		mark := "  "
		if at := c.index(c.chosen); at >= 0 && n >= c.blocks[at].from && n < c.blocks[at].to {
			mark = "▌ "
		}
		lines = append(lines, mark+c.lines[n])
	}
	for _, n := range m.notes() {
		lines = append(lines, m.cut(n, width))
	}
	var cursor *tea.Cursor
	if m.reply != nil {
		lines = append(lines, m.rule(m.replyTitle(), width))
		y := len(lines)
		lines = append(lines, m.reply.editor.view(width, m.replyHeight())...)
		cursor = m.reply.editor.cursor(0, y)
	}
	return lines, cursor
}

// position is the line above the messages. It says when there is more than the screen shows.
func (m *model) position(below, width int) string {
	c := &m.chat
	s := ""
	if c.top < c.end() {
		s = fmt.Sprintf("%d more lines below", c.end()-c.top)
		if below > 0 {
			s = fmt.Sprintf("%d new below", below)
		}
	}
	return m.rule(s, width)
}

func (m *model) rule(s string, width int) string {
	if s != "" {
		s = " " + m.cut(s, width-6) + " "
	}
	return faint.Render("──") + s + faint.Render(strings.Repeat("─", max(0, width-2-m.cells.StringWidth(s))))
}
