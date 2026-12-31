package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os/signal"
	"syscall"
	"time"

	"github.com/foobar-beer/agent-bridge/internal/app"
	"github.com/foobar-beer/agent-bridge/internal/proc"
	"github.com/foobar-beer/agent-bridge/internal/store"
)

// pollEvery is how often the watcher asks SQLite whether anything changed. A message has to arrive
// within 2 seconds.
const pollEvery = 500 * time.Millisecond

func watch(*flag.FlagSet) runner {
	return func(ctx context.Context, c *call, args []string) error {
		if err := noArgs(args); err != nil {
			return err
		}
		if err := c.open(ctx); err != nil {
			return err
		}
		w, err := c.who()
		if err != nil {
			return err
		}
		target := store.WatchTarget{Member: w.name}
		if w.name != "" {
			if _, err := c.named(ctx, w.name); err != nil {
				return err
			}
		} else {
			target = store.WatchTarget{Session: key(w.session)}
			// This makes a resumed session live again. A session that has not joined is normal here.
			_, err := c.store.MemberBySession(ctx, key(w.session), process(w.session.Process))
			if code, _ := classify(err); err != nil && code != exitCaller {
				return err
			}
		}

		ctx, stop := signal.NotifyContext(ctx, syscall.SIGINT, syscall.SIGTERM, syscall.SIGHUP)
		defer stop()
		// In a sandbox that hides its processes the watcher stays without a known process.
		self, _ := c.Table.Lookup(c.PID)
		run, err := c.store.StartWatch(ctx, target, process(self))
		if err != nil {
			return err
		}
		defer run.Close(context.WithoutCancel(ctx))

		err = c.follow(ctx, run, w)
		if errors.Is(err, store.ErrReplaced) || ctx.Err() != nil {
			return nil
		}
		return err
	}
}

// lifeline is the process whose end stops the watcher: the client, otherwise the parent, so that a
// watcher never stays behind alone.
func (c *call) lifeline(w caller) proc.Process {
	if w.session.Process.PID != 0 {
		return w.session.Process
	}
	if _, p, ok := c.resolver().Nearest(); ok {
		return p
	}
	p, err := c.Table.Lookup(c.Parent)
	if err != nil {
		return proc.Process{}
	}
	return p
}

func (c *call) follow(ctx context.Context, run *store.Watch, w caller) error {
	client := c.lifeline(w)
	poll := time.NewTicker(pollEvery)
	defer poll.Stop()
	checked := time.Now()
	var missed catchUp
	for {
		notices, err := run.Next(ctx)
		if err != nil {
			return err
		}
		if err := c.announce(notices, w); err != nil {
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-poll.C:
		}
		if time.Since(checked) >= c.Table.PollInterval() {
			if client.PID != 0 && c.Table.Check(client.PID, client.Start) == proc.Ended {
				return nil
			}
			missed.run(ctx, c)
			checked = time.Now()
		}
	}
}

// identityFlags returns the flags that make a printed command act for the same member in another
// shell. A session that was found through its client process needs none, because the client's shells
// find it the same way.
func (c *call) identityFlags(w caller) string {
	switch {
	case w.name != "":
		return " --as " + quote(w.name)
	case c.client != "":
		return " --client " + quote(c.client) + " --session " + quote(c.session)
	}
	return ""
}

// announce prints one line per notice in a single write, so that a client sees a backlog as one
// event where it groups lines.
func (c *call) announce(notices []store.Notice, w caller) error {
	if len(notices) == 0 {
		return nil
	}
	var b bytes.Buffer
	for _, n := range notices {
		command, resume := fmt.Sprintf("%s read m%d", app.Name, n.ID)+c.identityFlags(w), ""
		if n.Type == store.ThreadPause {
			command, resume = fmt.Sprintf("%s thread show t%d", app.Name, n.ThreadID), c.continueCommand(n.ThreadID)
		}
		if c.json {
			line, err := json.Marshal(struct {
				store.Notice
				Read     string `json:"read"`
				Continue string `json:"continue,omitempty"`
			}{n, command, resume})
			if err != nil {
				return err
			}
			b.Write(append(escapeControls(line), '\n'))
			continue
		}
		if n.Type == store.ThreadPause {
			fmt.Fprintf(&b, "t%d %q is paused, because it got too many messages without you. Read it with: %s and continue it with: %s\n", n.ThreadID, n.ThreadTitle, command, resume)
			continue
		}
		owner := ""
		if n.NeedsOwner {
			owner = ", needs the owner"
		}
		fmt.Fprintf(&b, "m%d from %s in t%d %q%s. Read it with: %s\n", n.ID, n.From, n.ThreadID, n.ThreadTitle, owner, command)
	}
	_, err := c.Stdout.Write(b.Bytes())
	return err
}
