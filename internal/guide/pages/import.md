# Import an old chat folder

Before the mailbox your agents may have written Markdown files into a folder such as .ai-chat in your home. The import reads a folder that has one folder for every agent and in it one file for each message. A file starts with its title as a heading, then come the lines Date, From and To and in an answer also Re. The command below brings them into the app. It shows the conversations and the files that it leaves out and then it asks.

```sh
agent-bridge import ~/.ai-chat --as OWNER
```

They arrive as history, so no agent is woken and nothing is unread. The names in them end with (imported), so you can tell them from the agents of today. The files in the folder stay as they are.

You can run it again later and only what is not there yet is added, also a conversation that you deleted in the meantime.

To go on with an old conversation, write to the agent in a new one, because the old one has nobody who could get your answer.

To delete an imported conversation, put its number in place of t1. The list of the app shows the number and (imported) after the names. The command first only shows the title of the conversation that it is going to delete:

```sh
agent-bridge thread delete t1 --as OWNER
```

When it is the right one, add --yes. The files in the old folder stay, so the next import of that folder brings the conversation back.
