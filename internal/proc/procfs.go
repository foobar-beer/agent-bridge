package proc

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// procfs reads the Linux /proc file system.
type procfs struct{ root string }

func (t procfs) PollInterval() time.Duration { return 2 * time.Second }

func (t procfs) Ancestry(pid int) []Process { return Walk(t.lookupWithArgs, pid) }

func (t procfs) lookupWithArgs(pid int) (Process, error) {
	p, err := t.Lookup(pid)
	if err != nil {
		return p, err
	}
	// It can be unreadable for a process of another user. The name is enough then.
	if cmd, err := os.ReadFile(filepath.Join(t.root, strconv.Itoa(pid), "cmdline")); err == nil && len(cmd) > 0 {
		p.Args = strings.Split(strings.TrimRight(string(cmd), "\x00"), "\x00")
	}
	return p, nil
}

func (t procfs) Lookup(pid int) (Process, error) {
	dir := filepath.Join(t.root, strconv.Itoa(pid))
	raw, err := os.ReadFile(filepath.Join(dir, "stat"))
	if errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ESRCH) {
		return Process{}, ErrGone
	}
	if err != nil {
		return Process{}, err
	}

	// The name is in parentheses and may contain both spaces and parentheses.
	stat := string(raw)
	open, end := strings.IndexByte(stat, '('), strings.LastIndexByte(stat, ')')
	if open < 0 || end < open {
		return Process{}, fmt.Errorf("unexpected format of %s/stat", dir)
	}
	// The fields after the name: state is the first, the parent the second, the start time the 20th.
	fields := strings.Fields(stat[end+1:])
	if len(fields) < 20 {
		return Process{}, fmt.Errorf("unexpected format of %s/stat", dir)
	}
	if fields[0] == "Z" || fields[0] == "X" {
		return Process{}, ErrGone
	}
	ppid, err := strconv.Atoi(fields[1])
	if err != nil {
		return Process{}, fmt.Errorf("unexpected format of %s/stat: %w", dir, err)
	}

	// The start time counts from boot, so the boot id keeps it unique across restarts.
	boot, err := os.ReadFile(filepath.Join(t.root, "sys/kernel/random/boot_id"))
	if err != nil {
		return Process{}, err
	}
	p := Process{
		PID:   pid,
		PPID:  ppid,
		Start: strings.TrimSpace(string(boot)) + ":" + fields[19],
		Name:  stat[open+1 : end],
	}
	// This can fail for a process of another user too.
	if exe, err := os.Readlink(filepath.Join(dir, "exe")); err == nil {
		p.Path = strings.TrimSuffix(exe, " (deleted)")
	}
	return p, nil
}
