package e2e

import (
	"fmt"
	"os"
	"regexp"
	"runtime"
	"strings"
	"syscall"
	"testing"
	"time"
)

// startup leaves room for starting and ending processes on a busy machine.
const startup = time.Minute

// promised is a time that the program has to keep. A machine with more work than processors cannot show
// that, so there it only has to happen at all.
func promised(d time.Duration) time.Duration {
	var load float64
	if b, err := os.ReadFile("/proc/loadavg"); err == nil {
		fmt.Sscan(string(b), &load)
	}
	if load > float64(runtime.NumCPU()) {
		return startup
	}
	return d
}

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
	if m := b.who().member("receiver"); m.Watcher != "live" || m.Presence != "live" {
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
	if b.who().member("receiver").Watcher != "none" {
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
	eventually(t, startup, "the watcher is registered", func() bool { return b.who().member("receiver").Watcher == "live" })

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

// The printed command is run as it is, by a shell that knows nothing about the watcher.
func TestTheAnnouncedCommandWorks(t *testing.T) {
	odd := `it's "$HOME" $(id) \ *`
	for name, c := range map[string]struct {
		join, watch []string
		client      func(command ...string) []string
	}{
		"explicit session": {
			join:  []string{bridge, "join", "receiver", "--client", "script", "--session", odd},
			watch: []string{bridge, "watch", "--client", "script", "--session", odd},
		},
		"flag":     {join: []string{bridge, "join", "receiver", "--no-session"}, watch: []string{bridge, "watch", "--as", "receiver"}},
		"variable": {join: []string{bridge, "join", "receiver", "--no-session"}, watch: []string{"env", "AGENT_BRIDGE_AS=receiver", bridge, "watch"}},
		"client process": {
			join:   inClaude("c1", bridge, "join", "receiver"),
			watch:  inClaude("c1", bridge, "watch"),
			client: func(command ...string) []string { return inClaude("c1", command...) },
		},
	} {
		t.Run(name, func(t *testing.T) {
			b := newBox(t)
			b.member("sender")
			if c.client == nil {
				// No session id, as in a client that does not publish one.
				c.client = func(command ...string) []string { return append([]string{claude, "--"}, command...) }
			}
			b.runAll(0, c.join)
			b.send("--as", "sender", "--to", "receiver", "--title", "One", "the body")
			line := b.watch(c.watch[0], c.watch[1:]...).next(startup)
			_, command, ok := strings.Cut(line, "Read it with: ")
			if !ok {
				t.Fatalf("the watcher printed %q", line)
			}
			if r := b.runAll(0, c.client("sh", "-c", command)); !strings.Contains(r.out, "the body") || !strings.Contains(r.out, "To receiver (read)") {
				t.Errorf("%s printed\n%s", command, r.out)
			}
			type notice struct {
				Type, Read string
			}
			b.send("--as", "sender", "--thread", "1", "second")
			line = b.watch(c.watch[0], append(c.watch[1:], "--json")...).next(startup)
			if n := parseJSON[notice](t, line); n.Type != "message" || !strings.Contains(b.runAll(0, c.client("sh", "-c", n.Read)).out, "second") {
				t.Errorf("the JSON notice is %+v", n)
			}
		})
	}
}

func TestAPauseHoldsBackTheAgentsAndNotTheOwner(t *testing.T) {
	b := newBox(t)
	b.configure(`{"owner": "jane", "pause": {"messages": 3, "window": "1h"}}`)
	b.member("sender", "receiver")
	agent := b.watch(bridge, "watch", "--as", "receiver")
	owner := b.watch(bridge, "watch", "--as", "jane")
	eventually(t, startup, "both watchers run", func() bool {
		w := b.who()
		return w.member("receiver").Watcher == "live" && w.member("jane").Watcher == "live"
	})

	m1 := b.send("--as", "sender", "--to", "receiver", "--title", "Loop", "x")
	id := fmt.Sprint(m1.ThreadID)
	m2 := b.send("--as", "sender", "--thread", id, "x")
	agent.expect(onTime, m1.ID, m2.ID)
	m3 := b.send("--as", "sender", "--thread", id, "x")
	paused := fmt.Sprintf(`t%s "Loop" is paused, because it got too many messages without you. Read it with: agent-bridge thread show t%[1]s and continue it with: agent-bridge thread continue t%[1]s --as jane`, id)
	if line := owner.next(onTime); line != paused {
		t.Fatalf("the owner's watcher printed %q, want %q", line, paused)
	}

	// More messages do not announce the pause again. One that needs the owner reaches only the owner.
	m4 := b.send("--as", "sender", "--thread", id, "x")
	m5 := b.send("--as", "sender", "--thread", id, "--needs-owner", "x")
	owner.expect(onTime, m5.ID)
	owner.silent(1200 * time.Millisecond)
	agent.silent(100 * time.Millisecond)

	// The printed commands are run as they are.
	commands := regexp.MustCompile(`with: (.*) and continue it with: (.*)$`).FindStringSubmatch(paused)
	shown := b.runAll(0, inClaude("c1", "sh", "-c", commands[1])).out
	if !strings.Contains(shown, "\nThe thread is paused and only the owner can continue it.\n") {
		t.Errorf("%s printed\n%s", commands[1], shown)
	}
	// An agent does not get the owner's command.
	for _, out := range []string{shown, b.runAll(0, inClaude("c1", bridge, "thread", "show", id)).out,
		b.runAll(0, inClaude("c1", bridge, "thread", "show", id, "--json")).out, b.ok("export", id), b.ok("inbox", "--as", "receiver")} {
		if strings.Contains(out, "thread continue") {
			t.Errorf("an agent gets the owner's command:\n%s", out)
		}
	}
	b.run(0, "sh", "-c", commands[2])
	agent.expect(onTime, m3.ID, m4.ID, m5.ID)
	if out := b.ok("thread", "show", id); strings.Contains(out, "is paused") {
		t.Errorf("an open thread can be continued:\n%s", out)
	}
	owner.silent(1200 * time.Millisecond)

	// The next pause is a new one.
	for range 3 {
		b.send("--as", "sender", "--thread", id, "x")
	}
	if line := owner.next(onTime); line != paused {
		t.Errorf("at the second pause the owner's watcher printed %q", line)
	}
	type notice struct{ Type, Read, Continue string }
	second := b.watch(bridge, "watch", "--as", "jane", "--json")
	second.next(startup) // The message that needs the owner.
	if n := parseJSON[notice](t, second.next(startup)); n != (notice{"pause", commands[1], commands[2]}) {
		t.Errorf("the JSON notice is %+v", n)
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
