package wake

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// script writes a program and returns a method that runs it.
func script(t *testing.T, body string, args ...string) Method {
	t.Helper()
	path := filepath.Join(t.TempDir(), "program")
	if err := os.WriteFile(path, []byte("#!/bin/sh\n"+body), 0o700); err != nil {
		t.Fatal(err)
	}
	return Method{Type: Command, Args: append([]string{path}, args...), Path: os.Getenv("PATH")}
}

func TestACommandGetsItsArgumentsAsTheyAre(t *testing.T) {
	t.Setenv("CODEX_THREAD_ID", "of the sender")
	t.Setenv("AGENT_BRIDGE_AS", "sender")
	args := []string{"--message", "it's $HOME `id` ; {x}", "*", ""}
	var out bytes.Buffer
	res := script(t, `printf '[%s]\n' "$@"; env; echo error >&2`, args...).Do(t.Context(), &out)
	if res.Outcome != Accepted {
		t.Errorf("the result is %+v", res)
	}
	if want := "[--message]\n[it's $HOME `id` ; {x}]\n[*]\n[]\n"; !strings.HasPrefix(out.String(), want) {
		t.Errorf("the program got:\n%s", &out)
	}
	for _, unwanted := range []string{"CODEX_THREAD_ID", "AGENT_BRIDGE_AS"} {
		if strings.Contains(out.String(), unwanted) {
			t.Errorf("the program has %s of whoever started it", unwanted)
		}
	}
	if !strings.Contains(out.String(), "HOME=") || !strings.Contains(out.String(), "error") {
		t.Errorf("the program printed:\n%s", &out)
	}
}

func TestTheResultOfACommand(t *testing.T) {
	missing := script(t, "")
	missing.Args[0] += "-gone"
	for _, c := range []struct {
		m    Method
		want Outcome
		part string
	}{
		{script(t, "exit 3"), Refused, "exit status 3"},
		{missing, Unreachable, "no such file"},
		{Method{Type: Command, Args: []string{"codex"}}, Unreachable, "whole path"},
		// What it leaves running does not hold up the result.
		{script(t, "sleep 5 & exit 0"), Accepted, ""},
	} {
		start := time.Now()
		if res := c.m.Do(t.Context(), &bytes.Buffer{}); res.Outcome != c.want || !strings.Contains(res.Detail, c.part) {
			t.Errorf("%v: the result is %+v, want %s with %q", c.m, res, c.want, c.part)
		}
		if d := time.Since(start); d > 4*time.Second {
			t.Errorf("%v took %s", c.m, d)
		}
	}
}

func TestACommandCanBeReadAsAWhole(t *testing.T) {
	for _, args := range [][]string{nil, {""}, {"codex", "one\ntwo"}, {"codex", "\x1b[2J"}, {"codex", "\u202eabc"}, {"codex", strings.Repeat("x", 1001)}} {
		if CheckArgs(args) == nil {
			t.Errorf("%q is accepted", args)
		}
	}
	if err := CheckArgs([]string{"codex", "queue", "Příliš žluťoučký kůň"}); err != nil {
		t.Error(err)
	}
}

// The owner confirms the program that the member only named. After that it is the same command.
func TestTheSameCommand(t *testing.T) {
	m := func(args ...string) Method { return Method{Type: Command, Args: args} }
	for _, c := range []struct {
		a, b Method
		want bool
	}{
		{m("codex", "queue"), m("/usr/bin/codex", "queue"), true},
		{m("codex", "queue"), m("/usr/bin/codex", "other"), false},
		{m("/opt/codex", "queue"), m("/usr/bin/codex", "queue"), false},
		{m("codex"), m("/usr/bin/other"), false},
		{m("codex"), Method{Type: Webhook, URL: "https://example.com"}, false},
		{Method{}, m("codex"), false},
	} {
		if c.a.Same(c.b) != c.want || c.b.Same(c.a) != c.want {
			t.Errorf("%v and %v: want %t", c.a, c.b, c.want)
		}
	}
}
