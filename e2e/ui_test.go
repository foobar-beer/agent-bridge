package e2e

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// pane is a terminal with a shell in it, in a tmux server of its own.
type pane struct {
	box
	socket string
}

func (b box) pane(width, height int) *pane {
	b.t.Helper()
	if _, err := exec.LookPath("tmux"); err != nil {
		b.t.Skip("tmux is not installed")
	}
	// The path of a socket has to be short.
	dir, err := os.MkdirTemp("", "ab-")
	if err != nil {
		b.t.Fatal(err)
	}
	p := &pane{b, filepath.Join(dir, "tmux")}
	b.t.Cleanup(func() {
		p.command("tmux", "-S", p.socket, "kill-server").Run()
		os.RemoveAll(dir)
	})
	p.tmux("-f", "/dev/null", "new-session", "-d", "-s", "ui", "-x", fmt.Sprint(width), "-y", fmt.Sprint(height), "env PS1='ready> ' sh")
	p.prompt()
	return p
}

func (p *pane) tmux(args ...string) string {
	p.t.Helper()
	return p.run(0, "tmux", append([]string{"-S", p.socket}, args...)...).out
}

func (p *pane) screen() string { p.t.Helper(); return p.tmux("capture-pane", "-p", "-t", "ui") }

func (p *pane) press(keys ...string) {
	p.t.Helper()
	p.tmux(append([]string{"send-keys", "-t", "ui"}, keys...)...)
}

func (p *pane) write(text string) { p.t.Helper(); p.press("-l", text) }

// prompt waits until the shell takes the next command. Keys that arrive while a program still ends are lost.
func (p *pane) prompt() {
	p.t.Helper()
	eventually(p.t, startup, "the shell waits for a command", func() bool {
		lines := strings.Split(strings.TrimSpace(p.screen()), "\n")
		return strings.TrimSpace(lines[len(lines)-1]) == "ready>"
	})
}

// shows waits for a text and returns how long that took.
func (p *pane) shows(text string) time.Duration {
	p.t.Helper()
	start := time.Now()
	for {
		s := p.screen()
		if strings.Contains(s, text) {
			return time.Since(start)
		}
		if time.Since(start) > startup {
			p.t.Fatalf("the terminal does not show %q:\n%s", text, s)
		}
		time.Sleep(30 * time.Millisecond)
	}
}

// modes describes the state of the terminal that a program can leave behind.
func (p *pane) modes() string {
	p.t.Helper()
	// The end of an earlier answer can still be on the screen, so every question has its own.
	end := fmt.Sprintf("END%d", time.Now().UnixNano())
	p.press("clear; stty -a; echo "+end, "Enter")
	p.shows("\n" + end)
	settings, _, _ := strings.Cut(p.screen(), "\n"+end)
	return settings + "\n" +
		p.tmux("display-message", "-p", "-t", "ui", "alternate=#{alternate_on} cursor=#{cursor_flag} keypad=#{keypad_flag} keys=#{keypad_cursor_flag} mouse=#{mouse_any_flag} wrap=#{wrap_flag}")
}

type inboxOutput struct {
	Messages []struct {
		ID   int64  `json:"id"`
		From string `json:"from"`
	} `json:"messages"`
}

