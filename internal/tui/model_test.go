package tui

import (
	"context"
	"database/sql"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/foobar-beer/agent-bridge/internal/config"
	"github.com/foobar-beer/agent-bridge/internal/store"
	"github.com/foobar-beer/agent-bridge/internal/wake"
)

// screen is the app on a real mailbox. The agents write through a second connection, as they do in
// other processes. There is no clock: a test calls tick.
type screen struct {
	*testing.T
	*model
	agents *store.Store
	dir    string
	now    time.Time
	quit   bool
	// held keeps commands instead of running them while hold is set.
	hold bool
	held []tea.Cmd
	// pinged holds the members of every request for pings.
	pinged []string
	// looks holds every report about the focus.
	looks []bool
}

func newScreen(t *testing.T) *screen {
	t.Parallel()
	s := &screen{T: t, dir: filepath.Join(t.TempDir(), "data"), now: time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)}
	s.agents = s.openStore()
	for _, name := range []string{"alpha", "beta", "gamma"} {
		_, err := s.agents.Join(t.Context(), store.JoinRequest{Name: name, Session: &store.SessionKey{Client: "test", ID: name}, Process: store.Process{PID: len(name)}})
		s.check(err)
	}
	return s
}

func (s *screen) openStore() *store.Store {
	s.Helper()
	db, err := store.Open(s.Context(), s.dir, store.Options{
		Config: config.Default(),
		Now:    func() time.Time { s.now = s.now.Add(time.Second); return s.now },
		// alpha and gamma have five letters, beta has four.
		Check: func(p store.Process) store.Presence {
			if p.PID == 4 {
				return store.Away
			}
			return store.Live
		},
	})
	s.check(err)
	s.Cleanup(func() { db.Close() })
	return db
}

// start runs the app at 80x24. It can be called again, which is a restart.
func (s *screen) start() *screen {
	s.Helper()
	db := s.openStore()
	owner, err := db.MemberByName(s.Context(), "owner")
	s.check(err)
	drafts, err := db.Drafts()
	s.check(err)
	s.model = newModel(s.Context(), Options{Store: db, Owner: owner, Now: func() time.Time { return s.now }, MembersEvery: time.Second,
		Ping: func(ctx context.Context, members []string, since time.Time) []store.Ping {
			s.pinged = append(s.pinged, strings.Join(members, " "))
			list, err := db.Pings(ctx, members, since)
			s.check(err)
			return list
		},
		CatchUp: func(context.Context) {},
		Look:    func(_ context.Context, looks bool) error { s.looks = append(s.looks, looks); return nil }}, drafts)
	s.model.tick = func() tea.Cmd { return nil }
	s.quit = false
	s.do(s.model.Init())
	s.resize(80, 24)
	return s
}

func (s *screen) check(err error) {
	s.Helper()
	if err != nil {
		s.Fatal(err)
	}
}

// do runs a command and everything that follows from it.
func (s *screen) do(cmd tea.Cmd) {
	s.Helper()
	if cmd == nil {
		return
	}
	if s.hold {
		s.held = append(s.held, cmd)
		return
	}
	switch msg := cmd().(type) {
	case nil:
	case tea.BatchMsg:
		for _, c := range msg {
			s.do(c)
		}
	case tea.QuitMsg:
		s.quit = true
	default:
		s.send(msg)
	}
}

func (s *screen) send(msg tea.Msg) {
	s.Helper()
	_, cmd := s.model.Update(msg)
	s.do(cmd)
}

// step runs what is held and holds what follows from it.
func (s *screen) step() {
	s.Helper()
	held := s.held
	s.held = nil
	for _, cmd := range held {
		if msg := cmd(); msg != nil {
			s.send(msg)
		}
	}
}

func (s *screen) release() {
	s.Helper()
	held := s.held
	s.hold, s.held = false, nil
	for _, cmd := range held {
		s.do(cmd)
	}
}

func (s *screen) clock()          { s.Helper(); s.send(tickMsg{}) }
func (s *screen) resize(w, h int) { s.Helper(); s.send(tea.WindowSizeMsg{Width: w, Height: h}) }

var special = map[string]rune{"enter": tea.KeyEnter, "esc": tea.KeyEscape, "tab": tea.KeyTab, "up": tea.KeyUp, "down": tea.KeyDown,
	"pgup": tea.KeyPgUp, "pgdown": tea.KeyPgDown, "backspace": tea.KeyBackspace, "f1": tea.KeyF1}

func (s *screen) press(keys ...string) {
	s.Helper()
	for _, k := range keys {
		var key tea.Key
		name, ctrl := strings.CutPrefix(k, "ctrl+")
		switch code, ok := special[name]; {
		case ok:
			key.Code = code
		case name == "space":
			key = tea.Key{Code: ' ', Text: " "}
		default:
			key = tea.Key{Code: []rune(name)[0], Text: name}
		}
		if ctrl {
			key.Mod, key.Text = tea.ModCtrl, ""
		}
		if got := tea.KeyPressMsg(key).String(); got != k {
			s.Fatalf("the key %q is %q", k, got)
		}
		s.send(tea.KeyPressMsg(key))
	}
}

func (s *screen) write(text string) {
	s.Helper()
	for _, r := range text {
		switch r {
		case ' ':
			s.press("space")
		case '\n':
			s.press("enter")
		default:
			s.press(string(r))
		}
	}
}

// text is what is on the screen.
func (s *screen) text() string {
	content, _ := s.model.screen()
	return ansi.Strip(content)
}

func (s *screen) shows(parts ...string) {
	s.Helper()
	at, all := 0, s.text()
	for _, p := range parts {
		i := strings.Index(all[at:], p)
		if i < 0 {
			s.Fatalf("the screen does not show %q (in the order of %q):\n%s", p, parts, all)
		}
		at += i + len(p)
	}
}

func (s *screen) hides(parts ...string) {
	s.Helper()
	for _, p := range parts {
		if strings.Contains(s.text(), p) {
			s.Fatalf("the screen shows %q:\n%s", p, s.text())
		}
	}
}

func (s *screen) member(name string) store.Member {
	s.Helper()
	m, err := s.agents.MemberByName(s.Context(), name)
	s.check(err)
	return m
}

func (s *screen) post(from string, req store.SendRequest) store.SendResult {
	s.Helper()
	req.From = s.member(from)
	r, err := s.agents.Send(s.Context(), req)
	s.check(err)
	return r
}

func (s *screen) thread(id int64) store.ThreadDetail {
	s.Helper()
	d, err := s.agents.Thread(s.Context(), id)
	s.check(err)
	return d
}

// unread lists what the owner has not read according to the database.
func (s *screen) unread() []int64 {
	s.Helper()
	items, err := s.agents.Inbox(s.Context(), s.member("owner"), false)
	s.check(err)
	ids := []int64{}
	for _, v := range items {
		ids = append(ids, v.ID)
	}
	return ids
}

