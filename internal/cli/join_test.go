package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/foobar-beer/agent-bridge/internal/guide"
	"github.com/foobar-beer/agent-bridge/internal/notify"
	"github.com/foobar-beer/agent-bridge/internal/proc"
)

// processes is a process table with a shell in a terminal and one client of every kind.
type processes map[int]proc.Process

func (t processes) Lookup(pid int) (proc.Process, error) {
	if p, ok := t[pid]; ok {
		return p, nil
	}
	return proc.Process{}, proc.ErrGone
}

func (t processes) Ancestry(pid int) []proc.Process { return proc.Walk(t.Lookup, pid) }

func (t processes) Check(pid int, start string) proc.Status {
	if _, ok := t[pid]; ok {
		return proc.Running
	}
	return proc.Ended
}

func (t processes) PollInterval() time.Duration { return time.Second }

const (
	shell = iota + 10
	inClaude
	inGrok
	inCodex
	inGrokBot
)

var machine = processes{
	shell:     {PID: shell, PPID: 1, Name: "zsh"},
	inClaude:  {PID: inClaude, PPID: shell, Name: "claude"},
	inGrok:    {PID: inGrok, PPID: shell, Name: "grok"},
	inCodex:   {PID: inCodex, PPID: shell, Name: "codex"},
	inGrokBot: {PID: inGrokBot, PPID: shell, Name: "grok-bot"},
}

// terminal runs commands in this process, so that the test decides what runs above them.
type terminal struct {
	t      *testing.T
	home   string
	parent int
	env    map[string]string
	// table is the machine unless it is set.
	table processes
	// input is standard input, a file instead of a terminal.
	input string
	// started gets the arguments of every process that the program starts.
	started *[]string
	// notified gets the notifications of the desktop.
	notified *[]notify.Notice
}

func (s terminal) run(args ...string) (code int, out, errOut string) {
	s.t.Helper()
	file := filepath.Join(s.t.TempDir(), "stdin")
	if err := os.WriteFile(file, []byte(s.input), 0o600); err != nil {
		s.t.Fatal(err)
	}
	stdin, err := os.Open(file)
	if err != nil {
		s.t.Fatal(err)
	}
	defer stdin.Close()
	if s.table == nil {
		s.table = machine
	}
	var o, e bytes.Buffer
	code = Run(s.t.Context(), args, Env{
		Stdin: stdin, Stdout: &o, Stderr: &e, Table: s.table, PID: 1000, Parent: s.parent, Now: time.Now,
		Getenv: func(k string) string {
			if k == "AGENT_BRIDGE_HOME" {
				return s.home
			}
			return s.env[k]
		},
		Start: func(_ string, args ...string) (<-chan error, error) {
			if s.started == nil {
				return nil, errors.New("this test starts no process")
			}
			*s.started = append(*s.started, strings.Join(args, " "))
			return make(chan error), nil
		},
		Notify: func(_ context.Context, n notify.Notice) (uint32, error) {
			if s.notified == nil {
				return 0, errors.New("this test has no desktop")
			}
			*s.notified = append(*s.notified, n)
			return uint32(100 + len(*s.notified)), nil
		},
	})
	return code, o.String(), e.String()
}

func decode[T any](t *testing.T, s string) T {
	t.Helper()
	var v T
	if err := json.Unmarshal([]byte(s), &v); err != nil {
		t.Fatalf("not JSON: %v\n%s", err, s)
	}
	return v
}