func TestTheOwnerTakesPartInTheTerminalApp(t *testing.T) {
	b := newBox(t)
	b.runAll(0, inClaude("c1", bridge, "join", "writer"))
	b.runAll(0, inGrok("g1", bridge, "join", "tester"))
	b.runAll(0, inClaude("c1", bridge, "send", "--to", "tester", "--title", "Between agents", "nobody asked the owner"))

	p := b.pane(80, 24)
	before := p.modes()
	p.press("agent-bridge ui", "Enter")
	p.shows("Between agents")

	// A message of another session appears by itself, first in the list and then in the conversation.
	b.runAll(0, inClaude("c1", bridge, "send", "--to", "owner", "--needs-owner", "--title", "Release", "May I release it?"))
	d := p.shows("NEEDS YOU")
	t.Logf("in the list after %s", d)
	if d > promised(1500*time.Millisecond) {
		t.Errorf("the message appeared after %s", d)
	}
	p.press("Up", "Enter")
	p.shows("May I release it?")
	for i := range 3 {
		text := fmt.Sprintf("more text %d", i)
		b.runAll(0, inClaude("c1", bridge, "send", "--thread", "t2", text))
		d := p.shows(text)
		t.Logf("in the conversation after %s", d)
		if d > promised(1500*time.Millisecond) {
			t.Errorf("message %d appeared after %s", i, d)
		}
	}
	eventually(t, startup, "the owner has read everything", func() bool {
		return len(parseJSON[inboxOutput](t, b.ok("inbox", "--as", "owner", "--json")).Messages) == 0
	})

	// The answer reaches the inbox of the session.
	p.press("r")
	p.shows("Answer m5 from writer")
	p.write("Yes, please.")
	p.press("Enter")
	p.write("Thank you.")
	p.press("C-s")
	p.shows("Sent m6")
	in := parseJSON[inboxOutput](t, b.runAll(0, inClaude("c1", bridge, "inbox", "--json")).out)
	if len(in.Messages) != 1 || in.Messages[0].From != "owner" {
		t.Fatalf("the inbox of the session: %+v", in)
	}
	if out := b.runAll(0, inClaude("c1", bridge, "read", "m6")).out; !strings.Contains(out, "answers m5") || !strings.Contains(out, "Yes, please.\nThank you.") {
		t.Errorf("the session reads:\n%s", out)
	}
	p.shows("To writer (read)")

	// Join a thread, start one and write to everybody.
	p.press("Escape")
	p.shows("Threads")
	p.press("G", "Enter")
	p.shows("You do not take part")
	p.press("t")
	p.shows("You take part in t1 now")
	p.press("n")
	p.shows("To 0 of 2")
	p.press("Space", "Tab")
	p.write("Question")
	p.press("Tab")
	p.write("How is it going?")
	// ctrl+enter as Alacritty sends it.
	p.press("-H", "1b", "5b", "31", "33", "3b", "35", "75")
	p.shows("t3 Question")
	p.press("b")
	p.shows("To 2 of 2")
	p.write("News")
	p.press("Tab")
	p.write("Hello everybody")
	p.press("C-s")
	p.shows("t4 News")
	if n := len(parseJSON[inboxOutput](t, b.runAll(0, inGrok("g1", bridge, "inbox", "--json")).out).Messages); n != 3 {
		t.Errorf("the other session has %d messages, want the first one, the question and the news", n)
	}

	// The window changes its size, also below what the app can use.
	p.press("G") // the keys come back in place of the notice
	// tmux tells the program a little later, so every size waits for what only it shows.
	for _, size := range [][3]string{{"130", "40", "│ t4 News"}, {"20", "5", "The window is too"}, {"50", "16", "d done …"}, {"80", "24", "esc back"}} {
		p.tmux("resize-window", "-t", "ui", "-x", size[0], "-y", size[1])
		p.shows(size[2])
		if size[0] != "20" {
			p.shows("Hello everybody")
		}
	}
	b.runAll(0, inClaude("c1", bridge, "send", "--thread", "t4", "still alive"))
	p.shows("still alive")

	p.press("Escape")
	p.shows("Threads")
	p.press("q")
	p.prompt()
	if s := p.screen(); !strings.Contains(s, "\nEND") || strings.Contains(s, "News") {
		t.Errorf("the app left something on the screen or did not bring back what was there:\n%s", s)
	}
	if after := p.modes(); after != before {
		t.Errorf("the terminal after the app is\n%s\nand before it was\n%s", after, before)
	}
}