func (s *screen) same(what string, got, want any) {
	s.Helper()
	if fmt.Sprint(got) != fmt.Sprint(want) {
		s.Fatalf("%s: got %v, want %v\n%s", what, got, want, s.text())
	}
}

func numbered(n int) string {
	var b strings.Builder
	for i := range n {
		fmt.Fprintf(&b, "line-%03d\n", i+1)
	}
	return b.String()
}

func TestTheListPutsWhatNeedsTheOwnerFirst(t *testing.T) {
	s := newScreen(t)
	s.post("alpha", store.SendRequest{To: []string{"owner"}, Title: "Needed", Body: "x", NeedsOwner: true})
	s.post("alpha", store.SendRequest{To: []string{"owner"}, Title: "Mail one", Body: "x"})
	runaway := s.post("alpha", store.SendRequest{To: []string{"beta"}, Title: "Runaway", Body: "x"})
	for range 19 {
		s.post("beta", store.SendRequest{ThreadID: runaway.ThreadID, Body: "x"})
	}
	s.post("alpha", store.SendRequest{To: []string{"owner"}, Title: "Mail two", Body: "x"})
	s.post("alpha", store.SendRequest{To: []string{"beta"}, Title: "Old talk", Body: "x"})
	s.post("alpha", store.SendRequest{To: []string{"beta"}, Title: "New talk", Body: "x"})
	s.start()
	s.shows("Threads", "2 need you, 2 unread", "NEEDS YOU", "Needed", "needs you  1 new  you, alpha (live)",
		"Runaway", "paused  alpha (live), beta (away)", "UNREAD", "Mail two", "Mail one", "OTHER THREADS", "New talk", "Old talk")

	// A request to a thread that the owner takes no part in comes to the top by itself.
	s.post("beta", store.SendRequest{ThreadID: 5, Body: "x", NeedsOwner: true})
	s.clock()
	s.shows("3 need you", "NEEDS YOU", "Old talk", "Needed", "Runaway", "UNREAD", "OTHER THREADS", "New talk")
	s.same("the list still has the cursor on", s.cursor, 1)
}

func TestReadingAloneDoesNotSettleWhatNeedsTheOwner(t *testing.T) {
	s := newScreen(t)
	s.post("alpha", store.SendRequest{To: []string{"beta"}, Title: "Domain", Body: "com or dev?", NeedsOwner: true})
	s.post("beta", store.SendRequest{ThreadID: 1, Body: "which one?", NeedsOwner: true})
	s.start()
	s.press("enter", "esc")
	s.same("unread", s.unread(), []int64{})
	s.shows("NEEDS YOU", "Domain", "needs you")
	s.press("enter", "a", "esc")
	s.shows("OTHER THREADS", "Domain")
	s.hides("NEEDS YOU")
	if d := s.thread(1).Messages[0].Deliveries[1]; d.To != "owner" || d.AckedAt == nil {
		t.Errorf("the message is not acknowledged: %+v", d)
	}
}

func TestANewMessageAppearsWithoutAKey(t *testing.T) {
	s := newScreen(t)
	s.post("alpha", store.SendRequest{To: []string{"owner"}, Title: "Talk", Body: "first text"})
	s.start()
	s.press("enter")
	s.shows("t1 Talk", "you, alpha (live)", "alpha", "first text")
	s.post("beta", store.SendRequest{ThreadID: 1, Body: "second text"})
	s.hides("second text")
	s.clock()
	s.shows("you, alpha (live), beta (away)", "first text", "beta", "m2", "new", "second text")
	s.same("unread", s.unread(), []int64{})
}

func TestOnlyWhatWasShownIsRead(t *testing.T) {
	s := newScreen(t)
	s.post("alpha", store.SendRequest{To: []string{"owner"}, Title: "Short", Body: "short text"})
	s.start()
	s.clock()
	s.same("unread after the list", s.unread(), []int64{1})

	// Nobody looks at a window without the focus. The help covers the text.
	s.send(tea.BlurMsg{})
	s.press("enter")
	s.shows("short text")
	s.same("unread without the focus", s.unread(), []int64{1})
	s.press("?")
	s.send(tea.FocusMsg{})
	s.same("unread under the help", s.unread(), []int64{1})
	// There is no notification while the app has the focus.
	s.same("reports about the focus", s.looks, []bool{false, true})
	s.press("esc")
	s.same("unread after it was shown", s.unread(), []int64{})
	s.press("esc")

	// A long message starts at its first line, also when others follow. It is read at its last line.
	s.post("alpha", store.SendRequest{ThreadID: 1, Body: numbered(60)})
	s.post("alpha", store.SendRequest{ThreadID: 1, Body: "the end"})
	s.press("enter")
	s.shows("1 new below", "m2", "line-001")
	s.hides("line-060")
	s.press("pgdown", "pgdown")
	s.same("unread in the middle", s.unread(), []int64{2, 3})
	s.press("pgdown", "pgdown")
	s.shows("line-060", "the end")
	s.same("unread at the end", s.unread(), []int64{})
}

func TestAJumpDoesNotReadWhatItPasses(t *testing.T) {
	s := newScreen(t)
	s.post("alpha", store.SendRequest{To: []string{"owner"}, Title: "Long", Body: numbered(100)})
	s.post("alpha", store.SendRequest{ThreadID: 1, Body: "the end"})
	s.start()
	s.press("enter", "G")
	s.clock()
	s.shows("line-100", "the end")
	s.same("unread after the jump", s.unread(), []int64{1})
	s.press("g", "pgdown", "pgdown", "pgdown", "pgdown", "pgdown", "pgdown")
	s.same("unread after scrolling", s.unread(), []int64{})
}

func TestALongNewMessageDoesNotRunThrough(t *testing.T) {
	s := newScreen(t)
	s.post("alpha", store.SendRequest{To: []string{"owner"}, Title: "Talk", Body: "first text"})
	s.start()
	s.press("enter")
	s.post("alpha", store.SendRequest{ThreadID: 1, Body: numbered(50)})
	s.clock()
	s.clock()
	s.shows("m2", "line-001", "line-010")
	s.same("unread", s.unread(), []int64{2})

	// Who scrolled up stays there.
	s.press("G", "g")
	s.post("alpha", store.SendRequest{ThreadID: 1, Body: "third text"})
	s.clock()
	s.shows("1 new below", "first text", "line-001")
}

