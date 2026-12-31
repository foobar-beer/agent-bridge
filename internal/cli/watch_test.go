package cli

import (
	"bytes"
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/foobar-beer/agent-bridge/internal/proc"
)

// judged is the process table with one answer for every check.
type judged struct {
	processes
	status proc.Status
}

func (t judged) Check(int, string) proc.Status { return t.status }

func (t judged) PollInterval() time.Duration { return time.Millisecond }

// A lookup that fails once must not end the watcher. The session would not be woken any more.
func TestOnlyAClientThatEndedStopsTheWatcher(t *testing.T) {
	for status, wantEnd := range map[proc.Status]bool{proc.Running: false, proc.Unknown: false, proc.Ended: true} {
		ctx, cancel := context.WithTimeout(t.Context(), 1500*time.Millisecond)
		if wantEnd {
			cancel()
			ctx, cancel = context.WithTimeout(t.Context(), 20*time.Second)
		}
		var out, errOut bytes.Buffer
		home := filepath.Join(t.TempDir(), "data")
		code := Run(ctx, []string{"watch"}, Env{
			Stdout: &out, Stderr: &errOut, Table: judged{machine, status}, PID: shell, Parent: inClaude, Now: time.Now,
			Getenv: func(k string) string {
				return map[string]string{"AGENT_BRIDGE_HOME": home, "CLAUDE_CODE_SESSION_ID": "c1"}[k]
			},
		})
		if ended := ctx.Err() == nil; code != 0 || ended != wantEnd {
			t.Errorf("status %v: exit code %d, ended by itself %v, want %v: %s", status, code, ended, wantEnd, errOut.String())
		}
		cancel()
	}
}
