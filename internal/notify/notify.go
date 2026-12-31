// Package notify shows a notification on the desktop of the owner with the program that the system has.
package notify

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/foobar-beer/agent-bridge/internal/app"
)

// Timeout is how long the desktop may take to answer.
const Timeout = 5 * time.Second

// Notice is one notification. Summary may contain text from an agent, because the desktop shows it as it
// is. Body may be read as markup and with escape sequences, so it must not.
type Notice struct {
	Summary string
	Body    string
	// Urgent stays on the screen until the owner closes it, where the desktop can do that.
	Urgent bool
	// Replace is the number of an earlier notice that this one takes the place of, or 0.
	Replace uint32
}

// Show shows a notice and returns its number. The number is 0 where the desktop has none.
func Show(ctx context.Context, n Notice) (uint32, error) {
	ctx, cancel := context.WithTimeout(ctx, Timeout)
	defer cancel()
	args := linux(n)
	if runtime.GOOS == "darwin" {
		args = mac(n)
	}
	cmd := exec.CommandContext(ctx, args[0], args[1:]...)
	cmd.Env = append(os.Environ(), bus()...)
	cmd.WaitDelay = time.Second
	out, err := cmd.Output()
	var exit *exec.ExitError
	switch {
	case ctx.Err() != nil:
		return 0, fmt.Errorf("the desktop did not answer within %s", Timeout)
	case errors.As(err, &exit):
		return 0, fmt.Errorf("%s failed: %s", args[0], strings.Join(strings.Fields(string(exit.Stderr)), " "))
	case errors.Is(err, exec.ErrNotFound):
		return 0, fmt.Errorf("the program %s is not installed", args[0])
	case err != nil:
		return 0, err
	}
	number, _ := strconv.ParseUint(strings.TrimSpace(string(out)), 10, 32)
	return uint32(number), nil
}

func linux(n Notice) []string {
	args := []string{"notify-send", "--app-name=" + app.Name, "--print-id"}
	if n.Urgent {
		args = append(args, "--urgency=critical")
	}
	if n.Replace != 0 {
		args = append(args, "--replace-id="+strconv.FormatUint(uint64(n.Replace), 10))
	}
	return append(args, "--", n.Summary, n.Body)
}

// mac hands the texts over as arguments, so that nothing in them is read as a script.
func mac(n Notice) []string {
	return []string{"osascript", "-e", "on run argv", "-e", "display notification (item 2 of argv) with title (item 1 of argv)", "-e", "end run", n.Summary, n.Body}
}

// bus names the session bus of the user for a process that was started without it, for example over SSH.
func bus() []string {
	const name = "DBUS_SESSION_BUS_ADDRESS"
	path := filepath.Join("/run/user", strconv.Itoa(os.Getuid()), "bus")
	info, err := os.Stat(path)
	if os.Getenv(name) != "" || err != nil || info.Mode().Type() != fs.ModeSocket {
		return nil
	}
	return []string{name + "=unix:path=" + path}
}