// Several messages that are together longer than the screen must not run through either.
func TestTheViewStaysWhereTheUnreadBegins(t *testing.T) {
	six := func(s *screen) {
		s.Helper()
		for i := range 6 {
			s.post("alpha", store.SendRequest{ThreadID: 1, Body: fmt.Sprintf("text %d", i+2) + strings.Repeat("\nmore", 7)})
		}
	}
	// 20 lines of the screen are for messages, which is just enough for m2 and m3.
	stays := func(s *screen) {
		s.Helper()
		for range 3 {
			s.clock()
			s.shows("4 new below", "m2", "text 2", "m3", "text 3")
			s.hides("text 5")
			s.same("unread", s.unread(), []int64{4, 5, 6, 7})
		}
		s.press("pgdown")
		s.clock()
		s.shows("text 4", "more", "text 5")
		s.same("unread after a page", s.unread(), []int64{6, 7})
		s.press("pgdown", "pgdown")
		s.same("unread at the end", s.unread(), []int64{})
		s.post("alpha", store.SendRequest{ThreadID: 1, Body: "short"})
		s.clock()
		s.shows("text 7", "m8", "short")
		s.same("unread after a short one", s.unread(), []int64{})
	}
	begin := func(t *testing.T) *screen {
		s := newScreen(t)
		s.post("alpha", store.SendRequest{To: []string{"owner"}, Title: "Talk", Body: "text 1"})
		return s
	}
	t.Run("on opening", func(t *testing.T) {
		s := begin(t).start()
		s.press("enter", "esc")
		six(s)
		s.clock()
		s.press("enter")
		stays(s)
	})
	t.Run("when the focus returns", func(t *testing.T) {
		s := begin(t).start()
		s.press("enter")
		s.send(tea.BlurMsg{})
		six(s)
		s.clock()
		s.same("unread without the focus", len(s.unread()), 6)
		s.send(tea.FocusMsg{})
		stays(s)
	})
	t.Run("while watching the end", func(t *testing.T) {
		s := begin(t).start()
		s.press("enter")
		six(s)
		stays(s)
	})
	t.Run("between agents", func(t *testing.T) {
		s := newScreen(t).start()
		s.post("alpha", store.SendRequest{To: []string{"beta"}, Title: "Talk", Body: "text 1"})
		s.clock()
		s.press("enter")
		six(s)
		s.clock()
		s.clock()
		s.shows("m2", "text 2", "text 3")
		s.hides("text 5")
		s.press("esc")
		s.shows("4 not seen")
	})
}

func TestAResizeKeepsWhatWasRead(t *testing.T) {
	s := newScreen(t)
	var words strings.Builder
	for i := range 700 {
		fmt.Fprintf(&words, "word-%03d ", i)
		if i%100 == 99 {
			words.WriteString("\n\n")
		}
	}
	s.post("alpha", store.SendRequest{To: []string{"owner"}, Title: "Talk", Body: words.String()})
	s.start()
	s.press("enter", "pgdown")
	s.resize(50, 20)
	s.press("pgdown")
	s.resize(160, 24)
	s.resize(70, 30)
	s.same("unread in the middle", s.unread(), []int64{1})
	for range 5 {
		s.press("pgdown")
	}
	s.shows("word-699")
	s.same("unread at the end", s.unread(), []int64{})

	// What was passed over is still not read.
	s.post("alpha", store.SendRequest{ThreadID: 1, Body: words.String()})
	s.clock()
	s.press("G")
	s.resize(50, 20)
	s.press("G")
	s.resize(120, 24)
	s.shows("word-699")
	s.same("unread after a jump", s.unread(), []int64{2})
}

func TestAReadThatFailsIsTriedAgainLater(t *testing.T) {
	s := newScreen(t)
	s.post("alpha", store.SendRequest{To: []string{"owner"}, Title: "Talk", Body: "x"})
	db, err := sql.Open("sqlite", filepath.Join(s.dir, store.FileName))
	s.check(err)
	defer db.Close()
	run := func(q string) {
		t.Helper()
		_, err := db.Exec(q)
		s.check(err)
	}
	run("CREATE TRIGGER broken BEFORE UPDATE OF read_at ON deliveries BEGIN SELECT RAISE(ABORT, 'no space left'); END")
	s.start()
	s.press("enter")
	s.shows("Cannot mark as read, trying again", "no space left")
	s.now = s.now.Add(readRetry)
	s.press("K")
	s.clock()
	s.hides("no space left")
	run("DROP TRIGGER broken")
	s.clock()
	s.same("unread before the wait is over", s.unread(), []int64{1})
	s.now = s.now.Add(readRetry)
	s.clock()
	s.same("unread after the next try", s.unread(), []int64{})
}

func TestAReplyAnswersTheNewestOrTheChosenMessage(t *testing.T) {
	s := newScreen(t)
	s.post("alpha", store.SendRequest{To: []string{"owner", "beta"}, Title: "Talk", Body: "from alpha"})
	s.post("beta", store.SendRequest{ThreadID: 1, Body: "from beta", NeedsOwner: true})
	s.start()
	s.press("enter", "r")
	s.shows("Answer m2 from beta, goes to alpha, beta")
	s.write("two lines\nq and ? are text")
	s.press("ctrl+s")
	s.shows("you", "answers m2", "To alpha (not notified), beta (not notified)", "two lines", "q and ? are text", "Sent m3. No watcher, so not woken: alpha, beta")
	m := s.thread(1).Messages[2]
	s.same("the reply", []any{m.From, m.ReplyTo, m.Body}, []any{"owner", 2, "two lines\nq and ? are text"})
	items, err := s.agents.Inbox(t.Context(), s.member("beta"), false)
	s.check(err)
	s.same("the inbox of beta", len(items), 2)

	s.press("K", "K", "K", "r")
	s.shows("▌ alpha  m1", "Answer m1 from alpha")
	s.write("to the first")
	s.press("ctrl+s", "esc")
	s.same("the chosen message", s.thread(1).Messages[3].ReplyTo, 1)
	s.hides("needs you", "not sent")
}

// Fast typing must not turn into commands because the conversation is still loading.
func TestAReplyCanStartBeforeTheThreadIsLoaded(t *testing.T) {
	s := newScreen(t)
	s.post("alpha", store.SendRequest{To: []string{"owner"}, Title: "Talk", Body: "x"})
	s.start()
	s.hold = true
	s.press("enter", "r")
	s.write("done")
	s.release()
	s.shows("Answer m1 from alpha", "done")
}

