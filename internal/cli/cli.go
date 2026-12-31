// Package cli is the command line. It reads arguments, finds out who is calling and prints what the
// store returns. The rules of the mailbox are in package store.
package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/foobar-beer/agent-bridge/internal/app"
	"github.com/foobar-beer/agent-bridge/internal/config"
	"github.com/foobar-beer/agent-bridge/internal/identity"
	"github.com/foobar-beer/agent-bridge/internal/notify"
	"github.com/foobar-beer/agent-bridge/internal/proc"
	"github.com/foobar-beer/agent-bridge/internal/store"
	"github.com/foobar-beer/agent-bridge/internal/text"
)

// The exit codes. They are documented in the help and in docs/design.md and stay stable.
const (
	exitOK        = 0
	exitError     = 1 // something unexpected, for example a full disk
	exitUsage     = 2 // wrong arguments or invalid input
	exitCaller    = 3 // it is not clear who is calling, or the session has not joined
	exitNotFound  = 4 // no such member, thread or message
	exitNameInUse = 5 // another session has the name
	exitRefused   = 6 // a rule of the mailbox forbids it
	exitNewer     = 7 // the database belongs to a newer version of the program
	exitConfig    = 8 // a configuration file cannot be used
)

// Env is everything a command uses from its surroundings.
type Env struct {
	Stdin  *os.File
	Stdout io.Writer
	Stderr io.Writer
	Getenv func(string) string
	Table  proc.Table
	PID    int
	Parent int
	Now    func() time.Time
	// Start runs this program again as a process that goes on by itself.
	Start func(home string, args ...string) (<-chan error, error)
	// Notify shows a notification on the desktop and returns its number.
	Notify func(context.Context, notify.Notice) (uint32, error)
}

// System is the real environment.
func System() Env {
	return Env{
		Stdin: os.Stdin, Stdout: os.Stdout, Stderr: os.Stderr, Getenv: os.Getenv,
		Table: proc.System(), PID: os.Getpid(), Parent: os.Getppid(), Now: time.Now, Start: startAgain, Notify: notify.Show,
	}
}

type command struct {
	name    string
	usage   string
	summary string
	details string
	// caller says that the command acts for a member and accepts the flags that name one.
	caller bool
	setup  func(*flag.FlagSet) runner
}

type runner func(ctx context.Context, c *call, args []string) error

// call is one run of one command.
type call struct {
	Env
	json    bool
	as      string
	client  string
	session string
	store   *store.Store
	config  config.Config
	home    string
	// clients are the AI clients that the owner added, badClients says why they cannot be read.
	clients    []identity.Client
	badClients error
	// ignored explains why the environment variable did not decide who is calling.
	ignored string
}

// Run executes one command and returns the exit code.
func Run(ctx context.Context, args []string, env Env) int {
	if len(args) == 0 {
		fmt.Fprint(env.Stderr, overview())
		return exitUsage
	}
	c, all := &call{Env: env}, args
	name, args := args[0], args[1:]
	switch name {
	case "help", "-h", "--help":
		if len(args) == 0 {
			fmt.Fprint(env.Stdout, overview())
			return exitOK
		}
		name, args = args[0], []string{"--help"}
	case "--version", "-v":
		name = "version"
	}
	cmd, ok := find(name)
	if !ok {
		c.json = wantsJSON(all)
		return c.fail(command{usage: "COMMAND [flags]"}, usagef("there is no command %q, see: %s help", name, app.Name))
	}

	fs := flag.NewFlagSet(cmd.name, flag.ContinueOnError)
	fs.BoolVar(&c.json, "json", false, "print JSON")
	if cmd.caller {
		fs.StringVar(&c.as, "as", "", "act as this `member`")
		fs.StringVar(&c.client, "client", "", "`name` of the AI client, for hooks (needs --session)")
		fs.StringVar(&c.session, "session", "", "session `id` in that client, for hooks (needs --client)")
	}
	run := cmd.setup(fs)
	rest, err := parse(fs, args)
	if errors.Is(err, flag.ErrHelp) {
		fmt.Fprint(env.Stdout, commandHelp(cmd, fs))
		return exitOK
	}
	if err != nil {
		// Parsing stopped at the mistake, maybe before it reached --json.
		c.json = wantsJSON(args)
		return c.fail(cmd, err)
	}
	// The clients decide who is calling, which some commands ask before they open the mailbox. An error
	// comes up there.
	if home, err := config.Home(env.Getenv); err == nil {
		c.clients, c.badClients = config.Clients(home)
	}
	err = c.checkCaller()
	if err == nil {
		err = run(ctx, c, rest)
	}
	if c.store != nil {
		err = errors.Join(err, c.store.Close())
	}
	if err == nil {
		return exitOK
	}
	return c.fail(cmd, err)
}

