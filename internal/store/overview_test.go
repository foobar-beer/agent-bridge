package store

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/foobar-beer/agent-bridge/internal/config"
)

func (w *world) overview(m Member) map[int64]ThreadStatus {
	w.Helper()
	list, err := w.Overview(w.Context(), m)
	w.check(err)
	byID := map[int64]ThreadStatus{}
	for _, t := range list {
		byID[t.ID] = t
	}
	return byID
}

func TestOverviewAgreesWithThreads(t *testing.T) {
	w := newWorld(t, nil)
	a, b := w.join("alpha"), w.join("beta")
	w.start(a, "beta")
	w.start(b, "alpha", w.owner.Name)
	w.post(a, 1)
	w.check(w.Finish(w.Context(), a, 2))
	threads, err := w.Threads(w.Context(), nil)
	w.check(err)
	list, err := w.Overview(w.Context(), w.owner)
	w.check(err)
	w.same("number of threads", len(list), len(threads))
	for i := range threads {
		w.same("thread", list[i].Thread, threads[i])
	}
	w.same("the owner is in t1", w.overview(w.owner)[1].Joined, false)
	w.same("the owner is in t2", w.overview(w.owner)[2].Joined, true)
	w.same("unread for the owner", w.overview(w.owner)[2].Unread, 1)
	w.same("unread for beta", w.overview(b)[1].Unread, 2)
}

func TestWhatSettlesARequestToTheOwner(t *testing.T) {
	w := newWorld(t, nil)
	ctx := w.Context()
	a := w.join("alpha")
	w.join("beta")
	ask := func(thread int64) int64 {
		t.Helper()
		req := SendRequest{From: a, ThreadID: thread, Body: "x", NeedsOwner: true}
		if thread == 0 {
			req.Title, req.To = "Title", []string{"beta"}
		}
		r, err := w.Send(ctx, req)
		w.check(err)
		return r.ID
	}
	needs := func(want bool) {
		t.Helper()
		w.same("needs the owner", w.overview(w.owner)[1].NeedsOwner, want)
	}
	first := ask(0)
	needs(true)
	w.same("needs beta", w.overview(w.get("beta"))[1].NeedsOwner, true)
	_, err := w.Read(ctx, w.owner, []int64{first})
	w.check(err)
	needs(true)
	second := ask(1)
	w.check(w.Ack(ctx, w.owner, []int64{first}))
	needs(true)
	w.check(w.Ack(ctx, w.owner, []int64{second}))
	needs(false)
	ask(1)
	needs(true)
	w.post(w.owner, 1)
	needs(false)
	ask(1)
	needs(true)
	w.check(w.Finish(ctx, w.owner, 1))
	needs(false)
}

func TestOnlyTheOwnerJoinsAThreadWithoutWriting(t *testing.T) {
	w := newWorld(t, nil)
	ctx := w.Context()
	a := w.join("alpha")
	w.join("beta")
	c := w.join("gamma")
	w.start(a, "beta")
	w.refused(KindRefused, w.Enter(ctx, c, 1))
	w.refused(KindNotFound, w.Enter(ctx, w.owner, 9))
	w.check(w.Enter(ctx, w.owner, 1))
	w.check(w.Enter(ctx, w.owner, 1))
	d, err := w.Thread(ctx, 1)
	w.check(err)
	w.same("participants", d.Participants, []string{"alpha", "beta", "owner"})
	w.same("messages", len(d.Messages), 1)
	w.same("unread", w.overview(w.owner)[1].Unread, 0)
	w.same("recipients of the next message", w.post(a, 1).To, []string{"beta", "owner"})
}

func TestRevisionChangesWhenAnotherProcessWrites(t *testing.T) {
	w := newWorld(t, nil)
	ctx := w.Context()
	other := w.open(config.Default())
	before, err := other.Revision(ctx)
	w.check(err)
	again, err := other.Revision(ctx)
	w.check(err)
	w.same("without a change", again, before)
	w.join("alpha")
	after, err := other.Revision(ctx)
	w.check(err)
	if after == before {
		t.Error("the change of another connection is not visible")
	}
}

func TestOverviewRefusesANewerDatabase(t *testing.T) {
	w := newWorld(t, nil)
	if _, err := w.db.Exec("PRAGMA user_version = 99"); err != nil {
		t.Fatal(err)
	}
	_, err := w.Overview(w.Context(), w.owner)
	w.refused(KindNewer, err)
}

func TestDrafts(t *testing.T) {
	w := newWorld(t, nil)
	other := w.open(config.Default())
	drafts := func() map[string]Draft {
		t.Helper()
		d, err := w.Drafts()
		w.check(err)
		return d
	}
	w.same("at the start", drafts(), map[string]Draft{})
	mine := Draft{To: []string{"alpha"}, Title: "Title", Body: "one\ntwo"}
	w.check(w.SaveDrafts(map[string]Draft{"new": mine}))
	w.check(other.SaveDrafts(map[string]Draft{"t1": {ReplyTo: 3, Body: "x"}}))
	w.same("both", drafts(), map[string]Draft{"new": mine, "t1": {ReplyTo: 3, Body: "x"}})
	w.check(w.SaveDrafts(map[string]Draft{"new": {To: []string{"alpha"}}}))
	w.same("after sending", drafts(), map[string]Draft{"t1": {ReplyTo: 3, Body: "x"}})

	path := filepath.Join(w.dir, draftsName)
	info, err := os.Stat(path)
	w.check(err)
	w.same("mode", info.Mode().Perm(), os.FileMode(0o600))

	// The file does not make the directory a foreign one.
	w.check(os.Chmod(w.dir, 0o755))
	w.open(config.Default())
	info, err = os.Stat(w.dir)
	w.check(err)
	w.same("mode of the directory", info.Mode().Perm(), os.FileMode(0o700))

	// Broken text is not thrown away.
	w.check(os.WriteFile(path, []byte("{"), 0o600))
	if err := w.SaveDrafts(map[string]Draft{"new": mine}); err == nil {
		t.Error("a file that cannot be read was replaced")
	}
}
