package tui

import (
	"context"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/foobar-beer/agent-bridge/internal/config"
	"github.com/foobar-beer/agent-bridge/internal/store"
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
	s.model = newModel(s.Context(), Options{Store: db, Owner: owner, Now: func() time.Time { return s.now }, MembersEvery: time.Second}, drafts)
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

	// Text that is being written stays where it can be copied.
	s.press("G", "enter", "r")
	s.write("a long thought")
	remove(1)
	s.clock()
	s.shows("a long thought", "t1 was deleted. Copy your text")
	s.press("ctrl+s")
	s.shows("a long thought", "t1 was deleted. Copy your text")
	s.press("esc")
	s.shows("Threads", "Talk 4", "t1 was deleted.")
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

// The session is resumed between the question and the answer.
func TestAMemberThatCameBackIsNotRemoved(t *testing.T) {
	s := newScreen(t).start()
	s.press("m", "down", "ctrl+x")
	s.shows("beta, away")
	_, err := s.agents.MemberBySession(t.Context(), store.SessionKey{Client: "test", ID: "beta"}, store.Process{PID: 5})
	s.check(err)
	s.press("y")
	s.shows("beta may be live again, nothing was removed")
	_, err = s.agents.MemberByName(t.Context(), "beta")
	s.check(err)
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

func TestTheHelpFitsTheSmallScreen(t *testing.T) {
	s := newScreen(t).start()
	s.press("?")
	s.shows("Delete a thread for good", "Undo / redo", "is not proven.", "Any key closes this.")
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
	states := [][]string{{}, {"enter"}, {"r"}, {"a", "enter", "b", "enter"}, {"esc", "d"}, {"n", "n", "esc", "?"}, {"esc", "n"}, {"tab"}, {"x", "tab"}, {"enter", "y"}, {"esc", "m"}, {"ctrl+x"}, {"t"}, {"x", "esc"}}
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

func TestWrapping(t *testing.T) {
	plain := func(rows []row) []string {
		var l []string
		for _, r := range rows {
			mark := " "
			if r.code {
				mark = "|"
			}
			l = append(l, mark+r.text)
		}
		return l
	}
	for _, c := range []struct {
		name, body string
		want       []string
	}{
		{"prose breaks at spaces", "one two three four", []string{" one two", " three four"}},
		{"a list item continues under its text", "- one two three", []string{" - one two", "   three"}},
		{"a long word breaks at the edge", "see 0123456789abcdef", []string{" see", " 0123456789", " abcdef"}},
		{"code keeps its spaces", "```\na  b  c  d  e\n\tx\n```\nend", []string{"|```", "|a  b  c  d", "|  e", "|    x", "|```", " end"}},
		{"a shorter fence inside does not end code", "````\n```\n````\nend", []string{"|````", "|```", "|````", " end"}},
		{"wide characters", "漢字漢字漢字", []string{" 漢字漢字漢", " 字"}},
		{"empty lines and control characters", "a\n\nb\x1b[31m\r\n\n", []string{" a", " ", " b[31m"}},
	} {
		if got := plain(wrapBody(c.body, 10, ansi.WcWidth)); !slices.Equal(got, c.want) {
			t.Errorf("%s: got %q, want %q", c.name, got, c.want)
		}
	}
	// Nothing but spaces may be lost.
	body := "A paragraph with several words.\n\n1. first item that is long\n  - `code` and  two spaces\n> a quote that goes on and on\n        deep indentation that is wide\nhttps://example.com/" + strings.Repeat("path/", 9)
	squeeze := func(s string) string { return strings.Join(strings.Fields(s), "") }
	for width := 4; width < 90; width++ {
		var b strings.Builder
		for _, r := range wrapBody(body, width, ansi.GraphemeWidth) {
			if ansi.StringWidth(r.text) > width {
				t.Fatalf("width %d: %q is too long", width, r.text)
			}
			b.WriteString(r.text)
		}
		if squeeze(b.String()) != squeeze(body) {
			t.Fatalf("width %d lost text:\n%s", width, b.String())
		}
	}
}