func (c *call) checkCaller() error {
	if (c.client == "") != (c.session == "") {
		return usagef("--client and --session belong together")
	}
	if c.as != "" && c.client != "" {
		return usagef("use either --as or --client with --session")
	}
	return nil
}

func classify(err error) (int, string) {
	var usage *usageError
	var unknown *identity.UnknownError
	var rule *store.Error
	var bad *config.Error
	switch {
	case errors.As(err, &bad):
		return exitConfig, "invalid_config"
	case errors.As(err, &usage):
		return exitUsage, "usage"
	case errors.As(err, &unknown):
		return exitCaller, "unknown_caller"
	case errors.As(err, &rule):
		return map[store.Kind]int{
			store.KindInvalid:   exitUsage,
			store.KindNotJoined: exitCaller,
			store.KindNotFound:  exitNotFound,
			store.KindNameInUse: exitNameInUse,
			store.KindRefused:   exitRefused,
			store.KindNewer:     exitNewer,
		}[rule.Kind], string(rule.Kind)
	}
	return exitError, "error"
}

// errorObject is an error in the JSON output.
type errorObject struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

// explain returns the message of an error. When it is not clear who is calling it also says that the
// environment variable was ignored.
func (c *call) explain(err error) string {
	if code, _ := classify(err); code == exitCaller && c.ignored != "" {
		return err.Error() + ". " + c.ignored
	}
	return err.Error()
}

// fail prints an error and returns its exit code.
func (c *call) fail(cmd command, err error) int {
	code, kind := classify(err)
	message := c.explain(err)
	if c.json {
		writeJSON(c.Stderr, map[string]any{"error": errorObject{kind, message}})
		return code
	}
	fmt.Fprintf(c.Stderr, "%s: %s\n", strings.TrimSpace(app.Name+" "+cmd.name), text.Clean(message))
	switch {
	case kind == "usage":
		fmt.Fprintf(c.Stderr, "Usage: %s %s\n", app.Name, cmd.usage)
	case kind == "unknown_caller" && c.ignored == "" && cmd.caller:
		fmt.Fprintf(c.Stderr, "Say who you are with --as NAME or with %s.\n", app.Env("AS"))
	case kind == string(store.KindNotJoined):
		fmt.Fprintf(c.Stderr, "Join first: %s join NAME\n", app.Name)
	}
	return code
}

// open opens the mailbox on first use.
func (c *call) open(ctx context.Context) error {
	if c.store != nil {
		return nil
	}
	var err error
	if c.home, err = config.Home(c.Getenv); err != nil {
		return err
	}
	if c.config, err = config.Load(c.home); err != nil {
		return err
	}
	if c.badClients != nil {
		return c.badClients
	}
	c.store, err = store.Open(ctx, c.home, store.Options{
		Config: c.config,
		Now:    c.Now,
		Check: func(p store.Process) store.Presence {
			return map[proc.Status]store.Presence{
				proc.Running: store.Live, proc.Ended: store.Away, proc.Unknown: store.Unknown,
			}[c.Table.Check(p.PID, p.Start)]
		},
	})
	return err
}

func (c *call) resolver() identity.Resolver {
	return identity.Resolver{Table: c.Table, Getenv: c.Getenv, Parent: c.Parent, Extra: c.clients}
}

