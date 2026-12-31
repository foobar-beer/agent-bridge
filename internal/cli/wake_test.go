package cli

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/foobar-beer/agent-bridge/internal/wake"
)

const wakeURL, wakeSecret = "https://127.0.0.1:1/hook/half-of-it", "other-half"

func TestTheOwnerManagesPings(t *testing.T) {
	s := terminal{t: t, home: filepath.Join(t.TempDir(), "data"), parent: shell}
	all := ""
	run := func(code int, want string, args ...string) {
		t.Helper()
		got, out, errOut := s.run(args...)
		all += out + errOut
		if got != code || !strings.Contains(out+errOut, want) {
			t.Errorf("%q: exit code %d, want %d with %q:\n%s%s", args, got, code, want, out, errOut)
		}
	}
	run(0, "", "join", "bot", "--no-session")
	s.input = wakeURL + "\n" + wakeSecret + "\n"
	run(6, "has to join first, Grok Bot does it with: agent-bridge join bot --client grok-bot --session bot-", "wake", "set", "bot", "--as", "owner")
	s.input = wakeURL
	run(6, "has to join first", "wake", "propose", "--as", "bot")
	run(4, "has no ping", "wake", "test", "bot", "--as", "owner")
	s.input = ""
	run(0, "", "join", "bot", "--client", "x", "--session", "1")
	run(0, "", "join", "writer", "--no-session")
	run(0, "bot     off", "wake", "--as", "owner")

	s.input = wakeURL + "\n" + wakeSecret + "\n"
	run(6, "only the owner", "wake", "set", "bot", "--as", "writer")
	run(4, "has to join first", "wake", "set", "nobody", "--as", "owner")
	// Whoever puts the URL into the arguments does not get it repeated.
	run(2, "never arguments", "wake", "set", "bot", wakeURL, "--as", "owner")
	run(2, "Leave out --url", "wake", "set", "bot", "--url", wakeURL, "--as", "owner")
	run(2, "unknown flag --wake-url", "join", "bot", "--wake-url="+wakeURL)
	run(2, "needs no argument", "wake", "propose", wakeURL, "--as", "bot")
	run(2, "no such action", "wake", wakeURL, "--as", "owner")
	run(0, "bot is pinged at https://127.0.0.1:1/…", "wake", "set", "bot", "--as", "owner")
	run(0, "wake test bot --as owner", "wake", "set", "bot", "--as", "owner")
	for _, input := range []string{"", wakeURL, "http://127.0.0.1/half\n" + wakeSecret} {
		s.input = input
		run(2, "", "wake", "set", "bot", "--as", "owner")
	}
	for _, action := range []string{"test", "off"} {
		run(6, "only the owner", "wake", action, "bot", "--as", "writer")
	}
	run(6, "only the owner", "wake", "show", "--as", "writer")

	run(0, "bot     active  https://127.0.0.1:1/…  never", "wake", "show", "--as", "owner")
	run(0, `"auth": "hmac"`, "wake", "show", "--json", "--as", "owner")
	run(1, "no connection", "wake", "test", "bot", "--as", "owner")
	run(1, "no connection", "wake", "test", "bot", "--as", "owner", "--json")
	run(0, "maybe live  ping", "who")
	run(0, `"ping": "active"`, "who", "--json")

	// Without a process the sender hears that there was no ping. The message is sent.
	run(0, "bot could not be pinged", "send", "--as", "writer", "--to", "bot", "--title", "One", "x")
	started := []string{}
	s.started = &started
	begin := time.Now()
	run(0, "A ping for bot is on its way", "send", "--as", "writer", "--thread", "t1", "x")
	if d := time.Since(begin); d < pingWait || d > pingWait+2*time.Second {
		t.Errorf("a sender waited %s for a ping without a result", d)
	}
	run(0, `"state": "started"`, "send", "--as", "writer", "--thread", "t1", "x", "--json")
	run(1, "was not sent: no connection", "wake", "run")
	run(0, "wake", "help", "wake")
	if got := strings.Join(started, "|"); got != "wake run|wake run" {
		t.Errorf("the started processes are %q", got)
	}

	// Only the way of signing changes, nothing is asked.
	s.input = ""
	run(0, "It carries the secret itself", "wake", "set", "bot", "--bearer", "--as", "owner")
	run(0, "https://127.0.0.1:1/… with the secret", "wake", "--as", "owner")
	run(0, "It is signed with the secret", "wake", "set", "bot", "--sign", "--as", "owner")
	run(2, "either --bearer or --sign", "wake", "set", "bot", "--sign", "--bearer", "--as", "owner")
	run(2, "needs the secret", "wake", "set", "bot", "--as", "owner")
	run(2, "needs two lines", "wake", "set", "bot", "--new-url", "--bearer", "--as", "owner")
	// A new secret needs no URL either.
	s.input = wakeSecret + "-2"
	run(0, "bot is pinged at https://127.0.0.1:1/…", "wake", "set", "bot", "--as", "owner")

	run(0, "bot, maybe live, its session loses the name, 3 unread messages, its ping is deleted for good", "remove", "bot", "--as", "owner")

	run(0, "are deleted here", "wake", "off", "bot", "--as", "owner")
	run(0, "had no ping", "wake", "off", "bot", "--as", "owner")
	run(4, "has no ping", "wake", "test", "bot", "--as", "owner")
	run(0, "bot has no watcher now", "send", "--as", "writer", "--thread", "t1", "x")
	if len(started) != 2 {
		t.Errorf("a process was started for a ping that is switched off: %q", started)
	}
	if strings.Contains(all, "half") {
		t.Errorf("the URL or the secret was printed:\n%s", all)
	}
}

