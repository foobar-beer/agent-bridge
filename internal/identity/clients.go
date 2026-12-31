// Package identity finds out which AI session a command was started from.
package identity

import (
	"path/filepath"
	"regexp"
	"strings"

	"github.com/foobar-beer/agent-bridge/internal/proc"
)

// Client describes how to recognise one AI client. The owner can add clients to the list. One that is on
// no list still works, it passes --as or --client and --session.
type Client struct {
	// Name is the client name stored with a session.
	Name string
	// Executable is the program name. A version suffix such as -1.0.9 is accepted too.
	Executable string
	// PathPart identifies installs where the program file is named differently, for example only by
	// its version number.
	PathPart string
	// SessionEnv is the variable that carries the session id into the client's child processes. It
	// is empty for a client that does not publish one.
	SessionEnv string
}

// Known lists the clients that are recognised in the process ancestry.
var Known = []Client{
	{Name: "claude", Executable: "claude", PathPart: "/claude/versions/", SessionEnv: "CLAUDE_CODE_SESSION_ID"},
	{Name: "claude", Executable: "claude", PathPart: "/@anthropic-ai/claude-code/", SessionEnv: "CLAUDE_CODE_SESSION_ID"},
	{Name: "grok", Executable: "grok", SessionEnv: "GROK_SESSION_ID"},
	{Name: "grok-bot", Executable: "grok-bot"},
	{Name: "codex", Executable: "codex", SessionEnv: "CODEX_THREAD_ID"},
}

// PublishesID reports whether the sessions of a client can be told apart by a variable. It is true
// for a client that is not in the list, because nothing is known about it.
func (r Resolver) PublishesID(client string) bool {
	for _, c := range r.clients() {
		if c.Name == client {
			return c.SessionEnv != ""
		}
	}
	return true
}

var versionSuffix = regexp.MustCompile(`^-v?[0-9][0-9A-Za-z.+_-]*$`)

// interpreters run a client whose program file is a script. The script is their first argument.
var interpreters = map[string]bool{"node": true, "bun": true, "deno": true}

func (c Client) matches(p proc.Process) bool {
	candidates := []string{p.Name, p.Path}
	if len(p.Args) > 0 {
		candidates = append(candidates, p.Args[0])
	}
	if len(p.Args) > 1 && (interpreters[filepath.Base(p.Args[0])] || interpreters[p.Name]) {
		candidates = append(candidates, p.Args[1])
	}
	for _, s := range candidates {
		if s == "" {
			continue
		}
		if rest, ok := strings.CutPrefix(filepath.Base(s), c.Executable); ok && (rest == "" || versionSuffix.MatchString(rest)) {
			return true
		}
		if c.PathPart != "" && strings.Contains(s, c.PathPart) {
			return true
		}
	}
	return false
}

func (r Resolver) recognise(p proc.Process) (Client, bool) {
	for _, c := range r.clients() {
		if c.matches(p) {
			return c, true
		}
	}
	return Client{}, false
}
