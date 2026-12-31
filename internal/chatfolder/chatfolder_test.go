package chatfolder

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"
)

var day = time.Date(2026, 1, 30, 0, 0, 0, 0, time.Local)

// write puts a file into the folder that was changed at a time of the day in its Date.
func write(t *testing.T, dir, name, text, clock string) {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
	at, err := time.ParseInLocation("2006-01-02 15:04", clock, time.Local)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(path, at, at); err != nil {
		t.Fatal(err)
	}
}

func text(title, from, to, re string) string {
	if re != "" {
		re = "\nRe: " + re
	}
	return "# " + title + "\n\nDate: 2026-01-30\nFrom: " + from + "\nTo: " + to + re + "\nStatus: open\n\nText of " + title + "\n"
}

func TestAFolderWithItsIrregularities(t *testing.T) {
	dir := t.TempDir()
	put := func(name, body, clock string) { t.Helper(); write(t, dir, name, body, "2026-01-30 "+clock) }
	put("README.md", "# The folder\n\nEvery file starts with:\n\nDate: 2026-01-30\nFrom: writer\n", "08:00")
	put("writer/README.md", "# writer\n\nWrites. Send mail with `To: writer`.\n", "08:00")
	put("writer/list.txt", "x", "08:00")
	put(".hidden/x.md", "x", "08:00")

	put("writer/2026-01-30-plan.md", text("Plan", "writer", "tester, Editor", ""), "09:00")
	put("tester/2026-01-30-plan-reply.md", text("First answer", "tester (Claude)", "writer", "`~/.ai-chat/writer/2026-01-30-plan.md`"), "09:10")
	put("tester/2026-01-30-plan-reply-addendum.md", text("One more thing", "tester", "writer", "~/.ai-chat/tester/2026-01-30-plan-reply.md"), "09:20")
	put("writer/2026-01-30-plan-reply-2.md", text("Second answer", "writer", "tester", "~/.ai-chat/tester/2026-01-30-plan-reply.md and its addendum"), "09:30")
	// Both answer a file that is gone. The second one was written before the first one by its file time.
	put("writer/2026-01-30-old-reply.md", text("Lost question", "writer", "editor", "~/.ai-chat/editor/2026-01-30-old.md"), "07:00")
	put("tester/2026-01-30-old-reply-2.md", text("Lost too", "tester", "editor", "~/.ai-chat/writer/2026-01-30-old-reply.md"), "06:00")
	write(t, dir, "editor/2026-01-30-touched.md", text("Touched later", "editor", "writer", ""), "2026-02-05 10:00")

	f, err := Read(dir)
	if err != nil {
		t.Fatal(err)
	}
	got := ""
	for _, h := range f.Conversations {
		got += h.Title + "\n"
		for _, m := range h.Messages {
			got += fmt.Sprintf("  %s %s to %q answers %d\n", m.SentAt.Sub(day), m.From, m.To, m.Answers)
		}
	}
	want := `Touched later
  0s editor to ["writer"] answers -1
Lost question
  7h0m0s writer to ["editor"] answers -1
  6h0m0s tester to ["editor"] answers 0
Plan
  9h0m0s writer to ["tester" "editor"] answers -1
  9h10m0s tester to ["writer"] answers 0
  9h20m0s tester to ["writer"] answers 1
  9h30m0s writer to ["tester"] answers 1
`
	if got != want {
		t.Errorf("the conversations are\n%s\nwant\n%s", got, want)
	}
	if body := f.Conversations[2].Messages[1].Body; body != text("First answer", "tester (Claude)", "writer", "`~/.ai-chat/writer/2026-01-30-plan.md`") {
		t.Errorf("the text is not the one of the file: %q", body)
	}
	if got, want := fmt.Sprint(f.LeftOut), "[{README.md no message, it has no valid Date, From, To} "+
		"{writer/README.md no message, it has no valid Date, From, To} {writer/list.txt no Markdown file}]"; got != want {
		t.Errorf("left out: %s", got)
	}
	if got, want := fmt.Sprint(f.Notes), "[{editor/2026-01-30-touched.md gets the day 2026-01-30 without a time, because the file was changed on another day} "+
		"{writer/2026-01-30-old-reply.md answers editor/2026-01-30-old.md, which is not here}]"; got != want {
		t.Errorf("notes: %s", got)
	}
}