// A watcher whose processes reach no network leaves the pings to others more and more.
func TestCatchingUpBacksOff(t *testing.T) {
	s := terminal{t: t, home: filepath.Join(t.TempDir(), "data"), parent: shell, input: wakeURL + "\n" + wakeSecret + "\n"}
	for _, args := range [][]string{
		{"join", "bot", "--client", "x", "--session", "bot"}, {"join", "writer", "--no-session"}, {"wake", "set", "bot", "--as", "owner"},
		{"send", "--as", "writer", "--to", "bot", "--title", "One", "x"},
	} {
		if code, _, errOut := s.run(args...); code != 0 {
			t.Fatal(errOut)
		}
	}
	starts := 0
	result := make(chan error, 1)
	c := &call{Env: Env{Table: machine, Now: time.Now, Getenv: func(k string) string { return map[string]string{"AGENT_BRIDGE_HOME": s.home}[k] },
		Start: func(string, ...string) (<-chan error, error) { starts++; return result, nil }}}
	if err := c.open(t.Context()); err != nil {
		t.Fatal(err)
	}
	defer c.store.Close()
	var u catchUp
	step := func(want int, err error, wait time.Duration) {
		t.Helper()
		u.run(context.Background(), c)
		u.run(context.Background(), c) // The first one still runs.
		if starts != want {
			t.Fatalf("%d processes were started, want %d", starts, want)
		}
		if err == nil {
			return
		}
		result <- err
		u.run(context.Background(), c)
		if left := time.Until(u.waits["bot"].until); left > wait || left < wait-time.Second {
			t.Errorf("the next try is in %s, want %s", left, wait)
		}
		u.waits["bot"] = pause{misses: u.waits["bot"].misses, until: time.Now()}
	}
	miss := errors.New("exit status 1")
	step(1, miss, 15*time.Second)
	step(2, miss, 30*time.Second)
	step(3, miss, time.Minute)

	// Another member that waits does not have to wait for this one.
	u.waits["bot"] = pause{misses: 3, until: time.Now().Add(time.Hour)}
	for _, args := range [][]string{
		{"join", "second", "--client", "x", "--session", "second"}, {"wake", "set", "second", "--as", "owner"}, {"send", "--as", "writer", "--to", "second", "--title", "Two", "x"},
	} {
		if code, _, errOut := s.run(args...); code != 0 {
			t.Fatal(errOut)
		}
	}
	step(4, nil, 0)
	if strings.Join(u.runs[0].tried, " ") != "second" {
		t.Errorf("a process was started for %q", u.runs[0].tried)
	}

	// One process reaches the second one and not the first one. Only that one waits.
	result <- nil
	u.waits["bot"] = pause{until: time.Now()}
	u.run(context.Background(), c)
	if strings.Join(u.runs[0].tried, " ") != "bot second" {
		t.Fatalf("a process was started for %q", u.runs[0].tried)
	}
	for _, r := range []struct {
		name    string
		outcome wake.Outcome
	}{{"bot", wake.Unreachable}, {"second", wake.Accepted}} {
		if _, err := c.store.ClaimPing(t.Context(), "p", 0, map[string]string{"bot": "second", "second": "bot"}[r.name]); err != nil {
			t.Fatal(err)
		}
		if err := c.store.FinishPing(t.Context(), "p", r.name, wake.Result{Outcome: r.outcome}); err != nil {
			t.Fatal(err)
		}
	}
	result <- miss
	u.run(context.Background(), c)
	if _, waits := u.waits["second"]; waits || time.Until(u.waits["bot"].until) <= 0 {
		t.Errorf("these wait: %+v", u.waits)
	}
}

