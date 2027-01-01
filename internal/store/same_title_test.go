package store

import (
	"testing"
	"time"
)

// titled sends a message with a title, as an agent does that starts a thread for every message.
func (w *world) titled(from Member, title string, to ...string) SendResult {
	w.Helper()
	r, err := w.Send(w.Context(), SendRequest{From: from, To: to, Title: title, Body: "body"})
	w.check(err)
	return r
}

func TestOneTopicStaysInOneThread(t *testing.T) {
	w := newWorld(t, nil)
	a, b := w.join("alpha"), w.join("beta")
	w.join("gamma")

	first := w.titled(a, "Příspěvek for X", "beta")
	w.same("the first one starts a thread", first.Existing, false)
	again := w.titled(a, "  PŘÍSPĚVEK  for x ", "gamma")
	w.same("thread, existing and title", []any{again.ThreadID, again.Existing, again.ThreadTitle}, []any{first.ThreadID, true, "Příspěvek for X"})
	w.same("both get it", again.To, []string{"beta", "gamma"})
	w.same("whoever was added answers there", w.titled(w.get("gamma"), "Příspěvek for X", "alpha").ThreadID, first.ThreadID)

	// --new starts a second one. The newest of several is the one that goes on.
	separate, err := w.Send(w.Context(), SendRequest{From: a, To: []string{"beta"}, Title: "Příspěvek for X", New: true, Body: "x"})
	w.check(err)
	w.same("a separate thread", []any{separate.ThreadID != first.ThreadID, separate.Existing}, []any{true, false})
	w.same("the newest thread", w.titled(b, "Příspěvek for X", "alpha").ThreadID, separate.ThreadID)

	// Another title, a finished thread and a thread of others start a new one.
	w.same("another title", w.titled(a, "Příspěvek", "beta").Existing, false)
	w.check(w.Finish(w.Context(), a, separate.ThreadID))
	w.check(w.Finish(w.Context(), a, first.ThreadID))
	w.same("after both are done", w.titled(a, "Příspěvek for X", "beta").Existing, false)
	w.same("a thread of others", w.titled(w.join("delta"), "Příspěvek for X", "beta").Existing, false)
}

func TestTheOwnerAlwaysStartsAThread(t *testing.T) {
	w := newWorld(t, nil)
	a := w.join("alpha")
	first := w.titled(a, "News", "owner")
	second := w.titled(w.owner, "News", "alpha")
	w.same("a new thread", []any{second.ThreadID != first.ThreadID, second.Existing}, []any{true, false})
}

func TestASecondThreadWithTheTitleDoesNotLeadAroundAPause(t *testing.T) {
	w := newWorld(t, nil)
	a, b := w.join("alpha"), w.join("beta")
	id := w.conversation(0, 20, time.Second, a, b)[0].ThreadID
	run := w.watch("beta")
	r := w.titled(a, "Title", "beta")
	w.same("thread, existing and state", []any{r.ThreadID, r.Existing, r.ThreadState}, []any{id, true, ThreadPaused})
	w.same("announced", w.notices(run), []int64{})
	_, err := w.Send(w.Context(), SendRequest{From: a, To: []string{"beta"}, Title: "Title", New: true, Body: "x"})
	w.refused(KindRefused, err)
}
