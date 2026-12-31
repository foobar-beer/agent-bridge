package e2e

import (
	"strings"
	"testing"
	"time"
)

func TestTheNearestClientDecides(t *testing.T) {
	b := newBox(t)
	who := []string{bridge, "who", "--json"}
	b.runAll(0, inClaude("c1", bridge, "join", "claude-one"))
	b.runAll(0, inClaude("c2", bridge, "join", "claude-two"))
	b.runAll(0, inGrok("g1", bridge, "join", "grok-one-role"))

	// In every nested case the command inherits the ids of all sessions around it.
	for _, c := range []struct {
		name    string
		command []string
		want    string
	}{
		{"claude", inClaude("c1", who...), "claude-one"},
		{"claude and a shell", inClaude("c1", inShell(who...)...), "claude-one"},
		{"grok", inGrok("g1", inShell(who...)...), "grok-one-role"},
		{"grok inside claude", inClaude("c1", inShell(inGrok("g1", inShell(who...)...)...)...), "grok-one-role"},
		{"claude inside grok", inGrok("g1", inShell(inClaude("c1", inShell(who...)...)...)...), "claude-one"},
		{"claude inside claude", inClaude("c1", inShell(inClaude("c2", inShell(who...)...)...)...), "claude-two"},
		{"claude inside grok inside claude", inClaude("c1", inGrok("g1", inClaude("c2", inShell(who...)...)...)...), "claude-two"},
	} {
		if got := parseJSON[whoOutput](t, b.runAll(0, c.command).out).You; got != c.want {
			t.Errorf("%s: the caller is %q, want %q", c.name, got, c.want)
		}
	}

	// The inner client has no id of its own. Taking the one of the outer session would be wrong.
	noID := append([]string{grok, "GROK_AGENT=1", "--"}, bridge, "inbox")
	b.runAll(3, inClaude("c1", inShell(noID...)...))
	// The flag and the variable go before the session.
	b.runAll(0, inClaude("c1", bridge, "inbox", "--as", "grok-one-role"))
	withVariable := append([]string{claude, "CLAUDE_CODE_SESSION_ID=c1", "AGENT_BRIDGE_AS=claude-two", "--"}, who...)
	if got := parseJSON[whoOutput](t, b.runAll(0, withVariable).out).You; got != "claude-two" {
		t.Errorf("with AGENT_BRIDGE_AS the caller is %q", got)
	}
	// The owner's own variable does not turn a session into the owner.
	withOwner := append([]string{claude, "CLAUDE_CODE_SESSION_ID=c1", "AGENT_BRIDGE_AS=owner", "--"}, who...)
	if got := parseJSON[whoOutput](t, b.runAll(0, withOwner).out).You; got != "claude-one" {
		t.Errorf("with the owner in AGENT_BRIDGE_AS the caller is %q", got)
	}
	// A hook names its session itself.
	hook := b.ok("who", "--json", "--client", "claude", "--session", "c2")
	if got := parseJSON[whoOutput](t, hook).You; got != "claude-two" {
		t.Errorf("with an explicit session the caller is %q", got)
	}
}

func TestANameSurvivesAResume(t *testing.T) {
	b := newBox(t)
	b.member("sender")
	who := []string{bridge, "who", "--json"}
	b.runAll(0, inClaude("c1", bridge, "join", "receiver"))
	if p := b.who().member("receiver").Presence; p != "away" {
		t.Errorf("after the client ended the presence is %q, want away", p)
	}
	m := b.send("--as", "sender", "--to", "receiver", "--title", "While away", "x")

	// A new client process with the same session id, which is what a resume is.
	out := parseJSON[whoOutput](t, b.runAll(0, inClaude("c1", inShell(who...)...)).out)
	if got := out.member("receiver"); out.You != "receiver" || got.Presence != "live" || got.Session != "c1" {
		t.Errorf("after a resume the caller is %q and the member %+v", out.You, got)
	}
	command := inClaude("c1", bridge, "watch")
	b.watch(command[0], command[1:]...).expect(10*time.Second, m.ID)

	// Another session of the same client is somebody else.
	b.runAll(3, inClaude("c9", bridge, "inbox"))
}

func TestAJoinWithoutASessionLeavesTheSessionAlone(t *testing.T) {
	b := newBox(t)
	noSession := []string{claude, "--", bridge, "join", "receiver", "--no-session"}
	// Without a holder it creates the mailbox. It can be repeated.
	b.runAll(0, noSession)
	b.runAll(0, noSession)

	b.runAll(0, inClaude("c1", bridge, "join", "receiver"))
	if p := b.who().member("receiver").Presence; p != "away" {
		t.Fatalf("the presence is %q, want away", p)
	}
	if r := b.runAll(5, noSession); r.out != "" || !strings.Contains(r.errOut, "is away and can come back") {
		t.Errorf("the output is %q and %q", r.out, r.errOut)
	}
	b.runAll(0, inClaude("c1", bridge, "inbox"))
	b.runAll(0, append(noSession, "--take-over"))
	b.runAll(3, inClaude("c1", bridge, "inbox"))
}

func TestAnIgnoredOwnerVariableIsExplained(t *testing.T) {
	b := newBox(t)
	b.configure(`{"owner": "jane"}`)
	r := b.run(3, claude, "AGENT_BRIDGE_AS=jane", "--", bridge, "inbox")
	if !strings.Contains(r.errOut, "AGENT_BRIDGE_AS=jane was ignored") || !strings.Contains(r.errOut, "--as jane") ||
		strings.Contains(r.errOut, "or with AGENT_BRIDGE_AS") {
		t.Errorf("the error is %q", r.errOut)
	}
	r = b.run(3, claude, "AGENT_BRIDGE_AS=jane", "CLAUDE_CODE_SESSION_ID=c1", "--", bridge, "inbox", "--json")
	if !strings.Contains(r.errOut, "AGENT_BRIDGE_AS=jane was ignored") {
		t.Errorf("the JSON error is %q", r.errOut)
	}
	// Without the variable the hint names it.
	if r = b.run(3, claude, "--", bridge, "inbox"); !strings.Contains(r.errOut, "or with AGENT_BRIDGE_AS") {
		t.Errorf("the error without the variable is %q", r.errOut)
	}
}

func TestALiveSessionKeepsItsName(t *testing.T) {
	b := newBox(t)
	b.runAll(0, inClaude("c1", bridge, "join", "receiver"))
	command := inClaude("c1", bridge, "watch")
	w := b.watch(command[0], command[1:]...)
	eventually(t, startup, "the first session is live", func() bool { return b.who().member("receiver").Presence == "live" })

	b.runAll(5, inGrok("g1", bridge, "join", "receiver"))
	b.runAll(0, inClaude("c1", bridge, "inbox"))
	b.runAll(0, inGrok("g1", bridge, "join", "receiver", "--take-over"))
	b.runAll(3, inClaude("c1", bridge, "inbox"))
	w.silent(100 * time.Millisecond)

	// The grok process ended, so its name is free without a flag.
	b.runAll(0, inClaude("c2", bridge, "join", "receiver"))
	if m := b.who().member("receiver"); m.Session != "c2" || m.Client != "claude" {
		t.Errorf("the name belongs to %+v", m)
	}
}