func TestTheOwnerFollowsAgentsThatTalkToEachOther(t *testing.T) {
	b := newBox(t)
	b.runAll(0, inClaude("c1", bridge, "join", "writer"))
	b.runAll(0, inGrok("g1", bridge, "join", "tester"))
	p := b.pane(80, 24)
	p.press("agent-bridge ui", "Enter")
	p.shows("There are no threads yet")

	b.runAll(0, inClaude("c1", bridge, "send", "--to", "tester", "--title", "Between agents", "Can you test it?"))
	p.shows("Between agents")
	p.shows("1 not seen")
	p.press("Enter")
	p.shows("Can you test it?")
	b.runAll(0, inGrok("g1", bridge, "reply", "m1", "It works."))
	p.shows("It works.")
	b.runAll(0, inClaude("c1", bridge, "reply", "m2", "Then I release it."))
	p.shows("Then I release it.")
	p.shows("You do not take part")

	// Both answers are still unread for the agents and the owner is no participant.
	out := b.ok("thread", "show", "t1")
	if !strings.Contains(out, "Participants: tester, writer\n") || strings.Contains(out, "(read)") || strings.Contains(out, "owner (") {
		t.Errorf("watching changed the thread:\n%s", out)
	}
	p.press("Escape")
	p.shows("Threads")
	if s := p.screen(); strings.Contains(s, "not seen") {
		t.Errorf("the thread is still marked:\n%s", s)
	}
	p.press("Enter", "r")
	p.shows("Answer m3 from writer")
	p.write("Wait for me.")
	p.press("C-s")
	p.shows("Sent m4")
	for _, inbox := range [][]string{inClaude("c1", bridge, "read", "m4"), inGrok("g1", bridge, "read", "m4")} {
		if out := b.runAll(0, inbox).out; !strings.Contains(out, "m4 from owner") {
			t.Errorf("the agent reads:\n%s", out)
		}
	}
}

// A bot that two others forgot gets into their thread, is woken by its URL and reads what was there before.
func TestTheOwnerInvitesABotIntoAThread(t *testing.T) {
	b := newBox(t)
	s := b.newService()
	s.member("alpha", "beta")
	s.runAll(0, inGrokBot(bridge, "join", "launch-bot", "--client", "grok-bot", "--session", "launch-bot"))
	s.set("launch-bot")
	s.send("--as", "alpha", "--to", "beta", "--title", "Launch copy", "the earlier text")

	p := s.pane(80, 24)
	p.press("agent-bridge ui", "Enter")
	p.shows("Launch copy")
	p.press("i")
	p.shows("[ ] launch-bot")
	p.press("Space")
	p.shows("launch-bot: I added you to this thread.")
	p.press("C-s")
	p.shows("launch-bot was pinged")
	s.pings(1, startup)

	if out := s.runAll(0, inGrokBot(bridge, "read", "m2", "--as", "launch-bot")).out; !strings.Contains(out, "`agent-bridge thread show t1`") {
		t.Errorf("the bot reads:\n%s", out)
	}
	if out := s.runAll(0, inGrokBot(bridge, "thread", "show", "t1")).out; !strings.Contains(out, "the earlier text") {
		t.Errorf("the thread for the bot:\n%s", out)
	}
	s.runAll(0, inGrokBot(bridge, "reply", "m2", "I am in", "--as", "launch-bot"))
	p.shows("I am in")
}

func TestTheOwnerDeletesAThread(t *testing.T) {
	b := newBox(t)
	b.member("writer", "reader")
	b.send("--as", "writer", "--to", "reader", "--title", "Old plan", "x")
	b.send("--as", "writer", "--to", "reader", "--title", "New plan", "x")
	b.send("--as", "writer", "--thread", "t2", "y")
	w := b.watch(bridge, "watch", "--as", "reader")
	w.expect(startup, 1, 2, 3)

	if r := b.run(6, bridge, "thread", "delete", "t1", "--as", "writer", "--yes"); !strings.Contains(r.errOut, "only the owner can delete thread t1") {
		t.Errorf("an agent gets: %s", r.errOut)
	}
	b.run(6, bridge, "thread", "delete", "t1", "--as", "writer")
	b.run(2, bridge, "thread", "done", "t1", "--as", "owner", "--yes")
	if out := b.ok("thread", "delete", "t1", "--as", "owner"); !strings.Contains(out, `Nothing was deleted. This removes t1 "Old plan" with 1 message for everybody`) {
		t.Errorf("without --yes: %s", out)
	}
	b.ok("thread", "show", "t1")
	if out := b.ok("thread", "delete", "t1", "--as", "owner", "--yes"); out != "Deleted t1 \"Old plan\" with 1 message.\n" {
		t.Errorf("with --yes: %s", out)
	}
	if r := b.run(4, bridge, "read", "m1", "--as", "reader"); !strings.Contains(r.errOut, "message m1 was deleted by the owner") {
		t.Errorf("read of a deleted message: %s", r.errOut)
	}
	b.run(4, bridge, "reply", "m1", "x", "--as", "reader")
	b.run(4, bridge, "send", "--thread", "t1", "x", "--as", "reader")

	p := b.pane(80, 24)
	p.press("agent-bridge ui", "Enter")
	p.shows("New plan")
	p.press("Enter", "C-x")
	p.shows(`Delete t2 "New plan" with 2 messages for everybody? This cannot be undone.`)
	p.press("Enter")
	p.shows("Nothing was changed.")
	p.press("C-x", "y")
	p.shows("There are no threads yet")

	// The watcher still runs and the numbers go on.
	if m := b.send("--as", "writer", "--to", "reader", "--title", "Next plan", "x"); m.ID != 4 || m.ThreadID != 3 {
		t.Errorf("the next message is %+v", m)
	}
	w.expect(startup, 4)
	p.shows("Next plan")
}

