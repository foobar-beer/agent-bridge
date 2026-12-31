package e2e

import (
	"fmt"
	"strings"
	"syscall"
	"testing"
	"time"
)

// startup leaves room for starting and ending processes on a busy machine.
const startup = 10 * time.Second

func TestWatchPrintsTheBacklogAndThenNewMail(t *testing.T) {
	b := newBox(t)
	b.member("sender")
	b.runAll(0, inClaude("c1", bridge, "join", "receiver"))
	first := b.send("--as", "sender", "--to", "receiver", "--title", "One", "secret body one")
	second := b.send("--as", "sender", "--to", "receiver", "--title", "Two", "secret body two")
	read := b.send("--as", "sender", "--to", "receiver", "--title", "Three", "already read")
	b.runAll(0, inClaude("c1", bridge, "read", fmt.Sprint(read.ID)))

	command := inClaude("c1", inShell(bridge, "watch")...)
	w := b.watch(command[0], command[1:]...)
	line := w.next(startup)
	want := fmt.Sprintf(`m%d from sender in t%d "One". Read it with: agent-bridge read m%[1]d`, first.ID, first.ThreadID)
	if line != want {
		t.Errorf("the watcher printed %q, want %q", line, want)
	}
	w.expect(onTime, second.ID)

	// Measured from before the send, so the time to start and store is included.
	for i := range 4 {
		start := time.Now()
		m := b.send("--as", "sender", "--thread", fmt.Sprint(first.ThreadID), "secret body")
		line := w.next(onTime - time.Since(start))
		if !strings.HasPrefix(line, fmt.Sprintf("m%d ", m.ID)) || strings.Contains(line, "secret") {
			t.Errorf("message %d: the watcher printed %q", i, line)
		}
		time.Sleep(time.Duration(i) * 130 * time.Millisecond)
	}
	w.silent(time.Second)
	if m := b.who().member("receiver"); !m.Watching || m.Presence != "live" {
		t.Errorf("the member with a watcher is listed as %+v", m)
	}
}

func TestWatchAnnouncesUnreadMessagesAgainAfterARestart(t *testing.T) {
	b := newBox(t)
	b.member("sender", "receiver")
	m1 := b.send("--as", "sender", "--to", "receiver", "--title", "One", "x")
	m2 := b.send("--as", "sender", "--to", "receiver", "--title", "Two", "x")

	w := b.watch(bridge, "watch", "--as", "receiver")
	w.expect(startup, m1.ID, m2.ID)
	b.ok("read", fmt.Sprint(m1.ID), "--as", "receiver")
	w.cmd.Process.Signal(syscall.SIGTERM)
	w.ends(startup)
	if err := w.cmd.Wait(); err != nil {
		t.Errorf("a watcher that is told to end: %v", err)
	}
	if b.who().member("receiver").Watching {
		t.Error("the watcher is still listed after its end")
	}

	w = b.watch(bridge, "watch", "--as", "receiver")
	w.expect(startup, m2.ID)
	w.silent(time.Second)
}

func TestWatchIsSilentUntilTheSessionJoins(t *testing.T) {
	b := newBox(t)
	b.member("sender", "receiver")
	b.ok("leave", "--as", "receiver")
	m := b.send("--as", "sender", "--to", "receiver", "--title", "Early", "x")

	command := inClaude("c1", bridge, "watch")
	w := b.watch(command[0], command[1:]...)
	w.silent(1500 * time.Millisecond)
	b.runAll(0, inClaude("c1", bridge, "join", "receiver"))
	w.expect(onTime, m.ID)

	b.runAll(0, inClaude("c1", bridge, "leave"))
	b.send("--as", "sender", "--to", "receiver", "--title", "Late", "x")
	w.silent(1500 * time.Millisecond)
}

func TestWatchEndsWithItsClient(t *testing.T) {
	b := newBox(t)
	command := inClaude("c1", inShell(bridge, "watch")...)
	w := b.watch(command[0], command[1:]...)
	b.runAll(0, inClaude("c1", bridge, "join", "receiver"))
	eventually(t, startup, "the watcher is registered", func() bool { return b.who().member("receiver").Watching })

	// Only the client is killed. The shell and the watcher lose their ancestor. There is no Wait here,
	// because it would close the pipe and end the watcher that way.
	w.cmd.Process.Kill()
	w.ends(startup)
}

func TestANewerWatcherReplacesTheOlderOne(t *testing.T) {
	b := newBox(t)
	b.member("sender")
	command := inGrok("g1", bridge, "watch")
	b.runAll(0, inGrok("g1", bridge, "join", "receiver"))
	first := b.watch(command[0], command[1:]...)
	m1 := b.send("--as", "sender", "--to", "receiver", "--title", "One", "x")
	first.expect(startup, m1.ID)

	second := b.watch(command[0], command[1:]...)
	second.expect(startup, m1.ID)
	first.ends(startup)
	m2 := b.send("--as", "sender", "--to", "receiver", "--title", "Two", "x")
	second.expect(onTime, m2.ID)
	select {
	case l := <-first.lines:
		t.Errorf("the replaced watcher printed %q", l)
	default:
	}
}

func TestAPausedThreadWakesNobodyUntilTheOwnerContinues(t *testing.T) {
	b := newBox(t)
	b.configure(`{"owner": "jane", "pause": {"messages": 3, "window": "1h"}}`)
	b.member("sender", "receiver")
	w := b.watch(bridge, "watch", "--as", "receiver")
	m1 := b.send("--as", "sender", "--to", "receiver", "--title", "Loop", "x")
	id := fmt.Sprint(m1.ThreadID)
	m2 := b.send("--as", "sender", "--thread", id, "x")
	w.expect(startup, m1.ID, m2.ID)
	m3 := b.send("--as", "sender", "--thread", id, "x")
	m4 := b.send("--as", "sender", "--thread", id, "x")
	if m2.State != "open" || m3.State != "paused" || m4.State != "paused" {
		t.Fatalf("states after messages 2, 3 and 4: %s, %s, %s", m2.State, m3.State, m4.State)
	}
	w.silent(1500 * time.Millisecond)

	// Another thread is not affected.
	other := b.send("--as", "sender", "--to", "receiver", "--title", "Other", "x")
	w.expect(onTime, other.ID)

	b.run(6, bridge, "thread", "continue", id, "--as", "sender")
	b.run(6, bridge, "thread", "done", id, "--as", "sender")
	b.ok("thread", "continue", id, "--as", "jane")
	w.expect(onTime, m3.ID, m4.ID)
}
