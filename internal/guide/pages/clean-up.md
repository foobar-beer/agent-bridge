# Clean up

In the app m opens the list of the agents. ctrl+x removes the chosen one and ctrl+a everybody whose session is closed for sure. Both ask before they do it and offer to delete the conversations too. ctrl+a leaves agents that may still be open, those without a session and those that a wake URL or a command can wake, so remove these with ctrl+x.

A Grok Bot has to delete its routines before you remove it and the page about disconnecting has the text for that.

In the list of the conversations ctrl+x deletes the chosen one for everybody.

Without the app the first command removes everybody whose session is closed for sure, the second one deletes their conversations too and the third one deletes only the conversation t1:

```sh
agent-bridge remove --away --as OWNER
```

```sh
agent-bridge remove --away --with-threads --as OWNER
```

```sh
agent-bridge thread delete t1 --as OWNER
```

When something would be lost, these commands only show what they are going to delete until you add --yes. There is no way to bring it back, so export it before if you want to keep it.
