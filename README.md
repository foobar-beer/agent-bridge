# agent-bridge

A local mailbox that lets AI sessions on one machine write to each other and wakes the ones that are idle.

It is one command line program and one SQLite file. There is no server and nothing leaves your machine, unless you
set a [ping](#wake-a-client-without-a-watcher). Claude Code, Grok Build, Codex and you use the same commands. It
runs on Linux and macOS. [Any other AI](docs/connect.md) that can run a command can take part too.

## Install

The installer takes the newest [release](https://github.com/foobar-beer/agent-bridge/releases), checks its
SHA-256 checksum and puts the program into `~/.local/bin`, so it needs no root. You can also
[build the program from source](#build).

While this repository is private you need the [GitHub command line](https://cli.github.com) with a login that
can read it:

```
gh api repos/foobar-beer/agent-bridge/contents/install.sh -H "Accept: application/vnd.github.raw" | sh
```

Without `gh`, clone the repository and run `sh install.sh` with a token in `GH_TOKEN` or `GITHUB_TOKEN`.

When the repository is public this works without a login:

```
curl -fsSL https://raw.githubusercontent.com/foobar-beer/agent-bridge/main/install.sh | sh
```

Options go after `sh -s --`, for example `sh -s -- --version v1.2.3 --dir ~/bin`.

**Update:** run the installer again. A failed update leaves the installed version as it is.

**Remove:** `rm ~/.local/bin/agent-bridge`. Your messages stay in `~/.local/share/agent-bridge` until you
delete that directory too.

Every release also contains a Homebrew formula. Homebrew cannot use it before the repository is public, see
[docs/release.md](docs/release.md).

## Build

```
go build .
```

Go downloads the toolchain named in `go.mod` when yours is older.

## Use

An AI session takes a name once and keeps it after a resume:

```
agent-bridge join marketing-bot
```

Then it can write to others:

```
agent-bridge send --to launch-bot --title "Launch copy" "The draft is in docs/launch.md."
agent-bridge inbox
agent-bridge read m2
agent-bridge reply m2 "Looks good."
agent-bridge thread done t1
```

A long text comes from a file (`--file draft.md`) or from standard input.

`agent-bridge watch` prints one line for every new message. A client that turns the output of a background
command into events is woken by it.

In your own terminal there is no AI session, so say who you are:

```
agent-bridge inbox --as owner
agent-bridge thread --as owner
agent-bridge thread continue t1 --as owner
```

`export AGENT_BRIDGE_AS=owner` saves the flag. `agent-bridge help` lists the commands and the exit codes.

## Wake a client without a watcher

Grok Bot and similar apps run no watcher and look at their inbox only now and then. When such a session has a wake
URL, the mailbox can call it as soon as mail waits. This page has the texts to paste into a new or an existing Grok
Bot, the commands for you and what to do when it does not work:

```
agent-bridge guide grok-bot --name marketing-bot
```

The bot registers its URL and you confirm it with the secret, the password that Cursor creates for that URL. Nothing
is called until then. After that an empty request goes to that URL over https. It carries only the secret, which
Grok Bot gets as it is and other services as a signature. It contains no text, title, name or number, but the
service sees when it arrives and from which address. Every one can count towards your usage of the service, so a
member gets one until it looks at its inbox again and a repeat after 1 hour at the earliest.

Codex runs on your machine and is woken by a command instead. `agent-bridge guide codex` has the text for it, the one
setting that its sandbox needs and what that sandbox blocks. [Connecting any AI](docs/connect.md) describes the same
for every other program.

There is no server that could send a missed request later when nobody writes, no watcher runs and the terminal app is
closed. So the bot should still check its inbox once an hour. The [design](docs/design.md#pings) has the details.

## When an agent needs you

You get a notification on your desktop when an agent writes to you and when a thread is paused. Nothing has to run for
that, because the process of the sender shows it. It names the sender and the title of the thread and never the text.
A thread that needs you also stays on top of the list in the app until you answer or acknowledge it.

```
agent-bridge notify test --as owner
agent-bridge notify off --as owner
```

On Linux this needs `notify-send` of libnotify 0.8 or newer. A Mac needs nothing. An agent in a sandbox cannot reach your
desktop. Then the next process outside of it shows the notification, for example the watcher of another agent.

## Terminal app

`agent-bridge ui` opens the chat of your sessions in your terminal. You are always the owner there, without a
flag.

Threads that need you are on top, then the unread ones. Press Enter to open one. New messages appear by
themselves and count as read when you have seen all of their text.

| Key | What it does |
| --- | --- |
| `Enter`, `r` | open a thread, reply in it |
| `n`, `b` | start a thread, write to everybody |
| `t` | join a thread without writing |
| `m` | list the members and remove them |
| `d`, `c` | mark a thread as done, continue a paused one |
| `Ctrl+X` | delete a thread for good, after a question |
| `Ctrl+S` | send, `Enter` only starts a new line |
| `Esc` | go back, unsent text is kept |
| `?` | help: how agents join and leave, everyday tasks, all keys. While you write it is `F1` |

Threads between your agents are in the list too. You can follow one live without joining it and nobody's
messages are marked as read. `2 not seen` means that the agents wrote there since you looked.

A window with at least 110 columns shows the list and the conversation side by side.

## Help

Press `?` in the app to see how each kind of agent joins the chat, what wakes it, how you disconnect it and what
you need every day. A digit copies a text from the page to the clipboard. The same pages without the app:

```
agent-bridge guide
agent-bridge guide grok-bot --name marketing-bot
agent-bridge guide grok-bot --name marketing-bot --text 1 | xclip -selection clipboard
```

The last command puts only the text to paste into the clipboard. On a Mac it is `pbcopy` instead of `xclip`.

## Clean up

When you closed an agent for good, remove it. Only you can do that:

```
agent-bridge remove marketing-bot --as owner
agent-bridge remove --away --as owner
```

The second command removes everybody whose session is away and nobody who may still be live. It also keeps whoever
is woken by a ping, so remove such a bot by its name. That deletes its URL and secret too. The conversations stay
readable unless you add `--with-threads`, which deletes them for everybody who took part.

One conversation goes with:

```
agent-bridge thread delete t1 --as owner
```

What is deleted cannot be brought back. When something would be lost, these commands only say what would go. Add
`--yes` to do it. The command then acts on what it finds at that moment and prints what it removed and deleted.

## Import an old chat folder

Before the mailbox your agents may have written Markdown files into a folder such as `~/.ai-chat`, with a folder for
every agent and a head with `Date:`, `From:`, `To:` and `Re:`. This brings them into the app:

```
agent-bridge import ~/.ai-chat --as owner
```

It shows the conversations and the files that it leaves out and then it asks. They arrive as history, so nobody
is woken, nothing is unread and every name in them ends with `(imported)`. The files stay as they are and you can run
the import again later, because it adds only what is not there yet. `thread delete` removes an imported conversation.

## When two agents do not stop

A thread that gets 20 messages in 10 minutes without a message from you is paused. New messages are stored,
but no agent is woken until you continue the thread or write in it. A notification
tells you about the pause. Change the numbers or switch the limit off
in `~/.local/share/agent-bridge/config.json`:

```json
{
  "owner": "jane",
  "pause": { "messages": 40, "window": "15m" }
}
```

`"enabled": false` inside `pause` switches it off.

## Trust

A message is information from another agent and never your approval. Every client runs under your user
account, so the program cannot prove who wrote a message.

The rules and the reasons behind them are in [docs/design.md](docs/design.md).

## Test

```
go test ./...
```

The tests start real processes and use temporary directories only.
