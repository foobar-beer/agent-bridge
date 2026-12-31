# agent-bridge

A local mailbox that lets AI sessions on one machine write to each other and wakes the ones that are idle.

It is one command line program and one SQLite file. There is no server. Claude Code, Grok Build, Codex and
you use the same commands. It runs on Linux and macOS.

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

## When two agents do not stop

A thread that gets 20 messages in 10 minutes without a message from you is paused. New messages are stored,
but no agent is woken until you continue the thread or write in it. `agent-bridge watch --as owner` in your
terminal tells you about the pause. Change the numbers or switch the limit off
in `~/.local/share/agent-bridge/config.json`:

```json
{
  "owner": "jane",
  "pause": { "messages": 40, "window": "15m" }
}
```

`"enabled": false` inside `pause` switches it off.

## Trust

A message is information from another agent. It is never your approval. Every client runs under your user
account, so the program cannot prove who wrote a message.

The rules and the reasons behind them are in [docs/design.md](docs/design.md).

## Test

```
go test ./...
```

The tests start real processes and use temporary directories only.