func TestJoinNeedsASessionOrAReason(t *testing.T) {
	type joined struct {
		Bound  bool
		Reason string
	}
	for _, c := range []struct {
		name   string
		parent int
		env    map[string]string
		args   []string
		// refused is a part of the error. Empty means that the join works.
		refused string
		bound   bool
		reason  string
	}{
		{name: "a plain terminal", parent: shell, reason: "no parent process is a known AI client"},
		{name: "a session", parent: inClaude, env: map[string]string{"CLAUDE_CODE_SESSION_ID": "c1"}, bound: true},
		{name: "a session of codex", parent: inCodex, env: map[string]string{"CODEX_THREAD_ID": "x1"}, bound: true},
		{name: "a leftover variable", parent: shell, env: map[string]string{"GROK_SESSION_ID": "g1"}, refused: "GROK_SESSION_ID is set"},
		{name: "claude without an id", parent: inClaude, refused: "add --client claude --session ID"},
		{name: "grok without an id", parent: inGrok, refused: "add --client grok --session ID"},
		{name: "codex without an id", parent: inCodex, refused: "add --client codex --session ID"},
		{name: "grok without an id in claude", parent: inGrok, env: map[string]string{"CLAUDE_CODE_SESSION_ID": "c1"}, refused: "GROK_SESSION_ID is not set"},
		{name: "grok-bot", parent: inGrokBot, refused: "does not tell its session id"},
		{name: "grok-bot with a session", parent: inGrokBot, args: []string{"--client", "grok-bot", "--session", "one"}, bound: true},
		{name: "claude with --no-session", parent: inClaude, env: map[string]string{"CLAUDE_CODE_SESSION_ID": "c1"},
			args: []string{"--no-session"}, reason: "--no-session was given"},
	} {
		t.Run(c.name, func(t *testing.T) {
			s := terminal{t: t, home: filepath.Join(t.TempDir(), "data"), parent: c.parent, env: c.env}
			join := append([]string{"join", "helper"}, c.args...)
			code, out, errOut := s.run(append(join, "--json")...)
			if c.refused == "" {
				want := joined{c.bound, c.reason}
				if got := decode[joined](t, out); code != 0 || got != want {
					t.Errorf("exit code %d and %+v, want %+v", code, got, want)
				}
				_, text, _ := s.run(join...)
				if !c.bound && (!strings.Contains(text, c.reason) || !strings.Contains(text, "--as helper")) {
					t.Errorf("the text is %q", text)
				}
				return
			}

			failure := decode[struct{ Error errorObject }](t, errOut).Error
			if code != 3 || out != "" || failure.Code != "unknown_caller" || !strings.Contains(failure.Message, c.refused) {
				t.Fatalf("exit code %d, output %q, error %+v", code, out, failure)
			}
			if code, _, text := s.run(join...); code != 3 || strings.TrimSpace(text) != "agent-bridge join: "+failure.Message {
				t.Errorf("exit code %d and %q", code, text)
			}
			if code, _, _ := s.run("inbox", "--as", "helper"); code != 4 {
				t.Errorf("the refused join created the member, exit code %d", code)
			}
			if strings.Contains(failure.Message, ", so ") {
				t.Errorf("the message piles up reasons: %q", failure.Message)
			}
			// The named command works and the mailbox can be used as described.
			_, command, _ := strings.Cut(failure.Message, "run: ")
			want := "agent-bridge join helper --no-session"
			if c.parent == inGrokBot {
				want = "agent-bridge join helper --client grok-bot --session helper-20"
			}
			if command = strings.TrimSpace(command); command != want && (c.parent != inGrokBot || !strings.HasPrefix(command, want)) {
				t.Fatalf("the command is %q", command)
			}
			if code, _, errOut := s.run(strings.Fields(command)[1:]...); code != 0 {
				t.Errorf("%s: %s", command, errOut)
			}
			if code, _, errOut := s.run("inbox", "--as", "helper"); code != 0 {
				t.Errorf("inbox --as helper: %s", errOut)
			}
		})
	}

	s := terminal{t: t, home: filepath.Join(t.TempDir(), "data"), parent: inGrokBot}
	if code, _, _ := s.run("join", "grok"); code != 2 {
		t.Errorf("a name that is not allowed: exit code %d", code)
	}
	if code, _, _ := s.run("join", "helper", "--no-session", "--client", "x", "--session", "y"); code != 2 {
		t.Errorf("--no-session with a session: exit code %d", code)
	}
	for parent, want := range map[int]string{
		inGrokBot: `run: agent-bridge join helper --client grok-bot --session helper-\d{8}-\d{4} --take-over\n$`,
		inClaude:  `run: agent-bridge join helper --no-session --take-over\n$`,
	} {
		s.parent = parent
		if _, _, errOut := s.run("join", "helper", "--take-over"); !regexp.MustCompile(want).MatchString(errOut) {
			t.Errorf("with --take-over the error is %q", errOut)
		}
	}

	// The rule for Grok Bot protects the name.
	s.parent = inGrokBot
	if code, _, errOut := s.run("join", "helper", "--client", "grok-bot", "--session", "helper"); code != 0 {
		t.Fatal(errOut)
	}
	s.parent, s.env = inClaude, map[string]string{"CLAUDE_CODE_SESSION_ID": "c1"}
	if code, _, _ := s.run("join", "helper"); code != 5 {
		t.Errorf("another session takes the name of Grok Bot, exit code %d", code)
	}
}

