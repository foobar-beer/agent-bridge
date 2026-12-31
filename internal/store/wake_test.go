package store

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/foobar-beer/agent-bridge/internal/config"
	"github.com/foobar-beer/agent-bridge/internal/wake"
)

var hook = wake.Method{Type: wake.Webhook, URL: "https://example.com/hook/half", Secret: "other-half"}

func webhook(url string) wake.Method { return wake.Method{Type: wake.Webhook, URL: url} }

func second(_ wake.Method, err error) error { return err }

func (w *world) setPing(name string) {
	w.Helper()
	w.check(second(w.SetPing(w.Context(), w.owner, name, hook, wake.Method{})))
}

// claim returns who gets a ping and how long it has to wait, or an empty text.
func (w *world) claim(by string) string {
	w.Helper()
	job, err := w.ClaimPing(w.Context(), by, PingAhead)
	w.check(err)
	if job == nil {
		return ""
	}
	if !reflect.DeepEqual(job.Method, hook) {
		w.Errorf("the method is %#v", job.Method)
	}
	return fmt.Sprint(job.Member, " ", job.Wait)
}

// due is claim for a check that must not leave the ping taken.
func (w *world) due() bool {
	w.Helper()
	due, err := w.PingsDue(w.Context(), PingAhead)
	w.check(err)
	return len(due) > 0
}

func (w *world) finish(by, name string, outcome wake.Outcome) {
	w.Helper()
	w.check(w.FinishPing(w.Context(), by, name, wake.Result{Outcome: outcome, Detail: "detail"}))
}

// pinged sends the ping that has to be due now.
func (w *world) pinged(name string) {
	w.Helper()
	w.same("claimed", w.claim("p"), name+" 0s")
	w.finish("p", name, wake.Accepted)
}

func (w *world) look(m Member) {
	w.Helper()
	_, err := w.Inbox(w.Context(), m, false)
	w.check(err)
}

func (w *world) told(name string, since time.Time) string {
	w.Helper()
	list, err := w.Pings(w.Context(), []string{name}, since)
	w.check(err)
	if len(list) == 0 {
		return ""
	}
	return string(list[0].State)
}

func TestAPingIsOffUntilTheOwnerSetsIt(t *testing.T) {
	w := newWorld(t, nil)
	ctx := w.Context()
	a, b := w.join("alpha"), w.join("beta")
	w.start(a, "beta")
	w.same("due without a ping", w.due(), false)
	if _, err := os.Stat(filepath.Join(w.dir, wakeDir)); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("there is a directory for pings: %v", err)
	}

	w.refused(KindRefused, second(w.SetPing(ctx, b, "beta", hook, wake.Method{})))
	_, err := w.PingInfos(ctx, b)
	w.refused(KindRefused, err)
	_, err = w.PingMethod(ctx, b, "beta")
	w.refused(KindRefused, err)
	_, err = w.DropPing(ctx, b, "beta")
	w.refused(KindRefused, err)
	w.refused(KindNotFound, second(w.SetPing(ctx, w.owner, "nobody", hook, wake.Method{})))
	w.refused(KindRefused, second(w.SetPing(ctx, w.owner, "owner", hook, wake.Method{})))
	w.refused(KindInvalid, second(w.SetPing(ctx, w.owner, "beta", wake.Method{Type: wake.Webhook, URL: "http://example.com/half", Secret: "x"}, wake.Method{})))

	// The message from before does not cost a ping, the next one does.
	w.setPing("beta")
	w.same("due for an old message", w.due(), false)
	w.post(a, 1)
	w.same("due for a new message", w.due(), true)

	for path, want := range map[string]fs.FileMode{"": 0o700, "beta.json": 0o600} {
		info, err := os.Stat(filepath.Join(w.dir, wakeDir, path))
		w.check(err)
		w.same("mode of "+path, info.Mode().Perm(), want)
	}
	infos, err := w.PingInfos(ctx, w.owner)
	w.check(err)
	if text := fmt.Sprintf("%+v", infos); strings.Contains(text, "half") || !strings.Contains(text, "https://example.com/…") {
		t.Errorf("the owner sees %s", text)
	}
	dropped, err := w.DropPing(ctx, w.owner, "beta")
	w.check(err)
	w.same("dropped", dropped, true)
	w.same("due without the ping", w.due(), false)
}

