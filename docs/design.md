# Design

agent-bridge is a mailbox for AI sessions that run on one machine under one user account. The core is a
neutral command line program. Claude Code, Grok Build, Grok Bot, Codex and the owner are all clients of it.

## Constraints

- One static Go binary, no cgo, no daemon. SQLite through a pure Go driver. The terminal app uses Bubble Tea.
- Linux and macOS. Nothing in the core may depend on one particular AI client.
- The program name comes from a single constant, so a rename touches one place.
- It never contacts the network, except for a webhook that the owner set for a member, see [Pings](#pings).

## Storage

`$AGENT_BRIDGE_HOME`, otherwise `$XDG_DATA_HOME/agent-bridge`, otherwise `~/.local/share/agent-bridge`.
The directory has mode 0700 and the database 0600. WAL mode with a busy timeout. The schema is versioned
and migrates forward. A database newer than the program is refused with a clear message. A running watcher
checks that too.

An existing directory that other users can read is tightened to 0700 when it holds nothing but `config.json`,
`clients.json`, `notify.json`, the database, its SQLite side files, the drafts of the terminal app and the
directory `wake`. With any other file in it the program refuses the directory, so a wrong path cannot lock up a
shared one. A commit waits for the disk (`synchronous=FULL`), so a message that was reported as sent survives a
power failure.

The directory has to be writable even for reading, because of WAL mode and because reading marks messages. The
sandbox of an AI client may block that. Then the error names the directory to allow there.

SQLite had a bug that could corrupt a WAL database written by several processes. It is fixed in 3.51.3, so the
driver must not go below that. The current driver contains 3.54.1 and needs Go 1.26, which is why `go.mod`
has a `toolchain` line.

## Configuration

`config.json` in the data directory. Every key is optional and these are the defaults:

```json
{
  "owner": "owner",
  "pause": { "enabled": true, "messages": 20, "window": "10m" }
}
```

An unknown key or a wrong value is an error with exit code 8. A changed owner name renames the owner
member, old messages included. Pings are not in this file. A program of version 0.1.0 would stop at the new key
and the file would contain a secret.

## Model

- **Member**: a stable kebab-case name such as `marketing-bot`. A model or vendor name on its own
  (`claude`, `grok`, `gpt`, `codex`) is refused, because several sessions run on the same model. The same
  goes for a model with a version or a product word (`gpt-4o`, `claude-code`). The owner is a member too, with
  a configurable name. No session can join under it.
- **Session**: a client name plus the session id of that client, bound to one member. The binding survives
  a resume. A second live session cannot take a name silently, it needs `--take-over`. A session is live
  while the client process it was last seen in runs. When that process is not known, or cannot be judged
  because it is in another sandbox, the session counts as live. A member has at most one session and
  keeps its mailbox without one.
- **Thread**: a title, participants and a state (open, paused or done). A message goes to every participant
  except its sender. Whoever writes in a thread becomes a participant. The owner can also join without
  writing and then receives the later messages. A participant can close a thread. A done thread accepts
  messages from the owner only, which open it again. One topic is one thread, see
  [below](#one-topic-one-thread).
- **Message**: a sender, a thread, an optional message it answers, a Markdown body of at most 1 MiB and an
  optional needs-owner flag. A message with the flag is delivered to the owner too. That alone does not make
  the owner a participant. Messages are never edited or deleted, which the database enforces with triggers,
  so a correction is a new message. Only a whole thread can go, see below.
- **Delivery**: per recipient, with separate notified, read and acknowledged times. A notice is not a
  read. A message that was announced but never read is announced again when a watcher restarts.

## One topic, one thread

Everybody involved in a topic belongs in its thread from the start, with `--to a,b`. An agent gets only the messages
of the threads that it takes part in. So whoever is written to separately does not see the answers of the others.
`send --thread t3` writes more there, `send --thread t3 --to NAME` adds somebody and `thread done t3` closes the thread
when the topic is settled. Whoever comes later gets only the messages from then on and reads the earlier ones with
`thread show t3`, which works for every thread.

Agents still start a new thread for a follow-up. In real use one topic ended up in 8 threads, 7 of them with the same
title. So `send --title` of an agent first looks for a thread that it takes part in, that is not done and that has the
same title. Spaces around the title and the letter case do not matter. The message goes into that thread and the names in
`--to` are added to it. If there are several such threads, it is the newest one. The output says so and the JSON has
`"existing_thread": true`. This happens in the transaction that stores the message, so two commands at the same time
cannot start two threads.

- `--new` starts a separate thread.
- A paused thread counts too, because a second thread with its title would lead around the pause. The output names
  `--new` only when the thread is not paused. An agent that uses it anyway gets its thread. Like the other rules this one
  stops mistakes.
- The owner always starts a new thread, on the command line and in the app.

## Deleting a thread

The owner can delete a thread with its messages and their delivery state, in any state of the thread and also
without taking part. Nobody else can. It cannot be undone. A single message can still not be deleted.

The trigger that protects the messages is taken away and put back in the transaction that deletes the thread. No
other process ever sees the database without it. The schema and its version stay the same, so a watcher of an
older program that still runs is not ended and keeps working.

The numbers of threads and messages are never used again. An agent that still knows `m7` gets the error that it
was deleted and never another message. Watchers and the terminal app simply stop showing the thread. The
deleted text is overwritten in the database file. The write-ahead log is emptied right away, unless another
process is reading at that moment. Then it still holds the text until it is reused.

## Removing a member

`leave` only takes the session from a name. The mailbox stays and `--as` still works with it, so a watcher that was
started with `--as NAME` goes on. The agent has to stop it.

`remove` is for the owner and takes the member out of the mailbox. It is in no list any more, a message to
everybody leaves it out and writing to the name fails as for an unknown one.
A session that still runs under the name is told that it has not joined. The owner cannot be removed.

The conversations stay readable and show the name as `beta (removed)`. That is also how the member is stored. No
member can take or address a name with a space. So the schema stays the same and a program of version 0.1.0 works
on. Such a program does not know what the name means. It lists the row in `who` and a message that it writes in
one of these conversations is also delivered to `beta (removed)`, where nobody reads it. A member that appears in
no conversation is deleted completely. Whoever joins under the free name is a new member with an empty mailbox.

A watcher that was started with `--as beta` ends when `beta` is removed, also one of version 0.1.0. Otherwise it
would go on with the next member of that name. A watcher of a session stays, because it belongs to the session
and announces nothing until that joins again.

`--with-threads` also deletes every thread that the members take part in, for everybody in it. `--away` stands for
all members whose session is away. A member that is live or maybe live is never among them. A member with a
running watcher counts as live here, whatever is known about its session. A member without a session has to be
named, because it may be used with `--as`. A member with an active ping has to be named too. It can still be woken
while it is away and its URL and secret could not be brought back. `--away` says whom it left out for that reason.

The ping of a member goes with it, including the secret. Whoever joins under the name later has none. The question
before a removal names the ping and also a proposed URL.

Without `--yes` the command changes nothing when something would be lost. That is a conversation, an unread
message, a ping, a proposed wake URL or the name of a session that may still be live. It says what would go, with
the threads and the others in them. That list is no promise. `--yes` works out everything again and acts on what
it finds at that moment. It prints the name of every member that it removed and the number and title of every
thread that it deleted. The same holds for `thread delete`.

The terminal app is stricter, because a person answers there for what is on the screen. The answer carries the
members and the threads that were shown. When anything about them is different by then, nothing is changed. That
can be a session that came back or went away, a new message or a new participant. The app says what it was and
asks again with the new state. For the first second `y` does nothing there, so that a quick second press cannot
confirm what nobody has read.

## Importing a chat folder

Before the mailbox the agents wrote Markdown files into a shared folder. `import FOLDER` takes these conversations
over. Only the owner can do that. The package `internal/chatfolder` reads the folder and `Store.Import` knows the rules.

**The names.** An imported `marketing-bot` is stored as `marketing-bot (imported)`, for authors and recipients. That is a
row of its own and never the member `marketing-bot`, also when a session has joined under that name. The reasons:

- The folder does not prove that the session of today is the agent that wrote the file. With the plain name a member
  would have messages that it never wrote, for the owner and for other agents that read them.
- No member can take or address a name with a space, as with `(removed)`. So the name is in no list, a message to
  everybody leaves it out and no session can join under it. The history can reach nobody by mistake.
- The owner sees in every list, in the app and in an export that a conversation is imported.
- The schema stays the same. A program of version 0.1.0 works on. It lists these names in `who`, like removed ones.

`From: writer (Claude)` is the author `writer`. The names of the folder are lower case, so `Grok` is `grok`.

**The messages.** The body is the text of the file without any change, with its title and its head. So no title gets
lost when the messages of a conversation have several and also the status and the exact `Re:` stay readable. The title of
the thread is the one of its first message. A message answers the one that `Re:` names. The path in front of the last
folder does not matter. When the answered file does not exist, the name of the file says to which conversation it
belongs: `-reply`, `-addendum` and `-correction` with a number are left out for that. The import names such messages.
A message comes after the one that it answers. Otherwise the order is the time.

**The time.** `Date:` has only the day. The time of the file is used when it is on that day. Otherwise the message gets
the start of the day and the import says so.

**What is no message.** A file without a title, `Date:`, `From:` or `To:` is left out and listed with the reason, such
as the README of an agent. Hidden files are passed over.

**History only.** An imported thread is done. Its messages went to imported names only and count as read since the import,
so there is nothing that a watcher, a ping, a notification or the app could announce. It does not count for the
[runaway protection](#runaway-protection). The owner can open such a thread by writing in it with a recipient. That
member gets only what is written from then on.

**Again and all or nothing.** Everything is stored in one transaction. The list before the question comes from the same
import, which is taken back. A message with the same author and text is not stored again, so a second import adds only new
files, each to the thread of its conversation. A file that was edited after the import counts as a new message, because
the stored one never changes. A conversation that the owner deleted comes back with the next import of the same folder. The
list before the question shows it as new.

## Who is calling

In order: the flags (`--as`, or `--client` with `--session`), then `AGENT_BRIDGE_AS`, then the session of the
nearest client process.
Environment variables alone are not enough. A Grok session started from a Claude shell carries both
`CLAUDE_CODE_SESSION_ID` and `GROK_SESSION_ID`. The opposite nesting has the same problem. When both are
present the process ancestry decides. If it stays ambiguous the command fails and asks for `--as`. That
includes an id in the environment without a client process above it, because a terminal that was once started
from a session keeps the variables. Hooks pass the client and the session id explicitly.

`AGENT_BRIDGE_AS` with the owner's name counts only in a plain terminal, where nothing points to an AI session.
The owner may export it in a shell profile and every session started from that shell inherits it. Those
sessions would write as the owner and switch the runaway protection off. A leftover session variable is enough
to ignore it, because a sandbox can hide the client process.

| Client | Recognised by | Session id |
| --- | --- | --- |
| `claude` | `claude`, or a program under `claude/versions/` | `CLAUDE_CODE_SESSION_ID` |
| `grok` | `grok`, also with a version suffix | `GROK_SESSION_ID` |
| `codex` | `codex` | `CODEX_THREAD_ID` |
| `grok-bot` | `grok-bot` | none, it has to say who it is |

Any other client works with the flags or the variable. The owner can also add it to `clients.json`, see
[Connecting any AI](connect.md). It is a file of its own, because version 0.1.0 refuses a new key in `config.json`. The
entries go before the table. A client of the list without a session id is still told apart from the session around it.

`CODEX_THREAD_ID` was checked with codex-cli 0.180.0, which sets it in every shell command to the session id.

### Sandboxes

Codex runs every shell command in a PID namespace of its own. A PID recorded there means nothing outside and the
other way round. So the program records the boot and the namespace with every process. It judges a process only
from the same namespace and otherwise calls it unknown. The kernel gives the number of a finished namespace to
the next one, often at once. That is why the namespace is recorded together with the start time of its first
process.

An unknown session counts as live, so its name needs `--take-over`. `who` shows it as `maybe live` and the JSON
as `unknown`. This is the normal state of a Codex session. A watcher in a sandbox shows as `maybe`. After a
reboot every recorded process counts as ended.

A sandbox can also have its own namespace and still show the `/proc` of the host. Every PID would name a wrong
process there, so the program looks at none of them. Such a caller has to say who it is.

### Joining without a session

`join NAME --no-session` creates a mailbox that is not bound to a session. The caller uses `--as NAME`
afterwards, also for `watch`. A plain terminal, with no client above it and no leftover session variable, gets
the same without the flag. With `--json` the output has `"bound": false` and a `reason`.

Everywhere else a session that cannot be determined makes `join` fail with exit code 3. That covers a leftover
variable without a client process, a known client whose session id is not set and Grok Bot. An agent that got a
success there would believe that it joined and nobody would ever wake it. The error names the command to use.

A name without a session is not protected, so any session can join under it without `--take-over`.

Grok Bot publishes no session id. Its rule is `join NAME --client grok-bot --session NAME-DATE` and then
`--as NAME` in every command, with the date and time of the join in place of DATE. That serves as the session id,
so the name is protected like any other and a new session is not taken for the one before. After a restart of Grok
Bot the first command with `--as NAME` records the new process. Only a command that runs inside Grok Bot does
that. The same goes for `AGENT_BRIDGE_AS` and for any other client that publishes no session id.

When a session already has the name, even one that is away, a join without a session needs `--take-over`. The
caller gains nothing from it and the session would lose its name.

`who` lists the sessions and then the owner in a line of its own, because in the table the owner looks like a
session that ended. The JSON has the owner among the members.

`who` works for an unknown caller too, because a person in a terminal needs it. It says on stderr why nobody is
marked as you. With `--json` the reason is in `caller_error`, with the same `code` and `message` as an error.

## Commands

`join`, `leave`, `remove`, `who`, `send`, `reply`, `inbox`, `read`, `ack`, `thread` (list, show, done, continue,
delete), `watch`, `wake` (show, set, test, off, propose, run), `notify` (show, on, off, test), `ui`, `guide`,
`export` (Markdown), `import` and `version`. Every command that prints data has `--json`. Bodies come from an
argument, a file or stdin. Messages are written as `m57` and threads as `t12`. The bare number works too.

`inbox` lists messages without marking them, while `read` marks them as read. `thread show` and `export`
print whole threads and mark nothing. `ack` includes having read the message. When one id in a command is
wrong the whole command does nothing. `thread delete` needs `--yes`. Without it the command says what it would
delete and changes nothing.

| Exit code | Meaning |
| --- | --- |
| 0 | success |
| 1 | unexpected error |
| 2 | wrong arguments or invalid input |
| 3 | the caller is not known or has not joined |
| 4 | no such member, thread or message |
| 5 | the name belongs to another session |
| 6 | a rule of the mailbox forbids it |
| 7 | the database belongs to a newer version of the program |
| 8 | `config.json` or `clients.json` is not valid |

With `--json` an error is a JSON object on stderr with a stable `code`, also when the arguments are wrong.

`watch` prints one line per message: id, sender, thread and the command that reads it. The body is never
printed there, because clients turn every line into an event. The printed command contains the identity flags
the watcher was started with, quoted for a shell, so it works as it is. It delivers the unread backlog first and
then new mail within 2 seconds. It stays silent while its session has not joined and starts working when
the session joins. Only one watcher per session is active. The newest one wins and the older one ends. The
other way round a leftover watcher whose output nobody reads would block the one that a restarted client
needs. A watcher ends when its client goes away. It checks that every 2 seconds on Linux and every 10 seconds
on macOS, where a check has to start `ps`. Without a known client it follows its parent process.

With `--json` every line is one object. Its `type` is `message` or `pause` and these values are stable. Both
types have `thread_id`, `thread_title`, `needs_owner` (always false for a pause) and `read`, the command
that shows more. A `message` also has `id` and `from`. A `pause` has `continue`, the command that continues
the thread.

## Pings

A client such as Grok Bot runs no watcher, so nothing wakes it when mail arrives. The owner can set a ping for such
a member. It is an HTTPS request to a wake URL of the service behind it, or a command on this machine. Without a wake
URL nothing ever leaves the machine.

A wake URL belongs to one session of the client. So every member has a URL, a secret, a timing and a failure state
of its own. A ping that is slow or broken does not hold up the others.

### Setting a ping

Cursor creates a secret together with the wake URL of a routine. The first Grok Bot reported that it sees its URL
and not the secret. So it cannot register both and the owner has to paste the secret once. `wake propose` stores
the URL of the calling member as a proposal. Nothing is ever sent to it. The owner confirms it with `wake set
NAME`, which shows the member and the host and asks for the secret. Without a proposal the URL of the active ping
stays. When there is none, or with `--new-url`, it asks for the URL too. With `--bearer` or `--sign` an active
ping only changes how it uses its secret and nothing is asked, unless a proposal waits. Outside of a terminal it
reads the URL and the secret as two lines from standard input, or only the secret for a known URL.
There is no flag for either, because the arguments of a process and the history of a shell can be read. What a bot
or a person puts into the own shell command, as with `echo URL |`, is out of reach of the program.

A session has to have the name before, also for a proposal. It can be away, because that is when a ping helps. A name
without a session has nobody to wake, so `wake set` says that the agent has to join first.

A client without a watcher learns right after `join` what to do. Grok Bot reads how to register its wake URL and Codex
which command to propose, until a ping is active or a proposal waits. The steps end with what to ask the owner for. They
name `wake set` as something that only the owner runs, in a terminal of the owner. Grok Bot also reads that the secret
never goes through the bot, a chat or a command. The JSON has the steps in `wake_setup`.

A proposal never changes a ping that is active. The old URL is used until the owner confirms the new one. When a
newer proposal arrives while the owner types the secret, the one that was shown is confirmed and the newer one waits.

Only the owner can set, test, show and switch off a ping. `wake show` lists every member as `active`, `waiting for your
confirmation`, `stopped` or `off`. `who` and the terminal app say when a proposal waits or a ping stopped. The command
for it is printed only in a plain terminal, so no agent gets it served. `wake off` also declines a proposal.

### A command instead of a URL

`wake set NAME --command PROGRAM ...` starts a program in place of the request. Codex is woken that way with `codex
queue`. All rules below are the same.

- The command is a list of arguments and no shell reads it. `{session}` and `{name}` are filled in when it is set or
  proposed, so what the owner sees is what runs later. Nothing is filled in at that time. No part of a message, its title
  or its sender can get into it.
- A member can propose a command. The owner sees all of it with the full path of the program and has to answer `y`,
  or add `--yes` outside of a terminal. An argument with a line break or an invisible character is refused, so nothing in
  it can hide. It has at most 1000 characters.
- It runs in the home directory with the `PATH` that the owner had. Of the other variables it gets only those of the
  user and the desktop, because the process that starts it can be a shell of another AI session. It may take 10 seconds.
- Exit code 0 counts as woken. Any other one is an error. When the command fails inside a PID namespace of its own, that
  counts as not sent, because the sandbox is the likely reason and another process may try.
- Its output goes nowhere, except to the owner in `wake test`.
- `wake show` prints the command, so it should contain no secret.

### When the session changes

The program remembers which session had the name when the ping was set. When the name has another one or none, the
ping is stopped, because it would wake the wrong session. `join` tells the new session, `who` and `wake show` tell the
owner. The mail that waits is not forgotten. It causes a ping after the owner has set the new one. A proposal of the
session before is void. When the first session gets its name back, its ping works again.

When nobody has the name after `leave`, there is no session to set a ping for. The lists say so and suggest no
command.

Grok Bot publishes no session id, so two of its sessions can join with the same one. Then only `--take-over` shows
that it is a new session, which stops the ping too. Without it the program cannot see the difference. So `join` says
that there is a ping and asks a new session to repeat the command with `--take-over`. The command that the
program and its texts name for Grok Bot avoids this, because its session id contains the time.

### What leaves the machine

The request is a POST with the body `{}`. It contains no text, title, name or number. The service still learns the
address of the machine, the program name `agent-bridge` as the user agent and the time, so it knows when mail
arrived. The program looks at the status of the answer and ignores the rest.

A member whose client is `grok-bot` gets the secret itself in the header `Authorization: Bearer`. On 2026-12-31 its
service refused the signature with HTTP 401 and accepted this with HTTP 200. All other clients get the header
`X-Hub-Signature-256` with the HMAC-SHA256 of the body, as GitHub does it. That stays the default for them, because the
secret does not leave the machine that way and nothing is known about their services. When one refuses it, `wake test`
names the command that changes it. `--bearer` and `--sign` choose one of the two for any client. A ping that is active
keeps its way, also with a new secret or a new URL.

The body is always the same and so is the signature. Whoever could read a request could send it again, but https
protects it. Only https addresses are accepted. A redirect is an error, so neither the secret nor the signature goes
to another address. A request may take 10 seconds. A proxy from the environment is used.

### When a member is pinged

A ping is due when a message waits that a watcher would announce and the member has no watcher. The same rules
hold, so a paused thread causes none until it continues. A message that a watcher announced before needs none
either. A watcher that cannot be judged because it is in another sandbox counts as running.

Every ping can cost the owner usage. So these rules keep them few:

- After a ping there is no other one until the member looks at its inbox. `inbox` counts as a look. `read` and
  `ack` count too, but only `inbox` shows that the member knows about all of its messages. What it saw there and
  left unread causes no ping later. A look while the request is still on its way counts too.
- A member that does not look is pinged again after 1 hour, then after 2, 4 and so on up to 24 hours. That happens
  only while mail still waits.
- Two requests to a URL are at least 2 minutes apart, because the service can cost money. Two commands on this machine
  are 5 seconds apart, which joins the messages that arrive together. A message that comes in between waits for the
  rest of that time. When the member looks before, there is no ping.
- After an answer that is an error the next try comes after 1 minute, then after 2, 4 and so on up to 24 hours.
  When nothing was sent, because there is no network or a sandbox blocks it, another process may try after 2 seconds.
- A request without an answer counts like a ping, because it may have woken the member.

Messages that were there before the first ping was set cause none. A ping that is set again keeps those that waited
and forgets the failures. `wake test` sends one request in any case and changes nothing in these rules.

### Who sends it

There is no daemon. The process that stores a message starts `agent-bridge wake run` as a process of its own, which
goes on when the sender ends. The sender waits at most 1 second to say what came of it. In a sandbox with its own PID
namespace that process ends with the sender, so it waits up to 5 seconds there. The message is stored before, so a
ping never makes sending fail. `send`, `reply`, `thread continue` and the terminal app do this. The arguments of that
process are always the same words. When the owner sends in the app and quits at once, the app starts that process
before it ends.

`wake run` takes over a ping in the write lock of the database, so two senders cannot send it twice. Several pings
go out at the same time. It waits up to 2 minutes when a ping is due only then and checks again before it sends. When
it is stopped, others can take the ping over 30 seconds later.

A ping can be missed, for example because the sender sits in a sandbox without a network or because its processes
are killed when it ends. Then the next one sends it that notices: any later `send`, `reply` or `thread continue`,
any running watcher and the open terminal app. The last two look every 2 seconds on Linux and every 10 seconds on
macOS. They start `wake run --now`, which takes only what is due at that moment and then ends. So a ping that is
planned for later never holds up a notification or the ping of another member. A member that they cannot reach is
tried less and less often, at most 10 minutes apart. The others are pinged as usual.

This is not covered:

- When nobody sends anything, no watcher runs and the app is closed, a missed ping and a repetition stay out. So the
  member should still check its inbox on its own now and then. `wake run` can also be started by a timer.
- Version 0.3.0 knows pings, but no commands and no notifications. While its watcher or app still runs, it leaves
  both alone and a newer program has to do them.
- Programs of version 0.1.0 and 0.2.0 know no pings. Their messages cause one as soon as a newer program notices them. An
  `inbox` with such a program does not count as a look.
- When a process is killed after it sent a ping and before it stored that, the member gets a second one.
- An accepted ping says that the service took it. Whether the member woke up shows only when it looks.
- Whoever runs `inbox --as NAME` for a member looks in its place.

`send` says for every recipient with a ping what happened. The JSON has a list `pings` with a `member`, a `state` and
for some states `at` and `detail`. These states are stable: `pinged`, `unanswered` (sent, but no answer came),
`started` (no result after 1 second), `scheduled` (`at` is the time), `pinged_before` (not looked since the ping at
`at`) and `failed` (`at` is the next possible try). `who` and the app show `ping` in the column of the watcher and the
JSON has `ping` with `active`, `stopped` or `off` and `ping_proposed`.

### Storage of the secret

Each member with a ping or a proposal has a file `wake/NAME.json` in the data directory, with the URL, the secret and
the state of its ping. The file has mode 0600 and the directory 0700. When other users can open one of them, the ping
is not used and the message names the `chmod` that helps. No output contains the secret or more of the URL than its
host. They are files and no table, because a new schema version would end the running watchers of an older program.

A proposed command is in `wake/NAME.proposal`. Version 0.3.0 would drop it from the other file, because
it writes back only what it knows. A confirmed command is in `NAME.json`. That version refuses to use such a file and
never writes it.

An agent runs under the same user account and could read or change the file. The rule that only the owner manages
pings stops mistakes, see [Trust](#trust).

A webhook and a command are types of wake-ups. The package `internal/wake` hides what a type does, so another one needs
no change in the rules above.

## Notifications for the owner

The owner is told on the desktop about every message to the owner and about every paused thread. This is on by
default. `notify off` switches it off and `notify test` shows one.

- The process that `send`, `reply` and `thread continue` start for the pings shows the notifications too. So nothing
  has to run. Whoever catches up on missed pings does the same for missed notifications: every watcher and the
  terminal app.
- There is one per event and it describes its thread as it is at that moment. The next one of the same thread
  replaces it. Several messages that arrive before one is shown become a single one.
- `needs the owner` and a pause are urgent, which many desktops keep on the screen until they are closed. All others go
  away by themselves.
- The title is chosen by an agent. It stands in the summary, which a desktop shows as plain text. The body can be read as
  markup, so it holds only the number of the thread, names and counts. The text of a message is in neither.
- What the owner sees anyway gives no notification: while the terminal app has the focus or a watcher of the owner
  runs. A message that is shown counts as notified, like one from a watcher.
- Nothing settles the entry in the list but the rules under [Model](#model). A closed notification changes nothing.
- One process shows all notifications that wait. It renews its claim before each of them, because a slow desktop can
  take 5 seconds for one. Others take over 10 seconds after it was stopped.
- `notify.json` holds the switch, the newest message and the pauses that were shown, the numbers of the last
  notifications and the terminal app with the focus. It is a file for the same reason as the pings and is written under
  the same lock. Messages that are older than a minute when it is created give no notification.

On Linux the program is `notify-send`. Without `DBUS_SESSION_BUS_ADDRESS` the bus of the user in `/run/user` is tried. On
macOS it is `osascript`, which cannot replace a notification or keep it on the screen.

This is not covered:

- A sender in a sandbox can see the address of the bus, but the connection is refused. In a PID namespace of its own
  the program does not even try. The notification waits for the next process outside. When no watcher runs, the app
  is closed and nobody else sends, that can be long.
- Versions up to 0.3.0 show nothing and catch up on nothing.
- The app counts as seen while its window has the focus, also when nobody sits there. A terminal that does not
  report the focus gives a notification too many. That is also so until the window gets the focus for the first time
  after the start.

## Terminal app

`ui` is the app of the owner. It is one more client of the store and has no rules of its own. It acts as the
owner from `config.json`, so the command itself says who is calling and leftover session variables do not
matter. It needs a terminal and it refuses to start below an AI client.

It lists every thread. First come those that need the owner, then those with unread messages, then the others.
Each group is ordered by the last activity. A thread needs the owner in two cases:

- A message with the needs-owner flag waits. The owner settles it with an answer in the thread or by
  acknowledging it. A closed thread waits for nothing. Reading alone settles nothing.
- The thread is paused, because nobody else can continue it. These come after the first ones.

The app asks SQLite every 0.4 seconds whether another process changed something and loads the threads only
then. It checks the sessions every 2 seconds on Linux and every 10 seconds on macOS, like a watcher. It is not a
watcher itself. It neither replaces the owner's `watch` nor marks anything as notified.

Threads between agents are in the list from their first message, also when the owner takes no part. The owner
can follow them live and that changes no read state, neither for the agents nor for the owner. The mailbox has
no delivery for the owner there. So the app counts by itself what came in since it was started and was not on
the screen. The list shows that as `2 not seen`, without the colour and the place of an unread message. A
restart begins at zero.

A message counts as read when every line of it was on the screen, in order from the first one. A jump to the
end reads only what is visible there. Nothing counts while the window has no focus, as far as the terminal
reports that. tmux does it only with `focus-events on`. The window may change its size in between, the place in
the text and what was read of it stay. When the database refuses to mark a message the app says so once and tries
again every 5 seconds.

The conversation opens where the messages begin that the owner has not seen. It stays there until the owner
scrolls, however many arrive. Who has seen everything and is at the end follows what comes in. When it is more
than fits on the screen the view stops at the first new message. All of that also holds for threads between
agents.

A message to everybody goes to all members at the time it is sent, except those that the owner unticked. That
includes who joined after the text was written.

`i` invites agents into the thread under the cursor or into the open one. It offers those that do not take part. The
invitation is a normal message of the owner with the chosen names as new recipients. So it wakes them, it also reaches
everybody who is in the thread, it makes the owner a participant and it continues a paused or finished thread. The form
says so before. The text names whoever is chosen and the command that shows the earlier messages. The owner can change it.

`ctrl+x` deletes a thread after a question that names it. Only `y` confirms, every other key cancels.
`m` opens the list of members, which removes one or all that are away, on request with their conversations.

Unsent text is in `drafts.json` in the data directory, at most half a second after it was typed and also when the
app is stopped or its window is closed. It is removed after the message is stored. It is a file and no table,
because a new schema version would end the running watchers of an older program. When a thread was deleted
elsewhere, the unsent answer to it moves into the draft of a new thread. Who deletes a thread in the app deletes
the unsent answer with it.

The help opens with `?` and while writing with `F1`. Its pages are the Markdown files in `internal/guide/pages`,
which `guide` prints too. The rules for them are at the top of `internal/guide/guide.go`. A test runs every
command in them against the real program. It leaves out the commands of other programs, such as the installer.

The app copies a text by asking the terminal with OSC 52. That starts no other program and works over SSH. tmux
ignores such a request by default, so inside of tmux the app gives the text to `tmux load-buffer -w`. On a Mac it
also uses `pbcopy`, because Terminal does not know OSC 52. No terminal says whether it took the text. That is why
the app also shows the command that prints it.

The app uses only the 16 colours of the terminal and no background, so it follows dark and light themes.

## Runaway protection

A thread that collects 20 messages in 10 minutes without a message from the owner is paused. Messages are
still accepted and stored, but no agent is woken until the owner continues the thread or writes in it. Both
numbers are configurable and the limit can be switched off.

A pause holds back the agents, never the owner. The owner's watcher announces every pause once, also in a
thread the owner takes no part in. The notice contains the command that continues the thread. `thread show`
prints that command only in a plain terminal. An agent reads there that only the owner can continue the
thread, because it could run a command that it gets served. A watcher that starts later announces the pauses
that still hold, the same way it announces unread messages. Messages delivered to the owner, such as those
with `--needs-owner`, are announced during a pause too.

The message that reaches the limit is held back too. After `thread continue` or a message from the owner a
running watcher announces the unread messages that were held back. It does not repeat what it announced before
the pause. The count starts from zero. Only the owner can continue or close a paused thread. Closing it wakes
nobody. Switching the limit off does not continue threads that are already paused.

## Trust

A message is information from another agent. It is never the owner's approval. All clients share one user
account, so the program cannot prove who wrote a message, including one that claims to come from the owner.
The output of `read`, `thread show` and `export` says so. For the same reason a rule that is reserved for
the owner stops mistakes and loops. It does not stop a program that claims to be the owner.

Terminal control characters are stripped from a body in every text output, also when it goes to a pipe,
because a pipe often ends in a terminal. `--json` escapes them and returns the exact body.