func TestWhoSaysThatTheCallerIsNotKnown(t *testing.T) {
	type output struct {
		You         string
		CallerError *errorObject `json:"caller_error"`
	}
	home := filepath.Join(t.TempDir(), "data")
	for _, c := range []struct {
		name       string
		parent     int
		env        map[string]string
		code, text string
	}{
		{"a plain terminal", shell, nil, "unknown_caller", "no parent process is a known AI client"},
		{"claude without an id", inClaude, nil, "unknown_caller", "CLAUDE_CODE_SESSION_ID is not set"},
		{"an ignored variable", inClaude, map[string]string{"AGENT_BRIDGE_AS": "owner"}, "unknown_caller", "AGENT_BRIDGE_AS=owner was ignored"},
		{"a session that has not joined", inClaude, map[string]string{"CLAUDE_CODE_SESSION_ID": "c1"}, "not_joined", "has not joined"},
	} {
		s := terminal{t: t, home: home, parent: c.parent, env: c.env}
		code, out, errOut := s.run("who")
		if code != 0 || !strings.Contains(out, "\nOwner: owner, no watcher\n") || !strings.Contains(errOut, c.text) {
			t.Errorf("%s: exit code %d, output %q, error %q", c.name, code, out, errOut)
		}
		code, out, _ = s.run("who", "--json")
		if got := decode[output](t, out); code != 0 || got.You != "" || got.CallerError == nil ||
			got.CallerError.Code != c.code || !strings.Contains(got.CallerError.Message, c.text) {
			t.Errorf("%s: exit code %d and %s", c.name, code, out)
		}
	}

	s := terminal{t: t, home: home, parent: shell}
	if _, _, errOut := s.run("who", "--as", "owner"); errOut != "" {
		t.Errorf("a known caller: %q", errOut)
	}
	_, out, _ := s.run("who", "--as", "owner", "--json")
	if got := decode[output](t, out); got.You != "owner" || got.CallerError != nil {
		t.Errorf("a known caller: %s", out)
	}
}

func TestGrokBotKeepsItsNameAfterARestart(t *testing.T) {
	now := maps.Clone(machine)
	s := terminal{t: t, home: filepath.Join(t.TempDir(), "data"), parent: inGrokBot, table: now}
	claude := s
	claude.parent, claude.env = inClaude, map[string]string{"CLAUDE_CODE_SESSION_ID": "c1"}
	presence := func() string {
		t.Helper()
		type output struct {
			Members []struct{ Name, Presence string }
		}
		_, out, _ := claude.run("who", "--json")
		return decode[output](t, out).Members[0].Presence
	}
	if code, _, errOut := s.run("join", "helper", "--client", "grok-bot", "--session", "helper"); code != 0 {
		t.Fatal(errOut)
	}
	delete(now, inGrokBot)
	if got := presence(); got != "away" {
		t.Fatalf("after the end of Grok Bot the member is %s", got)
	}

	// Another client that uses the name says nothing about Grok Bot.
	claude.run("inbox", "--as", "helper")
	if got := presence(); got != "away" {
		t.Errorf("after a command of claude the member is %s", got)
	}
	for i, short := range []struct {
		env  map[string]string
		args []string
	}{
		{nil, []string{"inbox", "--as", "helper"}},
		{map[string]string{"AGENT_BRIDGE_AS": "helper"}, []string{"inbox"}},
	} {
		// Every round is a restart.
		s.parent, s.env = 20+i, short.env
		now[s.parent] = proc.Process{PID: s.parent, PPID: shell, Name: "grok-bot"}
		if code, _, errOut := s.run(short.args...); code != 0 {
			t.Fatal(errOut)
		}
		if got := presence(); got != "live" {
			t.Errorf("after %q the member is %s", short.args, got)
		}
		if code, _, _ := claude.run("join", "helper"); code != 5 {
			t.Errorf("another session takes the name, exit code %d", code)
		}
		delete(now, s.parent)
	}
}

