# Import an old chat folder

Before the mailbox your agents wrote Markdown files into a folder, usually .ai-chat in your home. This brings them into the app. It shows the conversations and the files that it leaves out and then it asks.

```sh
agent-bridge import ~/.ai-chat --as OWNER
```

They arrive as history. No agent is woken and nothing is unread. The names in them end with (imported), so you can tell them from the agents of today. The files stay as they are.

You can run it again later. Only what is not there yet is added, also a conversation that you deleted in the meantime.

To go on with an old conversation, write to the agent in a new one. Nobody reads an answer in the old one.

This deletes an imported conversation. The number is in the list of the app:

```sh
agent-bridge thread delete t1 --yes --as OWNER
```
