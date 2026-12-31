package cli

import (
	"bytes"
	"context"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"strings"

	"github.com/charmbracelet/x/term"

	"github.com/foobar-beer/agent-bridge/internal/app"
	"github.com/foobar-beer/agent-bridge/internal/identity"
	"github.com/foobar-beer/agent-bridge/internal/tui"
)

// copyText helps where a terminal does not take a text for the clipboard from a program. tmux ignores that
// by default and passes it on only when it is asked itself. The Terminal app of macOS does not know it.
func (c *call) copyText(ctx context.Context, text string) error {
	var cmd *exec.Cmd
	switch {
	case c.Getenv("TMUX") != "":
		cmd = exec.CommandContext(ctx, "tmux", "load-buffer", "-w", "-")
	case runtime.GOOS == "darwin" && c.Getenv("SSH_CONNECTION") == "":
		cmd = exec.CommandContext(ctx, "pbcopy")
	default:
		return nil
	}
	cmd.Stdin = strings.NewReader(text)
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("%s: %w: %s", cmd.Args[0], err, bytes.TrimSpace(out))
	}
	return nil
}

func ui(*flag.FlagSet) runner {
	return func(ctx context.Context, c *call, args []string) error {
		if err := noArgs(args); err != nil {
			return err
		}
		if c.json {
			return usagef("ui has no JSON output")
		}
		// The command itself says that the owner is calling. A leftover session variable does not
		// matter, because the owner can only see the app in a terminal. A client above it does.
		if client, _, ok := c.resolver().Nearest(); ok {
			return &identity.UnknownError{Reason: "this is the app of the owner and it does not start inside the AI session of " + client.Name}
		}
		out, ok := c.Stdout.(*os.File)
		if !ok || !term.IsTerminal(out.Fd()) || !term.IsTerminal(c.Stdin.Fd()) {
			return usagef("ui needs a terminal, see the other commands: %s help", app.Name)
		}
		if err := c.open(ctx); err != nil {
			return err
		}
		owner, err := c.store.MemberByName(ctx, c.config.Owner)
		if err != nil {
			return err
		}
		self, err := c.Table.Lookup(c.PID)
		if err != nil {
			return err
		}
		var missed catchUp
		return tui.Run(ctx, tui.Options{Store: c.store, Owner: owner, Home: c.home, In: c.Stdin, Out: out, Now: c.Now, MembersEvery: c.Table.PollInterval(),
			Ping: c.ping, CatchUp: func(ctx context.Context) { missed.run(ctx, c) },
			Look: func(ctx context.Context, looks bool) error { return c.store.LookAt(ctx, process(self), looks) },
			Copy: c.copyText})
	}
}