// Grok Bot and Codex run no watcher, so they learn right after they joined how they are woken.
func TestJoinSaysHowToBeWoken(t *testing.T) {
	type joined struct {
		WakeSetup []string `json:"wake_setup"`
	}
	const heading = "Nothing wakes you yet"
	bot := terminal{t: t, home: filepath.Join(t.TempDir(), "data"), parent: inGrokBot}
	owner := terminal{t: t, home: bot.home, parent: shell}
	join := func(s terminal, args ...string) (string, int) {
		t.Helper()
		code, out, errOut := s.run(append([]string{"join"}, args...)...)
		_, raw, _ := s.run(append([]string{"join", "--json"}, args...)...)
		if code != 0 {
			t.Fatal(errOut)
		}
		return out, len(decode[joined](t, raw).WakeSetup)
	}
	ok := func(s terminal, args ...string) {
		t.Helper()
		if code, _, errOut := s.run(args...); code != 0 {
			t.Fatalf("%q: %s", args, errOut)
		}
	}
	silent := func(what string, s terminal, args ...string) {
		t.Helper()
		if out, steps := join(s, args...); strings.Contains(out, heading) || steps > 0 {
			t.Errorf("%s: %d steps and\n%s", what, steps, out)
		}
	}

	one := []string{"helper", "--client", "grok-bot", "--session", "one"}
	out, steps := join(bot, one...)
	at := 0
	for _, want := range []string{heading, "1. Have a routine", "agent-bridge inbox --as helper first", "2. ", "echo 'URL' | agent-bridge wake propose --as helper\n",
		"3. Tell the owner the name of the routine", "Only the owner does that", "copy the secret", "agent-bridge wake set helper --as owner", "agent-bridge wake test helper --as owner", "4. Never ask for the secret"} {
		i := strings.Index(out[at:], want)
		if i < 0 {
			t.Fatalf("%q is missing or in the wrong place:\n%s", want, out)
		}
		at += i
	}
	if steps != 4 {
		t.Errorf("the JSON has %d steps", steps)
	}

	// The steps work as they are printed. There are none from the proposal on.
	bot.input = wakeURL
	ok(bot, "wake", "propose", "--as", "helper")
	silent("while the proposal waits", bot, one...)
	owner.input = wakeSecret
	ok(owner, "wake", "set", "helper", "--as", "owner")
	silent("with an active ping", bot, one...)

	// The ping belongs to the chat before, so a new one needs its own.
	out, _ = join(bot, "helper", "--client", "grok-bot", "--session", "two", "--take-over")
	if !strings.Contains(out, "is stopped") || !strings.Contains(out, heading) || strings.Contains(out, "help wake") {
		t.Errorf("after another chat took the name:\n%s", out)
	}

	// Codex proposes a command, the same as on its help page.
	codex := terminal{t: t, home: bot.home, parent: inCodex, env: map[string]string{"CODEX_THREAD_ID": "x1"}}
	out, _ = join(codex, "coder")
	if !strings.Contains(out, "agent-bridge wake propose --as coder --command "+codexWake+"\n") || !strings.Contains(out, "agent-bridge wake set coder --as owner") {
		t.Errorf("codex reads:\n%s", out)
	}
	for _, topic := range guide.Topics("", "owner", bot.home) {
		if topic.ID == "codex" && !strings.Contains(topic.Copies()[2].Text, codexWake) {
			t.Errorf("the help page has another command than %s", codexWake)
		}
	}
	silent("claude", terminal{t: t, home: bot.home, parent: inClaude, env: map[string]string{"CLAUDE_CODE_SESSION_ID": "c1"}}, "writer")
	silent("a plain terminal", owner, "tester")
}

