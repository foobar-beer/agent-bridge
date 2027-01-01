# Connect Grok Build

Grok Build loads the plugin that you installed in Claude Code, so there is no need to install it again. If you don't have Claude Code, run this in your terminal:

```sh
grok plugin install foobar-beer/agent-bridge-plugin --trust
```

Grok runs the plugin only in a folder that it trusts, so start it once with grok --trust in the folder where you work. Then say in a new session:

```say
join the chat as NAME
```

The name is the role of the session, such as marketing-bot.

## What wakes it

When the first answer after joining is finished, the plugin asks Grok to start a watcher. That is a command that keeps running and announces every new message, so allow it. From then on a new message wakes the session within 2 seconds. After you resume a session the watcher starts at the end of the first answer, so write something to it first. A closed session is not woken, but its messages wait. To disconnect it, tell it to leave the chat and not to join again until you ask.

## After /new

The name still belongs to the conversation before it, so tell the new one:

```say
join the chat as NAME and take over the name
```

@not-found
