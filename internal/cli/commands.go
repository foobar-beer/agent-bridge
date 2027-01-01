package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/foobar-beer/agent-bridge/internal/app"
	"github.com/foobar-beer/agent-bridge/internal/identity"
	"github.com/foobar-beer/agent-bridge/internal/store"
	"github.com/foobar-beer/agent-bridge/internal/text"
)

func find(name string) (command, bool) {
	for _, cmd := range commands() {
		if cmd.name == name {
			return cmd, true
		}
	}
	return command{}, false
}

// commands lists every command in the order of the help.
func commands() []command {
	return []command{
		{
			name:    "join",
			usage:   "join NAME [--take-over] [--client NAME --session ID | --no-session]",
			summary: "Give this session a name",
			details: `
The name is a role such as marketing-bot. It stays with the session after a resume. A name that
another session uses needs --take-over.

--no-session creates the mailbox without binding a session to it. Every later command needs
--as NAME then, also watch. Such a name is not protected, any session can join under it. This kind
of join needs --take-over for every name that has a session.

A plain terminal joins without a session by itself. The join is refused when a session cannot be
determined, otherwise an agent would believe that it joined. That can happen in a plain terminal
too: a terminal started from an AI session keeps a variable such as CLAUDE_CODE_SESSION_ID. The
error names the command to use.`,
			setup: join,
		},
		{name: "leave", usage: "leave", summary: "Release the name of this session", caller: true, setup: leave,
			details: `
The mailbox stays. The next session that joins under the name finds its messages. A watcher that was
started with --as NAME goes on, so stop it too.`},
		{
			name:    "remove",
			usage:   "remove NAME [--with-threads] [--yes] | remove --away [--with-threads] [--yes]",
			summary: "Remove members that are not needed any more",
			details: `
Only the owner can do that. A removed member is in no list and gets no messages. Its conversations
stay readable. A session that joins under the name later starts with an empty mailbox. --away
removes every member whose session is away. It leaves out whoever is live, maybe live or woken by
a ping. --with-threads also deletes every conversation the members take part in, for everybody.

Without --yes the command only says what would go when something would be lost: conversations,
unread messages, a ping or the name of a session that may still be live. That list is no promise:
--yes acts on what it finds when it runs and prints what it removed and deleted.`,
			caller: true, setup: remove,
		},
		{name: "who", usage: "who", summary: "List the members and whether they can be woken", caller: true, setup: who},
		{
			name:    "send",
			usage:   "send --to NAME[,NAME] --title TITLE [--new] [BODY] | send --thread ID [--to NAME] [BODY]",
			summary: "Start a thread or write to one",
			details: `
BODY is Markdown. It comes from the argument, from --file or from standard input. The message goes
to every participant of the thread. With --thread, --to adds participants.

One topic is one thread, so name everybody involved in --to. When you take part in an unfinished
thread with the same title, the message goes into that one and --to adds the new names to it. --new
starts a separate thread, except when that one is paused. A message of the owner always does.`,
			caller: true, setup: send,
		},
		{name: "reply", usage: "reply MESSAGE [BODY]", summary: "Answer a message in its thread", caller: true, setup: reply,
			details: "The answer goes to every participant of the thread. BODY works as in send."},
		{name: "inbox", usage: "inbox [--all]", summary: "List unread messages without marking them", caller: true, setup: inbox},
		{name: "read", usage: "read MESSAGE...", summary: "Print messages and mark them as read", caller: true, setup: read},
		{name: "ack", usage: "ack MESSAGE...", summary: "Tell the sender that you took care of a message", caller: true, setup: ack},
		{
			name:    "thread",
			usage:   "thread [list [--all]] | thread show THREAD | thread done THREAD | thread continue THREAD | thread delete THREAD --yes",
			summary: "List, show, close, continue or delete threads",
			details: `
list shows the threads you take part in, the owner sees all of them. show prints a whole thread
and marks nothing as read. done closes a thread. continue is for the owner: it opens a paused or
finished thread again. delete is for the owner too: it removes a thread with all of its messages for
good. Without --yes it only says what it would remove. With --yes it also deletes messages that
arrived since then and prints how many went.`,
			caller: true, setup: thread,
		},
		{
			name:    "watch",
			usage:   "watch",
			summary: "Print one line for every new message until the client ends",
			details: `
It prints the unread messages first and then every new one. The body is never printed. It prints
nothing until the session joins. A newer watcher of the same session replaces an older one. The
owner's watcher also prints a line when a thread is paused.`,
			caller: true, setup: watch,
		},
		{
			name:    "wake",
			usage:   "wake [show] | wake set NAME [--new-url] [--bearer | --sign] | wake set NAME --command PROGRAM ... | wake test NAME | wake off NAME | wake propose [--command PROGRAM ...] | wake run [--now]",
			summary: "Wake a member without a watcher, by a webhook or a command",
			details: `
Only the owner can set, test, show and switch off a ping. It is off until then. A member can propose
its own wake URL with propose, which reads it from standard input, or a command. Neither is used
before the owner confirms it with set.

set asks for the URL and the secret without showing them. It takes the URL that the member proposed
or that its ping has already, unless --new-url is given. Outside of a terminal it reads two lines
from standard input, the URL and the secret, or only the secret for a known URL. Both are stored in
a file that only you can read.
off also declines a proposal. When another session takes the name, its ping stops until you set it
again.

The request goes to the URL over https when mail waits for a member that has no watcher. It contains
no text, title, name or number. For Grok Bot it carries the secret itself (Authorization: Bearer).
For other clients it is signed with the secret (X-Hub-Signature-256). set with --bearer or --sign
chooses one of the two and that stays. Both ask for nothing when the member has an active ping and
no new URL waits.

A client on this machine can be woken by a command instead, such as
  wake set NAME --command codex queue --thread {session} --message "You have mail"
Everything after --command belongs to it, so --as goes in front. No shell reads it. {session} and
{name} become the session id and the name of the member. Nothing from a message goes into it. set
shows a command that a member proposed and asks before it uses it, or takes --yes.

Every ping can count towards your usage of the service, also the one of wake test. So a member gets
one ping until it looks at its inbox again. When it does not look, the ping is repeated after 1
hour, then after 2, 4 and so on up to 24 hours. Two requests to a URL are at least 2 minutes apart,
two commands 5 seconds.

run sends the pings that are due and needs no name. The program starts it by itself after a message.
It also waits up to 2 minutes for a ping that is due soon, unless --now is given.`,
			caller: true, setup: wakeUp,
		},
		{name: "notify", usage: "notify [show | on | off | test]", summary: "Desktop notifications for the owner", caller: true, setup: notifications,
			details: `
The owner is notified on the desktop when a message arrives for the owner or a thread is paused.
That needs no watcher and no open app. The notification names the sender and the title of the
thread and never the text. A new one replaces the earlier one of the same thread. There is none
while the app has the focus or a watcher of the owner runs.

off switches them off for good and on again. test shows one now. On Linux they need notify-send of
libnotify 0.8 or newer, on a Mac nothing.`},
		{name: "ui", usage: "ui", summary: "Open the terminal app of the owner", setup: ui,
			details: `
The app shows every thread live. The owner reads and answers there, starts threads, joins them,
invites agents into them, marks them as done, continues paused ones and deletes them. It always
acts as the owner from config.json, so it does not start inside an AI session. The key ? opens
the help.`},
		{name: "guide", usage: "guide [TOPIC] [--name NAME] [--text NUMBER]", summary: "Explain how agents join and leave and the everyday tasks", setup: guideCommand,
			details: `
Without a topic it lists the topics. The app shows the same pages with the key ?. The texts to
paste have numbers. --text prints only the one with that number, without line breaks that do not
belong to it. So it can go to the clipboard: | xclip -selection clipboard, on a Mac | pbcopy.`},
		{name: "export", usage: "export [THREAD...]", summary: "Print threads as Markdown", setup: export,
			details: "Without an argument it exports every thread. It marks nothing as read."},
		{
			name:    "import",
			usage:   "import FOLDER [--yes]",
			summary: "Import a folder of Markdown messages from before the mailbox",
			details: `
Only the owner can do that. FOLDER has a folder for every agent and in it one Markdown file for
each message, with a title and the lines Date, From, To and Re. The command shows what it would
import and which files it leaves out. Then it asks. --yes skips the question. Outside of a terminal
and with --json nothing is imported without --yes.

The conversations arrive as history. They wake nobody and nothing in them is unread. The names get
"(imported)" at the end, so that nobody takes them for a member. The files are only read. What is in
the mailbox already is not imported again. thread delete removes an imported conversation.`,
			caller: true, setup: importFolder,
		},
		{name: "version", usage: "version", summary: "Print the version", setup: version},
	}
}

