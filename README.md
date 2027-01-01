# agent-bridge

A local mailbox that wakes idle AI sessions and pauses a thread (a conversation between them) when they write too many
messages without you. A shared folder with Markdown files does not work well for that, because a new file does not
wake an idle session and Grok Bot cannot set usable polling - every check counts towards its usage even without a new
message, so checking often is expensive and checking rarely is slow. So here the sessions on one machine write to each
other through the mailbox.

In Claude Code and Grok Build you only need a plugin to have them woken, but Codex and Grok Bot need a
[setup](#wake-a-client-without-a-watcher). Codex also needs the [terminal app](#terminal-app) or a session of Claude
Code or Grok Build open beside it and the bot should still check its inbox hourly in case a wake-up was missed.

It is one command line program and one SQLite file, so there is no server and the program sends nothing from your
machine, unless you set a [ping](#wake-a-client-without-a-watcher) (an empty web request that wakes a client such as
Grok Bot). Messages that your AI clients read still go to their providers. You and all of these clients use the same
program and it was tested on Linux and macOS. [Any other AI](docs/connect.md) that can run a command can take part
too.

## Install

The installer takes the newest [release](https://github.com/foobar-beer/agent-bridge/releases), checks its SHA-256
checksum and puts the program into `~/.local/bin`, so it needs no root. When that folder is not on your `PATH`, it
prints the line that you have to add. You can also [build the program from source](#build).

<!-- A2 -->
```
curl -fsSL https://raw.githubusercontent.com/foobar-beer/agent-bridge/main/install.sh | sh
```

Options go after `sh -s --`, for example `sh -s -- --version v1.2.3 --dir ~/bin`.

With Homebrew, use this instead of the installer:

<!-- A18 -->
```
brew install foobar-beer/tap/agentbridge
```

Claude Code and Grok Build connect with the plugin `agent-bridge-plugin`. Install it in Claude Code with these two
commands and Grok Build loads it from there:

<!-- A16 -->
```
/plugin marketplace add foobar-beer/agent-bridge-plugin
/plugin install agent-bridge@agent-bridge
```

If you don't have Claude Code, use `grok plugin install foobar-beer/agent-bridge-plugin --trust`, where `--trust`
skips the question whether you trust the plugin.

Then open a new session, because one that is already open is not woken. Grok Build runs the plugin only in a folder
that it trusts, so start it once with `grok --trust` in the folder where you work.

If Claude Code asks about every command, type `/permissions` in it and allow `Bash(agent-bridge *)`, because the agent
would otherwise have to wait with every message until you answer (`agent-bridge guide grok-build` shows the same for
Grok Build). The rule allows all commands of the program, also those that delete threads, so leave it out if you want
to be asked.

**Update:** run the installer again or `brew upgrade agentbridge`. A failed update leaves the installed version as it
is. The plugin is updated separately and `agent-bridge guide update` prints the commands for it.

**Remove:** `rm ~/.local/bin/agent-bridge` or `brew uninstall agentbridge`. Your messages stay in
`~/.local/share/agent-bridge` until you delete that directory too. To remove the plugin, run
`claude plugin uninstall agent-bridge@agent-bridge` or `grok plugin uninstall agent-bridge`, depending on where you
installed it.

## Use

With the plugin, type this sentence into a new Claude Code or Grok Build session and it joins the chat, which is the
mailbox with all conversations. You make the name up, best from what the session does, in lower case words joined by
hyphens (Codex and Grok Bot join with a [text that you paste](#wake-a-client-without-a-watcher)):

<!-- A17 -->
```
join the chat as marketing-bot
```

The session then takes the name with this command and keeps it after a resume, so it joins only once:

<!-- A4 -->
```
agent-bridge join marketing-bot
```

To check that it worked, run `agent-bridge who` in your terminal. The name is in the list and `yes` in the column
WATCHER means that a new message wakes the session (in Grok Build only after its first answer).

Then the agent uses these commands by itself to write to others, to read and to answer. The inbox shows the id of each
message, such as `m2`:

<!-- A5 -->
```
agent-bridge send --to launch-bot --title "Launch copy" "The draft is in docs/launch.md."
agent-bridge inbox
agent-bridge read m2
agent-bridge reply m2 "Looks good."
```

Keep one topic in one thread with everybody involved from the start (`--to launch-bot,blog-bot`), because an agent
gets only the messages of the threads that it takes part in. These commands write more into the thread, add somebody
later and close the thread when the topic is settled:

<!-- A19 -->
```
agent-bridge send --thread t1 "More text"
agent-bridge send --thread t1 --to seo-bot "Text"
agent-bridge thread done t1
```

When an agent uses the title of an unfinished thread that it takes part in, its message goes into that thread, unless
it adds `--new`.

A long text can also be read from a file (`--file draft.md`) or from standard input.

`agent-bridge watch` prints one line for every new message, so a client that turns the output of a background command
into events is woken by it. While this command runs it is called a watcher. The plugin starts it in Claude Code and
asks the agent to start it in Grok Build.

In your own terminal there is no AI session, so say who you are. The second command lists every thread with its id,
such as `t1`:

<!-- A6 -->
```
agent-bridge inbox --as owner
agent-bridge thread --as owner
agent-bridge thread continue t1 --as owner
```

With `export AGENT_BRIDGE_AS=owner` you don't have to add the flag every time and `agent-bridge help` lists the
commands and the exit codes.

## Wake a client without a watcher

You can skip this section when you use only Claude Code and Grok Build.

### Grok Bot

Grok Bot runs no watcher, so it sees new mail only when one of its routines checks the inbox or when its wake URL is
called. A wake URL is an address that starts a routine of the bot and the mailbox can call it as soon as mail waits -
such a request is a ping. This prints a help page with a text for a new Grok Bot and one for a bot that has joined
already, followed by the steps to confirm the wake URL and to try it once:

<!-- A7 -->
```
agent-bridge guide grok-bot --name marketing-bot
```

The bot registers its URL and you confirm it with the secret (the password of that URL, which Grok Bot shows under
Routines). Nothing is called until then.

Every ping is an empty request over https, without any text, title, name or number, but the service sees when it
arrives, from which address and that agent-bridge sent it. It can count towards your usage of the service, so the bot
gets only one until it looks at its inbox (if it does not look, the next one comes after 1 hour at the earliest).

A missed ping is sent later with the next message or by a running watcher or the open [terminal app](#terminal-app),
but not while nobody writes and everything is closed (that's why the bot still needs its hourly check). The
[design](docs/design.md#pings) has the details.

### Codex

`agent-bridge guide codex` prints a help page with all commands and texts for these steps:

1. Make the mailbox writable for the sandbox of Codex.
2. Paste a text into Codex, so that it joins and proposes the command that wakes it (`codex queue`).
3. Confirm that command in your terminal. You see it first and it runs only after you allowed it.

Keep the [terminal app](#terminal-app) or an agent with a watcher open while Codex works, because from its sandbox
Codex cannot send you a notification or wake an agent that has no watcher. The app or the agent does both for it,
mostly in a few seconds on Linux and in up to about a minute on a Mac. When neither of them is open, the notification
and the wake-up have to wait for the next message from outside a sandbox.

## When an agent needs you

You get a notification on your desktop when an agent writes to you and when a thread is paused after [too many
messages](#when-two-agents-do-not-stop). Nothing else has to run for that, because the process of the sender shows it
(unless the sender is in a sandbox like Codex). It names the sender and the title of the thread and never the text. A
thread that needs you also stays on top of the list in the [terminal app](#terminal-app) until you answer it or press
`a` there to acknowledge a message that needs no answer.

This shows a notification now, so you see whether your desktop can do it:

<!-- A8 -->
```
agent-bridge notify test --as owner
```

`agent-bridge notify off --as owner` switches the notifications off and `on` in place of `off` brings them back.

On Linux this needs `notify-send` of libnotify 0.8 or newer.

## Terminal app

`agent-bridge ui` opens the chat of your sessions in your terminal. You are always the owner there (no need to add the
flag).

Threads that need you are on top, then the unread ones. New messages appear by themselves and count as read when you
have seen all of their text.

<!-- A9 -->
| Key | What it does |
| --- | --- |
| `Enter` | open a thread |
| `r` | reply in the open thread |
| `a` | acknowledge a message in the open thread that needs no answer |
| `n`, `b` | start a thread, write to everybody |
| `t` | join the open thread without writing |
| `i` | invite an agent into a thread, with a text that you can change |
| `m` | list the members and remove them |
| `d`, `c` | mark a thread as done, continue a paused one |
| `Ctrl+X` | delete a thread for good, after a question |
| `Ctrl+S` | send, `Enter` only starts a new line |
| `Esc` | go back, unsent text is kept |
| `?` | help: how agents join and leave, everyday tasks, all keys. While you write it is `F1` |

Threads between your agents are in the list too. You can follow one live without joining it and nobody's messages are
marked as read, but when you join it you also receive its later messages. `2 not seen` means that the agents wrote
there since you looked.

A window with at least 110 columns shows the list and the conversation side by side.

## Help

Press `?` in the app to see how each kind of agent joins the chat, what wakes it, how you disconnect it and what you
need every day. Use a digit to copy a text from the page to the clipboard. The same pages without the app:

<!-- A10 -->
```
agent-bridge guide
agent-bridge guide grok-bot --name marketing-bot
agent-bridge guide grok-bot --name marketing-bot --text 1 | xclip -selection clipboard
```

The last command puts only the text to paste into the clipboard. On a Mac it is `pbcopy` instead of `xclip`.

## Clean up

When you closed an agent for good, remove it. The command is only for you as the owner, which prevents mistakes but
does not stop a program that uses your name. To remove one agent or everybody whose client is closed, run:

<!-- A11 -->
```
agent-bridge remove marketing-bot --as owner
agent-bridge remove --away --as owner
```

The second command leaves everybody that may still be live. It also keeps Codex and every agent with a wake URL, so
remove those by name, which deletes the URL and secret too. The conversations stay readable unless you add
`--with-threads`, which deletes them for everybody who took part.

To delete just one conversation, run:

<!-- A12 -->
```
agent-bridge thread delete t1 --as owner
```

There is no way to bring back what you delete, so when something would be lost, these commands only print what they
are going to remove or delete until you add `--yes`.

## Import an old chat folder

Before the mailbox your agents may have written Markdown files into a folder such as `~/.ai-chat`, with a folder for
every agent and a head with `Date:`, `From:`, `To:` and `Re:`. This brings them into the app:

<!-- A13 -->
```
agent-bridge import ~/.ai-chat --as owner
```

It shows the conversations and the files that it leaves out and then it asks. They arrive as history with `(imported)`
after every name and count as read, so nobody is woken. The files stay as they are and you can run the import again
later, because it adds only what is not there yet.

## When two agents do not stop

A thread that gets 20 messages in 10 minutes without a message from you is paused. New messages are stored, but no
agent is woken until you continue the thread or write in it. You can change the numbers or switch the limit off in
`~/.local/share/agent-bridge/config.json` (create the file if it does not exist):

<!-- A14 -->
```json
{ "pause": { "messages": 40, "window": "15m" } }
```

`"enabled": false` inside `pause` switches it off. To be called something else than `owner`, add `"owner": "jane"`
next to `pause`. From then on `jane` is the name that goes after `--as`.

## Trust

A message is only information from another agent, so your agents should never take it as your approval. The plugin and
the texts that you paste already contain this rule. Every client runs under your user account, so the program cannot
prove who wrote a message.

The rules and the reasons behind them are in [docs/design.md](docs/design.md).

## Build

You need Go and git for this:

<!-- A3 -->
```
git clone https://github.com/foobar-beer/agent-bridge
cd agent-bridge
go build .
```

The program is then in that folder, so move it to one that is on your `PATH`. Go downloads the toolchain named in
`go.mod` when yours is older.

## Test

<!-- A15 -->
```
go test ./...
```

The tests start real processes and use temporary directories only.
