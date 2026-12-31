package proc

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

// fakeProc writes a /proc with a first process and the test as PID 2.
func fakeProc(t *testing.T, boot, namespace string, firstStart, selfStart int) string {
	t.Helper()
	root := t.TempDir()
	must := func(err error) {
		if err != nil {
			t.Fatal(err)
		}
	}
	must(os.MkdirAll(filepath.Join(root, "sys/kernel/random"), 0o755))
	must(os.WriteFile(filepath.Join(root, "sys/kernel/random/boot_id"), []byte(boot+"\n"), 0o644))
	for pid, start := range map[int]int{1: firstStart, 2: selfStart} {
		dir := filepath.Join(root, fmt.Sprint(pid))
		must(os.MkdirAll(filepath.Join(dir, "ns"), 0o755))
		stat := fmt.Sprintf("%d (a (b) c) S %d 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 %d 0", pid, pid-1, start)
		must(os.WriteFile(filepath.Join(dir, "stat"), []byte(stat), 0o644))
		must(os.Symlink(namespace, filepath.Join(dir, "ns/pid")))
	}
	must(os.Symlink("2", filepath.Join(root, "self")))
	return root
}

func TestAPIDIsOnlyJudgedInItsOwnNamespace(t *testing.T) {
	const box = "pid:[4026536282]"
	host := newProcfs(fakeProc(t, "boot", initialNamespace, 1, 50), 2)
	sandbox := newProcfs(fakeProc(t, "boot", box, 700, 701), 2)
	// The kernel gives the number of a finished namespace to the next one.
	next := newProcfs(fakeProc(t, "boot", box, 800, 801), 2)
	rebooted := newProcfs(fakeProc(t, "other boot", initialNamespace, 1, 50), 2)

	start := func(table Table) string {
		p, err := table.Lookup(2)
		if err != nil {
			t.Fatal(err)
		}
		return p.Start
	}
	for _, c := range []struct {
		name     string
		checker  Table
		pid      int
		recorded string
		want     Status
	}{
		{"host in host", host, 2, start(host), Running},
		{"host in host, PID reused", host, 2, start(host) + "9", Ended},
		{"host in host, finished", host, 3, start(host), Ended},
		{"sandbox in the same sandbox", sandbox, 2, start(sandbox), Running},
		{"sandbox in host", host, 2, start(sandbox), Unknown},
		{"sandbox in host, no such PID", host, 3, start(sandbox), Unknown},
		{"host in sandbox", sandbox, 3, start(host), Unknown},
		{"sandbox in the next one with the same number", next, 2, start(sandbox), Unknown},
		{"before the reboot", rebooted, 2, start(host), Ended},
		{"sandbox before the reboot", rebooted, 2, start(sandbox), Ended},
		{"another format", host, 2, "Thu Dec 31 11:02:41 2026", Unknown},
	} {
		if got := c.checker.Check(c.pid, c.recorded); got != c.want {
			t.Errorf("%s: got %v, want %v", c.name, got, c.want)
		}
	}
}

func TestTheProcOfAnotherNamespaceIsNotUsed(t *testing.T) {
	// The program is PID 7 in its namespace, but this /proc says 2.
	table := newProcfs(fakeProc(t, "boot", initialNamespace, 1, 50), 7)
	if _, err := table.Lookup(2); err == nil {
		t.Error("a process is looked up")
	}
	if len(table.Ancestry(2)) != 0 || table.Check(2, "boot/"+initialNamespace+"/50") != Unknown {
		t.Error("a process is judged")
	}
}
