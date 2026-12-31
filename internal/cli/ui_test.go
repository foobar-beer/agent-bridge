package cli

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestTheAppStartsOnlyForAPersonInATerminal(t *testing.T) {
	home := filepath.Join(t.TempDir(), "data")
	for _, c := range []struct {
		name   string
		parent int
		args   []string
		code   int
		want   string
	}{
		{"output into a pipe", shell, nil, 2, "needs a terminal"},
		{"an AI session", inClaude, nil, 3, "does not start inside the AI session of claude"},
		{"JSON", shell, []string{"--json"}, 2, "no JSON output"},
		{"an argument", shell, []string{"t1"}, 2, "unexpected argument"},
	} {
		code, _, errOut := (terminal{t: t, home: home, parent: c.parent}).run(append([]string{"ui"}, c.args...)...)
		if code != c.code || !strings.Contains(errOut, c.want) {
			t.Errorf("%s: exit code %d, want %d with %q: %s", c.name, code, c.code, c.want, errOut)
		}
	}
}
