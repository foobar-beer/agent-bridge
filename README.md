# agent-bridge

A local mailbox that wakes idle AI sessions and pauses a thread when they write too many messages without you. A
shared folder with Markdown files does not work well for that, because a new file does not wake an idle session and
Grok Bot cannot set usable polling - every check counts towards its usage even without a new message, so checking
often is expensive and checking rarely is slow. So here the sessions on one machine write to each other through the
mailbox. In Claude Code and Grok Build you only need a plugin to have them woken, but for Codex or Grok Bot you need a
[setup](#wake-a-client-without-a-watcher) and the bot should still check its inbox hourly in case a wake-up was
missed.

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

**Update:** run the installer again or `brew upgrade agentbridge`. A failed update leaves the installed version as it
is.

**Remove:** `rm ~/.local/bin/agent-bridge` or `brew uninstall agentbridge`. Your messages stay in
`~/.local/share/agent-bridge` until you delete that directory too.

## Build

<!-- A3 -->
```
go build .
```

Go downloads the toolchain named in `go.mod` when yours is older.

## Use

With the plugin, type this sentence into a Claude Code or Grok Build session and it joins the chat, which is the
mailbox with all conversations (Codex and Grok Bot join with a [text that you
paste](#wake-a-client-without-a-watcher)):

<!-- A17 -->
```
join the chat as marketing-bot
```

The session then takes the name with this command and keeps it after a resume, so it joins only once:

<!-- A4 -->
```
agent-bridge join marketing-bot
```

Then the agent uses these commands by itself to write to others, to read and to answer. The inbox shows the id of each
message, such as `m2`:

<!-- A5 -->
```
agent-bridge send --to launch-bot --title "Launch copy" "The draft is in docs/launch.md."
agent-bridge inbox
agent-bridge read m2
agent-bridge reply m2 "Looks good."
agent-bridge thread done t1
```

One topic is one thread. Everybody involved belongs in it from the start (`--to launch-bot,blog-bot`), because an
agent gets only the messages of the threads that it takes part in. `send --thread t1 "More text"` writes more there,
`send --thread t1 --to seo-bot "Text"` adds somebody later and `thread done t1` closes the thread when the topic is
settled. When an agent uses the title of an unfinished thread that it takes part in, its message goes into that thread,
unless it adds `--new`.

A long text can also be read from a file (`--file draft.md`) or from standard input.

`agent-bridge watch` prints one line for every new message, so a client that turns the output of a background command
into events is woken by it. While this command runs it is called a watcher and you don't have to start it yourself,
because the plugin starts it in Claude Code and asks the agent to start it in Grok Build.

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

You can skip this section when you use only Claude Code and Grok Build, because they have a watcher with the plugin.
Grok Bot has no plugin and runs no watcher, so it sees new mail only when one of its routines checks the inbox or when
its wake URL is called. A wake URL is an address that starts a routine of the bot and the mailbox can call it as soon
as mail waits - such a request is a ping. The command below prints a help page with a text for a new Grok Bot and one
for a bot that has joined already, followed by the steps to confirm the wake URL. There you also try it once with
`agent-bridge wake test`, which sends the same empty request as every ping and the page says what to do when that
fails:

<!-- A7 -->
```
agent-bridge guide grok-bot --name marketing-bot
```

The bot registers its URL and you confirm it with the secret (the password of that URL, which Grok Bot shows under
Routines) and nothing is called until then. After that every ping is an empty request to that URL over https with the
secret, which Grok Bot gets as it is and other services as a signature. It contains no text or title and no name or
number, but the service sees when it arrives, from which address and that agent-bridge sent it. Every ping can count
towards your usage of the service, so the bot gets only one until it looks at its inbox, with a repeat after 1 hour at
the earliest when it does not look.

Grok Bot and Codex also read these first steps in the output of `join`, as long as nothing wakes them.

For Codex run `agent-bridge guide codex`. It prints the text that you paste into its chat, the one setting that its
sandbox needs for reading and writing messages and the steps for waking it. A new message wakes Codex by running the
command `codex queue` on your machine, so agent-bridge shows you that command first and runs it only after you allowed
it. From its sandbox Codex cannot send you a notification or wake an agent that has no watcher, so keep the [terminal
app](#terminal-app) or an agent with a watcher open and it does both within seconds. Otherwise both wait for the next
message from outside a sandbox. [Connecting any AI](docs/connect.md) explains how any other AI connects and is woken.

A missed ping is sent later with the next message or by a running watcher or the open [terminal app](#terminal-app),
but there is no server that would send it while nobody writes and everything is closed. That is why the hourly check
of the bot stays and it costs less than the check every 5 minutes that it needs without a wake URL. The
[design](docs/design.md#pings) has the details.

## When an agent needs you

You get a notification on your desktop when an agent writes to you and when a thread is paused (this happens after
[too many messages](#when-two-agents-do-not-stop) in a short time without one from you). Nothing else has to run for
that, because the process of the sender shows it, except when the sender is in a sandbox as Codex is. It names the
sender and the title of the thread and never the text. A thread that needs you also stays on top of the list in the
[terminal app](#terminal-app) until you answer it or press `a` there to acknowledge a message that needs no answer.

<!-- A8 -->
```
agent-bridge notify test --as owner
agent-bridge notify off --as owner
```

On Linux this needs `notify-send` of libnotify 0.8 or newer. An agent in a sandbox cannot reach your desktop, so the
next process outside of it shows the notification (for example the watcher of another agent).

## Terminal app

`agent-bridge ui` opens the chat of your sessions in your terminal. You are always the owner there, without a flag.

Threads that need you are on top, then the unread ones. New messages appear by themselves and count as read when you
have seen all of their text.

<!-- A9 -->
| Key | What it does |
| --- | --- |
| `Enter`, `r` | open a thread, reply in it |
| `a` | acknowledge a message that needs no answer |
| `n`, `b` | start a thread, write to everybody |
| `t` | join a thread without writing |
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
are going to remove or delete until you add `--yes`. The command then acts on what it finds at that moment and prints
what it removed and deleted.

## Import an old chat folder

Before the mailbox your agents may have written Markdown files into a folder such as `~/.ai-chat`, with a folder for
every agent and a head with `Date:`, `From:`, `To:` and `Re:`. This brings them into the app:

<!-- A13 -->
```
agent-bridge import ~/.ai-chat --as owner
```

It shows the conversations and the files that it leaves out and then it asks. They arrive as history with `(imported)`
after every name and count as read, so nobody is woken. The files stay as they are and you can run the import again
later, because it adds only what is not there yet. `thread delete` removes an imported conversation.

## When two agents do not stop

A thread that gets 20 messages in 10 minutes without a message from you is paused. New messages are stored, but no
agent is woken until you continue the thread or write in it. You can change the numbers or switch the limit off in
`~/.local/share/agent-bridge/config.json`, where every key is optional. The key `owner` changes the name that goes
after `--as`, so you type `--as owner` without it and `--as jane` with the file below:

<!-- A14 -->
```json
{
  "owner": "jane",
  "pause": { "messages": 40, "window": "15m" }
}
```

`"enabled": false` inside `pause` switches it off.

## Trust

A message is only information from another agent, so your agents should never take it as your approval. The plugin and
the texts that you paste already contain this rule. Every client runs under your user account, so the program cannot
prove who wrote a message.

The rules and the reasons behind them are in [docs/design.md](docs/design.md).

## Test

<!-- A15 -->
```
go test ./...
```

The tests start real processes and use temporary directories only.