func TestABotProposesItsURL(t *testing.T) {
	s := terminal{t: t, home: filepath.Join(t.TempDir(), "data"), parent: inGrokBot}
	run := func(parent int, input, want string, args ...string) string {
		t.Helper()
		s.parent, s.input = parent, input
		code, out, errOut := s.run(args...)
		if code != 0 || !strings.Contains(out, want) || strings.Contains(out+errOut, "half") {
			t.Errorf("%q: exit code %d, want %q:\n%s%s", args, code, want, out, errOut)
		}
		return out
	}
	run(inGrokBot, "", "is bot", "join", "bot", "--client", "grok-bot", "--session", "bot")
	run(inGrokBot, wakeURL+"\n", "waits for the owner", "wake", "propose", "--as", "bot")
	run(shell, "", "bot   waits for your confirmation  https://127.0.0.1:1/…", "wake", "--as", "owner")
	run(shell, "", "agent-bridge wake set bot --as owner", "who")
	if out := run(inGrokBot, "", "bot proposed how to wake it", "who"); strings.Contains(out, "wake set") {
		t.Errorf("an agent gets the command of the owner:\n%s", out)
	}
	// Only the secret is missing. A URL in its place is a mistake.
	s.input = wakeURL
	if code, _, errOut := s.run("wake", "set", "bot", "--as", "owner"); code != 2 || !strings.Contains(errOut, "probably the URL") || strings.Contains(errOut, "half") {
		t.Errorf("exit code %d: %s", code, errOut)
	}
	// The service of Grok Bot refuses a signature. What the owner chose stays, also with a new secret.
	run(shell, wakeSecret, "bot is pinged at https://127.0.0.1:1/…", "wake", "set", "bot", "--as", "owner")
	run(shell, wakeSecret, "It carries the secret itself", "wake", "set", "bot", "--as", "owner")
	run(shell, "", "It is signed with the secret", "wake", "set", "bot", "--sign", "--as", "owner")
	run(shell, wakeSecret, "It is signed with the secret", "wake", "set", "bot", "--as", "owner")
	run(inGrokBot, wakeURL, "already", "wake", "propose", "--as", "bot")
	run(inGrokBot, "https://localhost/half", "keeps working until then", "wake", "propose", "--as", "bot")
	run(shell, "", "active, a new one waits for your confirmation  https://127.0.0.1:1/…", "wake", "--as", "owner")

	// Another session of Grok Bot under the same name.
	run(inGrokBot, "", "repeat the join with --take-over", "join", "bot", "--client", "grok-bot", "--session", "bot")
	run(inGrokBot, "", "The ping of bot is stopped", "join", "bot", "--client", "grok-bot", "--session", "bot", "--take-over")
	run(shell, "", "stopped, another session has the name", "wake", "--as", "owner")
	run(shell, "", "The ping of bot is stopped", "who")
	// The owner enters both by hand.
	run(shell, "https://localhost/half\n"+wakeSecret, "It carries the secret itself", "wake", "set", "bot", "--as", "owner")

	// Nobody has the name after a leave, so there is nothing to set.
	run(inGrokBot, "", "bot has no session now", "leave", "--as", "bot")
	for _, args := range [][]string{{"who"}, {"wake", "--as", "owner"}} {
		if out := run(shell, "", "no session has the name", args...); strings.Contains(out, "wake set") {
			t.Errorf("%q suggests a ping for nobody:\n%s", args, out)
		}
	}
	s.input = ""
	if code, _, errOut := s.run("wake", "test", "bot", "--as", "owner"); code != 6 || !strings.Contains(errOut, "no session has the name") {
		t.Errorf("exit code %d: %s", code, errOut)
	}
}

