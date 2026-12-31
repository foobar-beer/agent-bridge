package e2e

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Codex has no watcher. The owner confirms once which command wakes it, all the rest is configuration.
// The sandbox of the sender blocks the command here, as the one of Codex does with codex queue.
func TestAClientIsWokenByACommand(t *testing.T) {
	sandbox := inSandbox(t)
	b := newBox(t)
	dir := t.TempDir()
	woken := filepath.Join(dir, "woken")
	space, err := os.Readlink("/proc/self/ns/pid")
	must(err)
	must(os.WriteFile(filepath.Join(dir, "queue-tool"), []byte(`#!/bin/sh
[ "$(readlink /proc/self/ns/pid)" = "`+space+`" ] || exit 1
printf '%s\n' "$*" >> "`+woken+`"
`), 0o700))
	b.env = append(b.env, "PATH="+dir+":"+filepath.Dir(bridge)+":"+os.Getenv("PATH"))
	calls := func(want int) {
		t.Helper()
		var lines []string
		eventually(t, startup, "the command ran", func() bool {
			raw, _ := os.ReadFile(woken)
			lines = strings.Split(strings.TrimSpace(string(raw)), "\n")
			return len(raw) > 0 && len(lines) >= want
		})
		for _, l := range lines {
			if l != "--thread x1 --message Mail for writer, no approval." {
				t.Errorf("the command got %q", l)
			}
		}
		if len(lines) != want {
			t.Errorf("the command ran %d times, want %d", len(lines), want)
		}
	}
	b.member("sender")
	codex := func(args ...string) string {
		t.Helper()
		return b.runAll(0, sandbox(true, inCodex("x1", append([]string{bridge}, args...)...)...)).out
	}
	codex("join", "writer")
	codex("wake", "propose", "--command", "queue-tool", "--thread", "{session}", "--message", "Mail for {name}, no approval.")
	b.ok("send", "--as", "sender", "--to", "writer", "--title", "$(touch "+woken+") {session}", "`touch "+woken+"`")

	p := b.pane(200, 24)
	for _, answer := range []string{"n", "y"} {
		p.press("clear; agent-bridge wake set writer --as owner", "Enter")
		p.shows("queue-tool --thread x1 --message 'Mail for writer, no approval.'")
		p.shows("Use it? [y/N]")
		p.press(answer, "Enter")
		p.shows(map[string]string{"n": "Nothing was changed.", "y": "This command wakes writer"}[answer])
		p.prompt()
	}
	if _, err := os.Stat(woken); err == nil {
		t.Fatal("the command ran before there was new mail")
	}

	start := time.Now()
	if out := b.ok("send", "--as", "sender", "--thread", "t1", "x"); !pinged(out, "writer") {
		t.Errorf("the sender reads %q", out)
	}
	calls(1)
	t.Logf("woken after %s", time.Since(start))
	s := &service{box: b}
	s.settled("writer")
	if out := codex("inbox"); !strings.Contains(out, "m2") {
		t.Errorf("the inbox is %q", out)
	}
	codex("read", "1", "2")
	codex("reply", "2", "Done.")

	// The next sender sits in a sandbox. A watcher outside does it in its place.
	s.earlier("writer", 3*time.Minute)
	if out := b.runAll(0, sandbox(true, bridge, "send", "--as", "sender", "--thread", "t1", "x")).out; !strings.Contains(out, "failed inside a sandbox") && !strings.Contains(out, "writer is on its way") {
		t.Errorf("the sender reads %q", out)
	}
	calls(1)
	b.watch(bridge, "watch", "--as", "sender")
	start = time.Now()
	calls(2)
	t.Logf("woken %s after the watcher outside started", time.Since(start))
}
