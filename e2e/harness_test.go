// Package e2e runs the real binary in real processes.
package e2e

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	// The binary is built by the go command, which the test cache does not see. This import makes a
	// change of the program run these tests again.
	_ "github.com/foobar-beer/agent-bridge/internal/cli"
)

// The programs under test. claude is installed the way the real one is: a link to a file that is
// named only by its version.
var bridge, claude, grok, codex, grokBot string

// desktop takes the place of notify-send. A file no-desktop in the home directory makes it fail like a
// session without a desktop.
const desktop = `#!/bin/sh
[ -e "$HOME/no-desktop" ] && { echo "Cannot autolaunch D-Bus" >&2; exit 1; }
(IFS='|'; echo "$*") >> "$HOME/notifications"
echo 7
`

func TestMain(m *testing.M) {
	os.Exit(func() int {
		dir, err := os.MkdirTemp("", "agent-bridge-e2e-")
		if err != nil {
			panic(err)
		}
		defer os.RemoveAll(dir)

		bridge = filepath.Join(dir, "agent-bridge")
		versions := filepath.Join(dir, "share", "claude", "versions")
		claude, grok, codex, grokBot = filepath.Join(dir, "claude"), filepath.Join(dir, "grok"), filepath.Join(dir, "codex"), filepath.Join(dir, "grok-bot")
		must(os.MkdirAll(versions, 0o755))
		build(bridge, "..")
		build(filepath.Join(versions, "2.1.358"), "./testdata/fakeclient")
		build(filepath.Join(dir, "grok-1.0.9"), "./testdata/fakeclient")
		must(os.Symlink(filepath.Join(versions, "2.1.358"), claude))
		must(os.Symlink("grok-1.0.9", grok))
		must(os.Link(filepath.Join(dir, "grok-1.0.9"), codex))
		must(os.Link(filepath.Join(dir, "grok-1.0.9"), grokBot))
		must(os.WriteFile(filepath.Join(dir, "notify-send"), []byte(desktop), 0o700))
		// No test may reach the screen of whoever runs it, also not one that sets its own PATH.
		must(os.Setenv("PATH", dir+":"+os.Getenv("PATH")))
		return m.Run()
	}())
}

func must(err error) {
	if err != nil {
		panic(err)
	}
}

func build(out, pkg string) {
	args := []string{"build", "-o", out}
	if raceEnabled {
		args = append(args, "-race")
	}
	cmd := exec.Command("go", append(args, pkg)...)
	cmd.Stderr = os.Stderr
	must(cmd.Run())
}

// box is one mailbox in its own directory.
type box struct {
	t    *testing.T
	home string
	// env is added to the environment of every process.
	env []string
}

func newBox(t *testing.T) box {
	t.Parallel()
	b := box{t: t, home: filepath.Join(t.TempDir(), "data")}
	// A sender leaves a process behind that notifies the owner. The directory is removed after it.
	t.Cleanup(func() { eventually(t, startup, "no process runs any more", func() bool { return !stopIn(b.home) }) })
	return b
}

func (b box) configure(json string) {
	b.t.Helper()
	if err := os.MkdirAll(b.home, 0o700); err != nil {
		b.t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(b.home, "config.json"), []byte(json), 0o600); err != nil {
		b.t.Fatal(err)
	}
}

// command prepares a process. The environment is built from nothing, because the tests may run
// inside a real AI session.
func (b box) command(name string, args ...string) *exec.Cmd {
	cmd := exec.Command(name, args...)
	cmd.Env = []string{"AGENT_BRIDGE_HOME=" + b.home, "HOME=" + filepath.Dir(b.home), "PATH=" + filepath.Dir(bridge) + ":" + os.Getenv("PATH")}
	cmd.Env = append(cmd.Env, b.env...)
	return cmd
}

type result struct {
	code        int
	out, errOut string
}

func exec1(cmd *exec.Cmd) (result, error) {
	var out, errOut bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errOut
	err := cmd.Run()
	var exit *exec.ExitError
	if err != nil && !errors.As(err, &exit) {
		return result{}, err
	}
	return result{cmd.ProcessState.ExitCode(), out.String(), errOut.String()}, nil
}

// run runs a program and expects an exit code.
func (b box) run(code int, name string, args ...string) result {
	b.t.Helper()
	r, err := exec1(b.command(name, args...))
	if err != nil {
		b.t.Fatal(err)
	}
	if r.code != code {
		b.t.Fatalf("%s %q: exit code %d, want %d\n%s%s", filepath.Base(name), args, r.code, code, r.out, r.errOut)
	}
	return r
}