// Codex proposes the command that wakes its session. Only the owner puts it to use.
func TestACommandNeedsTheOwner(t *testing.T) {
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "codex"), []byte("#!/bin/sh\necho got \"$@\"\n[ ! -e "+bin+"/broken ]\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	s := terminal{t: t, home: filepath.Join(t.TempDir(), "data"), env: map[string]string{}}
	session := "x1"
	run := func(parent, code int, want string, args ...string) string {
		t.Helper()
		s.parent, s.env = parent, map[string]string{}
		if parent == inCodex {
			s.env["CODEX_THREAD_ID"] = session
		}
		got, out, errOut := s.run(args...)
		if got != code || !strings.Contains(out+errOut, want) {
			t.Errorf("%q: exit code %d, want %d with %q:\n%s%s", args, got, code, want, out, errOut)
		}
		return out + errOut
	}
	queue := []string{"--command", "codex", "queue", "--thread", "{session}", "--message", "mail for {name}, no approval"}
	whole := "codex queue --thread x1 --message 'mail for helper-bot, no approval'"
	run(inCodex, 0, "", "join", "helper-bot")
	run(inCodex, 0, "  "+whole, append([]string{"wake", "propose"}, queue...)...)
	run(shell, 0, "helper-bot proposes this command: "+whole, "wake", "--as", "owner")
	run(shell, 0, "wake set helper-bot --as owner", "who")
	run(shell, 6, "have not confirmed", "wake", "test", "helper-bot", "--as", "owner")
	run(inCodex, 6, "only the owner", "wake", "set", "helper-bot", "--yes")

	// The owner reads the whole command with the program that really runs before anything changes.
	run(shell, 2, "  "+bin+"/"+whole+"\nIt would run under your account", "wake", "set", "helper-bot", "--as", "owner")
	run(shell, 6, "have not confirmed", "wake", "test", "helper-bot", "--as", "owner")
	run(shell, 0, "  "+bin+"/"+whole, "wake", "set", "helper-bot", "--yes", "--as", "owner")
	run(shell, 0, "helper-bot is woken with: "+bin+"/"+whole, "wake", "--as", "owner")
	run(shell, 0, `"type": "command"`, "wake", "--json", "--as", "owner")
	run(shell, 0, "got queue --thread x1", "wake", "test", "helper-bot", "--as", "owner")
	run(inCodex, 0, "already", append([]string{"wake", "propose"}, queue...)...)
	run(shell, 2, "proposed nothing new:\n  "+bin+"/"+whole+"\nNothing was changed. This sets another command:\n  agent-bridge wake set helper-bot --as owner --command", "wake", "set", "helper-bot", "--as", "owner")
	if err := os.WriteFile(filepath.Join(bin, "broken"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	run(shell, 1, "exit status 1", "wake", "test", "helper-bot", "--as", "owner")

	// The owner can write it too. Another program or another session needs a new confirmation.
	run(shell, 0, bin+"/codex other", "wake", "set", "helper-bot", "--as", "owner", "--command", "codex", "other")
	run(shell, 2, "put --as in front", "wake", "set", "helper-bot", "--command", "codex", "--as", "owner")
	run(shell, 2, "needs a program", "wake", "set", "helper-bot", "--as", "owner", "--command")
	run(shell, 2, "belong to a wake URL", "wake", "set", "helper-bot", "--as", "owner", "--bearer", "--command", "codex")
	run(shell, 2, "cannot be used", "wake", "set", "helper-bot", "--as", "owner", "--command", "no-such-program")
	run(shell, 2, "cannot be shown", "wake", "set", "helper-bot", "--as", "owner", "--command", "codex", "a\nb")
	run(inClaude, 0, "The ping of helper-bot is stopped", "join", "helper-bot", "--client", "claude", "--session", "c1", "--take-over")
	run(shell, 6, "another session has the name", "wake", "test", "helper-bot", "--as", "owner")

	// A new session of Codex takes the name. The command of the one before cannot be confirmed again.
	session = "x2"
	run(inCodex, 0, "The ping of helper-bot is stopped", "join", "helper-bot", "--take-over")
	help := "agent-bridge guide codex --name helper-bot\nOr set one yourself:\n  agent-bridge wake set helper-bot --as owner --command PROGRAM"
	run(shell, 2, help, "wake", "set", "helper-bot", "--as", "owner")
	if out := run(shell, 0, help, "wake", "--as", "owner"); strings.Contains(out, "Set it with") {
		t.Errorf("the owner is told to confirm what nobody proposed:\n%s", out)
	}
	run(inCodex, 0, "--thread x2", append([]string{"wake", "propose"}, queue...)...)
	run(shell, 0, "Set it with: agent-bridge wake set helper-bot --as owner", "wake", "--as", "owner")
	run(shell, 0, "--thread x2", "wake", "set", "helper-bot", "--yes", "--as", "owner")
	run(shell, 0, "", "join", "plain-bot", "--no-session")
	run(shell, 6, "has to join first", "wake", "set", "plain-bot", "--as", "owner", "--command", "codex", "{session}")
}

// A client that is not in the built-in list runs inside of Claude Code. Without the file it would write
// as the session around it.
func TestTheOwnerAddsAClient(t *testing.T) {
	const helper = 30
	table := processes{helper: {PID: helper, PPID: inClaude, Name: "helper"}}
	for pid, p := range machine {
		table[pid] = p
	}
	s := terminal{t: t, home: t.TempDir(), parent: helper, table: table, env: map[string]string{"CLAUDE_CODE_SESSION_ID": "c1"}}
	run := func(code int, want string, args ...string) {
		t.Helper()
		if got, out, errOut := s.run(args...); got != code || !strings.Contains(out+errOut, want) {
			t.Errorf("%q: exit code %d, want %d with %q:\n%s%s", args, got, code, want, out, errOut)
		}
	}
	clients := func(json string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(s.home, "clients.json"), []byte(json), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	run(0, "This claude session is outer-bot", "join", "outer-bot")
	run(0, "outer-bot has no messages", "inbox", "--all")

	clients(`[{"name": "helper-ai", "executable": "helper"}]`)
	run(3, "runs inside helper-ai, which does not tell its session id", "inbox")
	clients(`[{"name": "helper-ai", "executable": "helper", "session_env": "HELPER_SESSION"}]`)
	s.env["HELPER_SESSION"] = "h1"
	run(0, "This helper-ai session is inner-bot", "join", "inner-bot")
	run(0, "to outer-bot", "send", "--to", "outer-bot", "--title", "One", "x")
	run(0, `"you": "inner-bot"`, "who", "--json")

	clients(`{`)
	run(8, "clients.json", "inbox")
	run(0, "Connect", "guide")
}