func TestOnePingUntilTheMemberLooks(t *testing.T) {
	w := newWorld(t, nil)
	a, b := w.join("alpha"), w.join("beta")
	w.setPing("beta")
	since := w.clock
	w.start(a, "beta")
	w.same("told before the ping", w.told("beta", since), PingStarted)
	w.pinged("beta")
	w.same("told after the ping", w.told("beta", since), Pinged)
	// Its own messages and those to others wake nobody.
	w.join("gamma")
	w.start(b, "gamma")

	since = w.clock.Add(time.Second)
	for range 5 {
		w.clock = w.clock.Add(10 * time.Minute)
		w.post(a, 1)
		w.same("another ping", w.claim("p"), "")
		w.same("told", w.told("beta", w.clock), PingedBefore)
	}

	// Without a look it is repeated after 1 hour and then after 2.
	w.clock = w.clock.Add(9 * time.Minute)
	w.same("ping after 59 minutes", w.claim("p"), "beta 1m0s")
	w.clock = w.clock.Add(time.Minute)
	w.pinged("beta")
	w.clock = w.clock.Add(110 * time.Minute)
	w.same("ping 110 minutes later", w.claim("p"), "")
	w.clock = w.clock.Add(10 * time.Minute)
	w.pinged("beta")

	// It looks and leaves everything unread. Only new mail counts.
	w.look(b)
	w.clock = w.clock.Add(24 * time.Hour)
	w.same("ping for mail it has seen", w.claim("p"), "")
	w.post(a, 1)
	w.pinged("beta")

	// A message right after a look waits until two minutes after the last ping. The first process that
	// comes takes it over and the others hear when it goes out.
	w.clock = w.clock.Add(20 * time.Second)
	w.look(b)
	w.post(a, 1)
	w.same("told", w.told("beta", w.clock), PingScheduled)
	// A watcher looks again soon, so its process does not wait for that one.
	job, err := w.ClaimPing(w.Context(), "watcher", 0)
	w.check(err)
	w.same("nothing is due now", job == nil, true)
	w.same("first process", w.claim("first"), "beta 1m40s")
	w.same("second process", w.claim("second"), "")
	w.clock = w.clock.Add(100 * time.Second)
	w.same("first process later", w.claim("first"), "beta 0s")
	w.finish("first", "beta", wake.Accepted)

	// Another look before the time comes and the ping is not needed.
	w.look(b)
	w.post(a, 1)
	w.same("process", w.claim("first"), "beta 2m0s")
	w.look(b)
	w.clock = w.clock.Add(2 * time.Minute)
	w.same("process after a look", w.claim("first"), "")
	// It gave the ping back, so the next message does not wait for it.
	w.post(a, 1)
	w.same("next process", w.claim("second"), "beta 0s")
	w.finish("second", "beta", wake.Accepted)

	// Whoever reads or acknowledges a message without the inbox has reacted too.
	for _, react := range []func(id int64) error{
		func(id int64) error { _, err := w.Read(w.Context(), b, []int64{id}); return err },
		func(id int64) error { return w.Ack(w.Context(), b, []int64{id}) },
	} {
		w.look(b)
		w.clock = w.clock.Add(3 * time.Minute)
		m := w.post(a, 1)
		w.pinged("beta")
		w.check(react(m.ID))
		w.clock = w.clock.Add(3 * time.Minute)
		w.same("ping without unread mail", w.claim("p"), "")
		w.post(a, 1)
		w.pinged("beta")
	}
}