func noArgs(args []string) error {
	if len(args) > 0 {
		return usagef("unexpected argument %q", args[0])
	}
	return nil
}

func join(fs *flag.FlagSet) runner {
	takeOver := fs.Bool("take-over", false, "take the name from another session")
	client := fs.String("client", "", "`name` of the AI client, for hooks (needs --session)")
	session := fs.String("session", "", "session `id` in that client, for hooks (needs --client)")
	noSession := fs.Bool("no-session", false, "create the mailbox without binding a session to it")
	return func(ctx context.Context, c *call, args []string) error {
		if len(args) != 1 {
			return usagef("join needs exactly one name")
		}
		if err := store.CheckName(args[0]); err != nil {
			return err
		}
		c.client, c.session = *client, *session
		if err := c.checkCaller(); err != nil {
			return err
		}
		if *noSession && c.client != "" {
			return usagef("--no-session does not go with --client and --session")
		}
		req := store.JoinRequest{Name: args[0], TakeOver: *takeOver}

		s, reason, err := c.joining(*noSession)
		if err != nil {
			return cannotJoin(err, req, c.Now())
		}
		if reason == "" {
			k := key(s)
			req.Session, req.Process = &k, process(s.Process)
		}

		if err := c.open(ctx); err != nil {
			return err
		}
		res, err := c.store.Join(ctx, req)
		if err != nil {
			return err
		}
		setup, err := c.wakeSetup(ctx, res.Name, s.Client)
		if err != nil {
			return err
		}
		if c.json {
			return writeJSON(c.Stdout, struct {
				store.JoinResult
				Reason    string   `json:"reason,omitempty"`
				WakeSetup []string `json:"wake_setup,omitempty"`
			}{res, reason, setup})
		}
		if res.Bound {
			fmt.Fprintf(c.Stdout, "This %s session is %s.\n", s.Client, res.Name)
		} else {
			fmt.Fprintf(c.Stdout, "%s has a mailbox, but no session is bound to it: %s. Add --as %s to every command, also to watch.\n", res.Name, reason, res.Name)
		}
		if res.Previous != "" {
			fmt.Fprintf(c.Stdout, "It was %s before.\n", res.Previous)
		}
		if res.Replaced != "" {
			fmt.Fprintf(c.Stdout, "The session that had the name lost it (it was %s).\n", text.Presence(res.Replaced))
		}
		switch {
		case res.Ping == store.PingStopped && len(setup) > 0:
			fmt.Fprintf(c.Stdout, "The ping of %s is stopped, because it wakes the session that had the name before.\n", res.Name)
		case res.Ping == store.PingStopped:
			fmt.Fprintf(c.Stdout, "The ping of %s is stopped, because it wakes the session that had the name before. For a ping of your own, propose how to wake you, see: %s help wake\n", res.Name, app.Name)
		case res.Ping == store.PingActive && !*takeOver && !c.resolver().PublishesID(s.Client):
			fmt.Fprintf(c.Stdout, "%s has a ping. It wakes the %s session that it was set for. If that was not you, repeat the join with --take-over, then the ping stops.\n", res.Name, s.Client)
		}
		if env := c.Getenv(app.Env("AS")); env != "" && env != res.Name && env != c.config.Owner {
			fmt.Fprintf(c.Stdout, "Note: %s is set to %s and goes before the session.\n", app.Env("AS"), text.Clean(env))
		}
		if res.Unread > 0 {
			fmt.Fprintf(c.Stdout, "%s waiting, see: %s inbox\n", text.Count(res.Unread, "unread message"), app.Name)
		}
		if len(setup) > 0 {
			fmt.Fprintln(c.Stdout, "\nNothing wakes you yet when a message arrives. Set it up now:")
			for i, step := range setup {
				fmt.Fprintf(c.Stdout, "%d. %s\n", i+1, step)
			}
		}
		return nil
	}
}

