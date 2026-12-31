// Package tui is the terminal app of the owner. It shows what the store returns and calls the same
// functions as the commands. The rules of the mailbox are in package store.
package tui

import (
	"context"
	"errors"
	"io"
	"os"
	"os/signal"
	"syscall"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/foobar-beer/agent-bridge/internal/store"
)

// Options are what the app needs from its surroundings.
type Options struct {
	Store *store.Store
	Owner store.Member
	// Home is the data directory.
	Home string
	In   io.Reader
	Out  io.Writer
	Now  func() time.Time
	// MembersEvery is how often the app checks which sessions are live. A check starts a program on
	// macOS.
	MembersEvery time.Duration
	// Ping wakes members without a watcher after a message and says what became of it.
	Ping func(ctx context.Context, members []string, since time.Time) []store.Ping
	// CatchUp sends pings that others missed. It is called as often as the sessions are checked and
	// never twice at the same time.
	CatchUp func(context.Context)
	// Look records whether the owner looks at the app, so that there is no notification for what is on the
	// screen anyway.
	Look func(ctx context.Context, looks bool) error
	// Copy puts a text into the clipboard where the terminal itself does not. It can be nil.
	Copy func(ctx context.Context, text string) error
}

// Run shows the app until the owner quits, the terminal closes or ctx ends.
func Run(ctx context.Context, opt Options) error {
	drafts, err := opt.Store.Drafts()
	if err != nil {
		return err
	}
	m := newModel(ctx, opt, drafts)
	p := tea.NewProgram(m, tea.WithInput(opt.In), tea.WithOutput(opt.Out))

	// Bubble Tea handles SIGINT and SIGTERM. A closed terminal window sends SIGHUP.
	hangup := make(chan os.Signal, 1)
	signal.Notify(hangup, syscall.SIGHUP)
	defer signal.Stop(hangup)
	stopped := make(chan struct{})
	defer close(stopped)
	go func() {
		select {
		case <-hangup:
			p.Quit()
		case <-ctx.Done():
			p.Quit()
		case <-stopped:
		}
	}()

	_, err = p.Run()
	if errors.Is(err, tea.ErrInterrupted) {
		err = nil
	}
	// Whatever ended the app, the unsent text is kept.
	return errors.Join(m.fatal, err, m.saveDrafts())
}
