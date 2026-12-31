package proc

import (
	"errors"
	"os"
	"os/exec"
	"slices"
	"testing"
	"time"
)

// tables returns every implementation that works on this machine.
func tables(t *testing.T) map[string]Table {
	list := map[string]Table{}
	if _, err := os.Stat("/proc/self/stat"); err == nil {
		list["procfs"] = procfs{root: "/proc"}
	}
	if _, err := exec.LookPath("ps"); err == nil {
		list["ps"] = ps{}
	}
	if len(list) == 0 {
		t.Fatal("no process table works here")
	}
	return list
}

// wait gives a busy machine time and reports whether the condition came true.
func wait(check func() bool) bool {
	for deadline := time.Now().Add(20 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		if check() {
			return true
		}
	}
	return false
}

func TestLookup(t *testing.T) {
	for name, table := range tables(t) {
		cmd := exec.Command("sleep", "60")
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		pid := cmd.Process.Pid
		// Until the child runs sleep it is a copy of the test. The kernel then changes the name before
		// the arguments, so the arguments are what to wait for.
		var chain []Process
		wait(func() bool {
			chain = table.Ancestry(pid)
			return len(chain) > 0 && slices.Equal(chain[0].Args, []string{"sleep", "60"})
		})
		p, err := table.Lookup(pid)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if p.PID != pid || p.PPID != os.Getpid() || p.Name != "sleep" || p.Start == "" {
			t.Errorf("%s: %+v", name, p)
		}
		if len(chain) < 2 || chain[1].PID != os.Getpid() || !slices.Equal(chain[0].Args, []string{"sleep", "60"}) {
			t.Errorf("%s: the ancestry is %+v", name, chain)
		}
		if !Alive(table, pid, p.Start) {
			t.Errorf("%s: a running process is not alive", name)
		}
		if Alive(table, pid, "another start") {
			t.Errorf("%s: a reused PID counts as the same process", name)
		}

		// Killed but not waited for, it is a zombie. A client in that state is gone.
		cmd.Process.Kill()
		if !wait(func() bool { return !Alive(table, pid, p.Start) }) {
			t.Errorf("%s: a zombie counts as alive", name)
		}
		cmd.Wait()
		if _, err := table.Lookup(pid); !errors.Is(err, ErrGone) {
			t.Errorf("%s: a finished process: %v", name, err)
		}
	}
}

func TestParsePS(t *testing.T) {
	p, err := parsePS("  501     1 S+   Thu Dec  3 09:02:41 2026     /Applications/Some App.app/Contents/MacOS/Some App")
	want := Process{PID: 501, PPID: 1, Start: "Thu Dec 3 09:02:41 2026", Name: "Some App", Path: "/Applications/Some App.app/Contents/MacOS/Some App"}
	if err != nil || p.PID != want.PID || p.PPID != want.PPID || p.Start != want.Start || p.Name != want.Name || p.Path != want.Path {
		t.Errorf("got %+v and %v, want %+v", p, err, want)
	}
	if _, err := parsePS("501 1 Z Thu Dec  3 09:02:41 2026 (claude)"); !errors.Is(err, ErrGone) {
		t.Errorf("a zombie: %v", err)
	}
	if _, err := parsePS("nonsense"); err == nil || errors.Is(err, ErrGone) {
		t.Errorf("nonsense: %v", err)
	}
}

type broken struct{ Table }

func (broken) Lookup(int) (Process, error) { return Process{}, errors.New("no permission") }

func TestAFailedLookupIsNotTheEndOfAProcess(t *testing.T) {
	if !Alive(broken{}, 1, "") {
		t.Error("a process counts as finished although the lookup failed")
	}
}
