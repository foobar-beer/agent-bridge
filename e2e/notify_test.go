package e2e

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The sender is the only program that runs, as when the owner has closed everything.
func TestTheOwnerIsNotifiedOnTheDesktop(t *testing.T) {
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

	// This sender has no desktop. The watcher of another agent does it later.
	must(os.WriteFile(filepath.Join(home, "no-desktop"), nil, 0o600))
	b.send("--as", "beta", "--to", "owner", "--title", "Question", "Secret.")
	eventually(t, startup, "the failure is known", func() bool {
		return strings.Contains(b.ok("notify", "--as", "owner"), "Cannot autolaunch D-Bus")
	})
	must(os.Remove(filepath.Join(home, "no-desktop")))
	b.watch(bridge, "watch", "--as", "alpha")
	shown(first, paused, `--app-name=agent-bridge|--print-id|--|beta wrote to you in "Question"|t3 with beta, 1 unread message`)
}
