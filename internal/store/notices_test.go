package store

import (
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"
)

// notify plays the process that a sender starts and returns what the owner sees.
func (w *world) notify(failure error) string {
	w.Helper()
	due, err := w.NoticesDue(w.Context())
	w.check(err)
	job, err := w.ClaimNotices(w.Context(), "p")
	w.check(err)
	if job == nil {
		return ""
	}
	if !due {
		w.Error("there are notices, but no process would have been started")
	}
	var list []string
	shown := map[int64]uint32{}
	for _, n := range job.Notices {
		s := fmt.Sprintf("t%d %s unread %d", n.ThreadID, n.From, n.Unread)
		if n.NeedsOwner {
			s += " needs"
		}
		if n.Paused {
			s += " paused"
		}
		if n.Replace != 0 {
			s += fmt.Sprintf(" replaces %d", n.Replace)
		}
		list = append(list, s)
		if failure == nil {
			shown[n.ThreadID] = uint32(10 * n.ThreadID)
		}
	}
	w.check(w.FinishNotices(w.Context(), "p", job, shown, failure))
	if failure == nil {
		// The process looks once more before it ends, for what arrived meanwhile.
		job, err = w.ClaimNotices(w.Context(), "p")
		w.check(err)
		w.same("left after all was shown", job == nil, true)
	}
	return strings.Join(list, ", ")
}

func TestTheOwnerIsNotifiedOnce(t *testing.T) {
	w := newWorld(t, nil)
	a, b := w.join("alpha"), w.join("beta")
	w.start(a, "beta")
	w.same("a message between agents", w.notify(nil), "")
	w.start(b, "owner")
	w.same("a message", w.notify(nil), "t2 beta unread 1")
	w.same("the same again", w.notify(nil), "")

	// The desktop cannot be reached from a sandbox. The next process shows all of it.
	r, err := w.Send(w.Context(), SendRequest{From: a, To: []string{"owner"}, Title: "Help", Body: "x", NeedsOwner: true})
	w.check(err)
	w.post(b, 2)
	missed := "t2 beta unread 2 replaces 20, t3 alpha unread 1 needs"
	if got := w.notify(errors.New("no desktop")); !strings.Contains(got, "t3 alpha unread 1 needs") {
		t.Errorf("claimed %q", got)
	}
	w.clock = w.clock.Add(time.Hour)
	got := w.notify(nil)
	for _, part := range strings.Split(missed, ", ") {
		if !strings.Contains(got, part) {
			t.Errorf("shown %q, want %q in it", got, part)
		}
	}
	w.same("needs the owner in the app", w.overview(w.owner)[r.ThreadID].NeedsOwner, true)

	// Reading does not settle it, but there is nothing new to tell.
	_, err = w.Read(w.Context(), w.owner, []int64{r.ID})
	w.check(err)
	w.same("after reading", w.notify(nil), "")
	w.same("still needs the owner in the app", w.overview(w.owner)[r.ThreadID].NeedsOwner, true)
}

func TestAPauseNotifiesTheOwner(t *testing.T) {
	w := newWorld(t, nil)
	a, b := w.join("alpha"), w.join("beta")
	w.same("nothing", w.notify(nil), "")
	id := w.conversation(0, 20, time.Second, a, b)[0].ThreadID
	w.same("paused", w.notify(nil), "t1  unread 0 paused")
	w.post(a, id)
	w.same("a message in the paused thread", w.notify(nil), "")
	w.check(w.Continue(w.Context(), w.owner, id))
	w.same("continued", w.notify(nil), "")
	w.conversation(id, 20, time.Second, a, b)
	w.same("paused again", w.notify(nil), "t1  unread 0 paused replaces 10")
}

func TestNoNoticeForWhatTheOwnerSees(t *testing.T) {
	w := newWorld(t, nil)
	a := w.join("alpha")
	app := Process{PID: 7, Start: "x"}
	w.alive[app.PID] = true
	w.check(w.LookAt(w.Context(), app, true))
	w.start(a, "owner")
	w.same("the app has the focus", w.notify(nil), "")
	w.check(w.LookAt(w.Context(), app, false))
	w.same("it lost the focus later", w.notify(nil), "")
	w.start(a, "owner")
	w.same("another window has the focus", w.notify(nil), "t2 alpha unread 1")
	w.check(w.LookAt(w.Context(), app, true))
	w.alive[app.PID] = false
	w.start(a, "owner")
	w.same("the app was killed", w.notify(nil), "t3 alpha unread 1")

	w.alive[1] = true
	w.watch("owner")
	w.start(a, "owner")
	w.same("a watcher of the owner", w.notify(nil), "")
	w.alive[1] = false

	w.refused(KindRefused, w.SwitchNotices(w.Context(), a, false))
	w.check(w.SwitchNotices(w.Context(), w.owner, false))
	w.start(a, "owner")
	w.same("switched off", w.notify(nil), "")
	w.check(w.SwitchNotices(w.Context(), w.owner, true))
	w.same("switched on again", w.notify(nil), "")
	w.start(a, "owner")
	w.same("the next message", w.notify(nil), "t6 alpha unread 1")
}

// An update must not bring back everything that waits since last week.
func TestOldMessagesGiveNoNotice(t *testing.T) {
	w := newWorld(t, nil)
	a := w.join("alpha")
	w.start(a, "owner")
	w.clock = w.clock.Add(time.Hour)
	w.start(a, "owner")
	w.same("the first look", w.notify(nil), "t2 alpha unread 1")
}