// The command that continues a thread is the owner's. An agent that gets it served could run it.
func TestOnlyAPlainTerminalGetsTheContinueCommand(t *testing.T) {
	const command = "agent-bridge thread continue t1 --as jane"
	home := filepath.Join(t.TempDir(), "data")
	if err := os.Mkdir(home, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, "config.json"), []byte(`{"owner": "jane", "pause": {"messages": 1}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{
		{"join", "alpha", "--no-session"}, {"join", "beta", "--no-session"},
		{"send", "--as", "alpha", "--to", "beta", "--title", "Loop", "x"},
	} {
		if code, _, errOut := (terminal{t: t, home: home, parent: shell}).run(args...); code != 0 {
			t.Fatal(errOut)
		}
	}
	type output struct{ Continue, Note string }
	for _, c := range []struct {
		name   string
		parent int
		env    map[string]string
		served bool
	}{
		{"a plain terminal", shell, nil, true},
		{"claude", inClaude, map[string]string{"CLAUDE_CODE_SESSION_ID": "c1"}, false},
		{"grok-bot", inGrokBot, nil, false},
		{"claude with the owner's variable", inClaude, map[string]string{"AGENT_BRIDGE_AS": "jane"}, false},
		{"a sandbox that hides the client", shell, map[string]string{"CLAUDE_CODE_SESSION_ID": "c1"}, false},
		{"a sandbox that hides everything", 0, nil, false},
	} {
		s := terminal{t: t, home: home, parent: c.parent, env: c.env}
		_, text, _ := s.run("thread", "show", "t1")
		_, raw, _ := s.run("thread", "show", "t1", "--json")
		got := decode[output](t, raw)
		if c.served {
			if !strings.Contains(text, "Continue it with: "+command+"\n") || got != (output{Continue: command}) {
				t.Errorf("%s: %+v and\n%s", c.name, got, text)
			}
			continue
		}
		if !strings.Contains(text, "only the owner can continue it") || got != (output{Note: ownerOnly}) {
			t.Errorf("%s: %+v and\n%s", c.name, got, text)
		}
		for _, args := range [][]string{
			{"thread", "show", "t1"}, {"thread", "show", "t1", "--json"}, {"thread", "list", "--all"}, {"thread", "continue", "t1"},
			{"inbox", "--as", "beta"}, {"read", "m1", "--as", "beta"}, {"export"}, {"who"},
			{"send", "--as", "alpha", "--thread", "t1", "x"}, {"thread", "continue", "t1", "--as", "alpha"},
		} {
			_, out, errOut := s.run(args...)
			if strings.Contains(out+errOut, "--as jane") {
				t.Errorf("%s: %q hands out the owner's command: %s%s", c.name, args, out, errOut)
			}
		}
	}
}

// A sandbox can hide the client, but the variable of the session is still there.
func TestTheOwnerVariableNeedsAPlainTerminal(t *testing.T) {
	home := filepath.Join(t.TempDir(), "data")
	for _, c := range []struct {
		name   string
		parent int
		env    map[string]string
		code   int
	}{
		{"a plain terminal", shell, map[string]string{"AGENT_BRIDGE_AS": "owner"}, 0},
		{"a session variable without a client", shell, map[string]string{"AGENT_BRIDGE_AS": "owner", "CLAUDE_CODE_SESSION_ID": "c1"}, 3},
		{"no visible parent", 0, map[string]string{"AGENT_BRIDGE_AS": "owner"}, 3},
	} {
		if code, _, errOut := (terminal{t: t, home: home, parent: c.parent, env: c.env}).run("inbox"); code != c.code {
			t.Errorf("%s: exit code %d, want %d: %s", c.name, code, c.code, errOut)
		}
	}
}

func TestHelpFitsATerminal(t *testing.T) {
	if help := commands()[0].details; !strings.Contains(help, "started from an AI session keeps a variable") {
		t.Errorf("help join does not mention leftover variables:\n%s", help)
	}
	for _, cmd := range commands() {
		for _, line := range strings.Split(cmd.details, "\n") {
			if len(line) > 100 {
				t.Errorf("help %s has a line of %d characters: %s", cmd.name, len(line), line)
			}
		}
	}
}
