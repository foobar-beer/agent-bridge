package proc

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// ps asks the ps program. It is the way that works on macOS.
type ps struct{}

// PollInterval is longer than for /proc, because every lookup starts a program.
func (ps) PollInterval() time.Duration { return 10 * time.Second }

// columns is what parsePS reads. Every column has its own flag, because POSIX lets the text after an
// equals sign run to the end of the argument.
var columns = []string{"-o", "pid=", "-o", "ppid=", "-o", "stat=", "-o", "lstart=", "-o", "comm="}

func (ps) Lookup(pid int) (Process, error) {
	// A cheap check first, so that asking for a finished process starts no program.
	if errors.Is(syscall.Kill(pid, 0), syscall.ESRCH) {
		return Process{}, ErrGone
	}
	lines, err := runPS(append(slices.Clone(columns), "-p", strconv.Itoa(pid))...)
	if err != nil {
		return Process{}, err
	}
	if len(lines) == 0 {
		return Process{}, ErrGone
	}
	return parsePS(lines[0])
}

// Check needs no namespace, because macOS has none.
func (t ps) Check(pid int, start string) Status { return check(t.Lookup, pid, start) }

// Ancestry starts ps twice, however long the chain is.
func (ps) Ancestry(pid int) []Process {
	lines, err := runPS(append(slices.Clone(columns), "-A")...)
	if err != nil {
		return nil
	}
	all := map[int]Process{}
	for _, line := range lines {
		if p, err := parsePS(line); err == nil {
			all[p.PID] = p
		}
	}
	chain := Walk(func(pid int) (Process, error) {
		if p, ok := all[pid]; ok {
			return p, nil
		}
		return Process{}, ErrGone
	}, pid)

	// The arguments come from a second call, because the command name may contain spaces. Without
	// them the names still work.
	pids := make([]string, len(chain))
	for i, p := range chain {
		pids[i] = strconv.Itoa(p.PID)
	}
	if len(pids) == 0 {
		return nil
	}
	lines, _ = runPS("-o", "pid=", "-o", "args=", "-p", strings.Join(pids, ","))
	args := map[string][]string{}
	for _, line := range lines {
		if fields := strings.Fields(line); len(fields) > 1 {
			args[fields[0]] = fields[1:]
		}
	}
	for i := range chain {
		chain[i].Args = args[pids[i]]
	}
	return chain
}

// runPS returns the lines ps prints. No line means that no process matched.
func runPS(args ...string) ([]string, error) {
	cmd := exec.Command("ps", append([]string{"-ww"}, args...)...)
	// A fixed locale and time zone keep the start time comparable between callers.
	cmd.Env = append(os.Environ(), "LC_ALL=C", "TZ=UTC0")
	out, err := cmd.Output()
	text := strings.TrimSpace(string(out))
	var exit *exec.ExitError
	if errors.As(err, &exit) && text == "" && len(exit.Stderr) == 0 {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("ps: %w", err)
	}
	if text == "" {
		return nil, nil
	}
	return strings.Split(text, "\n"), nil
}

// parsePS reads "pid ppid stat Thu Dec 31 11:02:41 2026 command name".
func parsePS(line string) (Process, error) {
	bad := func() (Process, error) { return Process{}, fmt.Errorf("unexpected output of ps: %q", line) }
	fields := make([]string, 0, 8)
	rest := line
	for len(fields) < 8 {
		rest = strings.TrimLeft(rest, " \t")
		i := strings.IndexAny(rest, " \t")
		if i < 0 {
			return bad()
		}
		fields = append(fields, rest[:i])
		rest = rest[i:]
	}
	pid, err1 := strconv.Atoi(fields[0])
	ppid, err2 := strconv.Atoi(fields[1])
	command := strings.TrimSpace(rest)
	if err1 != nil || err2 != nil || command == "" {
		return bad()
	}
	if strings.HasPrefix(fields[2], "Z") {
		return Process{}, ErrGone
	}
	p := Process{PID: pid, PPID: ppid, Start: strings.Join(fields[3:], " "), Name: filepath.Base(command)}
	if filepath.IsAbs(command) {
		p.Path = command
	}
	return p, nil
}