// A command costs no paid request, so two of them only have to join the messages that arrive together.
func TestACommandMayFollowSoon(t *testing.T) {
	w := newWorld(t, nil)
	a, b := w.join("alpha"), w.join("beta")
	w.check(second(w.SetPing(w.Context(), w.owner, "beta", wake.Method{Type: wake.Command, Args: []string{"/bin/true"}}, wake.Method{})))
	next := func() string {
		t.Helper()
		job, err := w.ClaimPing(w.Context(), "p", PingAhead)
		w.check(err)
		if job == nil {
			return ""
		}
		return job.Wait.String()
	}
	w.start(a, "beta")
	w.same("the first", next(), "0s")
	w.finish("p", "beta", wake.Accepted)
	w.clock = w.clock.Add(time.Minute)
	w.post(a, 1)
	w.same("without a look", next(), "")
	w.look(b)
	w.post(a, 1)
	w.same("a minute later", next(), "0s")
	w.finish("p", "beta", wake.Accepted)
	w.look(b)
	w.post(a, 1)
	w.same("at once", next(), "5s")
}

func TestAPauseHoldsBackPingsToo(t *testing.T) {
	w := newWorld(t, func(c *config.Config) { c.Pause.Messages = 3 })
	a, b := w.join("alpha"), w.join("beta")
	w.setPing("beta")
	w.start(a, "beta")
	w.pinged("beta")
	w.look(b)
	w.clock = w.clock.Add(3 * time.Minute)
	w.post(b, 1)
	w.same("state", w.post(a, 1).ThreadState, ThreadPaused)
	w.same("due in a paused thread", w.due(), false)
	w.same("told", w.told("beta", w.clock), "")

	// It sees the message in its inbox during the pause. The owner continues and it wakes, the way a
	// watcher announces it then.
	w.look(b)
	w.check(w.Continue(w.Context(), w.owner, 1))
	w.pinged("beta")
}

func TestAWatcherMakesAPingNeedless(t *testing.T) {
	w := newWorld(t, nil)
	a := w.join("alpha")
	w.join("beta")
	w.setPing("beta")
	run, err := w.StartWatch(w.Context(), WatchTarget{Session: SessionKey{"test", "beta"}}, Process{PID: 7})
	w.check(err)
	w.alive[7] = true
	w.start(a, "beta")
	w.same("due with a watcher", w.due(), false)
	w.same("claimed with a watcher", w.claim("p"), "")

	// The watcher is killed. What it announced needs no ping, the next message does.
	w.same("announced", w.notices(run), []int64{1})
	w.alive[7] = false
	w.same("due for an announced message", w.due(), false)
	w.post(a, 1)
	w.pinged("beta")

	members, err := w.Members(w.Context())
	w.check(err)
	w.same("can be pinged", []PingStatus{members[0].Ping, members[1].Ping}, []PingStatus{PingOff, PingActive})
}

func TestOneOfManyProcessesPings(t *testing.T) {
	w := newWorld(t, nil)
	a := w.join("alpha")
	w.join("beta")
	w.setPing("beta")
	w.start(a, "beta")
	var wg sync.WaitGroup
	jobs := make(chan string, 8)
	for i := range 8 {
		s := w.open(config.Default())
		wg.Go(func() {
			if job, err := s.ClaimPing(context.Background(), fmt.Sprint(i), PingAhead); err != nil {
				t.Error(err)
			} else if job != nil {
				jobs <- fmt.Sprint(i)
			}
		})
	}
	wg.Wait()
	w.same("processes that got the ping", len(jobs), 1)

	// It was stopped before it was done. After a while another one may send the ping.
	first := <-jobs
	w.clock = w.clock.Add(pingLease - time.Second)
	w.same("claimed too early", w.claim("next"), "")
	w.clock = w.clock.Add(time.Second)
	w.same("claimed later", w.claim("next"), "beta 0s")
	w.finish(first, "beta", wake.Accepted)
	w.same("a late result does not count", w.told("beta", w.clock), PingStarted)
	if pingLease <= wake.Timeout {
		t.Error("a ping can take longer than others wait for it")
	}
}

