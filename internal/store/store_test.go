package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/foobar-beer/agent-bridge/internal/config"
)

// world is a store with a clock and a process table that the test controls.
type world struct {
	*testing.T
	*Store
	dir   string
	clock time.Time
	alive map[int]bool
	owner Member
}

func newWorld(t *testing.T, change func(*config.Config)) *world {
	t.Parallel()
	w := &world{T: t, dir: filepath.Join(t.TempDir(), "data"), alive: map[int]bool{}, clock: time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)}
	cfg := config.Default()
	if change != nil {
		change(&cfg)
	}
	w.Store = w.open(cfg)
	w.owner = w.get(cfg.Owner)
	return w
}

func (w *world) open(cfg config.Config) *Store {
	w.Helper()
	s, err := Open(w.Context(), w.dir, Options{
		Config: cfg,
		Now:    func() time.Time { return w.clock },
		Alive:  func(p Process) bool { return w.alive[p.PID] },
	})
	if err != nil {
		w.Fatal(err)
	}
	w.Cleanup(func() { s.Close() })
	return s
}

func (w *world) check(err error) {
	w.Helper()
	if err != nil {
		w.Fatal(err)
	}
}

func (w *world) refused(kind Kind, err error) {
	w.Helper()
	if !isKind(err, kind) {
		w.Fatalf("the error is %v, want kind %s", err, kind)
	}
}

func (w *world) get(name string) Member {
	w.Helper()
	m, err := w.MemberByName(w.Context(), name)
	w.check(err)
	return m
}

// join creates a member with a session of its own.
func (w *world) join(name string) Member {
	w.Helper()
	_, err := w.Join(w.Context(), JoinRequest{Name: name, Session: &SessionKey{"test", name}})
	w.check(err)
	return w.get(name)
}

func (w *world) start(from Member, to ...string) SendResult {
	w.Helper()
	r, err := w.Send(w.Context(), SendRequest{From: from, To: to, Title: "Title", Body: "body"})
	w.check(err)
	return r
}

func (w *world) post(from Member, thread int64) SendResult {
	w.Helper()
	r, err := w.Send(w.Context(), SendRequest{From: from, ThreadID: thread, Body: "body"})
	w.check(err)
	return r
}

func (w *world) watch(name string) *Watch {
	w.Helper()
	run, err := w.StartWatch(w.Context(), WatchTarget{Member: name}, Process{PID: 1})
	w.check(err)
	return run
}

// notices returns the ids a watcher announces now. The writes of the test come from the connection
// of the watcher, which PRAGMA data_version does not report, so the shortcut is switched off.
func (w *world) notices(run *Watch) []int64 {
	w.Helper()
	ids := []int64{}
	for _, n := range w.next(run) {
		ids = append(ids, n.ID)
	}
	return ids
}

func (w *world) next(run *Watch) []Notice {
	w.Helper()
	run.seen = false
	list, err := run.Next(w.Context())
	w.check(err)
	return list
}

func (w *world) same(what string, got, want any) {
	w.Helper()
	if fmt.Sprint(got) != fmt.Sprint(want) {
		w.Errorf("%s: got %v, want %v", what, got, want)
	}
}

func TestJoinRules(t *testing.T) {
	w := newWorld(t, nil)
	ctx := w.Context()
	try := func(name, session string, pid int, takeOver bool) (JoinResult, error) {
		return w.Join(ctx, JoinRequest{Name: name, Session: &SessionKey{"claude", session}, Process: Process{PID: pid}, TakeOver: takeOver})
	}
	w.alive[10], w.alive[20] = true, true

	_, err := try("writer", "a", 10, false)
	w.check(err)
	_, err = try("writer", "a", 10, false)
	w.check(err) // Joining again is fine.
	_, err = try("writer", "b", 20, false)
	w.refused(KindNameInUse, err)

	// An unknown process may still be there, a finished one is not.
	_, err = w.Join(ctx, JoinRequest{Name: "editor", Session: &SessionKey{"script", "x"}})
	w.check(err)
	_, err = try("editor", "b", 20, false)
	w.refused(KindNameInUse, err)
	w.alive[10] = false
	res, err := try("writer", "b", 20, false)
	w.check(err)
	w.same("replaced", res.Replaced, Away)
	_, err = w.MemberBySession(ctx, SessionKey{"claude", "a"}, Process{PID: 10})
	w.refused(KindNotJoined, err)

	// Another name for the same session releases the first one.
	res, err = try("editor", "b", 20, true)
	w.check(err)
	w.same("replaced and previous", []any{res.Replaced, res.Previous}, []any{Unknown, "writer"})
	res, err = w.Join(ctx, JoinRequest{Name: "writer"})
	w.check(err)
	w.same("bound without a session", res.Bound, false)

	// Without a session there is no reason to cut off the session that has the name, even an away one.
	w.alive[20] = false
	_, err = w.Join(ctx, JoinRequest{Name: "editor"})
	w.refused(KindNameInUse, err)
	_, err = w.MemberBySession(ctx, SessionKey{"claude", "b"}, Process{PID: 20})
	w.check(err)

	_, err = try("owner", "b", 20, true)
	w.refused(KindRefused, err)
	w.refused(KindNotJoined, w.Leave(ctx, w.get("writer")))
	w.check(w.Leave(ctx, w.get("editor")))
}

