package cli

import (
	"context"
	"crypto/rand"
	"flag"
	"fmt"
	"time"

	"github.com/foobar-beer/agent-bridge/internal/app"
	"github.com/foobar-beer/agent-bridge/internal/notify"
	"github.com/foobar-beer/agent-bridge/internal/proc"
	"github.com/foobar-beer/agent-bridge/internal/store"
	"github.com/foobar-beer/agent-bridge/internal/text"
)

func notifications(*flag.FlagSet) runner {
	return func(ctx context.Context, c *call, args []string) error {
		action := "show"
		if len(args) > 0 {
			action, args = args[0], args[1:]
		}
		if err := noArgs(args); err != nil {
			return err
		}
		m, err := c.member(ctx)
		if err != nil {
			return err
		}
		switch action {
		case "show":
		case "on", "off":
			if err := c.store.SwitchNotices(ctx, m, action == "on"); err != nil {
				return err
			}
		case "test":
			if !m.Owner {
				return &store.Error{Kind: store.KindRefused, Message: "only the owner can try the notifications"}
			}
			if _, err := c.Notify(ctx, notify.Notice{Summary: "This is a test of " + app.Name, Body: "A message for you looks like this."}); err != nil {
				return fmt.Errorf("the notification could not be shown: %w", err)
			}
		default:
			return usagef("notify has no such action, use show, on, off or test")
		}
		status, err := c.store.Notices(ctx)
		if err != nil {
			return err
		}
		if c.json {
			return writeJSON(c.Stdout, status)
		}
		if action == "test" {
			fmt.Fprintln(c.Stdout, "The desktop took a notification.")
		}
		as := " --as " + quote(c.config.Owner)
		if !status.On {
			fmt.Fprintf(c.Stdout, "The notifications are off. Switch them on with: %s notify on%s\n", app.Name, as)
			return nil
		}
		fmt.Fprintf(c.Stdout, "The notifications are on. Switch them off with: %s notify off%s\n", app.Name, as)
		if status.ShownAt != nil {
			fmt.Fprintf(c.Stdout, "The last one was shown at %s.\n", clock(*status.ShownAt))
		}
		if status.FailedAt != nil {
			fmt.Fprintf(c.Stdout, "One failed at %s: %s\n", clock(*status.FailedAt), text.Clean(status.Detail))
		}
		return nil
	}
}

// showNotices shows what waits for the owner on the desktop. What arrives meanwhile comes right after it.
func (c *call) showNotices(ctx context.Context) error {
	if proc.Sandboxed() {
		// The desktop is out of reach there. A process that ends with the sandbox in the middle would
		// keep the others from trying for a while.
		return nil
	}
	by := rand.Text()
	for {
		job, err := c.store.ClaimNotices(ctx, by)
		if err != nil || job == nil {
			return err
		}
		shown := map[int64]uint32{}
		var failure error
		for i, n := range job.Notices {
			if i > 0 {
				if mine, err := c.store.KeepNotices(ctx, by); err != nil || !mine {
					return err
				}
			}
			summary, body := text.OwnerNotice(n)
			number, err := c.Notify(ctx, notify.Notice{Summary: summary, Body: body, Urgent: n.NeedsOwner || n.Paused, Replace: n.Replace})
			if err != nil {
				// The desktop is out of reach, so the others would fail too.
				failure = err
				break
			}
			shown[n.ThreadID] = number
		}
		if err := c.store.FinishNotices(ctx, by, job, shown, failure); err != nil {
			return err
		}
		if failure != nil {
			return fmt.Errorf("the owner could not be notified: %w", failure)
		}
	}
}

// due names the members for which a process should be started, also for the pings that are due only within
// ahead. The owner is among them when a notification waits.
func (c *call) due(ctx context.Context, ahead time.Duration) ([]string, error) {
	names, err := c.store.PingsDue(ctx, ahead)
	if err != nil {
		return nil, err
	}
	// A problem with the notifications does not stop the pings. A sandbox leaves them to the others, see
	// showNotices.
	if waits, err := c.store.NoticesDue(ctx); err == nil && waits && !proc.Sandboxed() {
		names = append(names, c.config.Owner)
	}
	return names, nil
}
