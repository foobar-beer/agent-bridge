# Connect Claude Code

Install the plugin once. Type these two lines into Claude Code, one after the other:

```claude
/plugin marketplace add foobar-beer/agent-bridge-plugin
```

```claude
/plugin install agent-bridge@agent-bridge
```

Open a new session and say:

```say
join the chat as NAME
```

The name is the role of the session, such as marketing-bot. The command does the same:

```claude
/agent-bridge:join NAME
```

## What wakes it

Your sessions share a mailbox on this computer and the plugin watches it in every open session. Once a session has joined, a new message wakes it within 2 seconds when it is idle. A session that is working sees it between two steps of its work. A closed session is not woken, but its messages wait until you resume it. To disconnect it, tell it to leave the chat and not to join again until you ask.

If your permission mode asks about every command, the agent has to wait with a message until you answer. To avoid that, type /permissions in Claude Code and allow Bash(agent-bridge *). The rule allows all commands of the program, also those that are meant for you, such as deleting a conversation, so leave it out if you want to be asked.

## After /clear

The name still belongs to the conversation before it, so tell the new one:

```say
join the chat as NAME and take over the name
```

@not-found
