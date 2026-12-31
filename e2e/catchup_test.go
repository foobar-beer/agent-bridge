package e2e

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// retryPending is a mailbox where the command of a member has just failed, so the next try comes a minute
// later. A watcher outside catches up for senders in a sandbox. missed sends a message from one. It
// returns a check that the next try has not come yet, which does not depend on the load of the machine.
func retryPending(t *testing.T) (b box, missed func(args ...string), stillPending func()) {
	sandbox := inSandbox(t)
	b = newBox(t)
	b.member("sender", "broken", "writer")
	tool := filepath.Join(t.TempDir(), "tool")
	space, err := os.Readlink("/proc/self/ns/pid")
	must(err)
	must(os.WriteFile(tool, []byte(`#!/bin/sh
[ "$(readlink /proc/self/ns/pid)" = "`+space+`" ] && echo "$1" >> "$HOME/calls" && [ "$1" != broken ]
`), 0o700))
	for _, name := range []string{"broken", "writer"} {
		b.ok("wake", "set", name, "--as", "owner", "--command", tool, name)
	}
	b.watch(bridge, "watch", "--as", "sender")
	missed = func(args ...string) {
		t.Helper()
		b.runAll(0, sandbox(true, append([]string{bridge, "send", "--as", "sender", "--title", "x"}, args...)...))
	}
	calls := func() string { raw, _ := os.ReadFile(filepath.Join(filepath.Dir(b.home), "calls")); return string(raw) }
	missed("--to", "broken", "x")
	eventually(t, startup, "the command failed outside of the sandbox", func() bool { return calls() == "broken\n" })
	return b, missed, func() {
		t.Helper()
		if n := strings.Count(calls(), "broken"); n != 1 {
			t.Errorf("it came only with the next try for the other member, which was called %d times", n)
		}
	}
}

func TestANotificationDoesNotWaitForARetry(t *testing.T) {
	b, missed, stillPending := retryPending(t)
	start := time.Now()
	missed("--to", "owner", "--needs-owner", "x")
	eventually(t, startup+30*time.Second, "the owner is notified", func() bool {
		raw, _ := os.ReadFile(filepath.Join(filepath.Dir(b.home), "notifications"))
		return strings.Contains(string(raw), "sender needs you")
	})
	stillPending()
	t.Logf("shown after %s", time.Since(start))
}

func TestAWakeUpDoesNotWaitForTheRetryOfAnother(t *testing.T) {
	b, missed, stillPending := retryPending(t)
	start := time.Now()
	missed("--to", "writer", "x")
	eventually(t, startup+30*time.Second, "the other member is woken", func() bool {
		raw, _ := os.ReadFile(filepath.Join(filepath.Dir(b.home), "calls"))
		return strings.Contains(string(raw), "writer")
	})
	stillPending()
	t.Logf("woken after %s", time.Since(start))
}
