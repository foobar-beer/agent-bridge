package identity

import (
	"fmt"

	"github.com/foobar-beer/agent-bridge/internal/proc"
)

// Session is one conversation in one client.
type Session struct {
	Client string
	ID     string
	// Process is the client process. It is the zero value when it is not known.
	Process proc.Process
}

// UnknownError says why the calling session cannot be determined.
type UnknownError struct {
	Reason string
	// NoSession is true when nothing points to an AI session. Otherwise there may be one that could
	// not be determined.
	NoSession bool
	// Client is a client that should have published its session id and did not.
	Client string
}

func (e *UnknownError) Error() string { return e.Reason }

// Resolver finds the session of the nearest client process.
type Resolver struct {
	Table  proc.Table
	Getenv func(string) string
	// Parent is the PID where the search starts, the parent of this program.
	Parent int
}

// Nearest returns the closest ancestor that is a known client.
func (r Resolver) Nearest() (Client, proc.Process, bool) {
	for _, p := range r.Table.Ancestry(r.Parent) {
		if c, ok := recognise(p); ok {
			return c, p, true
		}
	}
	return Client{}, proc.Process{}, false
}

// Session returns the calling session. The environment alone decides nothing: variables are
// inherited, so a session started from another client's shell carries the ids of both. The nearest
// client process says which variable is the right one.
func (r Resolver) Session() (Session, error) {
	c, p, ok := r.Nearest()
	if !ok {
		for _, k := range Known {
			if k.SessionEnv != "" && r.Getenv(k.SessionEnv) != "" {
				return Session{}, &UnknownError{Reason: fmt.Sprintf(
					"%s is set, but no parent process is a known AI client, so the variable may be left over from another session", k.SessionEnv)}
			}
		}
		return Session{}, &UnknownError{Reason: "no parent process is a known AI client", NoSession: true}
	}
	if c.SessionEnv == "" {
		return Session{}, &UnknownError{Reason: fmt.Sprintf("this runs inside %s, which does not tell its session id", c.Name)}
	}
	id := r.Getenv(c.SessionEnv)
	if id == "" {
		return Session{}, &UnknownError{Reason: fmt.Sprintf("this runs inside %s, but %s is not set", c.Name, c.SessionEnv), Client: c.Name}
	}
	return Session{Client: c.Name, ID: id, Process: p}, nil
}

// Explicit returns the session a hook names itself. The client process is filled in when the nearest
// client is the named one.
func (r Resolver) Explicit(client, id string) Session {
	s := Session{Client: client, ID: id}
	if c, p, ok := r.Nearest(); ok && c.Name == client {
		s.Process = p
	}
	return s
}