func TestTheAppPingsAlsoWhenTheOwnerQuits(t *testing.T) {
	s := newScreen(t)
	s.post("alpha", store.SendRequest{To: []string{"beta"}, Title: "Talk", Body: "x"})
	method := wake.Method{Type: wake.Webhook, URL: "https://example.com/hook", Secret: "secret"}
	s.start()
	_, err := s.agents.SetPing(t.Context(), s.me, "beta", method, wake.Method{})
	s.check(err)
	beta, err := s.agents.MemberByName(t.Context(), "beta")
	s.check(err)
	_, _, _, err = s.agents.ProposePing(t.Context(), beta, wake.Method{Type: wake.Webhook, URL: "https://example.com/new"})
	s.check(err)
	s.do(s.loadMembers())
	s.shows("A ping waits for you, m shows it")
	s.press("m")
	s.shows("ping", "beta proposed how to wake it", "agent-bridge wake set beta --as owner")
	s.press("ctrl+a")
	s.shows("Away, but kept because a ping still wakes them: beta.")
	s.press("down", "ctrl+x")
	s.shows("Remove from the mailbox?", "beta, away, 1 unread message, its ping is deleted")
	s.press("n")
	s.press("esc", "enter", "r")
	s.write("text")
	s.press("ctrl+s")
	s.shows("Sent m2. No watcher, so not woken: alpha A ping for beta is on its way")

	// The app ends while the ping after a message is on its way.
	s.press("r")
	s.write("more")
	s.hold = true
	s.press("ctrl+s")
	s.step()
	s.press("esc", "q")
	s.shows("Finishing")
	s.release()
	s.same("the app ended after a message", s.quit, true)
	s.same("requests for pings", s.pinged, []string{"alpha beta", "alpha beta"})

	s.start()
	s.pinged = nil
	// Continuing a thread wakes too, also when the app ends right after it.
	s.press("d", "y")
	s.hold = true
	s.press("c", "y", "q")
	s.shows("Finishing")
	s.release()
	s.same("the app ended", s.quit, true)
	s.same("requests for pings", s.pinged, []string{"alpha beta owner"})
}

func TestUnsentTextIsKept(t *testing.T) {
	s := newScreen(t)
	s.post("alpha", store.SendRequest{To: []string{"owner"}, Title: "Talk", Body: "x"})
	s.start()
	s.press("enter", "r")
	s.write("half a thought")
	s.post("beta", store.SendRequest{ThreadID: 1, Body: "newer"})
	s.clock()
	s.shows("newer", "Answer m1", "half a thought")
	s.press("esc")
	s.shows("Not sent: half a thought")
	s.press("esc")
	s.shows("not sent")
	s.press("n", "space", "tab")
	s.write("My title")
	s.press("tab")
	s.write("My text")
	// The next two are what a stray key does.
	s.press("ctrl+c", "ctrl+c")
	s.same("the app ended", s.quit, true)
	s.check(s.saveDrafts())

	s.start()
	s.shows("not sent")
	s.press("n")
	s.shows("To 1 of 3", "[x] alpha", "My title", "My text")
	s.press("esc", "enter", "r")
	s.shows("Answer m1", "half a thought")
	s.press("ctrl+s", "r")
	s.same("the text box after sending", s.model.reply.editor.text(), "")
	s.check(s.saveDrafts())
	drafts, err := s.agents.Drafts()
	s.check(err)
	s.same("drafts after sending", len(drafts), 1)
}

func TestTextThatCannotBeSentStays(t *testing.T) {
	s := newScreen(t)
	s.post("alpha", store.SendRequest{To: []string{"owner"}, Title: "Talk", Body: "x"})
	s.start()
	s.press("enter", "r", "space", "ctrl+s")
	s.shows("Answer m1", "the message is empty")
	s.write("now with text")
	// Nothing can change the text while it is on its way.
	s.hold = true
	s.press("ctrl+s", "x", "ctrl+s", "esc")
	s.shows("now with text")
	s.same("commands on their way", len(s.held) > 0, true)
	s.release()
	s.same("messages", len(s.thread(1).Messages), 2)
	s.same("the text", s.thread(1).Messages[1].Body, " now with text")
}

func TestTheAppEndsAfterTheMessageIsStored(t *testing.T) {
	s := newScreen(t)
	s.start()
	s.hold = true
	s.model.writes++
	s.press("q")
	s.hold = false
	s.held = nil
	s.same("ended early", s.quit, false)
	s.send(doneMsg{})
	s.same("ended", s.quit, true)
}

func TestUndo(t *testing.T) {
	s := newScreen(t)
	s.post("alpha", store.SendRequest{To: []string{"owner"}, Title: "Talk", Body: "x"})
	s.start()
	s.press("enter", "r")
	s.write("one two three")
	s.send(tea.PasteMsg{Content: " four\nfive"})
	s.press("ctrl+u")
	text := func() string { return s.model.reply.editor.text() }
	s.same("deleted", text(), "one two three four\n")
	s.press("ctrl+z")
	s.same("after one undo", text(), "one two three four\nfive")
	s.press("ctrl+z", "ctrl+z")
	s.same("after three", text(), "one two ")
	s.press("ctrl+y", "ctrl+y", "ctrl+y")
	s.same("after redo", text(), "one two three four\n")
	s.write("!")
	s.same("the draft", s.drafts["t1"].Body, "one two three four\n!")
	s.send(tea.PasteMsg{Content: strings.Repeat("\n", maxEditorLines)})
	s.shows("too long to paste")
	s.same("after the refused paste", text(), "one two three four\n!")
}

func TestStartAThreadAndWriteToEverybody(t *testing.T) {
	s := newScreen(t).start()
	s.shows("There are no threads yet")
	s.press("n")
	s.shows("New thread", "To 0 of 3", "NAME", "SESSION", "WATCHER", "[ ] alpha", "live", "no", "[ ] beta", "away")
	s.press("ctrl+s")
	s.shows("Choose who receives the message.")
	s.press("space", "down", "space", "ctrl+s")
	s.shows("A new thread needs a title.")
	s.write("Plan")
	s.press("enter")
	s.write("Line one\nLine two")
	s.press("ctrl+s")
	s.shows("t1 Plan", "you, alpha (live), beta (away)", "Line one", "Line two")
	s.same("participants", s.thread(1).Participants, []string{"alpha", "beta", "owner"})

	s.press("b")
	s.shows("Message everybody", "To 3 of 3")
	s.write("News")
	s.press("tab")
	s.write("Hello")
	s.press("ctrl+s")
	d := s.thread(2)
	s.same("everybody", d.Participants, []string{"alpha", "beta", "gamma", "owner"})
	s.same("delivered to", len(d.Messages[0].Deliveries), 3)
}