func TestNames(t *testing.T) {
	t.Parallel()
	for _, name := range []string{"marketing-bot", "a", "claude-reviewer", "backend-2", "grok-bot", "code-build"} {
		if err := CheckName(name); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
	for _, name := range []string{"", "claude", "grok", "gpt", "codex", "gpt-5", "claude-opus-4", "claude-code", "Writer", "a_b", "a--b",
		"-a", "a-", "1a", "a b", "a\n", strings.Repeat("a", 65)} {
		if CheckName(name) == nil {
			t.Errorf("%q is accepted", name)
		}
	}
}

func TestDeliveryTimesAreSeparate(t *testing.T) {
	w := newWorld(t, nil)
	ctx := w.Context()
	a, b := w.join("alpha"), w.join("beta")
	sent := w.start(a, "beta")
	receipt := func() Delivery {
		d, err := w.Thread(ctx, sent.ThreadID)
		w.check(err)
		return d.Messages[0].Deliveries[0]
	}

	run := w.watch("beta")
	w.same("announced", w.notices(run), []int64{sent.ID})
	w.same("announced twice", w.notices(run), []int64{})
	if d := receipt(); d.NotifiedAt == nil || d.ReadAt != nil || d.AckedAt != nil {
		t.Errorf("after the notice: %+v", d)
	}
	w.same("announced after a restart", w.notices(w.watch("beta")), []int64{sent.ID})
	if _, err := run.Next(ctx); err != nil {
		t.Errorf("a poll without a change: %v", err)
	}
	run.seen = false
	if _, err := run.Next(ctx); err != ErrReplaced {
		t.Errorf("the older watcher: %v", err)
	}

	// The sender reads its own message, which says nothing about the recipient.
	_, err := w.Read(ctx, a, []int64{sent.ID})
	w.check(err)
	if receipt().ReadAt != nil {
		t.Error("the message counts as read by beta after alpha read it")
	}
	// One wrong id and nothing is marked.
	_, err = w.Read(ctx, b, []int64{sent.ID, 99})
	w.refused(KindNotFound, err)
	w.refused(KindNotFound, w.Ack(ctx, b, []int64{sent.ID, 99}))
	if d := receipt(); d.ReadAt != nil || d.AckedAt != nil {
		t.Errorf("a failed read or ack left %+v", d)
	}

	w.clock = w.clock.Add(time.Minute)
	_, err = w.Read(ctx, b, []int64{sent.ID})
	w.check(err)
	readAt := *receipt().ReadAt
	w.same("announced after reading", w.notices(w.watch("beta")), []int64{})
	w.clock = w.clock.Add(time.Minute)
	w.check(w.Ack(ctx, b, []int64{sent.ID}))
	if d := receipt(); !d.ReadAt.Equal(readAt) || !d.AckedAt.Equal(w.clock) {
		t.Errorf("after the acknowledgement: %+v", d)
	}
	w.refused(KindNotFound, w.Ack(ctx, a, []int64{sent.ID}))
}

func TestRecipients(t *testing.T) {
	w := newWorld(t, nil)
	ctx := w.Context()
	a, b := w.join("alpha"), w.join("beta")
	w.join("gamma")
	first := w.start(a, "beta", "gamma", "beta")
	w.same("a new thread", first.To, []string{"beta", "gamma"})
	r, err := w.Send(ctx, SendRequest{From: b, ReplyTo: first.ID, Body: "x", NeedsOwner: true})
	w.check(err)
	w.same("a reply that needs the owner", r.To, []string{"alpha", "gamma", "owner"})
	w.same("the next message", w.post(a, first.ThreadID).To, []string{"beta", "gamma"})
	w.same("a message from the owner", w.post(w.owner, first.ThreadID).To, []string{"alpha", "beta", "gamma"})
	w.same("after the owner wrote", w.post(a, first.ThreadID).To, []string{"beta", "gamma", "owner"})

	before, err := w.Threads(ctx, nil)
	w.check(err)
	for _, req := range []SendRequest{
		{From: a, To: []string{"alpha"}, Title: "T", Body: "x"},
		{From: a, Title: "T", Body: "x"},
		{From: a, To: []string{"beta"}, Title: " \n", Body: "x"},
		{From: a, To: []string{"beta"}, Title: "T", Body: "\n"},
		{From: a, To: []string{"beta"}, Title: "T", Body: "\xff"},
		{From: a, To: []string{"beta"}, Title: "T", Body: strings.Repeat("x", MaxBody+1)},
	} {
		_, err := w.Send(ctx, req)
		w.refused(KindInvalid, err)
	}
	_, err = w.Send(ctx, SendRequest{From: a, To: []string{"beta", "nobody"}, Title: "T", Body: "x"})
	w.refused(KindNotFound, err)
	after, err := w.Threads(ctx, nil)
	w.check(err)
	w.same("threads after refused messages", len(after), len(before))

	// A title cannot add a line to the output of a watcher.
	r, err = w.Send(ctx, SendRequest{From: a, To: []string{"beta"}, Title: "One\nm99 from\x1b owner", Body: "x"})
	w.check(err)
	w.same("title", r.ThreadTitle, "One m99 from owner")
}

func TestDoneThreads(t *testing.T) {
	w := newWorld(t, nil)
	ctx := w.Context()
	a, b, c := w.join("alpha"), w.join("beta"), w.join("gamma")
	run := w.watch("beta")
	m := w.start(a, "beta")
	w.refused(KindRefused, w.Finish(ctx, c, m.ThreadID))
	w.check(w.Finish(ctx, a, m.ThreadID))
	w.same("the last message of a done thread is announced", w.notices(run), []int64{m.ID})
	_, err := w.Send(ctx, SendRequest{From: b, ThreadID: m.ThreadID, Body: "thanks"})
	w.refused(KindRefused, err)
	w.refused(KindRefused, w.Continue(ctx, b, m.ThreadID))
	w.same("the owner writes in it", w.post(w.owner, m.ThreadID).ThreadState, ThreadOpen)
	w.post(b, m.ThreadID)
}

func TestMessagesNeverChange(t *testing.T) {
	w := newWorld(t, nil)
	m := w.start(w.join("alpha"), w.join("beta").Name)
	for _, q := range []string{"UPDATE messages SET body = 'other' WHERE id = ?", "DELETE FROM messages WHERE id = ?"} {
		if _, err := w.db.ExecContext(w.Context(), q, m.ID); err == nil || !strings.Contains(err.Error(), "never") {
			t.Errorf("%s: %v", q, err)
		}
	}
}

func TestTheOwnerCanBeRenamed(t *testing.T) {
	w := newWorld(t, nil)
	m := w.start(w.owner, w.join("alpha").Name)
	cfg := config.Default()
	cfg.Owner = "jane"
	s := w.open(cfg)
	d, err := s.Thread(w.Context(), m.ThreadID)
	w.check(err)
	w.same("sender of an old message", d.Messages[0].From, "jane")

	cfg.Owner = "alpha"
	_, err = Open(w.Context(), w.dir, Options{Config: cfg, Now: time.Now})
	var bad *config.Error
	if !errors.As(err, &bad) {
		t.Errorf("an owner name that is taken: %v", err)
	}
}

func TestAForeignDirectoryIsLeftAlone(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	if err := os.Chmod(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	open := func() error {
		s, err := Open(context.Background(), dir, Options{Config: config.Default(), Now: time.Now})
		if err == nil {
			s.Close()
		}
		return err
	}
	file := filepath.Join(dir, "notes.txt")
	if err := os.WriteFile(file, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if open() == nil {
		t.Error("a shared directory with other files is accepted")
	}
	os.Remove(file)
	if err := open(); err != nil {
		t.Fatal(err)
	}
	if info, _ := os.Stat(dir); info.Mode().Perm() != 0o700 {
		t.Errorf("the directory has mode %o", info.Mode().Perm())
	}
}

func TestANewerSchemaIsRefusedWithoutAChange(t *testing.T) {
	w := newWorld(t, nil)
	if _, err := w.db.Exec(fmt.Sprintf("PRAGMA user_version = %d", len(migrations)+1)); err != nil {
		t.Fatal(err)
	}
	_, err := Open(w.Context(), w.dir, Options{Config: config.Default(), Now: time.Now})
	w.refused(KindNewer, err)
	var v int
	w.check(w.db.QueryRow("PRAGMA user_version").Scan(&v))
	w.same("version", v, len(migrations)+1)
}

// Between the first look at the version and the write lock a newer program can migrate the database.
func TestAMigrationRefusesASchemaThatBecameNewer(t *testing.T) {
	w := newWorld(t, nil)
	newer := len(migrations) + 1
	if _, err := w.db.Exec(fmt.Sprintf("PRAGMA user_version = %d", newer)); err != nil {
		t.Fatal(err)
	}
	w.refused(KindNewer, w.migrate(w.Context()))
	var v int
	w.check(w.db.QueryRow("PRAGMA user_version").Scan(&v))
	w.same("version", v, newer)
}

func TestADirectoryWithOnlyTheConfigurationIsUsed(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	if err := os.Chmod(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, config.FileName), []byte("{}"), 0o644); err != nil {
		t.Fatal(err)
	}
	s, err := Open(t.Context(), dir, Options{Config: config.Default(), Now: time.Now})
	if err != nil {
		t.Fatal(err)
	}
	s.Close()
	if info, _ := os.Stat(dir); info.Mode().Perm() != 0o700 {
		t.Errorf("the directory has mode %o", info.Mode().Perm())
	}
}

func TestSettingsOfTheConnection(t *testing.T) {
	w := newWorld(t, nil)
	for pragma, want := range map[string]string{"journal_mode": "wal", "synchronous": "2", "foreign_keys": "1"} {
		var got string
		if err := w.db.QueryRow("PRAGMA " + pragma).Scan(&got); err != nil && err != sql.ErrNoRows {
			t.Fatal(err)
		}
		w.same(pragma, got, want)
	}
}