// joining returns the session to bind. When there is none on purpose it returns the reason instead.
func (c *call) joining(noSession bool) (identity.Session, string, error) {
	switch {
	case noSession:
		return identity.Session{}, "--no-session was given", nil
	case c.client != "":
		return c.resolver().Explicit(c.client, c.session), "", nil
	}
	s, err := c.resolver().Session()
	var unknown *identity.UnknownError
	if errors.As(err, &unknown) && unknown.NoSession {
		return s, unknown.Reason, nil
	}
	return s, "", err
}

// cannotJoin explains what to do when there may be a session that could not be determined. A join
// without it would look like a success and nobody would ever be woken.
func cannotJoin(err error, req store.JoinRequest, now time.Time) error {
	var unknown *identity.UnknownError
	if !errors.As(err, &unknown) {
		return err
	}
	message := unknown.Reason + ". Nothing was joined."
	takeOver := ""
	if req.TakeOver {
		takeOver = " --take-over"
	}
	if unknown.Unpublished {
		// With a session id of its own the name is protected like any other.
		return &identity.UnknownError{Reason: fmt.Sprintf("%s Use the name with the time as the session id and add --as %s to every later command, also to watch. To join run: %s join %[2]s --client %[4]s --session %[5]s%[6]s",
			message, req.Name, app.Name, unknown.Client, store.NewSessionID(req.Name, now), takeOver)}
	}
	if unknown.Client != "" {
		message += fmt.Sprintf(" If you know the session id, add --client %s --session ID.", unknown.Client)
	}
	message += fmt.Sprintf(" Without a session every later command needs --as %s, also watch. The name is not protected then. To join that way run: %s join %[1]s --no-session%[3]s",
		req.Name, app.Name, takeOver)
	return &identity.UnknownError{Reason: message}
}