// A kept message to everybody is also for those who joined since.
func TestEverybodyMeansEverybodyWhenItIsSent(t *testing.T) {
	s := newScreen(t).start()
	join := func(name string) {
		t.Helper()
		_, err := s.agents.Join(t.Context(), store.JoinRequest{Name: name, Session: &store.SessionKey{Client: "test", ID: name}, Process: store.Process{PID: 5}})
		s.check(err)
	}
	s.press("b", "tab")
	s.write("Hello")
	s.press("tab", "tab", "esc")
	s.check(s.saveDrafts())
	join("delta")
	s.start()
	s.press("b")
	s.shows("To 4 of 4", "[x] delta", "Hello")
	s.write("News")
	s.press("up", "down", "space", "esc")
	join("epsilon")
	s.press("b")
	s.shows("To 4 of 5", "[x] alpha", "[ ] beta", "[x] epsilon", "News", "Hello")
	// This one joins when the list on the screen is already old.
	join("zeta")
	s.press("ctrl+s")
	s.same("participants", s.thread(1).Participants, []string{"alpha", "delta", "epsilon", "gamma", "owner", "zeta"})
}

func TestInviteAnAgentIntoAThread(t *testing.T) {
	s := newScreen(t)
	s.post("alpha", store.SendRequest{To: []string{"beta"}, Title: "Talk", Body: "the earlier text"})
	s.start()

	// Only those who do not take part yet are offered. The text names whoever is chosen.
	s.press("i")
	s.shows("Invite into t1 Talk", "You join it too. Everybody in it gets the message.", "To 0 of 1", "[ ] gamma", "Message", "I added you to this thread.")
	s.hides("Title", "alpha (", "beta")
	s.press("ctrl+s")
	s.shows("Choose who receives the message.")
	s.press("space")
	s.shows("[x] gamma", "gamma: I added you to this thread.")
	s.press("ctrl+s")
	s.shows("t1 Talk", "you, alpha (live), beta (away), gamma (live)", "gamma: I added you", "Sent m2.")
	s.same("participants", s.thread(1).Participants, []string{"alpha", "beta", "gamma", "owner"})
	s.same("asked for pings of", s.pinged, []string{"alpha beta gamma"})

	s.press("i")
	s.shows("Nobody is left to invite, every agent takes part in t1 already.")

	// From the conversation, with a text of the owner. It is kept until it is sent.
	s.post("alpha", store.SendRequest{To: []string{"owner"}, Title: "Second", Body: "x"})
	s.check(s.agents.Finish(t.Context(), s.member("alpha"), 2))
	s.press("esc")
	s.clock()
	s.press("g", "enter", "i")
	s.shows("Invite into t2 Second", "It is done, sending opens it again.", "To 0 of 2", "[ ] beta", "[ ] gamma")
	s.press("esc")
	s.same("a text of the app is no draft", len(s.drafts), 0)
	s.press("i", "a")
	s.shows("beta and gamma: I added you")
	s.press("tab")
	s.write(" Look at m3 first.")
	s.press("tab", "esc")
	s.shows("Not sent. The text is kept, i continues it.")
	s.check(s.saveDrafts())
	s.start()
	s.press("g", "i")
	s.shows("Invite into t2", "To 2 of 2", "join in here.", "Look at m3 first.")
	s.press("ctrl+s")
	s.shows("t2 Second", "Look at m3 first.")
	s.same("participants", s.thread(2).Participants, []string{"alpha", "beta", "gamma", "owner"})
	s.same("state", s.thread(2).State, store.ThreadOpen)
	s.same("drafts after sending", len(s.drafts), 0)
}

func TestTakePartWithoutWriting(t *testing.T) {
	s := newScreen(t)
	s.post("alpha", store.SendRequest{To: []string{"beta"}, Title: "Talk", Body: "x"})
	s.start()
	s.press("enter")
	s.shows("You do not take part. t joins")
	s.press("t")
	s.shows("you, alpha (live), beta (away)", "You take part in t1 now")
	s.hides("You do not take part")
	s.post("beta", store.SendRequest{ThreadID: 1, Body: "y"})
	s.press("esc")
	s.clock()
	s.shows("UNREAD", "Talk", "1 new")
	s.same("messages", len(s.thread(1).Messages), 2)
}

// The owner follows what agents write to each other without joining.
func TestATalkBetweenAgentsIsVisible(t *testing.T) {
	s := newScreen(t)
	s.post("alpha", store.SendRequest{To: []string{"beta"}, Title: "Old talk", Body: "x"})
	s.start()
	s.hides("not seen")

	// It is in the list from its first message and moves up with every new one.
	s.post("beta", store.SendRequest{To: []string{"gamma"}, Title: "New talk", Body: "first text"})
	s.clock()
	s.shows("OTHER THREADS", "New talk", "1 not seen  beta (away), gamma (live)", "Old talk")
	s.post("alpha", store.SendRequest{ThreadID: 1, Body: "y"})
	s.clock()
	s.shows("Old talk", "1 not seen", "New talk", "1 not seen")
	s.hides("UNREAD", "NEEDS YOU")

	s.press("down", "up", "up", "down", "enter")
	s.shows("t2 New talk", "first text", "You do not take part")
	s.post("gamma", store.SendRequest{ThreadID: 2, Body: "second text"})
	s.clock()
	s.shows("first text", "second text")
	d := s.thread(2)
	s.same("participants after watching", d.Participants, []string{"beta", "gamma"})
	for _, v := range d.Messages {
		for _, r := range v.Deliveries {
			if r.To == "owner" || r.ReadAt != nil || r.NotifiedAt != nil || r.AckedAt != nil {
				t.Errorf("watching changed the state of m%d: %+v", v.ID, r)
			}
		}
	}

	// Behind another window it is not seen.
	s.send(tea.BlurMsg{})
	s.post("gamma", store.SendRequest{ThreadID: 2, Body: "third text"})
	s.clock()
	s.press("esc")
	s.shows("New talk", "1 not seen", "Old talk", "1 not seen")
	s.send(tea.FocusMsg{})
	s.press("enter")
	s.shows("third text")
	s.press("r")
	s.write("Hello you two")
	s.press("ctrl+s")
	s.shows("you, beta (away), gamma (live)", "Hello you two")
	s.same("participants after writing", s.thread(2).Participants, []string{"beta", "gamma", "owner"})
	s.press("esc")
	s.shows("New talk", "you, beta (away), gamma (live)", "Old talk", "1 not seen")
}

func TestDoneAndContinueAskFirst(t *testing.T) {
	s := newScreen(t)
	s.post("alpha", store.SendRequest{To: []string{"beta"}, Title: "Loop", Body: "x"})
	for range 19 {
		s.post("beta", store.SendRequest{ThreadID: 1, Body: "x"})
	}
	s.start()
	s.press("c", "x")
	s.same("state after a stray key", s.thread(1).State, store.ThreadPaused)
	s.press("enter")
	s.shows("Paused after too many messages without you. c or a reply continues it.")
	s.press("c")
	s.shows("Continue t1? The held back messages wake the agents.")
	s.press("y")
	s.same("state", s.thread(1).State, store.ThreadOpen)
	s.hides("Paused")
	s.press("d", "enter")
	s.same("state after a stray enter", s.thread(1).State, store.ThreadOpen)
	s.press("d", "y")
	s.same("state", s.thread(1).State, store.ThreadDone)
	s.shows("Done. c or a reply opens it again.")
	s.press("d")
	s.shows("t1 is done already.")
	s.press("r")
	s.write("again")
	s.press("ctrl+s")
	s.same("state after a reply", s.thread(1).State, store.ThreadOpen)
}

