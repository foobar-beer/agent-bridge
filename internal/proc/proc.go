// Package proc looks up running processes. Linux has /proc, macOS does not, so both ways to look a
// process up sit behind one interface.
package proc

import (
	"errors"
	"os"
	"runtime"
	"time"
)

// ErrGone means that the process does not exist or is a zombie.
var ErrGone = errors.New("no such process")

// Process is one entry of the process table.
type Process struct {
	PID  int
	PPID int
	// Start identifies this run of the PID, because the system reuses PIDs. The format is private
	// to the Table that produced it.
	Start string
	// Name is the short command name the kernel keeps.
	Name string
	// Path is the resolved executable, if it is known.
	Path string
	// Args is the command line, if it is known. Only Ancestry fills it in.
	Args []string
}

// Table looks up processes. Lookup returns ErrGone for a process that ended. Any other error means
// that the lookup itself failed and says nothing about the process.
type Table interface {
	Lookup(pid int) (Process, error)
	// Ancestry returns the process pid and its parents, nearest first. It ends where the table does.
	Ancestry(pid int) []Process
	// PollInterval is how often a process may be looked up again and again without a noticeable load.
	PollInterval() time.Duration
}

// System returns the table for this machine.
func System() Table {
	if runtime.GOOS == "linux" {
		if _, err := os.Stat("/proc/self/stat"); err == nil {
			return procfs{root: "/proc"}
		}
	}
	return ps{}
}

// maxDepth guards against a cycle in an inconsistent process table.
const maxDepth = 128

// Walk follows the parents of a process with a lookup function.
func Walk(lookup func(pid int) (Process, error), pid int) []Process {
	var chain []Process
	for i := 0; pid > 0 && i < maxDepth; i++ {
		p, err := lookup(pid)
		if err != nil {
			break
		}
		chain = append(chain, p)
		pid = p.PPID
	}
	return chain
}

// Alive reports whether the same run of a process still exists. When the lookup fails the process
// counts as alive, because nothing shows that it ended.
func Alive(t Table, pid int, start string) bool {
	p, err := t.Lookup(pid)
	if errors.Is(err, ErrGone) {
		return false
	}
	return err != nil || p.Start == start
}
