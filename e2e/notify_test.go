package e2e

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// The sender is the only program that runs, as when the owner has closed everything.
func TestTheOwnerIsNotifiedOnTheDesktop(t *testing.T) {
	sandbox := inSandbox(t)
	b := newBox(t)
	b.configure(`{"pause": {"messages": 3}}`)
	home := filepath.Dir(b.home)
	shown := func(want ...string) {
		t.Helper()
		var got string
		eventually(t, startup, "the desktop shows "+strings.Join(want, " and "), func() bool {
			raw, _ := os.ReadFile(filepath.Join(home, "notifications"))
			got = strings.TrimSpace(string(raw))
			return strings.Count(got, "\n")+1 >= len(want) && got != ""
		})
		if got != strings.Join(want, "\n") {
			t.Errorf("the desktop got\n%s\nwant\n%s", got, strings.Join(want, "\n"))
		}
	}
	b.member("alpha", "beta")
	b.send("--as", "alpha", "--to", "owner", "--needs-owner", "--title", "Launch copy", "Secret.")
	first := `--app-name=agent-bridge|--print-id|--urgency=critical|--|alpha needs you in "Launch copy"|t1 with alpha, 1 unread message`
	shown(first)

	b.send("--as", "alpha", "--to", "beta", "--title", "Talk", "1")
	b.send("--as", "beta", "--thread", "t2", "2")
	b.send("--as", "alpha", "--thread", "t2", "3")
	paused := `--app-name=agent-bridge|--print-id|--urgency=critical|--|Paused: "Talk"|t2 with alpha, beta got too many messages without you. Nobody is woken there until you continue it.`
	shown(first, paused)

	// Two senders without a desktop, one of them in a sandbox. The watcher of another agent does it for both.
	must(os.WriteFile(filepath.Join(home, "no-desktop"), nil, 0o600))
	b.send("--as", "beta", "--to", "owner", "--title", "Question", "Secret.")
	eventually(t, startup, "the failure is known", func() bool {
		return strings.Contains(b.ok("notify", "--as", "owner"), "Cannot autolaunch D-Bus")
	})
	must(os.Remove(filepath.Join(home, "no-desktop")))
	b.runAll(0, sandbox(true, bridge, "send", "--as", "alpha", "--to", "owner", "--title", "From a sandbox", "Secret."))
	shown(first, paused)
	b.watch(bridge, "watch", "--as", "beta")
	start := time.Now()
	shown(first, paused, `--app-name=agent-bridge|--print-id|--|beta wrote to you in "Question"|t3 with beta, 1 unread message`,
		`--app-name=agent-bridge|--print-id|--|alpha wrote to you in "From a sandbox"|t4 with alpha, 1 unread message`)
	t.Logf("shown %s after the watcher started", time.Since(start))

	// The terminal reports that the owner looks at the app now.
	p := b.pane(80, 24)
	p.press("agent-bridge ui", "Enter")
	p.shows("From a sandbox")
	p.press("-H", "1b", "5b", "49")
	state := func(want string) {
		t.Helper()
		eventually(t, startup, "notify.json has "+want, func() bool {
			raw, _ := os.ReadFile(filepath.Join(b.home, "notify.json"))
			return strings.Contains(string(raw), want)
		})
	}
	state(`"focus"`)
	before, _ := os.ReadFile(filepath.Join(home, "notifications"))
	m := b.send("--as", "alpha", "--to", "owner", "--title", "On the screen", "x")
	state(fmt.Sprintf(`"seen": %d,`, m.ID))
	if after, _ := os.ReadFile(filepath.Join(home, "notifications")); string(after) != string(before) {
		t.Errorf("there is a notification while the owner looks at the app: %s", after[len(before):])
	}
}