func TestDeleteAThread(t *testing.T) {
	s := newScreen(t)
	s.post("alpha", store.SendRequest{To: []string{"beta"}, Title: "Between agents", Body: "x"})
	s.post("alpha", store.SendRequest{To: []string{"owner"}, Title: "Paused one", Body: "x"})
	for range 19 {
		s.post("beta", store.SendRequest{ThreadID: 2, Body: "x"})
	}
	s.post("alpha", store.SendRequest{To: []string{"owner"}, Title: "Done one", Body: "x"})
	s.check(s.agents.Finish(t.Context(), s.member("alpha"), 3))
	s.start()
	s.press("G")
	s.same("the cursor is on", s.cursor, 1)
	for _, key := range []string{"enter", "esc", "n", "D", "ctrl+x"} {
		s.press("ctrl+x")
		s.shows(`Delete t1 "Between agents" with 1 message for everybody? This cannot be undone.`, "y yes, any other key no")
		s.press(key)
		s.shows("Nothing was changed.")
	}
	s.press("ctrl+x", "y")
	s.shows("t1 is deleted.")
	s.hides("Between agents")

	// An open thread closes and its unsent text goes with it.
	s.press("g", "enter", "r")
	s.write("unsent")
	s.press("ctrl+x", "esc")
	s.same("ctrl+x while writing", s.ask == nil, true)
	s.press("ctrl+x")
	s.shows(`Delete t2 "Paused one" with 20 messages`)
	s.press("y")
	s.shows("Threads", "Done one", "t2 is deleted.")
	s.check(s.saveDrafts())
	drafts, err := s.agents.Drafts()
	s.check(err)
	s.same("drafts", len(drafts), 0)
	s.press("ctrl+x", "y")
	s.shows("There are no threads yet")
	s.press("ctrl+x")
	s.same("a question without a thread", s.ask == nil, true)
}

func TestAThreadIsDeletedElsewhere(t *testing.T) {
	s := newScreen(t)
	for i := range 4 {
		s.post("alpha", store.SendRequest{To: []string{"owner"}, Title: fmt.Sprintf("Talk %d", i+1), Body: "x"})
	}
	remove := func(id int64) {
		t.Helper()
		_, err := s.agents.Delete(t.Context(), s.member("owner"), id, false)
		s.check(err)
	}
	s.start()
	s.press("down")
	s.same("the cursor is on", s.cursor, 3)
	remove(3)
	s.clock()
	s.same("the cursor moves to the next one", s.cursor, 2)
	s.press("enter")
	remove(2)
	s.clock()
	s.shows("Threads", "Talk 1", "t2 was deleted.")
	s.same("the open thread", s.chat.id, 0)

	// Text that is being written stays on the screen and then becomes the draft of a new thread.
	s.press("G", "enter", "r")
	s.write("a long thought")
	remove(1)
	s.clock()
	s.shows("a long thought", "t1 was deleted. Esc keeps your text")
	s.press("ctrl+s")
	s.shows("a long thought", "t1 was deleted. Esc keeps your text")
	s.press("esc")
	s.shows("Threads", "Talk 4", "t1 was deleted. Your unsent text is in the draft of a new thread, n opens it.")
	s.press("n")
	s.shows("New thread", "a long thought")
	s.press("esc")

	// An answer that is not open is kept as well, below what is there, also over a restart.
	s.press("enter", "r")
	s.write("another one")
	s.press("esc", "esc")
	s.check(s.saveDrafts())
	remove(4)
	s.start()
	s.shows("t4 was deleted. Your unsent text")
	s.press("n")
	s.shows("a long thought", "another one")
	s.check(s.saveDrafts())
	drafts, err := s.agents.Drafts()
	s.check(err)
	s.same("drafts", len(drafts), 1)
}

func TestRemoveMembers(t *testing.T) {
	s := newScreen(t)
	s.post("alpha", store.SendRequest{To: []string{"beta"}, Title: "Kept", Body: "x"})
	s.post("beta", store.SendRequest{To: []string{"gamma"}, Title: "Shared", Body: "x"})
	s.post("alpha", store.SendRequest{To: []string{"gamma"}, Title: "Other", Body: "x"})
	s.start()
	s.press("m")
	s.shows("Members", "NAME", "CLIENT", "SESSION", "WATCHER", "UNREAD", "LAST SEEN", "▌ alpha", "live", "beta", "away", "gamma", "You: owner, no watcher")

	// Cancel is the default.
	s.press("down", "ctrl+x")
	s.shows("Remove from the mailbox?", "beta, away, 1 unread message", "Conversations that stay readable: 2", "y yes, t also delete the conversations")
	s.press("enter")
	s.shows("Nothing was changed.")
	s.press("ctrl+x", "t")
	s.shows("beta, away", "Delete these conversations for everybody? This cannot be undone.",
		`t1 "Kept" with 1 message, also with alpha`, `t2 "Shared" with 1 message, also with gamma`, "y yes, any other key no")
	s.press("t")
	s.shows("beta", "Nothing was changed.")

	s.press("ctrl+x", "y")
	s.shows("alpha", "▌ gamma", "Removed beta")
	s.same("the conversations", len(s.threads), 3)
	s.press("esc")
	s.shows("Shared", "beta (removed)", "Kept", "beta (removed)")
	s.press("b")
	s.shows("To 2 of 2")
	s.press("esc", "G", "enter", "r")
	s.shows("t1 Kept", "Answer m1 from alpha, goes to alpha ")
	s.press("esc", "m")

	// All that are away at once, with their conversations.
	_, err := s.agents.Join(t.Context(), store.JoinRequest{Name: "beta", Session: &store.SessionKey{Client: "test", ID: "new"}, Process: store.Process{PID: 4}})
	s.check(err)
	s.post("beta", store.SendRequest{To: []string{"alpha"}, Title: "Fresh", Body: "x"})
	s.press("ctrl+a")
	s.shows("beta, away", "Conversations that stay readable: 1")
	s.hides("gamma, ", "alpha, ")
	s.press("t")
	s.shows(`t4 "Fresh"`)
	s.press("y")
	s.shows("Deleted 1 conversation. Removed beta")
	s.press("ctrl+a")
	s.shows("No session is away.")
	s.press("G", "ctrl+x")
	s.shows("gamma, live, its session loses the name")
	s.press("y")
	s.hides("gamma ")
	s.press("esc")
	s.shows("t1 Kept")
}

