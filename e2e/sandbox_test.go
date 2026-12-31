package e2e

import (
	"fmt"
	"os/exec"
	"slices"
	"strings"
	"testing"
	"time"
)

// inSandbox returns a function that runs a command as the first process of a new PID namespace. That
// is how Codex runs every shell command. ownProc says whether the sandbox has a /proc of its own.
func inSandbox(t *testing.T) func(ownProc bool, command ...string) []string {
	t.Helper()
	bwrap := []string{"bwrap", "--dev-bind", "/", "/", "--unshare-pid", "--as-pid-1"}
	unshare := []string{"unshare", "--user", "--map-root-user", "--pid", "--fork"}
	var reasons []string
	for _, c := range []struct{ base, proc []string }{
		{bwrap, []string{"--proc", "/proc"}}, {unshare, []string{"--mount-proc"}},
	} {
		if out, err := exec.Command(c.base[0], slices.Concat(c.base[1:], c.proc, []string{"true"})...).CombinedOutput(); err != nil {
			reasons = append(reasons, fmt.Sprintf("%s: %v %s", c.base[0], err, strings.TrimSpace(string(out))))
			continue
		}
		return func(ownProc bool, command ...string) []string {
			if ownProc {
				return slices.Concat(c.base, c.proc, command)
			}
			return slices.Concat(c.base, command)
		}
	}
	t.Skipf("this machine allows no PID namespace, so sandboxes are not tested here: %s", strings.Join(reasons, "; "))
	return nil
}

func inCodex(session string, command ...string) []string {
	return slices.Concat([]string{codex, "CODEX_THREAD_ID=" + session, "--"}, command)
}

func TestASandboxedSessionKeepsItsName(t *testing.T) {
	sandbox := inSandbox(t)
	b := newBox(t)
	b.runAll(0, sandbox(true, inCodex("x1", bridge, "join", "writer")...))

	// The namespace is gone and so is the process in it. The session may still run.
	if m := b.who().member("writer"); m.Presence != "unknown" || m.Client != "codex" || m.Session != "x1" {
		t.Errorf("outside of the sandbox the member is %+v", m)
	}
	if out := b.ok("who"); !strings.Contains(out, "maybe live") {
		t.Errorf("who printed\n%s", out)
	}
	b.runAll(5, inClaude("c1", bridge, "join", "writer"))
	// The next namespace usually gets the number of the one before.
	for range 3 {
		b.runAll(5, sandbox(true, inCodex("x2", bridge, "join", "writer")...))
	}
	b.runAll(0, sandbox(true, inCodex("x1", bridge, "inbox")...))
	b.runAll(0, sandbox(true, inCodex("x2", bridge, "join", "writer", "--take-over")...))
}

func TestASandboxDoesNotJudgeTheProcessesOutside(t *testing.T) {
	sandbox := inSandbox(t)
	b := newBox(t)
	b.runAll(0, inClaude("c1", bridge, "join", "writer"))
	command := inClaude("c1", bridge, "watch")
	w := b.watch(command[0], command[1:]...)
	eventually(t, startup, "the watcher runs", func() bool { return b.who().member("writer").Watcher == "live" })

	out := parseJSON[whoOutput](t, b.runAll(0, sandbox(true, inCodex("x1", bridge, "who", "--json")...)).out)
	if m := out.member("writer"); m.Presence != "unknown" || m.Watcher != "unknown" {
		t.Errorf("inside of the sandbox the member is %+v", m)
	}
	b.runAll(5, sandbox(true, inCodex("x1", bridge, "join", "writer")...))
	w.silent(100 * time.Millisecond)
}

func TestAWatcherInASandbox(t *testing.T) {
	sandbox := inSandbox(t)
	b := newBox(t)
	b.member("sender")
	b.runAll(0, sandbox(true, inCodex("x1", bridge, "join", "receiver")...))
	command := sandbox(true, inCodex("x1", inShell(bridge, "watch")...)...)
	w := b.watch(command[0], command[1:]...)
	eventually(t, startup, "the watcher is registered", func() bool { return b.who().member("receiver").Watcher == "unknown" })
	m := b.send("--as", "sender", "--to", "receiver", "--title", "One", "x")
	w.expect(onTime, m.ID)
	// It checks its client every 2 seconds, which it can see in there.
	w.silent(2500 * time.Millisecond)
	if out := b.ok("send", "--as", "sender", "--thread", "t1", "x"); !strings.Contains(out, "receiver may have no watcher now") {
		t.Errorf("send printed %q", out)
	}
}

// With the /proc of the host in a new namespace every PID names a wrong process.
func TestASandboxThatShowsTheProcOfTheHost(t *testing.T) {
	sandbox := inSandbox(t)
	b := newBox(t)
	b.member("sender", "receiver")
	r := b.runAll(3, sandbox(false, "sh", "-c", bridge+" join writer; exit $?"))
	if !strings.Contains(r.errOut, "parent processes are not visible") {
		t.Errorf("the error is %q", r.errOut)
	}
	b.runAll(5, sandbox(false, inCodex("x1", bridge, "join", "receiver", "--client", "codex", "--session", "x1")...))
	command := sandbox(false, inCodex("x1", bridge, "watch", "--as", "receiver")...)
	w := b.watch(command[0], command[1:]...)
	m := b.send("--as", "sender", "--to", "receiver", "--title", "One", "x")
	w.expect(startup, m.ID)
	w.silent(2500 * time.Millisecond)
}
