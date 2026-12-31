package identity

import (
	"errors"
	"fmt"
	"slices"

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
	// Client is the client whose session id is missing.
	Client string
	// Unpublished is true when that client never tells its session id.
	Unpublished bool
}

func (e *UnknownError) Error() string { return e.Reason }

// Resolver finds the session of the nearest client process.
type Resolver struct {
	Table  proc.Table
	Getenv func(string) string
	// Parent is the PID where the search starts, the parent of this program.
	Parent int
	// Extra are the clients that the owner added. They go before the known ones.
	Extra []Client
}

func (r Resolver) clients() []Client { return slices.Concat(r.Extra, Known) }

// Nearest returns the closest ancestor that is a known client.
func (r Resolver) Nearest() (Client, proc.Process, bool) {
	return r.nearest(r.Table.Ancestry(r.Parent))
}

func (r Resolver) nearest(chain []proc.Process) (Client, proc.Process, bool) {
	for _, p := range chain {
		if c, ok := r.recognise(p); ok {
			return c, p, true
		}
	}
	return Client{}, proc.Process{}, false
}

// Session returns the calling session. The environment alone decides nothing: variables are
// inherited, so a session started from another client's shell carries the ids of both. The nearest
// client process says which variable is the right one.
func (r Resolver) Session() (Session, error) {
	chain := r.Table.Ancestry(r.Parent)
	c, p, ok := r.nearest(chain)
	if !ok {
		for _, k := range r.clients() {
			if k.SessionEnv != "" && r.Getenv(k.SessionEnv) != "" {
				return Session{}, &UnknownError{Reason: fmt.Sprintf(
					"%s is set, but no parent process is a known AI client. The variable may be left over from another session", k.SessionEnv)}
			}
		}
		if len(chain) == 0 {
			return Session{}, &UnknownError{Reason: "the parent processes are not visible from here, as in some sandboxes"}
		}
		return Session{}, &UnknownError{Reason: "no parent process is a known AI client", NoSession: true}
	}
	if c.SessionEnv == "" {
		return Session{}, &UnknownError{Reason: fmt.Sprintf("this runs inside %s, which does not tell its session id", c.Name), Client: c.Name, Unpublished: true}
	}
	id := r.Getenv(c.SessionEnv)
	if id == "" {
		return Session{}, &UnknownError{Reason: fmt.Sprintf("this runs inside %s, but %s is not set", c.Name, c.SessionEnv), Client: c.Name}
	}
	return Session{Client: c.Name, ID: id, Process: p}, nil
}

// PlainTerminal reports whether nothing points to an AI session above the caller.
func (r Resolver) PlainTerminal() bool {
	_, err := r.Session()
	var unknown *UnknownError
	return errors.As(err, &unknown) && unknown.NoSession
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
