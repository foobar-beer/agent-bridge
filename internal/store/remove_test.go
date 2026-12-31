package store

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/foobar-beer/agent-bridge/internal/config"
)

// joinAt creates a member whose session runs in a process.
func (w *world) joinAt(name string, pid int, live bool) Member {
	w.Helper()
	w.alive[pid] = live
	_, err := w.Join(w.Context(), JoinRequest{Name: name, Session: &SessionKey{"test", name}, Process: Process{PID: pid}})
	w.check(err)
	return w.get(name)
}

func (w *world) names() []string {
	w.Helper()
	list, err := w.Members(w.Context())
	w.check(err)
	names := []string{}
	for _, m := range list {
		names = append(names, m.Name)
	}
	return names
}

func (w *world) remove(req RemoveRequest) Removal {
	w.Helper()
	r, err := w.Remove(w.Context(), w.owner, req)
	w.check(err)
	return r
}

func TestRemoveKeepsTheConversationsAndFreesTheName(t *testing.T) {
	w := newWorld(t, nil)
	ctx := w.Context()
	a, b := w.joinAt("alpha", 10, true), w.joinAt("beta", 20, false)
	w.start(a, "beta", w.owner.Name)
	w.post(b, 1)

	_, err := w.Remove(ctx, a, RemoveRequest{Name: "beta", Confirmed: true})
	w.refused(KindRefused, err)
	_, err = w.Remove(ctx, w.owner, RemoveRequest{Name: "nobody"})
	w.refused(KindNotFound, err)
	_, err = w.Remove(ctx, w.owner, RemoveRequest{Name: w.owner.Name, Confirmed: true})
	w.refused(KindRefused, err)

	// Unread messages need a confirmation.
	r := w.remove(RemoveRequest{Name: "beta"})
	w.same("removed without a confirmation", r.Removed, false)
	w.same("what would go", r.Members, []RemovedMember{{"beta", Away, 1}})
	w.same("members", w.names(), []string{"alpha", "beta", "owner"})
	w.same("removed", w.remove(RemoveRequest{Name: "beta", Confirmed: true}).Removed, true)
	w.same("members", w.names(), []string{"alpha", "owner"})

	d, err := w.Thread(ctx, 1)
	w.check(err)
	w.same("sender of the old message", d.Messages[1].From, "beta (removed)")
	w.same("participants", d.Participants, []string{"alpha", "beta (removed)", "owner"})
	w.same("recipients of the next message", w.post(a, 1).To, []string{"owner"})
	for _, name := range []string{"beta", "beta (removed)"} {
		_, err = w.Send(ctx, SendRequest{From: a, To: []string{name}, Title: "x", Body: "x"})
		w.refused(KindNotFound, err)
		_, err = w.MemberByName(ctx, name)
		w.refused(KindNotFound, err)
	}
	_, err = w.MemberBySession(ctx, SessionKey{"test", "beta"}, Process{PID: 20})
	w.refused(KindNotJoined, err)

	// The name starts fresh, also a second time.
	b = w.joinAt("beta", 21, false)
	items, err := w.Inbox(ctx, b, true)
	w.check(err)
	w.same("the new inbox", len(items), 0)
	w.same("takes part in", len(w.overviewJoined(b)), 0)
	w.start(b, "alpha")
	w.remove(RemoveRequest{Name: "beta"})
	d, err = w.Thread(ctx, 2)
	w.check(err)
	w.same("sender after the second removal", d.Messages[0].From, "beta (removed 2)")
}

func (w *world) overviewJoined(m Member) []int64 {
	w.Helper()
	var ids []int64
	for id, t := range w.overview(m) {
		if t.Joined {
			ids = append(ids, id)
		}
	}
	return ids
}

