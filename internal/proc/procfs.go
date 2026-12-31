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
//
// A PID only means something inside its PID namespace. Sandboxes such as the one of Codex run every
// command in a new namespace, so a recorded PID may point to nothing or to a stranger here. That is
// why Process.Start contains the boot, the namespace and the start time, separated by slashes.
type procfs struct {
	root string
	// boot is the id of the current boot. All namespaces of a machine share it.
	boot string
	// space identifies the PID namespace of this program. It is empty when it is not known.
	space string
}

// initialNamespace is the inode the kernel reserves for the first PID namespace.
const initialNamespace = "pid:[4026531836]"

// newProcfs returns the table for the program with this PID.
func newProcfs(root string, pid int) Table {
	// A sandbox can have its own namespace and still show the /proc of the host. Every PID would
	// then name a wrong process.
	if self, err := os.Readlink(filepath.Join(root, "self")); err != nil || self != strconv.Itoa(pid) {
		return hidden{}
	}
	boot, err := os.ReadFile(filepath.Join(root, "sys/kernel/random/boot_id"))
	if err != nil {
		return hidden{}
	}
	t := procfs{root: root, boot: strings.TrimSpace(string(boot))}

	space, err := os.Readlink(filepath.Join(root, "self/ns/pid"))
	if err != nil {
		return t
	}
	if space != initialNamespace {
		// The kernel gives the number of a finished namespace to the next one, often at once. The
		// start of its first process tells them apart.
		_, fields, err := t.stat(1)
		if err != nil {
			return t
		}
		space += "@" + fields[startField]
	}
	t.space = space
	return t
}

func (t procfs) Check(pid int, start string) Status {
	parts := strings.Split(start, "/")
	switch {
	case len(parts) != 3:
		return Unknown
	case parts[0] != t.boot:
		return Ended
	case t.space == "" || parts[1] != t.space:
		return Unknown
	}
	return check(t.Lookup, pid, start)
}

// hidden is the table of a program that cannot see its own processes. It knows nothing.
type hidden struct{}

var errHidden = errors.New("/proc belongs to another PID namespace")

func (hidden) Lookup(int) (Process, error) { return Process{}, errHidden }
func (hidden) Ancestry(int) []Process      { return nil }
func (hidden) Check(int, string) Status    { return Unknown }
func (hidden) PollInterval() time.Duration { return 2 * time.Second }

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

// The positions in /proc/PID/stat, counted after the name.
const (
	stateField  = 0
	parentField = 1
	startField  = 19
)

// stat returns the name of a process and the fields after it.
func (t procfs) stat(pid int) (string, []string, error) {
	path := filepath.Join(t.root, strconv.Itoa(pid), "stat")
	raw, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ESRCH) {
		return "", nil, ErrGone
	}
	if err != nil {
		return "", nil, err
	}
	// The name is in parentheses and may contain both spaces and parentheses.
	stat := string(raw)
	open, end := strings.IndexByte(stat, '('), strings.LastIndexByte(stat, ')')
	if open < 0 || end < open {
		return "", nil, fmt.Errorf("unexpected format of %s", path)
	}
	fields := strings.Fields(stat[end+1:])
	if len(fields) <= startField {
		return "", nil, fmt.Errorf("unexpected format of %s", path)
	}
	return stat[open+1 : end], fields, nil
}

func (t procfs) Lookup(pid int) (Process, error) {
	name, fields, err := t.stat(pid)
	if err != nil {
		return Process{}, err
	}
	if s := fields[stateField]; s == "Z" || s == "X" {
		return Process{}, ErrGone
	}
	ppid, err := strconv.Atoi(fields[parentField])
	if err != nil {
		return Process{}, fmt.Errorf("unexpected parent of process %d: %w", pid, err)
	}
	p := Process{
		PID:   pid,
		PPID:  ppid,
		Start: strings.Join([]string{t.boot, t.space, fields[startField]}, "/"),
		Name:  name,
	}
	// This can fail for a process of another user too.
	if exe, err := os.Readlink(filepath.Join(t.root, strconv.Itoa(pid), "exe")); err == nil {
		p.Path = strings.TrimSuffix(exe, " (deleted)")
	}
	return p, nil
}

// Sandboxed says that this program runs in a PID namespace of its own, as in the sandbox of Codex.
func Sandboxed() bool {
	space, err := os.Readlink("/proc/self/ns/pid")
	return err == nil && space != initialNamespace
}
