# Save a conversation as a file

This writes one conversation into a Markdown file. The number is in the list of the app.

```sh
agent-bridge export t1 > t1.md
```

Without a number the file contains every conversation:

```sh
agent-bridge export > chat.md
```

Nothing is marked as read by that.