func TestAFailedPingIsTriedAgain(t *testing.T) {
	w := newWorld(t, nil)
	a, _ := w.join("alpha"), w.join("beta")
	w.setPing("beta")
	w.start(a, "beta")
	attempt := func(outcome wake.Outcome) {
		t.Helper()
		w.same("claimed", w.claim("p"), "beta 0s")
		w.finish("p", "beta", outcome)
		w.same("told", w.told("beta", w.clock), PingFailed)
	}
	attempt(wake.Unreachable)
	w.clock = w.clock.Add(2 * time.Second)
	attempt(wake.Unreachable)
	w.clock = w.clock.Add(2 * time.Second)
	attempt(wake.Refused)
	w.same("after an error", w.claim("p"), "beta 1m0s")
	w.clock = w.clock.Add(time.Minute)
	attempt(wake.Refused)
	w.clock = w.clock.Add(2 * time.Minute)
	attempt(wake.Refused)
	w.same("after three errors", w.claim("p"), "")

	// A corrected secret does not have to wait and the message is not forgotten.
	w.setPing("beta")
	w.same("claimed", w.claim("p"), "beta 0s")
	// It may have arrived, so it counts like a ping.
	w.finish("p", "beta", wake.Unanswered)
	w.same("told", w.told("beta", w.clock), PingUnanswered)
	w.clock = w.clock.Add(50 * time.Minute)
	w.same("claimed after no answer", w.claim("p"), "")
	w.same("the longest wait", doubled(refusedRetry, 1000), longestWait.Milliseconds())
}

func TestRemovingAMemberDeletesItsSecret(t *testing.T) {
	w := newWorld(t, nil)
	a, _ := w.join("alpha"), w.join("beta")
	w.setPing("beta")
	w.setPing("alpha")
	// The question names the ping, also without unread mail.
	r := w.remove(RemoveRequest{Name: "beta"})
	w.same("what would go", []any{r.Removed, r.Members[0].Ping, r.Members[0].Unread}, []any{false, PingActive, 0})
	w.start(a, "beta")
	w.same("due after the question", w.due(), true)
	w.same("removed", w.remove(RemoveRequest{Name: "beta", Confirmed: true}).Removed, true)
	files, err := os.ReadDir(filepath.Join(w.dir, wakeDir))
	w.check(err)
	w.same("files", files, "[- alpha.json]")

	w.join("beta")
	w.start(a, "beta")
	w.same("due for the new member", w.due(), false)
}

func TestAFileThatOthersCanReadIsNotUsed(t *testing.T) {
	w := newWorld(t, nil)
	a, b := w.join("alpha"), w.join("beta")
	w.setPing("beta")
	file := filepath.Join(w.dir, wakeDir, "beta.json")
	for _, c := range []struct {
		path        string
		open, tight fs.FileMode
	}{{file, 0o640, 0o600}, {filepath.Dir(file), 0o755, 0o700}} {
		w.check(os.Chmod(c.path, c.open))
		w.start(a, "beta")
		w.same("due", w.due(), false)
		w.same("claimed", w.claim("p"), "")
		list, err := w.Pings(w.Context(), []string{"beta"}, w.clock)
		w.check(err)
		want := fmt.Sprintf("%s holds the secret of a ping and other users can open it: run chmod %o", c.path, c.tight)
		if len(list) != 1 || list[0].State != PingFailed || !strings.HasPrefix(list[0].Detail, want) {
			t.Errorf("the sender is told %+v, want %q", list, want)
		}
		if _, err := w.PingMethod(w.Context(), w.owner, "beta"); err == nil || !strings.HasPrefix(err.Error(), want) {
			t.Errorf("the error is %v", err)
		}
		w.look(b) // The mailbox still works.
		w.check(os.Chmod(c.path, c.tight))
	}
	w.pinged("beta")
}

