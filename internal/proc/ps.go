package proc

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
)

// ps asks the ps program. It is the way that works on macOS.
type ps struct{}

func (ps) Lookup(pid int) (Process, error) {
	// A cheap check first, so that polling a finished process starts no program.
	if errors.Is(syscall.Kill(pid, 0), syscall.ESRCH) {
		return Process{}, ErrGone
	}
	line, err := runPS(pid, "pid=,ppid=,stat=,lstart=,comm=")
	if err != nil {
		return Process{}, err
	}
	p, err := parsePS(line)
	if err != nil {
		return Process{}, err
	}
	// The arguments come from a second call, because the command name may contain spaces.
	args, err := runPS(pid, "args=")
	if err != nil {
		return Process{}, err
	}
	p.Args = strings.Fields(args)
	return p, nil
}

func runPS(pid int, format string) (string, error) {
	cmd := exec.Command("ps", "-ww", "-o", format, "-p", strconv.Itoa(pid))
	// A fixed locale and time zone keep the start time comparable between callers.
	cmd.Env = append(os.Environ(), "LC_ALL=C", "TZ=UTC0")
	out, err := cmd.Output()
	line := strings.TrimSpace(string(out))
	var exit *exec.ExitError
	if errors.As(err, &exit) && line == "" && len(exit.Stderr) == 0 {
		return "", ErrGone
	}
	if err != nil {
		return "", fmt.Errorf("ps: %w", err)
	}
	if line == "" {
		return "", ErrGone
	}
	return line, nil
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