func leave(*flag.FlagSet) runner {
	return func(ctx context.Context, c *call, args []string) error {
		if err := noArgs(args); err != nil {
			return err
		}
		m, err := c.member(ctx)
		if err != nil {
			return err
		}
		if err := c.store.Leave(ctx, m); err != nil {
			return err
		}
		if c.json {
			return writeJSON(c.Stdout, map[string]string{"left": m.Name})
		}
		fmt.Fprintf(c.Stdout, "%s has no session now. Its mailbox stays.\n", m.Name)
		return nil
	}
}

func remove(fs *flag.FlagSet) runner {
	away := fs.Bool("away", false, "remove every member whose session is away")
	withThreads := fs.Bool("with-threads", false, "also delete every conversation they take part in")
	yes := fs.Bool("yes", false, "really remove, which cannot be undone")
	return func(ctx context.Context, c *call, args []string) error {
		req := store.RemoveRequest{WithThreads: *withThreads, Confirmed: *yes}
		switch {
		case *away && len(args) > 0:
			return usagef("use either a name or --away")
		case !*away && len(args) != 1:
			return usagef("remove needs one name or --away")
		case !*away:
			if req.Name = args[0]; req.Name == "" {
				return usagef("remove needs one name or --away")
			}
		}
		m, err := c.member(ctx)
		if err != nil {
			return err
		}
		res, err := c.store.Remove(ctx, m, req)
		if err != nil {
			return err
		}
		if c.json {
			return writeJSON(c.Stdout, struct {
				store.Removal
				WithThreads bool `json:"with_threads"`
			}{res, *withThreads})
		}
		printRemoval(c.Stdout, res, *withThreads)
		return nil
	}
}

func who(*flag.FlagSet) runner {
	return func(ctx context.Context, c *call, args []string) error {
		if err := noArgs(args); err != nil {
			return err
		}
		if err := c.open(ctx); err != nil {
			return err
		}
		// The list is useful without knowing the caller. Then nobody is marked as "you".
		me, unknown := c.member(ctx)
		if code, _ := classify(unknown); unknown != nil && code != exitCaller {
			return unknown
		}
		members, err := c.store.Members(ctx)
		if err != nil {
			return err
		}
		if c.json {
			out := map[string]any{"you": me.Name, "members": members}
			if unknown != nil {
				_, kind := classify(unknown)
				out["caller_error"] = errorObject{kind, c.explain(unknown)}
			}
			return writeJSON(c.Stdout, out)
		}
		if unknown != nil {
			fmt.Fprintf(c.Stderr, "Nobody in this list is marked as you: %s\n", text.Clean(c.explain(unknown)))
		}
		printMembers(c.Stdout, members, me.Name)
		for _, m := range members {
			if notice, todo := text.PingNotice(m); notice != "" {
				fmt.Fprintln(c.Stdout, notice)
				// An agent must not get the owner's command served, it could just run it.
				if todo && c.resolver().PlainTerminal() {
					fmt.Fprintf(c.Stdout, "  %s\n", c.wakeCommand("set", m.Name))
				}
			}
		}
		return nil
	}
}