// ok runs agent-bridge and expects success.
func (b box) ok(args ...string) string {
	b.t.Helper()
	return b.run(0, bridge, args...).out
}

// member creates a member that is not bound to a session of a client under test.
func (b box) member(names ...string) {
	b.t.Helper()
	for _, n := range names {
		b.ok("join", n, "--client", "script", "--session", "session-of-"+n)
	}
}

func parseJSON[T any](t *testing.T, s string) T {
	t.Helper()
	var v T
	if err := json.Unmarshal([]byte(s), &v); err != nil {
		t.Fatalf("not JSON: %v\n%s", err, s)
	}
	return v
}

type sent struct {
	ID       int64  `json:"id"`
	ThreadID int64  `json:"thread_id"`
	State    string `json:"thread_state"`
}

func (b box) send(args ...string) sent {
	b.t.Helper()
	return parseJSON[sent](b.t, b.ok(append([]string{"send", "--json"}, args...)...))
}

type member struct {
	Name     string `json:"name"`
	Presence string `json:"presence"`
	Client   string `json:"client"`
	Session  string `json:"session"`
	Watcher  string `json:"watcher"`
}

type whoOutput struct {
	You     string   `json:"you"`
	Members []member `json:"members"`
}

func (w whoOutput) member(name string) member {
	for _, m := range w.Members {
		if m.Name == name {
			return m
		}
	}
	return member{}
}

func (b box) who() whoOutput {
	b.t.Helper()
	return parseJSON[whoOutput](b.t, b.ok("who", "--json"))
}

// watcher is a running watch process, possibly with a client around it.
type watcher struct {
	t     *testing.T
	cmd   *exec.Cmd
	lines chan string
	done  chan struct{}
}

func (b box) watch(name string, args ...string) *watcher {
	b.t.Helper()
	cmd := b.command(name, args...)
	cmd.Stderr = b.t.Output()
	// A group of its own, so that the cleanup reaches the watcher behind a fake client too.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	out, err := cmd.StdoutPipe()
	if err != nil {
		b.t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		b.t.Fatal(err)
	}
	w := &watcher{t: b.t, cmd: cmd, lines: make(chan string, 1000), done: make(chan struct{})}
	go func() {
		// The pipe closes when the last process that holds it ends, which is the watcher itself.
		for s := bufio.NewScanner(out); s.Scan(); {
			w.lines <- s.Text()
		}
		close(w.done)
	}()
	b.t.Cleanup(func() {
		syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		cmd.Wait()
	})
	return w
}

// next returns the next line.
func (w *watcher) next(limit time.Duration) string {
	w.t.Helper()
	select {
	case l := <-w.lines:
		return l
	case <-time.After(limit):
		w.t.Fatalf("the watcher printed nothing within %s", limit)
		return ""
	}
}

// expect checks that the next lines announce these messages in this order.
func (w *watcher) expect(limit time.Duration, ids ...int64) {
	w.t.Helper()
	deadline := time.Now().Add(limit)
	for _, id := range ids {
		if l := w.next(time.Until(deadline)); !strings.HasPrefix(l, fmt.Sprintf("m%d ", id)) {
			w.t.Fatalf("the watcher printed %q, want m%d", l, id)
		}
	}
}

func (w *watcher) silent(d time.Duration) {
	w.t.Helper()
	select {
	case l := <-w.lines:
		w.t.Fatalf("the watcher printed %q, want nothing", l)
	case <-w.done:
		w.t.Fatal("the watcher ended")
	case <-time.After(d):
	}
}

func (w *watcher) ends(limit time.Duration) {
	w.t.Helper()
	select {
	case <-w.done:
	case <-time.After(limit):
		w.t.Fatalf("the watcher still runs after %s", limit)
	}
}

func eventually(t *testing.T, limit time.Duration, what string, check func() bool) {
	t.Helper()
	for deadline := time.Now().Add(limit); !check(); time.Sleep(50 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("after %s still not true: %s", limit, what)
		}
	}
}

// inClaude and inGrok wrap a command in a client process.
func inClaude(session string, command ...string) []string {
	return slices.Concat([]string{claude, "CLAUDE_CODE_SESSION_ID=" + session, "--"}, command)
}

func inGrok(session string, command ...string) []string {
	return slices.Concat([]string{grok, "GROK_SESSION_ID=" + session, "GROK_AGENT=1", "--"}, command)
}

// inShell runs a command through a shell that stays its parent, as the clients do.
func inShell(command ...string) []string {
	return slices.Concat([]string{"sh", "-c", `"$@"; exit $?`, "sh"}, command)
}

func (b box) runAll(code int, command []string) result {
	b.t.Helper()
	return b.run(code, command[0], command[1:]...)
}