func TestTheOwnerRemovesMembers(t *testing.T) {
	b := newBox(t)
	b.member("maybe")
	b.runAll(0, inClaude("c1", bridge, "join", "retired"))
	b.runAll(0, inGrok("g1", bridge, "join", "finished"))
	b.watch(claude, "CLAUDE_CODE_SESSION_ID=c2", "--", bridge, "watch")
	b.runAll(0, inClaude("c2", bridge, "join", "active"))
	eventually(t, startup, "the watcher is registered", func() bool { return b.who().member("active").Watcher == "live" })
	b.send("--as", "retired", "--to", "maybe", "--title", "Old plan", "x")
	b.send("--as", "maybe", "--to", "finished", "--title", "Waiting", "x")

	remove := func(code int, args ...string) result {
		t.Helper()
		return b.run(code, bridge, append([]string{"remove"}, args...)...)
	}
	has := func(r result, parts ...string) {
		t.Helper()
		for _, p := range parts {
			if !strings.Contains(r.out+r.errOut, p) {
				t.Errorf("the output has no %q: %s%s", p, r.out, r.errOut)
			}
		}
	}
	has(remove(6, "retired", "--as", "maybe", "--yes"), "only the owner can remove a member")
	has(remove(6, "owner", "--as", "owner", "--yes"), "is the owner and cannot be removed")
	has(remove(4, "nobody", "--as", "owner"), "no member named")
	remove(2, "--as", "owner")
	remove(2, "retired", "--away", "--as", "owner")
	remove(2, "", "--away=false", "--yes", "--as", "owner")
	has(remove(0, "maybe", "--as", "owner"), "Nothing was removed yet. Add --yes", "maybe, maybe live, its session loses the name, 1 unread message")
	has(remove(0, "--away", "--with-threads", "--as", "owner"), "Nothing was removed yet", "finished, away, 1 unread message", "retired, away",
		`t1 "Old plan" with 1 message, also with maybe`, `t2 "Waiting" with 1 message, also with maybe`)
	if n := len(b.who().Members); n != 5 {
		t.Errorf("%d members after asking, want 5", n)
	}
	has(remove(0, "retired", "--as", "owner"), "Removed:", "Conversations that stay readable: 1")
	if out := b.ok("read", "m1", "--as", "maybe"); !strings.Contains(out, "from retired (removed)") {
		t.Errorf("the kept message: %s", out)
	}
	has(remove(0, "--away", "--with-threads", "--yes", "--as", "owner"), "Removed:\n  finished, away, 1 unread message\nDeleted for everybody:\n  t2 \"Waiting\" with 1 message, also with maybe\n")
	has(remove(0, "--away", "--as", "owner"), "No session is away")
	b.run(4, bridge, "send", "--as", "maybe", "--to", "retired", "--title", "x", "x")
	out := b.who()
	if len(out.Members) != 3 || out.member("active").Watcher != "live" || out.member("maybe").Name == "" {
		t.Errorf("members at the end: %+v", out.Members)
	}

	p := b.pane(80, 24)
	p.press("agent-bridge ui", "Enter")
	p.shows("Old plan")
	p.press("m")
	p.shows("You: owner, no watcher")
	p.press("G", "C-x")
	p.shows("maybe, maybe live")
	p.press("Enter")
	p.shows("Nothing was changed.")
	p.press("C-x")
	p.shows("Conversations that stay readable: 1")
	p.press("t")
	p.shows(`t1 "Old plan" with 1 message, also with retired (removed)`)
	p.press("y")
	p.shows("Deleted 1 conversation. Removed maybe")
	if out := b.who(); len(out.Members) != 2 {
		t.Errorf("members after the app: %+v", out.Members)
	}
}