func TestRemoveWithThreads(t *testing.T) {
	w := newWorld(t, nil)
	a, b := w.joinAt("alpha", 10, true), w.joinAt("beta", 20, false)
	w.joinAt("gamma", 30, true)
	w.start(a, "beta")
	w.start(a, "gamma")
	w.start(b, "gamma", w.owner.Name)
	schema := w.schema()

	r := w.remove(RemoveRequest{Name: "beta", WithThreads: true})
	w.same("removed without a confirmation", r.Removed, false)
	w.same("threads that would go", []int64{r.Threads[0].ID, r.Threads[1].ID}, []int64{1, 3})
	w.same("others in them", r.Threads[1].Participants, []string{"beta", "gamma", "owner"})
	w.same("threads", len(w.overview(w.owner)), 3)

	r = w.remove(RemoveRequest{Name: "beta", WithThreads: true, Confirmed: true})
	w.same("removed", r.Removed, true)
	w.same("threads", len(w.overview(w.owner)), 1)
	w.protected(2)
	w.same("schema", w.schema(), schema)
	var rows int
	w.check(w.db.QueryRow("SELECT count(*) FROM members WHERE name LIKE 'beta%'").Scan(&rows))
	w.same("rows of a member without conversations", rows, 0)
}

func TestTheBulkRemovalTakesOnlyWhoIsAway(t *testing.T) {
	w := newWorld(t, nil)
	w.joinAt("live-one", 10, true)
	w.joinAt("away-one", 20, false)
	w.joinAt("away-two", 30, false)
	w.join("unknown-one")
	_, err := w.Join(w.Context(), JoinRequest{Name: "no-session"})
	w.check(err)

	// One of them comes back while the others are checked.
	w.onCheck = func(p Process) {
		if p.PID == 30 {
			w.alive[30] = true
		}
	}
	r := w.remove(RemoveRequest{Confirmed: true})
	w.same("removed", r.Members, []RemovedMember{{"away-one", Away, 0}})
	w.same("members", w.names(), []string{"away-two", "live-one", "no-session", "owner", "unknown-one"})
	w.onCheck = nil
	w.same("a second time", w.remove(RemoveRequest{Confirmed: true}).Removed, false)

	// A running watcher shows that somebody is still there.
	w.alive[30], w.alive[40] = false, true
	run, err := w.StartWatch(w.Context(), WatchTarget{Session: SessionKey{"test", "away-two"}}, Process{PID: 40})
	w.check(err)
	w.same("with a watcher", w.remove(RemoveRequest{Confirmed: true}).Removed, false)
	w.same("with a watcher", w.remove(RemoveRequest{Name: "away-two"}).Removed, false)
	w.check(run.Close(w.Context()))
	w.same("without the watcher", w.remove(RemoveRequest{}).Removed, true)

	// A single one that may be live needs a confirmation. A confirmation for an away one is not enough.
	for _, name := range []string{"live-one", "unknown-one"} {
		w.same(name, w.remove(RemoveRequest{Name: name}).Removed, false)
		_, err := w.Remove(w.Context(), w.owner, RemoveRequest{Name: name, Confirmed: true, AwayOnly: true})
		w.refused(KindRefused, err)
		w.same(name, w.remove(RemoveRequest{Name: name, Confirmed: true}).Removed, true)
	}
	w.same("without anything to lose", w.remove(RemoveRequest{Name: "no-session"}).Removed, true)
}

func TestRemoveInADatabaseOfTheFirstRelease(t *testing.T) {
	w := newWorld(t, nil)
	w.openFirstRelease()
	schema := w.schema()
	w.same("removed", w.remove(RemoveRequest{Name: "beta", Confirmed: true}).Removed, true)
	w.same("schema", w.schema(), schema)
	w.same("members", w.names(), []string{"alpha", "owner"})
	w.same("recipients", w.post(w.get("alpha"), 1).To, []string{"owner"})
}

// openFirstRelease continues with the database that v0.1.0 wrote.
func (w *world) openFirstRelease() {
	w.Helper()
	raw, err := os.ReadFile("testdata/v0.1.0.db")
	w.check(err)
	w.check(w.Close())
	w.dir = filepath.Join(w.TempDir(), "data")
	w.check(os.Mkdir(w.dir, 0o700))
	w.check(os.WriteFile(filepath.Join(w.dir, FileName), raw, 0o600))
	w.Store = w.open(config.Default())
	w.owner = w.get("owner")
}
