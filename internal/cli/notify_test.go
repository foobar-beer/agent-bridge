package cli

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/foobar-beer/agent-bridge/internal/notify"
)

func TestANotificationNamesTheSenderAndNotTheText(t *testing.T) {
	var shown []notify.Notice
	s := terminal{t: t, home: filepath.Join(t.TempDir(), "data"), parent: shell, notified: &shown, started: &[]string{}}
	run := func(code int, args ...string) string {
		t.Helper()
		got, out, errOut := s.run(args...)
		if got != code {
			t.Fatalf("%q: exit code %d, want %d:\n%s%s", args, got, code, out, errOut)
		}
		return out + errOut
	}
	run(0, "join", "bot", "--no-session")
	run(0, "send", "--as", "bot", "--to", "owner", "--needs-owner", "--title", "<b>Launch</b> \\n copy", "The secret text.")
	run(0, "send", "--as", "bot", "--thread", "t1", "The secret text.")
	run(0, "wake", "run")
	if len(shown) != 1 {
		t.Fatalf("shown %+v", shown)
	}
	// Only the summary is plain text for a desktop, so the title must not be in the body.
	want := notify.Notice{Summary: `bot needs you in "<b>Launch</b> \n copy"`, Body: "t1 with bot, 2 unread messages", Urgent: true}
	if shown[0] != want {
		t.Errorf("shown %+v, want %+v", shown[0], want)
	}

	run(6, "notify", "off", "--as", "bot")
	run(6, "notify", "test", "--as", "bot")
	run(0, "notify", "test", "--as", "owner")
	if len(shown) != 2 || !strings.Contains(shown[1].Summary, "test") {
		t.Errorf("shown %+v", shown)
	}
	if out := run(0, "notify", "off", "--as", "owner"); !strings.Contains(out, "agent-bridge notify on --as owner") {
		t.Errorf("notify off printed %q", out)
	}
	run(0, "send", "--as", "bot", "--to", "owner", "--title", "Two", "x")
	run(0, "wake", "run")
	if len(shown) != 2 {
		t.Errorf("shown after switching off %+v", shown[2:])
	}
}

// Every notification of a batch can take almost as long as the desktop may take to answer.
func TestASlowDesktopShowsNothingTwice(t *testing.T) {
	s := terminal{t: t, home: filepath.Join(t.TempDir(), "data"), parent: shell, started: &[]string{}}
	for _, args := range [][]string{{"join", "bot", "--no-session"},
		{"send", "--as", "bot", "--to", "owner", "--title", "One", "x"}, {"send", "--as", "bot", "--to", "owner", "--title", "Two", "x"},
		{"send", "--as", "bot", "--to", "owner", "--title", "Three", "x"}, {"send", "--as", "bot", "--to", "owner", "--title", "Four", "x"},
	} {
		if code, _, errOut := s.run(args...); code != 0 {
			t.Fatal(errOut)
		}
	}
	clock, shown := time.Now(), 0
	c := &call{}
	c.Env = Env{Table: machine, Now: func() time.Time { return clock }, Getenv: func(k string) string { return map[string]string{"AGENT_BRIDGE_HOME": s.home}[k] },
		Notify: func(ctx context.Context, _ notify.Notice) (uint32, error) {
			shown++
			clock = clock.Add(notify.Timeout)
			if job, err := c.store.ClaimNotices(ctx, "another process"); err != nil || job != nil {
				t.Errorf("another process shows them too during notification %d: %v", shown, err)
			}
			return 1, nil
		}}
	if err := c.open(t.Context()); err != nil {
		t.Fatal(err)
	}
	defer c.store.Close()
	if err := c.showNotices(t.Context()); err != nil || shown != 4 {
		t.Errorf("%d notifications, want 4: %v", shown, err)
	}
}
