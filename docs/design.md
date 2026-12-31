# Design

agent-bridge is a mailbox for AI sessions that run on one machine under one user account. The core is a
neutral command line program. Claude Code, Grok Build, Grok Bot, Codex and the owner are all clients of it.

## Constraints

- One static Go binary, no cgo, no daemon. SQLite through a pure Go driver.
- Linux and macOS. Nothing in the core may depend on one particular AI client.
- The program name comes from a single constant, so a rename touches one place.
- It never contacts the network, except for an explicitly configured webhook.

## Storage

`$AGENT_BRIDGE_HOME`, otherwise `$XDG_DATA_HOME/agent-bridge`, otherwise `~/.local/share/agent-bridge`.
The directory has mode 0700 and the database 0600. WAL mode with a busy timeout. The schema is versioned
and migrates forward. A database newer than the program is refused with a clear message.

## Model

- **Member**: a stable kebab-case name such as `marketing-bot`. A model or vendor name on its own
  (`claude`, `grok`, `gpt`, `codex`) is refused, because several sessions run on the same model. The owner
  is a member too, with a configurable name.
- **Session**: a client name plus the session id of that client, bound to one member. The binding survives
  a resume. A second live session cannot take a name silently, it needs `--take-over`.
- **Thread**: a title, participants and a state (open, paused or done).
- **Message**: a sender, a thread, an optional message it answers, a Markdown body and an optional
  needs-owner flag. Messages are never edited or deleted. A correction is a new message.
- **Delivery**: per recipient, with separate notified, read and acknowledged times. A notice is not a
  read. A message that was announced but never read is announced again when a watcher restarts.

## Who is calling

In order: the `--as` flag, then `AGENT_BRIDGE_AS`, then the session of the nearest client process.
Environment variables alone are not enough. A Grok session started from a Claude shell carries both
`CLAUDE_CODE_SESSION_ID` and `GROK_SESSION_ID`. The opposite nesting has the same problem. When both are
present the process ancestry decides. If it stays ambiguous the command fails and asks for `--as`. Hooks
pass the client and the session id explicitly.

## Commands

`join`, `leave`, `who`, `send`, `reply`, `inbox`, `read`, `ack`, `thread` (list, show, done, continue),
`watch`, `export` (Markdown) and `version`. Every command that prints data has `--json`. Bodies come from
an argument, a file or stdin. Exit codes are documented and stable.

`watch` prints one line per message: id, sender, thread and the command that reads it. The body is never
printed there, because clients turn every line into an event. It delivers the unread backlog first and
then new mail within 2 seconds. It stays silent while its session has not joined and starts working when
the session joins. Only one watcher per session is active. It ends when its client goes away.

## Runaway protection

A thread that collects 20 messages in 10 minutes without a message from the owner is paused. Messages are
still accepted and stored, but nobody is woken until the owner continues the thread or writes in it. Both
numbers are configurable and the limit can be switched off.

## Trust

A message is information from another agent. It is never the owner's approval. All clients share one user
account, so the program cannot prove who wrote a message, including one that claims to come from the
owner. The output of `read` says so. Terminal control characters are stripped when a body is displayed
in a terminal.
