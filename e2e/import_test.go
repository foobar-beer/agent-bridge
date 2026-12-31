package e2e

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// oldChat writes a small chat folder from before the mailbox: a README, a question of writer and an answer
// of tester.
func (b box) oldChat(dir string) {
	b.t.Helper()
	b.oldFile(dir, "README.md", "# The chat folder\n\nEvery agent has a folder.\n", 0)
	b.oldFile(dir, "writer/2026-01-30-plan.md", "# The plan\n\nDate: 2026-01-30\nFrom: writer\nTo: tester\nStatus: open\n\nIs the plan good?\n", 1)
	b.oldFile(dir, "tester/2026-01-30-plan-reply.md",
		"# About your plan\n\nDate: 2026-01-30\nFrom: tester (Claude)\nTo: writer\nRe: `~/.ai-chat/writer/2026-01-30-plan.md`\nStatus: done\n\nIt is good.\n", 2)
}

func (b box) oldFile(dir, name, text string, minute int) {
	b.t.Helper()
	path, at := filepath.Join(dir, name), time.Date(2026, 1, 30, 9, minute, 0, 0, time.Local)
	for _, err := range []error{os.MkdirAll(filepath.Dir(path), 0o755), os.WriteFile(path, []byte(text), 0o644), os.Chtimes(path, at, at)} {
		if err != nil {
			b.t.Fatal(err)
		}
	}
}