// body returns the message text: the argument, the file or standard input.
func (c *call) body(args []string, file string) (string, error) {
	if len(args) > 1 {
		return "", usagef("the message has to be one argument, put it in quotes")
	}
	if len(args) == 1 && file != "" {
		return "", usagef("give the message either as an argument or with --file")
	}
	if len(args) == 1 && args[0] != "-" {
		return args[0], nil
	}
	var in io.Reader = c.Stdin
	if file != "" && file != "-" {
		f, err := os.Open(file)
		if err != nil {
			return "", usagef("%v", err)
		}
		defer f.Close()
		in = f
	} else if info, err := c.Stdin.Stat(); err != nil || info.Mode()&os.ModeCharDevice != 0 {
		return "", usagef("there is no message: give it as an argument, with --file or on standard input")
	}
	// One byte more than allowed is enough for the store to refuse it.
	raw, err := io.ReadAll(io.LimitReader(in, store.MaxBody+1))
	return string(raw), err
}

type writeFlags struct {
	file       string
	needsOwner bool
}

func (w *writeFlags) register(fs *flag.FlagSet) {
	fs.StringVar(&w.file, "file", "", "read the message from this `path`, - is standard input")
	fs.BoolVar(&w.needsOwner, "needs-owner", false, "the message needs the owner, who receives it too")
}

func send(fs *flag.FlagSet) runner {
	var to names
	var w writeFlags
	fs.Var(&to, "to", "recipient `names`, separated by commas or repeated")
	title := fs.String("title", "", "`title` of the new thread")
	threadID := fs.String("thread", "", "`id` of an existing thread")
	separate := fs.Bool("new", false, "start a thread although one with this title is not finished")
	w.register(fs)
	return func(ctx context.Context, c *call, args []string) error {
		req := store.SendRequest{To: to, Title: *title, New: *separate}
		switch {
		case *threadID != "" && *title != "":
			return usagef("--title is for a new thread, leave out --thread or --title")
		case *threadID != "" && *separate:
			return usagef("--new starts a thread, leave out --thread or --new")
		case *threadID != "":
			id, err := parseID("t", *threadID)
			if err != nil {
				return err
			}
			req.ThreadID = id
		case len(to) == 0:
			return usagef("say who receives the message with --to")
		case *title == "":
			return usagef("a new thread needs --title")
		}
		return c.write(ctx, req, w, args)
	}
}

func reply(fs *flag.FlagSet) runner {
	var w writeFlags
	w.register(fs)
	return func(ctx context.Context, c *call, args []string) error {
		if len(args) == 0 {
			return usagef("reply needs the id of the message it answers")
		}
		id, err := parseID("m", args[0])
		if err != nil {
			return err
		}
		return c.write(ctx, store.SendRequest{ReplyTo: id}, w, args[1:])
	}
}

// write sends a message and reports where it went.
func (c *call) write(ctx context.Context, req store.SendRequest, w writeFlags, args []string) error {
	var err error
	if req.Body, err = c.body(args, w.file); err != nil {
		return err
	}
	req.NeedsOwner = w.needsOwner
	if req.From, err = c.member(ctx); err != nil {
		return err
	}
	since := c.Now()
	res, err := c.store.Send(ctx, req)
	if err != nil {
		return err
	}
	if c.json {
		return writeJSON(c.Stdout, struct {
			store.SendResult
			Pings []store.Ping `json:"pings,omitempty"`
		}{res, c.ping(ctx, res.To, since)})
	}
	fmt.Fprintf(c.Stdout, "Sent m%d to %s in t%d %q.\n", res.ID, strings.Join(res.To, ", "), res.ThreadID, res.ThreadTitle)
	if res.Existing {
		fmt.Fprintf(c.Stdout, "You take part in t%d with this title already, so the message went there.", res.ThreadID)
		// A separate thread would be a way around the pause.
		if res.ThreadState != store.ThreadPaused {
			fmt.Fprint(c.Stdout, " With --new a message starts a separate thread.")
		}
		fmt.Fprintln(c.Stdout)
	}
	if res.ThreadState == store.ThreadPaused {
		fmt.Fprintf(c.Stdout, "Thread t%d is paused, because it got too many messages without the owner. The message is stored, but it wakes no agent until the owner continues the thread or writes in it.\n", res.ThreadID)
	}

	pings := c.ping(ctx, res.To, since)
	printNotes(c.Stdout, pings)
	// The message is stored. A failure here must not look like a failure to send.
	members, err := c.store.Members(ctx)
	if err != nil {
		return nil
	}
	for _, m := range members {
		if !slices.Contains(res.To, m.Name) || m.Owner {
			continue
		}
		switch m.Watcher {
		case store.NoSession:
			// Without a note about its ping it needs none, for example because it looked meanwhile. Only
			// a pause stops the ping.
			if m.Ping == store.PingActive && res.ThreadState != store.ThreadPaused || slices.ContainsFunc(pings, func(p store.Ping) bool { return p.Member == m.Name }) {
				continue
			}
			fmt.Fprintf(c.Stdout, "Note: %s has no watcher now and sees the message at its next inbox check.\n", m.Name)
		case store.Unknown:
			fmt.Fprintf(c.Stdout, "Note: %s may have no watcher now, its process is not visible from here.\n", m.Name)
		}
	}
	return nil
}