// The watchers of an older program run on while a newer one is installed. The test needs the older
// program: AGENT_BRIDGE_TEST_OLD=/path/to/agent-bridge.
func TestAnOlderProgramWorksOnTheSameMailbox(t *testing.T) {
	old := os.Getenv("AGENT_BRIDGE_TEST_OLD")
	if old == "" {
		t.Skip("AGENT_BRIDGE_TEST_OLD is not set")
	}
	b := newBox(t)
	for _, name := range []string{"writer", "reader"} {
		b.run(0, old, "join", name, "--client", "script", "--session", name)
	}
	b.run(0, old, "send", "--as", "writer", "--to", "reader", "--title", "One", "x")
	b.run(0, old, "send", "--as", "writer", "--to", "reader", "--title", "Two", "x")
	w := b.watch(old, "watch", "--as", "reader")
	w.expect(startup, 1, 2)
	b.ok("thread", "delete", "t2", "--as", "owner", "--yes")
	w.silent(1500 * time.Millisecond)
	b.send("--as", "writer", "--thread", "t1", "from the new program")
	w.expect(startup, 3)
	b.run(0, old, "send", "--as", "writer", "--thread", "t1", "from the old program")
	w.expect(startup, 4)
	b.run(4, old, "read", "m2", "--as", "reader")

	// A removed member does not disturb it either and its name can be used again.
	b.run(0, old, "join", "gone", "--client", "script", "--session", "gone")
	b.run(0, old, "send", "--as", "gone", "--thread", "t1", "last words")
	w.expect(startup, 5)
	named := b.watch(old, "watch", "--as", "gone")
	eventually(t, startup, "the watcher is registered", func() bool { return b.who().member("gone").Watcher == "live" })
	b.ok("remove", "gone", "--as", "owner", "--yes")
	named.ends(startup)
	b.run(0, old, "send", "--as", "writer", "--thread", "t1", "after that")
	w.expect(startup, 6)
	if out := b.run(0, old, "read", "m5", "--as", "reader").out; !strings.Contains(out, "from gone (removed)") {
		t.Errorf("the old program reads: %s", out)
	}
	b.run(0, old, "join", "gone", "--client", "script", "--session", "again")
	b.run(0, old, "read", "m3", "--as", "reader")
	b.ok("read", "m4", "--as", "reader")
}

func TestTheAppKeepsTextAndTerminalWhenItIsStopped(t *testing.T) {
	b := newBox(t)
	b.member("writer")
	b.send("--as", "writer", "--to", "owner", "--title", "Talk", "x")
	p := b.pane(80, 24)
	before := p.modes()
	for i, signal := range []string{"TERM", "INT", "HUP"} {
		p.press(`sh -c 'echo $$ > "$HOME/pid"; exec agent-bridge ui'`, "Enter")
		p.shows("Talk")
		p.press("Enter", "r")
		p.shows("Answer m1")
		p.write(fmt.Sprintf("part%d ", i))
		p.shows(fmt.Sprintf("part%d", i))
		b.run(0, "sh", "-c", `kill -"$1" "$(cat "$HOME/pid")"`, "sh", signal)
		p.prompt()
		if after := p.modes(); after != before {
			t.Errorf("after SIG%s the terminal is\n%s\nand before it was\n%s", signal, after, before)
		}
	}

	// The window is closed under the app.
	p.press("agent-bridge ui", "Enter")
	p.shows("Talk")
	p.press("Enter", "r")
	p.shows("part0 part1 part2")
	p.write("part3")
	p.shows("part3")
	p.tmux("kill-server")
	eventually(t, startup, "the text is saved", func() bool {
		raw, _ := os.ReadFile(filepath.Join(b.home, "drafts.json"))
		return strings.Contains(string(raw), "part0 part1 part2 part3")
	})
}
