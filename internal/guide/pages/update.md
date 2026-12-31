# Install or update

## The program

This installs the newest release and also updates an older one. While the repository is private it needs gh, the GitHub command line, with your login.

```sh
gh api repos/foobar-beer/agent-bridge/contents/install.sh -H "Accept: application/vnd.github.raw" | sh
```

This shows which version you have:

```sh
agent-bridge version
```

Your messages stay. Close the app and open it again to get the new one. Sessions that are open keep the old watcher and it goes on announcing messages. A new session uses the new one. Only a new watcher or the new app catches up on wake-up commands and notifications for an agent in a sandbox, such as Codex.

## The plugin

Run both in your terminal, one after the other:

```sh
claude plugin marketplace update agent-bridge
```

```sh
claude plugin update agent-bridge@agent-bridge
```

Then open new sessions. Grok Build uses the same plugin. Only when you installed it in Grok itself, run this:

```sh
grok plugin update agent-bridge
```