func (w *world) propose(m Member, url string) {
	w.Helper()
	_, stored, _, err := w.ProposePing(w.Context(), m, webhook(url))
	w.check(err)
	w.same("stored", stored, true)
}

// status is what the lists say about a member: its ping and whether a proposal waits.
func (w *world) status(name string) string {
	w.Helper()
	members, err := w.Members(w.Context())
	w.check(err)
	infos, err := w.PingInfos(w.Context(), w.owner)
	w.check(err)
	for _, m := range members {
		if m.Name == name {
			info := infos[slices.IndexFunc(infos, func(p PingInfo) bool { return p.Member == name })]
			w.same("status in both lists", []any{info.Member, info.Status, info.Proposed != ""}, []any{name, m.Ping, m.PingProposed})
			return fmt.Sprint(m.Ping, " ", m.PingProposed)
		}
	}
	return ""
}

func TestAProposalNeedsTheOwner(t *testing.T) {
	w := newWorld(t, nil)
	ctx := w.Context()
	a, b := w.join("alpha"), w.join("beta")
	w.same("status", w.status("beta"), "off false")
	w.propose(b, "https://example.com/hook/half-of-beta")
	w.same("status", w.status("beta"), "off true")
	w.start(a, "beta")
	w.same("due with a proposal", w.due(), false)
	_, err := w.PingMethod(ctx, w.owner, "beta")
	w.refused(KindRefused, err)
	_, err = w.ProposedPing(ctx, b, "beta")
	w.refused(KindRefused, err)
	_, _, _, err = w.ProposePing(ctx, w.owner, webhook(hook.URL))
	w.refused(KindRefused, err)
	_, _, _, err = w.ProposePing(ctx, b, webhook("http://example.com/half"))
	w.refused(KindInvalid, err)

	confirm := func(address string) {
		t.Helper()
		proposed, err := w.ProposedPing(ctx, w.owner, "beta")
		w.check(err)
		w.same("proposed", proposed, webhook(address))
		w.check(second(w.SetPing(ctx, w.owner, "beta", wake.Method{Type: wake.Webhook, URL: address, Secret: "x"}, proposed)))
	}
	confirm("https://example.com/hook/half-of-beta")
	w.same("status", w.status("beta"), "active false")
	w.post(a, 1)
	job, err := w.ClaimPing(ctx, "p", PingAhead)
	w.check(err)
	w.same("URL", job.Method.URL, "https://example.com/hook/half-of-beta")
	w.finish("p", "beta", wake.Accepted)

	// The same URL again is no news. Another one leaves the ping as it is until the owner confirms it.
	_, stored, _, err := w.ProposePing(ctx, b, webhook(job.Method.URL))
	w.check(err)
	w.same("stored", stored, false)
	w.propose(b, "https://example.com/new")
	w.same("status", w.status("beta"), "active true")
	old, err := w.PingMethod(ctx, w.owner, "beta")
	w.check(err)
	w.same("URL in use", old.URL, job.Method.URL)

	// A proposal that comes while the owner types the secret for the one before is not lost.
	w.propose(b, "https://example.com/newer")
	w.check(second(w.SetPing(ctx, w.owner, "beta", hook, webhook("https://example.com/new"))))
	w.same("status", w.status("beta"), "active true")
	confirm("https://example.com/newer")
	dropped, err := w.DropPing(ctx, w.owner, "beta")
	w.check(err)
	w.same("dropped", dropped, true)
	w.same("status", w.status("beta"), "off false")
}

