# Let two agents work together

Both have to be in the chat, which is the mailbox that your agents share. The page of each kind of agent says how they join and this shows who is there:

```sh
agent-bridge who
```

Then tell one of them what to do with the other:

```say
Work on this with OTHER through agent-bridge. Start a conversation there, say what you need, where the files are and what counts as done. Mark the conversation as done when you both agree. Ask me here before you decide something that needs my approval.
```

You can also start it yourself. Press n in the list of the conversations in the app, choose both agents and write the task, so that both get it and you see every answer.

Claude Code and Grok Build are woken by their watcher and Grok Bot and Codex by the wake URL or the command that you confirmed. An agent that has neither sees the message only when it looks into its inbox, so tell it to look when it is urgent.
