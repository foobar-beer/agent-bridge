package identity

import (
	"errors"
	"testing"
	"time"

	"github.com/foobar-beer/agent-bridge/internal/proc"
)

type fakeTable map[int]proc.Process

func (t fakeTable) Lookup(pid int) (proc.Process, error) {
	p, ok := t[pid]
	if !ok {
		return p, proc.ErrGone
	}
	return p, nil
}

func (t fakeTable) Ancestry(pid int) []proc.Process { return proc.Walk(t.Lookup, pid) }

func (t fakeTable) Check(int, string) proc.Status { return proc.Unknown }

func (t fakeTable) PollInterval() time.Duration { return time.Second }

func TestRecognise(t *testing.T) {
	for _, c := range []struct {
		p    proc.Process
		want string
	}{
		{proc.Process{Name: "claude"}, "claude"},
		{proc.Process{Name: "2.1.358", Path: "/home/x/.local/share/claude/versions/2.1.358"}, "claude"},
		{proc.Process{Name: "node", Args: []string{"node", "/usr/lib/node_modules/@anthropic-ai/claude-code/cli.js"}}, "claude"},
		{proc.Process{Name: "node", Args: []string{"/usr/bin/node", "/usr/local/bin/codex"}}, "codex"},
		{proc.Process{Name: "MainThread", Args: []string{"grok", "--continue"}}, "grok"},
		{proc.Process{Name: "grok-1.0.122"}, "grok"},
		{proc.Process{Name: "grok-bot", Path: "/opt/Grok Bot/grok-bot"}, "grok-bot"},
		{proc.Process{Name: "vim", Args: []string{"vim", "claude"}}, ""},
		{proc.Process{Name: "claude-desktop"}, ""},
		{proc.Process{Name: "zsh", Path: "/usr/bin/zsh"}, ""},
	} {
		if got, _ := (Resolver{}).recognise(c.p); got.Name != c.want {
			t.Errorf("%+v is recognised as %q, want %q", c.p, got.Name, c.want)
		}
	}
}

func TestSession(t *testing.T) {
	table := fakeTable{
		1:  {PID: 1, Name: "systemd"},
		10: {PID: 10, PPID: 1, Name: "zsh"},
		20: {PID: 20, PPID: 10, Name: "claude"},
		30: {PID: 30, PPID: 20, Name: "grok"},
		40: {PID: 40, PPID: 20, Name: "grok-bot"},
	}
	both := map[string]string{"CLAUDE_CODE_SESSION_ID": "c", "GROK_SESSION_ID": "g"}
	for _, c := range []struct {
		name         string
		parent       int
		env          map[string]string
		client, want string
	}{
		{"claude", 20, both, "claude", "c"},
		{"grok in claude", 30, both, "grok", "g"},
		{"grok without an id in claude", 30, map[string]string{"CLAUDE_CODE_SESSION_ID": "c"}, "", ""},
		{"a client that publishes no id", 40, both, "", ""},
		{"variables left over in a plain shell", 10, both, "", ""},
		{"a plain shell", 10, nil, "", ""},
	} {
		r := Resolver{Table: table, Parent: c.parent, Getenv: func(k string) string { return c.env[k] }}
		s, err := r.Session()
		var unknown *UnknownError
		if s.Client != c.client || s.ID != c.want || (c.want == "") != errors.As(err, &unknown) {
			t.Errorf("%s: got %+v and %v", c.name, s, err)
		}
		if c.want != "" && s.Process.PID != c.parent {
			t.Errorf("%s: the client process is %d", c.name, s.Process.PID)
		}
	}

	// PID 0 stands for a parent outside of the sandbox and 99 for a table that shows nothing.
	for parent, want := range map[int]bool{10: true, 20: false, 40: false, 0: false, 99: false} {
		r := Resolver{Table: table, Parent: parent, Getenv: func(string) string { return "" }}
		if got := r.PlainTerminal(); got != want {
			t.Errorf("parent %d: a plain terminal is %v, want %v", parent, got, want)
		}
	}

	r := Resolver{Table: table, Parent: 30, Getenv: func(string) string { return "" }}
	if s := r.Explicit("grok", "x"); s.ID != "x" || s.Process.PID != 30 {
		t.Errorf("an explicit session of the nearest client: %+v", s)
	}
	if s := r.Explicit("claude", "x"); s.Process.PID != 0 {
		t.Errorf("an explicit session of another client got the process %d", s.Process.PID)
	}
}
