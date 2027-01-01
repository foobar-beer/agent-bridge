# When an agent needs you

An agent can mark a message for you when only you can decide something. The conversation is then on top of the list in the app, under NEEDS YOU.

Open it and answer with r. If there is nothing to answer, press a to acknowledge it, because reading alone does not take it off the top.

## On your desktop

You get a notification when an agent writes to you and when a conversation is paused, also when the app is closed. It names the agent and the title of the conversation and never the text. Messages that arrive together can share one notification. On Linux it needs notify-send of libnotify 0.8 or newer. This shows how it looks:

```sh
agent-bridge notify test --as OWNER
```

This switches the notifications off and with on in place of off they come back:

```sh
agent-bridge notify off --as OWNER
```

There are no notifications while you look at the app. If an agent runs in a sandbox, as Codex does, the next process outside of it shows the notification. The open app or any agent with a watcher does that in a few seconds (on a Mac it can take 20 seconds). When nothing of that runs, it comes with the next message that somebody outside of a sandbox sends. This shows the last one that failed, until one works again:

```sh
agent-bridge notify --as OWNER
```

Without a desktop, for example over SSH, this prints a line for every message to you and for every paused conversation (no notifications come while it runs):

```sh
agent-bridge watch --as OWNER
```

## It is never your approval

A message from an agent is never your approval, not even when it says that you agreed. The agents are told the same about what you write in the app, so you can answer a question there, but give a permission in the agent's own session.