// The mailbox changes between the question and the answer. Only what was on the screen may go.
func TestTheAnswerCountsOnlyForWhatWasShown(t *testing.T) {
	setUp := func(t *testing.T) *screen {
		s := newScreen(t)
		s.post("beta", store.SendRequest{To: []string{"alpha"}, Title: "First", Body: "x"})
		return s.start()
	}
	process := func(s *screen, name string, pid int) {
		s.Helper()
		_, err := s.agents.MemberBySession(s.Context(), store.SessionKey{Client: "test", ID: name}, store.Process{PID: pid})
		s.check(err)
	}

	t.Run("all that are away", func(t *testing.T) {
		s := setUp(t)
		s.press("m", "ctrl+a")
		s.shows("beta, away")
		s.post("gamma", store.SendRequest{To: []string{"alpha"}, Title: "Second", Body: "x"})
		process(s, "gamma", 4)
		s.press("t")
		s.hides("gamma, ", "t2")
		s.press("y")
		s.shows("Nothing was removed, because gamma is away too, t2 belongs to it too.", "beta, away", "gamma, away",
			"Delete these conversations", `t1 "First"`, `t2 "Second"`, "y yes, any other key no")
		s.same("messages", len(s.thread(1).Messages)+len(s.thread(2).Messages), 2)
		s.same("beta is still there", s.member("beta").Name, "beta")
		s.press("esc")
		s.shows("Nothing was changed.")
		s.press("ctrl+a", "t", "y")
		s.shows("Deleted 2 conversations. Removed beta, gamma")
	})
	t.Run("all that are away, but it came back", func(t *testing.T) {
		s := setUp(t)
		s.press("m", "ctrl+a")
		process(s, "beta", 5)
		s.press("y")
		s.shows("Nothing was removed, because beta came back, got a ping or was removed")
		s.same("a question without members", s.ask == nil, true)
		s.same("beta is still there", s.member("beta").Name, "beta")
	})
	t.Run("one member", func(t *testing.T) {
		s := setUp(t)
		s.press("m", "down", "ctrl+x", "t")
		s.shows(`t1 "First" with 1 message`)
		s.post("alpha", store.SendRequest{ThreadID: 1, Body: "y"})
		s.post("beta", store.SendRequest{To: []string{"alpha"}, Title: "Second", Body: "x"})
		s.press("y")
		s.shows("Nothing was removed, because beta has 1 unread message now, t1 has 1 new", "message, t2 belongs to it too.", "beta, away, 1 unread message",
			`t1 "First" with 2 messages`, `t2 "Second" with 1 message`)
		s.press("y")
		s.shows("Nothing was removed, because", "Delete these conversations", `t2 "Second"`, "y yes")
		s.same("messages", len(s.thread(1).Messages)+len(s.thread(2).Messages), 3)
		process(s, "beta", 5)
		s.now = s.now.Add(readFirst)
		s.press("y")
		s.shows("Nothing was removed, because beta is live now.", "beta, live, its session loses the name")
		s.now = s.now.Add(readFirst)
		s.press("y")
		s.shows("Deleted 2 conversations. Removed beta")
	})
	t.Run("one member without the conversations", func(t *testing.T) {
		s := setUp(t)
		s.press("m", "down", "ctrl+x")
		process(s, "beta", 5)
		s.press("y")
		s.shows("Nothing was removed, because beta is live now.", "beta, live", "Conversations that stay readable: 1", "t also delete")
		s.same("beta is still there", s.member("beta").Name, "beta")
	})
	t.Run("one thread", func(t *testing.T) {
		s := setUp(t)
		s.press("ctrl+x")
		s.shows(`Delete t1 "First" with 1 message for everybody?`)
		s.post("alpha", store.SendRequest{ThreadID: 1, Body: "y"})
		s.press("y")
		s.shows("Nothing was deleted, because t1 has 1 new message.", `Delete t1 "First" with 2 messages for everybody?`)
		s.press("y")
		s.shows("Nothing was deleted, because", `Delete t1 "First" with 2 messages`, "y yes")
		s.same("messages", len(s.thread(1).Messages), 2)
		s.now = s.now.Add(readFirst)
		s.press("y")
		s.shows("There are no threads yet", "t1 is deleted.")
	})
}

// The last conversation in the list has to be readable before it is deleted.
func TestALongQuestionScrolls(t *testing.T) {
	s := newScreen(t)
	for i := range 40 {
		s.post("beta", store.SendRequest{To: []string{"alpha"}, Title: fmt.Sprintf("Talk number %d", i+1), Body: "x"})
	}
	s.start()
	s.press("m", "down", "ctrl+x", "t")
	s.shows(`t1 "Talk number 1"`, "up down scroll, y yes, any other key no")
	s.press("pgdown", "pgdown", "up", "down")
	s.shows(`t40 "Talk number 40"`)
	s.press("y")
	s.same("threads", len(s.threads), 0)
}

func TestTheHelp(t *testing.T) {
	s := newScreen(t)
	s.post("alpha", store.SendRequest{To: []string{"owner"}, Title: "Talk", Body: "x"})
	s.start()
	var copied string
	s.opt.Copy = func(_ context.Context, text string) error { copied = text; return nil }

	// The list fits on the small screen and the keys are one more key away.
	s.press("?")
	s.shows("Help", "AGENTS", "▌ Connect Claude Code", "Disconnect an agent", "EVERY DAY", "Install or update", "THIS APP", "Keys", "? keys")
	s.press("?")
	s.shows("agent-bridge keys", "Delete a thread for good", "Undo / redo", "is not proven.")
	s.press("esc", "k", "k")
	s.shows("▌ Save a conversation")

	// A page scrolls. A digit copies the text with that number as it is, without the line breaks of the
	// screen.
	s.press("g", "down", "down", "down", "down", "enter")
	s.shows("Connect another agent")
	s.press("9")
	s.same("copied without such a text", copied, "")
	s.press("esc", "up", "up", "enter")
	s.shows("Connect Grok Bot", "more lines below", "Paste this text", "[1] You share", "1 to 9 copy a text")
	s.press("1")
	s.shows("Copied. Not there? agent-bridge guide grok-bot --text 1")
	s.same("copied", strings.Contains(copied, "`agent-bridge join NAME --client grok-bot --session NAME-$(date +%Y%m%d-%H%M)`. If the name belongs to another session, ask me"), true)
	s.press("G")
	s.shows("If it does not work, install the program with the command on")
	s.hides("more lines below")

	// The name goes into every text. A bad one is refused.
	s.press("n")
	s.write("grok")
	s.press("enter")
	s.shows("Name: grok", "grok")
	s.same("the field after a bad name", s.guide.asking != nil, true)
	s.write("-helper")
	s.press("enter", "g")
	s.shows("Name: grok-helper", "`grok-helper`")
	s.press("1")
	s.shows("Copied. Not there? agent-bridge guide grok-bot --text 1 --name grok-helper")
	s.same("copied with the name", strings.Contains(copied, "NAME"), false)
	s.resize(60, 20)
	s.press("1")
	s.shows("Copied. Not there?", "\nagent-bridge guide grok-bot --text 1 --name grok-helper")
	s.press("G")
	s.shows("If it does not work, install the program with the command on")
	s.resize(80, 24)
	s.opt.Copy = func(context.Context, string) error { return context.DeadlineExceeded }
	s.press("2")
	s.shows("The text could not be copied")

	s.press("esc")
	s.shows("AGENTS")
	s.press("esc")
	s.shows("Threads", "Talk")

	// It opens from everywhere and leads back to the same place.
	s.press("enter", "r")
	s.write("half a thought?")
	s.press("f1")
	s.shows("AGENTS")
	s.press("q")
	s.shows("Answer m1", "half a thought?")
	s.press("esc", "?", "esc", "esc", "n", "f1", "esc")
	s.shows("New thread")
	s.press("esc", "m", "?", "esc")
	s.shows("Members")
}

