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

// Status is what a table can say about a recorded process.
type Status int

const (
	// Unknown means that nothing shows whether the process runs. It may be in another PID namespace.
	Unknown Status = iota
	Running
	Ended
)

// Table looks up processes. Lookup returns ErrGone for a process that ended. Any other error means
// that the lookup itself failed and says nothing about the process.
type Table interface {
	Lookup(pid int) (Process, error)
	// Ancestry returns the process pid and its parents, nearest first. It ends where the table does.
	Ancestry(pid int) []Process
	// Check says whether the same run of a process still exists. start is Process.Start, possibly
	// recorded by a program in another PID namespace.
	Check(pid int, start string) Status
	// PollInterval is how often a process may be looked up again and again without a noticeable load.
	PollInterval() time.Duration
}

// System returns the table for this machine.
func System() Table {
	if runtime.GOOS == "linux" {
		if _, err := os.Stat("/proc/self/stat"); err == nil {
			return newProcfs("/proc", os.Getpid())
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

// check compares a recorded process with what the lookup finds now.
func check(lookup func(pid int) (Process, error), pid int, start string) Status {
	p, err := lookup(pid)
	switch {
	case errors.Is(err, ErrGone):
		return Ended
	case err != nil:
		return Unknown
	case p.Start != start:
		return Ended
	}
	return Running
}
