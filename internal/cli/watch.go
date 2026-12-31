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

const (
	// pollEvery is how often the watcher asks SQLite whether anything changed. A message has to
	// arrive within 2 seconds.
	pollEvery = 500 * time.Millisecond
	// clientEvery is how often it checks that the client still runs.
	clientEvery = 2 * time.Second
)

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
			if _, err := c.store.MemberByName(ctx, w.name); err != nil {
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
		self, err := c.Table.Lookup(c.PID)
		if err != nil {
			return fmt.Errorf("look up the own process: %w", err)
		}
		run, err := c.store.StartWatch(ctx, target, process(self))
		if err != nil {
			return err
		}
		defer run.Close(context.WithoutCancel(ctx))

		err = c.follow(ctx, run, c.lifeline(w))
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

func (c *call) follow(ctx context.Context, run *store.Watch, client proc.Process) error {
	poll := time.NewTicker(pollEvery)
	defer poll.Stop()
	checked := time.Now()
	for {
		notices, err := run.Next(ctx)
		if err != nil {
			return err
		}
		if err := c.announce(notices); err != nil {
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-poll.C:
		}
		if time.Since(checked) >= clientEvery {
			if client.PID != 0 && !proc.Alive(c.Table, client.PID, client.Start) {
				return nil
			}
			checked = time.Now()
		}
	}
}

// announce prints one line per message in a single write, so that a client sees a backlog as one
// event where it groups lines.
func (c *call) announce(notices []store.Notice) error {
	if len(notices) == 0 {
		return nil
	}
	var b bytes.Buffer
	for _, n := range notices {
		command := fmt.Sprintf("%s read m%d", app.Name, n.ID)
		if c.as != "" {
			command += " --as " + c.as
		}
		if c.json {
			line, err := json.Marshal(struct {
				store.Notice
				Read string `json:"read"`
			}{n, command})
			if err != nil {
				return err
			}
			b.Write(append(escapeControls(line), '\n'))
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