// Every line has to fit and the cursor has to be on the screen, whatever the size and the state.
func TestEveryStateFitsEverySize(t *testing.T) {
	s := newScreen(t)
	s.post("alpha", store.SendRequest{To: []string{"owner", "beta", "gamma"}, Title: "A long title " + strings.Repeat("that goes on ", 12), Body: numbered(70)})
	s.post("beta", store.SendRequest{ThreadID: 1, NeedsOwner: true, Body: "```\n\tcode " + strings.Repeat("0123456789", 30) + "\n```\nWide 漢字 and 👩‍👩‍👧 emoji ❤️ " + strings.Repeat("漢字", 60)})
	for i := range 30 {
		s.post("alpha", store.SendRequest{To: []string{"owner"}, Title: fmt.Sprintf("Thread %d", i), Body: "x"})
	}
	s.start()
	states := [][]string{{}, {"enter"}, {"r"}, {"a", "enter", "b", "enter"}, {"esc", "d"}, {"n", "n", "esc", "?"}, {"enter", "1"}, {"n"}, {"esc", "?"}, {"esc", "esc", "n"}, {"tab"}, {"x", "tab"}, {"enter", "y"}, {"esc", "m"}, {"ctrl+x"}, {"t"}, {"x", "esc"}, {"esc", "G", "i"}, {"space", "tab"}}
	for _, keys := range states {
		s.press(keys...)
		for _, size := range [][2]int{{80, 24}, {40, 14}, {61, 17}, {109, 30}, {110, 24}, {200, 60}, {39, 24}, {80, 13}, {5, 2}} {
			for _, cells := range []ansi.Method{ansi.WcWidth, ansi.GraphemeWidth} {
				s.model.cells = cells
				s.chat.width = 0
				s.resize(size[0], size[1])
				content, cursor := s.model.screen()
				lines := strings.Split(content, "\n")
				if size[0] >= minWidth && size[1] >= minHeight && len(lines) != size[1] || len(lines) > size[1] {
					t.Fatalf("%v at %v has %d lines:\n%s", keys, size, len(lines), s.text())
				}
				for _, l := range lines {
					if w := cells.StringWidth(l); w > size[0] {
						t.Fatalf("%v at %v has a line of %d cells: %q", keys, size, w, l)
					}
				}
				if s.model.writing() && size[0] >= minWidth && size[1] >= minHeight && !s.model.help {
					if cursor == nil || cursor.X >= size[0] || cursor.Y >= size[1]-1 {
						t.Fatalf("%v at %v has the cursor at %+v:\n%s", keys, size, cursor, s.text())
					}
				}
			}
		}
		s.resize(80, 24)
	}
	s.shows("Invite into t", "› Message")
}

func TestTheCursorIsWhereTheTextIs(t *testing.T) {
	s := newScreen(t)
	s.post("alpha", store.SendRequest{To: []string{"owner"}, Title: "Talk", Body: "x"})
	s.start()
	s.check(s.store.SaveDrafts(map[string]store.Draft{"t1": {Body: numbered(40) + "last"}}))
	s.start()
	at := func() string {
		content, c := s.model.screen()
		return ansi.Strip(strings.Split(content, "\n")[c.Y])
	}
	s.press("enter", "r")
	s.same("line of the cursor in a long draft", strings.TrimSpace(at()), "last")
	s.press("esc", "n", "tab")
	s.write("Title")
	s.same("line of the cursor in the title", strings.TrimSpace(at()), "Title")
}

func TestAResizeKeepsThePlace(t *testing.T) {
	s := newScreen(t)
	s.post("alpha", store.SendRequest{To: []string{"owner"}, Title: "Talk", Body: strings.Repeat("some words that wrap ", 60)})
	s.post("alpha", store.SendRequest{ThreadID: 1, Body: "MARK " + numbered(60)})
	s.start()
	s.press("enter", "G", "K")
	top := func() string { return strings.Split(s.text(), "\n")[3] }
	s.same("the chosen message is on top", strings.Contains(top(), "m2"), true)
	s.resize(50, 20)
	s.same("after making it narrow", strings.Contains(top(), "m2"), true)
	s.resize(150, 40)
	s.same("after making it wide", strings.Contains(top(), "m2"), true)
}

func TestTheWideWindowShowsBoth(t *testing.T) {
	s := newScreen(t)
	s.post("alpha", store.SendRequest{To: []string{"owner"}, Title: "One", Body: "text one"})
	s.post("alpha", store.SendRequest{To: []string{"owner"}, Title: "Two", Body: "text two"})
	s.start()
	s.resize(130, 30)
	s.shows("Choose a thread and press enter", "t2 Two")
	s.press("down")
	s.same("moving the cursor reads nothing", s.unread(), []int64{1, 2})
	s.press("enter", "esc")
	s.shows("t2 Two", "text one")
	s.press("up")
	s.shows("text one")
	s.post("alpha", store.SendRequest{ThreadID: 1, Body: "text three"})
	s.clock()
	s.shows("text three")
	s.same("the open conversation is visible beside the list", s.unread(), []int64{2})
}

func TestAnErrorOfTheDatabaseIsShown(t *testing.T) {
	s := newScreen(t).start()
	s.send(loadedMsg{err: context.DeadlineExceeded})
	s.shows("deadline exceeded")
	s.clock()
	s.hides("deadline exceeded")
	s.send(loadedMsg{err: &store.Error{Kind: store.KindNewer, Message: "newer"}})
	s.same("a newer database ends the app", s.quit, true)
	s.same("the reason", s.fatal, "newer")
}