// files describes everything in a folder with its time and content.
func files(t *testing.T, dir string) string {
	t.Helper()
	var s strings.Builder
	err := filepath.Walk(dir, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		fmt.Fprintln(&s, path, info.Mode(), info.ModTime())
		if !info.IsDir() {
			raw, err := os.ReadFile(path)
			fmt.Fprintf(&s, "%q\n", raw)
			return err
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return s.String()
}

type importOutput struct {
	Imported bool `json:"imported"`
	Threads  []struct {
		ID  int64 `json:"id"`
		New int   `json:"new_messages"`
	} `json:"threads"`
}

// writer is an old author and the name of a session that is live with a watcher.
func TestTheOwnerImportsAnOldChatFolder(t *testing.T) {
	b := newBox(t)
	b.runAll(0, inClaude("c1", bridge, "join", "writer"))
	b.member("editor")
	agent, owner := b.watch(bridge, "watch", "--as", "writer"), b.watch(bridge, "watch", "--as", "owner")
	chat := filepath.Join(filepath.Dir(b.home), ".ai-chat")
	b.oldChat(chat)
	before := files(t, chat)
	threads := func() string { t.Helper(); return b.ok("thread", "--as", "owner") }

	b.run(6, bridge, "import", chat, "--as", "writer", "--yes")
	if out := b.ok("import", chat, "--as", "owner"); !strings.Contains(out, "Nothing was imported yet. Add --yes") {
		t.Errorf("without a terminal it says:\n%s", out)
	}
	p := b.pane(130, 40)
	p.press("agent-bridge import ~/.ai-chat --as owner", "Enter")
	p.shows("Import this? [y/N]")
	for _, want := range []string{".ai-chat has 2 messages in 1 conversation", "The plan\n    2 messages\n    by writer (imported), tester (imported)", "README.md: no message"} {
		if s := p.screen(); !strings.Contains(s, want) {
			t.Errorf("the question does not show %q:\n%s", want, s)
		}
	}
	p.press("n", "Enter")
	p.shows("Nothing was imported.")
	p.prompt()
	if out := threads(); !strings.Contains(out, "There are no threads") {
		t.Fatalf("after n there is:\n%s", out)
	}
	p.press("clear; agent-bridge import ~/.ai-chat --as owner", "Enter")
	p.shows("Import this? [y/N]")
	p.press("y", "Enter")
	p.shows("Imported 2 messages")
	p.prompt()

	out := b.ok("thread", "show", "t1")
	for _, want := range []string{
		`t1 "The plan" is done. Participants: tester (imported), writer (imported)`,
		"m1 from writer (imported)\nSent 2026-01-30 09:01\nTo tester (imported)\n\n# The plan\n",
		"m2 from tester (imported)\nSent 2026-01-30 09:02, answers m1\nTo writer (imported)\n\n# About your plan\n",
		"It is good.",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("the conversation does not contain %q:\n%s", want, out)
		}
	}

	// A second import adds nothing and a new file adds only itself, to the same conversation.
	again := func(messages int) {
		t.Helper()
		res := parseJSON[importOutput](t, b.ok("import", chat, "--as", "owner", "--yes", "--json"))
		if len(res.Threads) != 1 || res.Threads[0].ID != 1 || res.Threads[0].New != messages || res.Imported != (messages > 0) {
			t.Errorf("another import: %+v, want %d new messages", res, messages)
		}
	}
	again(0)
	if after := files(t, chat); after != before {
		t.Errorf("the folder was\n%s\nand is\n%s", before, after)
	}
	b.oldFile(chat, "writer/2026-01-30-plan-reply-2.md", "# Thanks\n\nDate: 2026-01-30\nFrom: writer\nTo: tester\nRe: ~/.ai-chat/tester/2026-01-30-plan-reply.md\n\nThanks.\n", 3)
	again(1)
	if out := b.ok("thread", "show", "t1"); !strings.Contains(out, "m3 from writer (imported)\nSent 2026-01-30 09:03, answers m2") {
		t.Errorf("the new file is not in the conversation:\n%s", out)
	}

	// The first thing that the watchers print is mail from after the import.
	b.send("--as", "editor", "--to", "writer,owner", "--title", "New", "x")
	agent.expect(startup, 4)
	owner.expect(startup, 4)

	b.ok("thread", "delete", "t1", "--yes", "--as", "owner")
	if out := threads(); strings.Contains(out, "The plan") {
		t.Errorf("after deleting there is:\n%s", out)
	}
}

// Nothing holds back a notification or a wake-up here: the owner has no watcher and the app is closed, and
// writer is a session without a watcher that a command wakes. The old messages went to both names.
func TestAnImportNotifiesAndWakesNobody(t *testing.T) {
	b := newBox(t)
	b.member("writer", "editor")
	dir := t.TempDir()
	tool, woken := filepath.Join(dir, "queue-tool"), filepath.Join(dir, "woken")
	must(os.WriteFile(tool, []byte("#!/bin/sh\necho x >> '"+woken+"'\n"), 0o700))
	b.ok("wake", "set", "writer", "--as", "owner", "--yes", "--command", tool)
	lines := func(path string) int {
		raw, _ := os.ReadFile(path)
		return strings.Count(string(raw), "\n")
	}
	notified := filepath.Join(filepath.Dir(b.home), "notifications")
	happened := func(want int) {
		t.Helper()
		eventually(t, startup, fmt.Sprintf("%d notifications and wake-ups", want), func() bool { return lines(notified) >= want && lines(woken) >= want })
	}
	// From here on the mailbox knows what the owner was shown, so also old mail would count.
	b.send("--as", "editor", "--to", "writer,owner", "--title", "Before", "x")
	happened(1)
	(&service{box: b}).settled("writer")
	b.ok("read", "m1", "--as", "writer")

	chat := filepath.Join(filepath.Dir(b.home), ".ai-chat")
	b.oldChat(chat)
	b.oldFile(chat, "tester/2026-01-30-both.md", "# To both\n\nDate: 2026-01-30\nFrom: tester\nTo: writer, owner\nStatus: open\n\nHello.\n", 4)
	b.ok("import", chat, "--as", "owner", "--yes")
	// This does at once what a watcher or the app would do about everything that waits.
	b.ok("wake", "run")
	if n, w := lines(notified), lines(woken); n != 1 || w != 1 {
		raw, _ := os.ReadFile(notified)
		t.Errorf("after the import there are %d notifications and %d wake-ups, want the 1 from before:\n%s", n, w, raw)
	}

	// New mail still does both.
	b.send("--as", "editor", "--to", "writer,owner", "--title", "After", "x")
	happened(2)
	raw, _ := os.ReadFile(notified)
	if s := string(raw); strings.Count(s, "\n") != 2 || !strings.Contains(s, `in "After"`) {
		t.Errorf("the desktop got\n%s", s)
	}
}
