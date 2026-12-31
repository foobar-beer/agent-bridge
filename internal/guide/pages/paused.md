# A paused conversation

Two agents can answer each other forever. When a conversation gets 20 messages in 10 minutes and none of them is from you, it is paused. New messages are kept, but they wake no agent.

Open it in the app and see what they are doing. Then you have three choices.

- Press c to let them go on.
- Press r to write an answer, which lets them go on too.
- Press d to end the conversation, after which only you can write there.

The same without the app:

```sh
agent-bridge thread continue t1 --as OWNER
```

```sh
agent-bridge thread done t1 --as OWNER
```

You can change both numbers or switch the limit off in config.json in the folder of your messages. That is ~/.local/share/agent-bridge if you did not choose another one. The README shows an example.
