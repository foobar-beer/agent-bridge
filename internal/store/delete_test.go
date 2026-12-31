package store

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"github.com/foobar-beer/agent-bridge/internal/config"
)

func (w *world) schema() []string {
	w.Helper()
	rows, err := w.db.Query("SELECT type || ' ' || name || ' ' || coalesce(sql, '') FROM sqlite_master ORDER BY 1")
	w.check(err)
	defer rows.Close()
	var list []string
	for rows.Next() {
		var s string
		w.check(rows.Scan(&s))
		list = append(list, s)
	}
	w.check(rows.Err())
	return list
}

// protected checks that a single message can neither change nor go.
func (w *world) protected(id int64) {
	w.Helper()
	for _, q := range []string{"DELETE FROM messages WHERE id = ?", "UPDATE messages SET body = 'x' WHERE id = ?"} {
		if _, err := w.db.Exec(q, id); err == nil {
			w.Errorf("%q works", q)
		}
	}
}

func TestDeleteRemovesAWholeThread(t *testing.T) {
	w := newWorld(t, nil)
	ctx := w.Context()
	a, b := w.join("alpha"), w.join("beta")
	secret := "a text that must not stay in the file"
	_, err := w.Send(ctx, SendRequest{From: a, To: []string{"beta"}, Title: "Gone", Body: secret})
	w.check(err)
	kept := w.start(a, "beta", w.owner.Name)
	_, err = w.Send(ctx, SendRequest{From: b, ReplyTo: 1, Body: "answer"})
	w.check(err)
	_, err = w.Send(ctx, SendRequest{From: b, ReplyTo: kept.ID, Body: "answer"})
	w.check(err)
	before, schema := w.overview(w.owner)[kept.ThreadID], w.schema()

	_, err = w.Delete(ctx, a, 1, false)
	w.refused(KindRefused, err)
	_, err = w.Delete(ctx, a, 1, true)
	w.refused(KindRefused, err)
	found, err := w.Delete(ctx, w.owner, 1, true)
	w.check(err)
	w.same("messages that would go", found.MessageCount, 2)
	w.same("threads after asking", len(w.overview(w.owner)), 2)
	_, err = w.Delete(ctx, w.owner, 1, false)
	w.check(err)

	w.same("threads", w.overview(w.owner), map[int64]ThreadStatus{kept.ThreadID: before})
	w.same("schema", w.schema(), schema)
	w.protected(kept.ID)
	for table, want := range map[string]int{"messages": 2, "deliveries": 4, "participants": 3} {
		var n int
		w.check(w.db.QueryRow("SELECT count(*) FROM " + table).Scan(&n))
		w.same("rows in "+table, n, want)
	}
	for _, name := range []string{FileName, FileName + "-wal"} {
		raw, err := os.ReadFile(filepath.Join(w.dir, name))
		if err == nil && bytes.Contains(raw, []byte(secret)) {
			t.Errorf("the text is still in %s", name)
		}
	}
}

func TestNumbersAreNeverUsedAgain(t *testing.T) {
	w := newWorld(t, nil)
	ctx := w.Context()
	a := w.join("alpha")
	w.join("beta")
	w.start(a, "beta")
	w.start(a, "beta")
	for _, id := range []int64{2, 1} {
		_, err := w.Delete(ctx, w.owner, id, false)
		w.check(err)
	}
	again := w.open(config.Default())
	r, err := again.Send(ctx, SendRequest{From: a, To: []string{"beta"}, Title: "New", Body: "x"})
	w.check(err)
	w.same("new numbers", []int64{r.ThreadID, r.ID}, []int64{3, 3})

	_, read := w.Read(ctx, a, []int64{2})
	_, reply := w.Send(ctx, SendRequest{From: a, ReplyTo: 2, Body: "x"})
	_, send := w.Send(ctx, SendRequest{From: a, ThreadID: 2, Body: "x"})
	_, show := w.Thread(ctx, 2)
	_, del := w.Delete(ctx, w.owner, 2, false)
	for what, err := range map[string]error{"read": read, "reply": reply, "ack": w.Ack(ctx, a, []int64{2})} {
		w.refused(KindNotFound, err)
		w.same(what, err, "message m2 was deleted by the owner")
	}
	for what, err := range map[string]error{"send": send, "show": show, "delete": del, "finish": w.Finish(ctx, a, 2)} {
		w.refused(KindNotFound, err)
		w.same(what, err, "thread t2 was deleted by the owner")
	}
	_, err = w.Read(ctx, a, []int64{4})
	w.same("a number that was never used", err, "there is no message m4")
}

func TestAWatcherSurvivesADeletedThread(t *testing.T) {
	w := newWorld(t, nil)
	a := w.join("alpha")
	w.join("beta")
	run := w.watch("beta")
	w.start(a, "beta")
	w.same("announced", w.notices(run), []int64{1})
	w.start(a, "beta")
	_, err := w.Delete(w.Context(), w.owner, 1, false)
	w.check(err)
	_, err = w.Delete(w.Context(), w.owner, 2, false)
	w.check(err)
	w.same("announced after the deletion", w.notices(run), []int64{})
	w.start(a, "beta")
	w.same("announced later", w.notices(run), []int64{3})
}

// testdata/v0.1.0.db was written by the released v0.1.0: alpha, beta and the owner in t1 with m1 and
// m2, alpha and beta in t2 with m3.
func TestADatabaseOfTheFirstRelease(t *testing.T) {
	w := newWorld(t, nil)
	raw, err := os.ReadFile("testdata/v0.1.0.db")
	w.check(err)
	w.check(w.Close())
	w.dir = filepath.Join(t.TempDir(), "data")
	w.check(os.Mkdir(w.dir, 0o700))
	w.check(os.WriteFile(filepath.Join(w.dir, FileName), raw, 0o600))
	w.Store = w.open(config.Default())
	w.owner = w.get("owner")
	schema := w.schema()

	w.same("threads", len(w.overview(w.owner)), 2)
	w.same("unread", w.overview(w.owner)[1].Unread, 2)
	_, err = w.Delete(w.Context(), w.owner, 2, false)
	w.check(err)
	w.protected(1)
	w.same("the next message", w.post(w.get("alpha"), 1).ID, 4)
	// The first release has to be able to go on with it.
	w.same("schema", w.schema(), schema)
	var v int
	w.check(w.db.QueryRow("PRAGMA user_version").Scan(&v))
	w.same("version", v, 1)
}
