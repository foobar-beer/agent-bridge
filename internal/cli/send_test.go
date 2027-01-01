package cli

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestSendSaysThatItWentIntoTheExistingThread(t *testing.T) {
	type sent struct {
		ThreadID int64 `json:"thread_id"`
		Existing bool  `json:"existing_thread"`
	}
	s := terminal{t: t, home: filepath.Join(t.TempDir(), "data"), parent: shell}
	run := func(code int, args ...string) string {
		t.Helper()
		got, out, errOut := s.run(args...)
		if got != code {
			t.Fatalf("%q: exit code %d, want %d: %s", args, got, code, errOut)
		}
		return out + errOut
	}
	for _, name := range []string{"alpha", "beta", "gamma"} {
		run(0, "join", name, "--no-session")
	}
	const where = "You take part in t1 with this title already, so the message went there."
	send := []string{"send", "--as", "alpha", "--title", "Plan", "x", "--to"}
	if out := run(0, append(send, "beta")...); strings.Contains(out, where) {
		t.Errorf("the first message:\n%s", out)
	}
	out := run(0, append(send, "gamma")...)
	if !strings.Contains(out, `Sent m2 to beta, gamma in t1 "Plan".`) || !strings.Contains(out, where+" With --new a message starts a separate thread.\n") {
		t.Errorf("the second message:\n%s", out)
	}
	if got := decode[sent](t, run(0, append(send, "beta", "--json")...)); got != (sent{1, true}) {
		t.Errorf("the JSON is %+v", got)
	}
	if got := decode[sent](t, run(0, append(send, "beta", "--json", "--new")...)); got != (sent{2, false}) {
		t.Errorf("the JSON with --new is %+v", got)
	}
	run(2, "send", "--as", "alpha", "--thread", "t1", "--new", "x")

	// An agent does not read how to get around a pause.
	run(0, "thread", "done", "t2", "--as", "alpha")
	for range 17 {
		run(0, "send", "--as", "alpha", "--thread", "t1", "x")
	}
	if out := run(0, append(send, "beta")...); !strings.Contains(out, where+"\nThread t1 is paused") || strings.Contains(out, "--new") {
		t.Errorf("in a paused thread:\n%s", out)
	}
}