func TestAPingWakesOnlyTheSessionItWasSetFor(t *testing.T) {
	w := newWorld(t, nil)
	ctx := w.Context()
	a := w.join("alpha")
	take := func(session string, takeOver bool) PingStatus {
		t.Helper()
		r, err := w.Join(ctx, JoinRequest{Name: "beta", Session: &SessionKey{"grok-bot", session}, TakeOver: takeOver})
		w.check(err)
		return r.Ping
	}
	w.same("ping of a new name", take("one", false), PingOff)
	w.setPing("beta")
	w.start(a, "beta")
	w.same("ping after joining again", take("one", false), PingActive)
	w.same("due", w.due(), true)

	w.same("ping after another session came", take("two", true), PingStopped)
	w.same("status", w.status("beta"), "stopped false")
	w.same("due", w.due(), false)
	w.same("claimed", w.claim("p"), "")
	_, err := w.PingMethod(ctx, w.owner, "beta")
	w.refused(KindRefused, err)

	// A proposal of the session before is void. The new one brings its own and the mail still waits.
	w.propose(w.get("beta"), "https://example.com/two")
	w.same("status", w.status("beta"), "stopped true")
	take("three", true)
	w.same("status", w.status("beta"), "stopped false")
	w.setPing("beta")
	w.pinged("beta")

	// Two sessions of Grok Bot can use the same id. Only --take-over tells them apart.
	w.same("ping after a take-over with the same id", take("three", true), PingStopped)
	w.post(a, 1)
	w.same("due", w.due(), false)
	w.setPing("beta")
	w.check(w.Leave(ctx, w.get("beta")))
	w.same("status without a session", w.status("beta"), "stopped false")
}

func TestABrokenPingLeavesTheOthersAlone(t *testing.T) {
	w := newWorld(t, nil)
	a := w.join("alpha")
	for _, name := range []string{"beta", "gamma", "delta"} {
		w.join(name)
		w.setPing(name)
	}
	w.check(os.Chmod(filepath.Join(w.dir, wakeDir, "beta.json"), 0o644))
	w.start(a, "beta", "gamma", "delta")
	w.same("claimed", w.claim("p"), "delta 0s")
	w.finish("p", "delta", wake.Refused)
	w.pinged("gamma")
	w.same("delta later", w.claim("p"), "delta 1m0s")
	job, err := w.ClaimPing(w.Context(), "p", PingAhead, "delta")
	w.check(err)
	w.same("job without delta", job == nil, true)
}

func TestRemovingAllThatAreAwayKeepsWhoIsPinged(t *testing.T) {
	w := newWorld(t, nil)
	ctx := w.Context()
	names := []string{"away", "pinged", "proposed", "replaced"}
	for i, name := range names {
		w.joinAt(name, 10+i, false)
	}
	w.setPing("pinged")
	w.setPing("replaced")
	w.propose(w.get("proposed"), "https://example.com/hook")
	_, err := w.Join(ctx, JoinRequest{Name: "replaced", Session: &SessionKey{"test", "other"}, Process: Process{PID: 20}})
	w.check(err)

	// A proposal and a stopped ping are lost only after a question.
	r := w.remove(RemoveRequest{})
	w.same("removed without a confirmation", r.Removed, false)
	w.same("kept", r.Pinged, []string{"pinged"})
	var lost []string
	for _, m := range r.Members {
		lost = append(lost, fmt.Sprint(m.Name, " ", m.Ping, " ", m.PingProposed))
	}
	w.same("what would go", lost, []string{"away off false", "proposed off true", "replaced stopped false"})
	w.same("removed", w.remove(RemoveRequest{Confirmed: true}).Removed, true)
	w.same("members", w.names(), []string{"owner", "pinged"})
	w.same("status", w.status("pinged"), "active false")
}

