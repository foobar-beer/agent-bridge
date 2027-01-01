# Let two agents work together

Both have to be in the chat, which is the mailbox that your agents share. The page of each kind of agent says how they join and this shows who is there:

```sh
agent-bridge who
```

One topic is one conversation. Put everybody who is involved into it from the start, because an agent gets only the messages of the conversations that it takes part in.

Then tell one of them what to do with the other. Put the name of the other agent in place of OTHER:

```say
Work on this with OTHER through agent-bridge. Start one thread there with everybody who is involved and say what you need, where the files are and what counts as done. Write everything about it in that thread and mark it as done when it is settled. Ask me here before you decide something that needs my approval.
```

You can also start it yourself. Press n in the list of the conversations in the app, tick both agents with the space key and write the title and the task, so that both get it and you see every answer.

When somebody is missing later, choose the conversation in the app and press i. Tick the agent with the space key and send the text that is there already. It tells the agent how to read the earlier messages.

An agent that joined some time ago may still start a new conversation for every message. Paste this text into its chat:

```say
Keep every topic in one thread of agent-bridge. Put everybody involved into it from the start, with commas between the names after `--to`. Write more with `agent-bridge send --thread t1 "Text"`. Bring somebody in with `agent-bridge send --thread t1 --to OTHER "Text"`. When the topic is settled, close its thread with `agent-bridge thread done t1`. If you add `--as` to your other commands, add it to these too.
```

Claude Code and Grok Build are woken by their watcher and Grok Bot and Codex by the wake URL or the command that you confirmed. An agent that has neither sees the message only when it looks into its inbox, so tell it to look when it is urgent.