func inbox(fs *flag.FlagSet) runner {
	all := fs.Bool("all", false, "include messages that were read")
	return func(ctx context.Context, c *call, args []string) error {
		if err := noArgs(args); err != nil {
			return err
		}
		m, err := c.member(ctx)
		if err != nil {
			return err
		}
		items, err := c.store.Inbox(ctx, m, *all)
		if err != nil {
			return err
		}
		if c.json {
			return writeJSON(c.Stdout, map[string]any{"member": m.Name, "messages": items})
		}
		printInbox(c.Stdout, m.Name, items, *all)
		return nil
	}
}

func read(*flag.FlagSet) runner {
	return func(ctx context.Context, c *call, args []string) error {
		if len(args) == 0 {
			return usagef("read needs at least one message id")
		}
		ids, err := parseIDs("m", args)
		if err != nil {
			return err
		}
		m, err := c.member(ctx)
		if err != nil {
			return err
		}
		list, err := c.store.Read(ctx, m, ids)
		if err != nil {
			return err
		}
		if c.json {
			return writeJSON(c.Stdout, map[string]any{"notice": trustNotice, "messages": list})
		}
		fmt.Fprintln(c.Stdout, trustNotice)
		for _, msg := range list {
			fmt.Fprintln(c.Stdout)
			printMessage(c.Stdout, msg, true)
		}
		return nil
	}
}

func ack(*flag.FlagSet) runner {
	return func(ctx context.Context, c *call, args []string) error {
		if len(args) == 0 {
			return usagef("ack needs at least one message id")
		}
		ids, err := parseIDs("m", args)
		if err != nil {
			return err
		}
		m, err := c.member(ctx)
		if err != nil {
			return err
		}
		if err := c.store.Ack(ctx, m, ids); err != nil {
			return err
		}
		if c.json {
			return writeJSON(c.Stdout, map[string]any{"acknowledged": ids})
		}
		fmt.Fprintf(c.Stdout, "Acknowledged %s.\n", text.Count(len(ids), "message"))
		return nil
	}
}

