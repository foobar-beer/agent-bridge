package store

import (
	"testing"
	"time"

	"github.com/foobar-beer/agent-bridge/internal/config"
)

// conversation lets two members write in turns, one message per step of the clock. It returns the
// results. It continues the thread of the first result when there is one.
func (w *world) conversation(thread int64, n int, step time.Duration, a, b Member) []SendResult {
	w.Helper()
	list := make([]SendResult, 0, n)
	for i := range n {
		w.clock = w.clock.Add(step)
		from := []Member{a, b}[i%2]
		if thread == 0 {
			list = append(list, w.start(a, b.Name))
			thread = list[0].ThreadID
			continue
		}
		list = append(list, w.post(from, thread))
	}
	return list
}

func (w *world) state(id int64) ThreadState {
	w.Helper()
	d, err := w.Thread(w.Context(), id)
	w.check(err)
	return d.State
}

// to returns the ids of the messages that a member received.
func to(name string, list []SendResult) []int64 {
	ids := []int64{}
	for _, r := range list {
		for _, n := range r.To {
			if n == name {
				ids = append(ids, r.ID)
			}
		}
	}
	return ids
}

func TestDefaultPauseAtTwentyMessagesInTenMinutes(t *testing.T) {
	w := newWorld(t, nil)
	a, b := w.join("alpha"), w.join("beta")
	run := w.watch("beta")

	// 20 messages, 29 seconds apart, all within ten minutes.
	first := w.conversation(0, 19, 29*time.Second, a, b)
	id := first[0].ThreadID
	w.same("state after 19 messages", w.state(id), ThreadOpen)
	w.same("announced before the pause", w.notices(run), to("beta", first))
	held := w.conversation(id, 1, 29*time.Second, a, b)
	w.same("state after 20 messages", w.state(id), ThreadPaused)

	// Messages are still accepted and nobody is woken, not even by a new watcher.
	held = append(held, w.conversation(id, 30, time.Second, a, b)...)
	w.same("announced during the pause", w.notices(run), []int64{})
	late, err := w.StartWatch(w.Context(), WatchTarget{Session: SessionKey{"test", "beta"}}, Process{PID: 1})
	w.check(err)
	w.same("announced by a new watcher during the pause", w.notices(late), []int64{})

	// A pause does not end by itself.
	w.clock = w.clock.Add(24 * time.Hour)
	w.same("state a day later", w.state(id), ThreadPaused)

	// Nothing is lost: the thread and the inbox are complete.
	d, err := w.Thread(w.Context(), id)
	w.check(err)
	w.same("stored messages", len(d.Messages), 50)
	inbox, err := w.Inbox(w.Context(), b, false)
	w.check(err)
	w.same("unread messages", len(inbox), len(to("beta", first))+len(to("beta", held)))

	// Only the owner continues. The watcher that ran before the pause announces what was held back,
	// one that started during the pause everything unread. Counting starts from zero.
	w.refused(KindRefused, w.Continue(w.Context(), a, id))
	w.refused(KindRefused, w.Finish(w.Context(), a, id))
	w.check(w.Continue(w.Context(), w.owner, id))
	w.same("announced after continue", w.notices(run), to("beta", held))
	w.same("announced by the new watcher after continue", w.notices(late), append(to("beta", first), to("beta", held)...))
	w.conversation(id, 19, time.Second, a, b)
	w.same("state 19 messages after continue", w.state(id), ThreadOpen)
	w.conversation(id, 1, time.Second, a, b)
	w.same("state 20 messages after continue", w.state(id), ThreadPaused)
}

func TestASlowThreadIsNotPaused(t *testing.T) {
	w := newWorld(t, nil)
	a, b := w.join("alpha"), w.join("beta")
	// The first and the 20th of any 20 messages are more than ten minutes apart.
	list := w.conversation(0, 60, 32*time.Second, a, b)
	w.same("state", w.state(list[0].ThreadID), ThreadOpen)
}

func TestThreadsAreCountedSeparately(t *testing.T) {
	w := newWorld(t, nil)
	a, b := w.join("alpha"), w.join("beta")
	one := w.conversation(0, 19, time.Second, a, b)[0].ThreadID
	two := w.conversation(0, 19, time.Second, a, b)[0].ThreadID
	w.same("states", []any{w.state(one), w.state(two)}, []any{ThreadOpen, ThreadOpen})
}

func TestTheOwnerResetsTheLimit(t *testing.T) {
	w := newWorld(t, nil)
	a, b := w.join("alpha"), w.join("beta")
	id := w.conversation(0, 19, time.Second, a, b)[0].ThreadID
	w.post(w.owner, id)
	w.conversation(id, 19, time.Second, a, b)
	w.same("state 19 messages after the owner wrote", w.state(id), ThreadOpen)
	w.conversation(id, 1, time.Second, a, b)
	w.same("state 20 messages after the owner wrote", w.state(id), ThreadPaused)

	// Writing in a paused thread continues it.
	run := w.watch("beta")
	w.same("announced during the pause", w.notices(run), []int64{})
	last := w.post(w.owner, id)
	w.same("state after the owner wrote", []any{last.ThreadState, w.state(id)}, []any{ThreadOpen, ThreadOpen})
	inbox, err := w.Inbox(w.Context(), b, false)
	w.check(err)
	w.same("announced after the owner wrote", len(w.notices(run)), len(inbox))
}