// caller is either a named member or a session.
type caller struct {
	name    string
	session identity.Session
}

// who applies the order from the design: flags, then the environment variable, then the session of
// the nearest client process.
func (c *call) who() (caller, error) {
	r := c.resolver()
	switch {
	case c.as != "":
		return caller{name: c.as}, nil
	case c.client != "":
		return caller{session: r.Explicit(c.client, c.session)}, nil
	}
	if name := c.Getenv(app.Env("AS")); name != "" {
		// The owner may export the variable in a shell profile. AI sessions started from that shell
		// inherit it and must not write as the owner because of that. A sandbox can hide the client,
		// so a leftover session variable is enough to be careful.
		if name != c.config.Owner || r.PlainTerminal() {
			return caller{name: name}, nil
		}
		c.ignored = fmt.Sprintf("%s=%s was ignored, because it names the owner and this may be an AI session. An agent adds --as with its own name. The owner uses a terminal that was not started from an AI session",
			app.Env("AS"), name)
	}
	s, err := r.Session()
	return caller{session: s}, err
}

func key(s identity.Session) store.SessionKey { return store.SessionKey{Client: s.Client, ID: s.ID} }

func process(p proc.Process) store.Process { return store.Process{PID: p.PID, Start: p.Start} }

// member opens the mailbox and returns the member the caller acts as.
func (c *call) member(ctx context.Context) (store.Member, error) {
	if err := c.open(ctx); err != nil {
		return store.Member{}, err
	}
	w, err := c.who()
	if err != nil {
		return store.Member{}, err
	}
	if w.name != "" {
		return c.named(ctx, w.name)
	}
	return c.store.MemberBySession(ctx, key(w.session), process(w.session.Process))
}

// named returns the member a caller names. A client that publishes no session id always names itself,
// so this is where its binding learns that the client was restarted. Any other client that uses the
// name leaves the binding alone.
func (c *call) named(ctx context.Context, name string) (store.Member, error) {
	m, err := c.store.MemberByName(ctx, name)
	if err != nil || m.Client == "" || c.resolver().PublishesID(m.Client) {
		return m, err
	}
	if client, p, ok := c.resolver().Nearest(); ok && client.Name == m.Client {
		err = c.store.Seen(ctx, m, m.Client, process(p))
	}
	return m, err
}

func overview() string {
	var b strings.Builder
	fmt.Fprintf(&b, `%[1]s is a local mailbox for AI sessions on one machine.

Usage: %[1]s COMMAND [flags]

Commands:
`, app.Name)
	for _, cmd := range commands() {
		fmt.Fprintf(&b, "  %-9s %s\n", cmd.name, cmd.summary)
	}
	fmt.Fprintf(&b, `
%[1]s help COMMAND shows the flags of a command. Every command accepts --json.

Who is calling: --as NAME, then %[2]s, then the AI session the command runs in.

Exit codes:
  0  success
  1  unexpected error
  2  wrong arguments or invalid input
  3  the caller is not known or has not joined
  4  no such member, thread or message
  5  the name belongs to another session
  6  a rule of the mailbox forbids it
  7  the database belongs to a newer version of the program
  8  config.json or clients.json is not valid
`, app.Name, app.Env("AS"))
	return b.String()
}

func commandHelp(cmd command, fs *flag.FlagSet) string {
	var b strings.Builder
	fmt.Fprintf(&b, "%s\n\nUsage: %s %s\n", cmd.summary, app.Name, cmd.usage)
	if cmd.details != "" {
		fmt.Fprintf(&b, "\n%s\n", strings.TrimSpace(cmd.details))
	}
	fmt.Fprint(&b, "\nFlags:\n")
	fs.VisitAll(func(f *flag.Flag) {
		value, usage := flag.UnquoteUsage(f)
		fmt.Fprintf(&b, "  %-20s %s\n", strings.TrimSpace("--"+f.Name+" "+value), usage)
	})
	return b.String()
}
