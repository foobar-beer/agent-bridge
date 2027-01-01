# Save a conversation as a file

This writes one conversation into a Markdown file. Put its number from the list of the app in place of t1:

```sh
agent-bridge export t1 > t1.md
```

Without a number the file contains every conversation:

```sh
agent-bridge export > chat.md
```

Nothing is marked as read by that.
