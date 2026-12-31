package wake

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"time"
	"unicode"

	"github.com/foobar-beer/agent-bridge/internal/proc"
)

// longestCommand keeps a command short enough to be read as a whole before it is confirmed.
const longestCommand = 1000

// CheckArgs says what is wrong with a command that somebody wants to run. Nothing in it can hide from
// the owner who reads it: no line break, no control character and none that turns the direction of text.
func CheckArgs(args []string) error {
	if len(args) == 0 || args[0] == "" {
		return errors.New("the command is empty")
	}
	for _, a := range args {
		if strings.ContainsFunc(a, func(r rune) bool { return !unicode.IsPrint(r) || r == unicode.ReplacementChar }) {
			return errors.New("the command contains a line break or another character that cannot be shown")
		}
	}
	if len(Quote(args)) > longestCommand {
		return fmt.Errorf("the command is longer than %d characters, put it into a script", longestCommand)
	}
	return nil
}

func (m Method) checkCommand() error {
	if err := CheckArgs(m.Args); err != nil {
		return err
	}
	if !filepath.IsAbs(m.Args[0]) {
		return errors.New("the program of the command needs its whole path")
	}
	return nil
}

var plainWord = regexp.MustCompile(`^[A-Za-z0-9_./:-]+$`)

// Quote writes arguments the way a shell reads them.
func Quote(args []string) string {
	words := make([]string, len(args))
	for i, a := range args {
		if words[i] = a; !plainWord.MatchString(a) {
			words[i] = "'" + strings.ReplaceAll(a, "'", `'\''`) + "'"
		}
	}
	return strings.Join(words, " ")
}

// Fill puts fixed values into the arguments of a command, for example the session id for {session}.
// It happens once, before the owner sees the command. Nothing is filled in when it runs.
func (m Method) Fill(values map[string]string) Method {
	args := make([]string, len(m.Args))
	for i, a := range m.Args {
		for name, value := range values {
			a = strings.ReplaceAll(a, "{"+name+"}", value)
		}
		args[i] = a
	}
	m.Args = args
	return m
}

// passed are the variables that a command gets. The process that starts it can be a shell of any AI
// client, whose own variables must not reach the command.
var passed = regexp.MustCompile(`^(HOME|USER|LOGNAME|SHELL|LANG|LC_[A-Z]+|TMPDIR|XDG_[A-Z_]+|DBUS_SESSION_BUS_ADDRESS|DISPLAY|WAYLAND_DISPLAY|XAUTHORITY)=`)

// start runs the command once. No shell reads it. Its output goes to out, or nowhere without one.
func (m Method) start(ctx context.Context, out io.Writer) Result {
	ctx, cancel := context.WithTimeout(ctx, Timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, m.Args[0], m.Args[1:]...)
	cmd.Env = []string{"PATH=" + m.Path}
	for _, v := range os.Environ() {
		if passed.MatchString(v) {
			cmd.Env = append(cmd.Env, v)
		}
	}
	if home, err := os.UserHomeDir(); err == nil {
		cmd.Dir = home
	}
	cmd.Stdout, cmd.Stderr = out, out
	// A group of its own, so that the end of the time also ends what the command started.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	cmd.WaitDelay = time.Second
	if err := cmd.Start(); err != nil {
		return Result{Outcome: Unreachable, Detail: "the command cannot be started: " + err.Error()}
	}
	err := cmd.Wait()
	switch {
	case err == nil, errors.Is(err, exec.ErrWaitDelay):
		return Result{Outcome: Accepted, Detail: "the command worked"}
	case ctx.Err() != nil:
		return Result{Outcome: Unanswered, Detail: fmt.Sprintf("the command did not end within %s", Timeout)}
	case proc.Sandboxed():
		// The sandbox of an AI client blocks most programs. The next process may be outside of one.
		return Result{Outcome: Unreachable, Detail: "the command failed inside a sandbox: " + err.Error()}
	}
	return Result{Outcome: Refused, Detail: "the command failed: " + err.Error()}
}
