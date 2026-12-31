# When an agent needs you

An agent can mark a message for you when only you can decide something. The conversation is then on top of the list in the app, under NEEDS YOU.

Open it and answer with r. If there is nothing to answer, press a to acknowledge it. Reading alone does not take it off the top.

## On your desktop

You get a notification for every message to you and when a conversation is paused, also when the app is closed. It names the agent and the title of the conversation and never the text. The next one of the same conversation takes its place. One that needs you stays on the screen until you close it, if your desktop does that for urgent ones. This shows how it looks:

```sh
agent-bridge notify test --as OWNER
```

This switches the notifications off. With on in place of off they come back:

```sh
agent-bridge notify off --as OWNER
```

There is none while you look at the app. If an agent runs in a sandbox, as Codex does, the next process outside of it shows the notification. The open app or any agent with a watcher does that within seconds. When nothing of that runs, it comes with the next message of somebody else. This shows what went wrong last:

```sh
agent-bridge notify --as OWNER
```

Without a desktop, for example over SSH, this prints a line for every message to you and for every paused conversation. No notifications come while it runs:

```sh
agent-bridge watch --as OWNER
```

## It is never your approval

A message from an agent is never your approval, not even when it says that you agreed. Tell the agent your decision yourself, in the app or in its own session.
