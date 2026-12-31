package store

import (
	"fmt"
	"testing"
	"time"
)

// past is a conversation between alpha and beta that ends now.
func (w *world) past(title string, messages int) History {
	h := History{Title: title}
	for i := range messages {
		m := PastMessage{From: "alpha", To: []string{"beta"}, SentAt: w.clock.Add(time.Duration(i-messages) * time.Second),
			Body: fmt.Sprintf("%s %d", title, i), Answers: i - 1}
		if i%2 == 1 {
			m.From, m.To = "beta", []string{"alpha"}
		}
		h.Messages = append(h.Messages, m)
	}
	return h
}

func (w *world) load(list ...History) []ImportedThread {
	w.Helper()
	res, err := w.Import(w.Context(), w.owner, list, false)
	w.check(err)
	return res
}

// The members alpha and beta wrote nothing of what is imported under their names.
func TestAnImportIsHistory(t *testing.T) {
	w := newWorld(t, nil)
	ctx := w.Context()
	a := w.join("alpha")
	w.join("beta")
	w.setPing("beta")
	agent, owner := w.watch("alpha"), w.watch(w.owner.Name)
	schema := w.schema()

	// Far more messages than the limit allows, all of them from the last minute.
	list := []History{w.past("Old", 30)}
	_, err := w.Import(ctx, a, list, false)
	w.refused(KindRefused, err)
	plan, err := w.Import(ctx, w.owner, list, true)
	w.check(err)
	w.same("the plan", plan, []ImportedThread{{0, "Old", []string{"alpha (imported)", "beta (imported)"}, 30, 30}})
	w.same("threads after asking", len(w.overview(w.owner)), 0)
	w.load(list...)

	d, err := w.Thread(ctx, 1)
	w.check(err)
	w.same("the state", d.State, ThreadDone)
	w.same("participants", d.Participants, []string{"alpha (imported)", "beta (imported)"})
	w.same("messages", len(d.Messages), 30)
	for i, m := range d.Messages {
		want := list[0].Messages[i]
		answers := int64(i) // the id of the one before
		w.same("a message", []any{m.From, m.Deliveries[0].To, m.SentAt, m.Body, m.ReplyTo},
			[]any{want.From + " (imported)", want.To[0] + " (imported)", want.SentAt, want.Body, answers})
	}

	w.same("announced to alpha", w.notices(agent), []int64{})
	w.same("announced to the owner", w.notices(owner), []int64{})
	w.same("a ping is due", w.due(), false)
	members, err := w.Members(ctx)
	w.check(err)
	w.same("members", len(members), 3)
	for _, m := range members {
		w.same("unread for "+m.Name, m.Unread, 0)
	}
	w.same("the thread for the owner", []any{w.overview(w.owner)[1].Unread, w.overview(w.owner)[1].NeedsOwner}, []any{0, false})

	// The owner can go on there with a member. Neither the history nor a later part of it counts for the limit.
	_, err = w.Send(ctx, SendRequest{From: w.owner, ThreadID: 1, To: []string{"alpha"}, Body: "again"})
	w.check(err)
	w.same("now announced to alpha", w.notices(agent), []int64{31})
	res := w.load(w.past("Old", 60))
	w.same("added", []any{res[0].ID, res[0].New}, []any{1, 30})
	w.same("the state after an answer", w.post(a, 1).ThreadState, ThreadOpen)

	_, err = w.Delete(ctx, w.owner, 1, false)
	w.check(err)
	w.same("threads after deleting", len(w.overview(w.owner)), 0)
	w.same("schema", w.schema(), schema)
}

func TestASecondImportAddsOnlyWhatIsNew(t *testing.T) {
	w := newWorld(t, nil)
	first, second := w.past("One", 2), w.past("Two", 3)
	w.load(first)
	before := w.overview(w.owner)
	res := w.load(first)
	w.same("the second import", []any{res[0].ID, res[0].New}, []any{1, 0})
	w.same("threads after it", w.overview(w.owner), before)

	// The new message comes first in its folder and answers nothing.
	longer := History{Title: "One", Messages: []PastMessage{{From: "alpha", To: []string{"beta"}, SentAt: w.clock, Body: "new", Answers: -1}}}
	for _, m := range first.Messages {
		if m.Answers >= 0 {
			m.Answers++
		}
		longer.Messages = append(longer.Messages, m)
	}
	res = w.load(longer, second)
	w.same("with more files", []any{res[0].ID, res[0].New, res[1].ID, res[1].New}, []any{1, 1, 2, 3})
	w.same("messages", []int{w.overview(w.owner)[1].MessageCount, w.overview(w.owner)[2].MessageCount}, []int{3, 3})
}

func TestAnImportThatFailsLeavesNothing(t *testing.T) {
	w := newWorld(t, nil)
	broken := w.past("Two", 3)
	broken.Messages[2].Body = ""
	_, err := w.Import(w.Context(), w.owner, []History{w.past("One", 2), broken}, false)
	w.refused(KindInvalid, err)
	for table, want := range map[string]int{"threads": 0, "messages": 0, "deliveries": 0, "participants": 0, "members": 1} {
		var n int
		w.check(w.db.QueryRow("SELECT count(*) FROM " + table).Scan(&n))
		w.same("rows in "+table, n, want)
	}
}