func TestCustomLimit(t *testing.T) {
	w := newWorld(t, func(c *config.Config) { c.Pause.Messages, c.Pause.Window = 3, time.Minute })
	a, b := w.join("alpha"), w.join("beta")
	slow := w.conversation(0, 10, 31*time.Second, a, b)
	w.same("state of the slow thread", w.state(slow[0].ThreadID), ThreadOpen)
	fast := w.conversation(0, 3, 29*time.Second, a, b)
	w.same("states of the fast thread", []any{fast[1].ThreadState, fast[2].ThreadState}, []any{ThreadOpen, ThreadPaused})

	// Continue forgets the messages before it, even those inside the window.
	id := fast[0].ThreadID
	w.check(w.Continue(w.Context(), w.owner, id))
	again := w.conversation(id, 3, time.Second, a, b)
	w.same("states after continue", []any{again[0].ThreadState, again[1].ThreadState, again[2].ThreadState},
		[]any{ThreadOpen, ThreadOpen, ThreadPaused})
}

func TestLimitSwitchedOff(t *testing.T) {
	w := newWorld(t, func(c *config.Config) { c.Pause.Enabled = false })
	a, b := w.join("alpha"), w.join("beta")
	run := w.watch("beta")
	list := w.conversation(0, 200, time.Millisecond, a, b)
	w.same("state", w.state(list[0].ThreadID), ThreadOpen)
	w.same("announced", w.notices(run), to("beta", list))
}

func TestAPauseIsAnnouncedToTheOwnerOnly(t *testing.T) {
	w := newWorld(t, func(c *config.Config) { c.Pause.Messages = 2 })
	a, b := w.join("alpha"), w.join("beta")
	owner, agent := w.watch("owner"), w.watch("beta")
	list := w.conversation(0, 2, time.Second, a, b)
	id := list[0].ThreadID

	got := w.next(owner)
	if len(got) != 1 || got[0].Type != ThreadPause || got[0].ThreadID != id || got[0].ThreadTitle != "Title" {
		t.Fatalf("the owner's watcher announced %+v", got)
	}
	w.conversation(id, 5, time.Second, a, b)
	w.same("announced after more messages", len(w.next(owner)), 0)
	w.same("announced to the agent", len(w.next(agent)), 0)

	// Like an unread message, a pause that still holds is announced again by a new watcher.
	owner = w.watch("owner")
	w.same("announced by a new watcher", len(w.next(owner)), 1)

	// Messages to the owner are not held back.
	r, err := w.Send(w.Context(), SendRequest{From: a, ThreadID: id, Body: "x", NeedsOwner: true})
	w.check(err)
	w.same("a message that needs the owner", w.notices(owner), []int64{r.ID})
	w.same("the same message for the agent", len(w.next(agent)), 0)

	w.check(w.Continue(w.Context(), w.owner, id))
	w.same("announced to the owner after continue", len(w.next(owner)), 0)
	w.conversation(id, 2, time.Second, a, b)
	got = w.next(owner)
	w.same("announced at the next pause", len(got), 1)
	w.check(w.Finish(w.Context(), w.owner, id))
	w.same("announced after closing", len(w.next(w.watch("owner"))), 1) // The unread message only.
}

func TestASecondPauseInTheSameMillisecondIsAnnounced(t *testing.T) {
	w := newWorld(t, func(c *config.Config) { c.Pause.Messages = 1 })
	a := w.join("alpha")
	w.join("beta")
	owner := w.watch("owner")
	// The clock stands still.
	id := w.start(a, "beta").ThreadID
	w.same("announced at the first pause", len(w.next(owner)), 1)
	w.check(w.Continue(w.Context(), w.owner, id))
	w.post(a, id)
	w.same("announced at the second pause", len(w.next(owner)), 1)
	w.same("announced again", len(w.next(owner)), 0)
}

func TestAnOwnerWhoTakesPartIsNotHeldBack(t *testing.T) {
	w := newWorld(t, func(c *config.Config) { c.Pause.Messages = 2 })
	a, b := w.join("alpha"), w.join("beta")
	id := w.start(w.owner, "alpha", "beta").ThreadID
	owner := w.watch("owner")
	w.notices(owner)
	list := w.conversation(id, 4, time.Second, a, b)
	w.same("announced messages", w.notices(owner), append(to("owner", list), 0)) // 0 is the pause.
}

func TestClosingAPausedThreadWakesNobody(t *testing.T) {
	w := newWorld(t, func(c *config.Config) { c.Pause.Messages = 2 })
	a, b := w.join("alpha"), w.join("beta")
	run := w.watch("beta")
	list := w.conversation(0, 2, time.Second, a, b)
	id := list[0].ThreadID
	w.check(w.Finish(w.Context(), w.owner, id))
	w.same("state", w.state(id), ThreadDone)
	w.same("announced", w.notices(run), []int64{})
	w.check(w.Continue(w.Context(), w.owner, id))
	w.same("announced after continue", w.notices(run), to("beta", list))
}