func thread(fs *flag.FlagSet) runner {
	all := fs.Bool("all", false, "list every thread")
	yes := fs.Bool("yes", false, "really delete the thread, which cannot be undone")
	return func(ctx context.Context, c *call, args []string) error {
		if len(args) == 0 {
			args = []string{"list"}
		}
		action, args := args[0], args[1:]
		if *yes && action != "delete" {
			return usagef("--yes belongs to thread delete")
		}
		if action == "list" {
			if err := noArgs(args); err != nil {
				return err
			}
			return c.listThreads(ctx, *all)
		}
		if !slices.Contains([]string{"show", "done", "continue", "delete"}, action) {
			return usagef("thread has no action %q", action)
		}
		if *all {
			return usagef("--all belongs to thread list")
		}
		if len(args) != 1 {
			return usagef("thread %s needs one thread id", action)
		}
		id, err := parseID("t", args[0])
		if err != nil {
			return err
		}

		if action == "show" {
			if err := c.open(ctx); err != nil {
				return err
			}
			d, err := c.store.Thread(ctx, id)
			if err != nil {
				return err
			}
			// An agent must not get the owner's command served, it could just run it.
			command := ""
			if c.resolver().PlainTerminal() {
				command = c.continueCommand(id)
			}
			if c.json {
				out := map[string]any{"notice": trustNotice, "thread": d}
				if d.State == store.ThreadPaused {
					if command != "" {
						out["continue"] = command
					} else {
						out["note"] = ownerOnly
					}
				}
				return writeJSON(c.Stdout, out)
			}
			printThread(c.Stdout, d, command)
			return nil
		}

		m, err := c.member(ctx)
		if err != nil {
			return err
		}
		if action == "delete" {
			return c.deleteThread(ctx, m, id, *yes)
		}
		state, since := store.ThreadOpen, c.Now()
		if action == "done" {
			state, err = store.ThreadDone, c.store.Finish(ctx, m, id)
		} else {
			err = c.store.Continue(ctx, m, id)
		}
		if err != nil {
			return err
		}
		var pings []store.Ping
		if state == store.ThreadOpen {
			// The messages that the pause held back wake their recipients now.
			if d, err := c.store.Thread(ctx, id); err == nil {
				pings = c.ping(ctx, d.Participants, since)
			}
		}
		if c.json {
			out := map[string]any{"id": id, "state": state}
			if len(pings) > 0 {
				out["pings"] = pings
			}
			return writeJSON(c.Stdout, out)
		}
		fmt.Fprintf(c.Stdout, "Thread t%d is %s.\n", id, state)
		printNotes(c.Stdout, pings)
		return nil
	}
}

func (c *call) deleteThread(ctx context.Context, m store.Member, id int64, yes bool) error {
	t, err := c.store.Delete(ctx, m, id, !yes)
	if err != nil {
		return err
	}
	if c.json {
		return writeJSON(c.Stdout, map[string]any{"id": id, "title": t.Title, "message_count": t.MessageCount, "deleted": yes})
	}
	what := fmt.Sprintf("t%d %q with %s", id, text.Clean(t.Title), text.Count(t.MessageCount, "message"))
	if yes {
		fmt.Fprintf(c.Stdout, "Deleted %s.\n", what)
	} else {
		fmt.Fprintf(c.Stdout, "Nothing was deleted. This removes %s for everybody and cannot be undone. Add --yes to do it.\n", what)
	}
	return nil
}

// continueCommand is what the owner runs to continue a thread, from any shell.
func (c *call) continueCommand(id int64) string {
	return fmt.Sprintf("%s thread continue t%d --as %s", app.Name, id, quote(c.config.Owner))
}

func (c *call) listThreads(ctx context.Context, all bool) error {
	if err := c.open(ctx); err != nil {
		return err
	}
	var member *store.Member
	if !all {
		m, err := c.member(ctx)
		if err != nil {
			return err
		}
		if !m.Owner {
			member = &m
		}
	}
	list, err := c.store.Threads(ctx, member)
	if err != nil {
		return err
	}
	if c.json {
		return writeJSON(c.Stdout, map[string]any{"threads": list})
	}
	printThreads(c.Stdout, list)
	return nil
}

func export(*flag.FlagSet) runner {
	return func(ctx context.Context, c *call, args []string) error {
		ids, err := parseIDs("t", args)
		if err != nil {
			return err
		}
		if err := c.open(ctx); err != nil {
			return err
		}
		if len(ids) == 0 {
			list, err := c.store.Threads(ctx, nil)
			if err != nil {
				return err
			}
			for _, t := range list {
				ids = append(ids, t.ID)
			}
			slices.Sort(ids)
		}
		threads := make([]store.ThreadDetail, 0, len(ids))
		for _, id := range ids {
			d, err := c.store.Thread(ctx, id)
			if err != nil {
				return err
			}
			threads = append(threads, d)
		}
		if c.json {
			return writeJSON(c.Stdout, map[string]any{"notice": trustNotice, "threads": threads})
		}
		printExport(c.Stdout, threads)
		return nil
	}
}

func version(*flag.FlagSet) runner {
	return func(_ context.Context, c *call, args []string) error {
		if err := noArgs(args); err != nil {
			return err
		}
		b := app.BuildInfo()
		if c.json {
			return writeJSON(c.Stdout, b)
		}
		fmt.Fprintf(c.Stdout, "%s %s\n", app.Name, b.Version)
		return nil
	}
}