// A bot can be woken and look before the answer to the request arrives here.
func TestALookDuringTheRequestCounts(t *testing.T) {
	for name, react := range map[string]func(w *world, m Member, id int64){
		"inbox": func(w *world, m Member, _ int64) { w.look(m) },
		"read":  func(w *world, m Member, id int64) { _, err := w.Read(w.Context(), m, []int64{id}); w.check(err) },
		"ack":   func(w *world, m Member, id int64) { w.check(w.Ack(w.Context(), m, []int64{id})) },
	} {
		t.Run(name, func(t *testing.T) {
			w := newWorld(t, nil)
			a, b := w.join("alpha"), w.join("beta")
			w.setPing("beta")
			first := w.start(a, "beta")
			w.same("claimed", w.claim("p"), "beta 0s")
			react(w, b, first.ID)
			w.finish("p", "beta", wake.Accepted)
			w.post(a, first.ThreadID)
			w.same("the next ping", w.claim("p"), "beta 2m0s")
			w.clock = w.clock.Add(pingGap)
			w.pinged("beta")

			// Without a look after that one the long wait begins.
			w.post(a, first.ThreadID)
			w.clock = w.clock.Add(pingGap)
			w.same("due without a look", w.due(), false)
		})
	}
}

func TestAPingNeedsASessionToWake(t *testing.T) {
	w := newWorld(t, nil)
	ctx := w.Context()
	a := w.join("alpha")
	_, err := w.Join(ctx, JoinRequest{Name: "beta"})
	w.check(err)
	w.refused(KindRefused, second(w.SetPing(ctx, w.owner, "beta", hook, wake.Method{})))
	_, _, _, err = w.ProposePing(ctx, w.get("beta"), webhook(hook.URL))
	w.refused(KindRefused, err)
	w.start(a, "beta")
	w.same("due without a session", w.due(), false)
	// An earlier build of the program stored such a ping.
	w.check(w.saveWake("beta", wakeFile{Method: hook}))
	w.start(a, "beta")
	w.same("due with a ping for nobody", w.due(), false)
	w.same("its status", w.status("beta"), "stopped false")
	_, err = w.PingMethod(ctx, w.owner, "beta")
	w.refused(KindRefused, err)

	// A bot whose session is away can be woken, that is what the ping is for.
	away := w.joinAt("gamma", 7, false)
	w.setPing("gamma")
	w.start(a, "gamma")
	w.pinged("gamma")
	w.check(w.Leave(ctx, away))
	w.refused(KindRefused, second(w.SetPing(ctx, w.owner, "gamma", hook, wake.Method{})))
	_, err = w.PingMethod(ctx, w.owner, "gamma")
	w.refused(KindRefused, err)
	w.same("after leave", w.status("gamma"), "stopped false")
	w.joinAt("gamma", 8, false)
	w.same("the same session again", w.status("gamma"), "active false")
}

// The first program with pings knows no commands. While one still runs, it writes the file of a ping back
// without what it does not know.
func TestAnOlderProgramKeepsAProposedCommand(t *testing.T) {
	w := newWorld(t, nil)
	b := w.join("beta")
	w.setPing("beta")
	command := wake.Method{Type: wake.Command, Args: []string{"queue-tool", "hello"}}
	_, _, _, err := w.ProposePing(w.Context(), b, command)
	w.check(err)
	raw, err := os.ReadFile(w.wakePath("beta"))
	w.check(err)
	if strings.Contains(string(raw), "queue-tool") {
		t.Errorf("an older program reads and loses the command: %s", raw)
	}
	proposed := func() wake.Method {
		t.Helper()
		m, err := w.ProposedPing(w.Context(), w.owner, "beta")
		w.check(err)
		return m
	}
	w.same("proposed", proposed(), command)

	// The next proposal takes its place, also when it is a URL.
	w.propose(b, "https://example.com/other")
	w.same("proposed after that", proposed().Type, wake.Webhook)

	v, err := w.loadWake("beta")
	w.check(err)
	v.Proposal = &proposal{Session: v.Session}
	w.check(w.saveWake("beta", v))
	_, err = w.ProposedPing(w.Context(), w.owner, "beta")
	w.refused(KindInvalid, err)
	dropped, err := w.DropPing(w.Context(), w.owner, "beta")
	w.check(err)
	w.same("dropped", dropped, true)
	w.same("after switching off", proposed(), wake.Method{})
}
