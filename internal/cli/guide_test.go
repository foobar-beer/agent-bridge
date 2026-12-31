package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestGuide(t *testing.T) {
	home := t.TempDir()
	if err := os.WriteFile(filepath.Join(home, "config.json"), []byte(`{"owner": "jane"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	s := terminal{t: t, home: home, parent: shell}
	guide := func(code int, args ...string) string {
		t.Helper()
		got, out, errOut := s.run(append([]string{"guide"}, args...)...)
		if got != code {
			t.Fatalf("guide %q: exit code %d, want %d: %s", args, got, code, errOut)
		}
		return out + errOut
	}
	if out := guide(0); !strings.Contains(out, "  grok-bot     Connect Grok Bot\n") {
		t.Errorf("the topics: %s", out)
	}
	if out := guide(0, "disconnect"); !strings.Contains(out, "[3] agent-bridge remove NAME --as jane\n") {
		t.Errorf("the page: %s", out)
	}
	if out := guide(0, "disconnect", "--name", "helper", "--text", "3"); out != "agent-bridge remove helper --as jane\n" {
		t.Errorf("the text alone: %q", out)
	}
	if out := guide(0, "disconnect", "--text", "3", "--json"); !strings.Contains(out, `"text": "agent-bridge remove NAME --as jane"`) || strings.Contains(out, "leave") {
		t.Errorf("JSON: %s", out)
	}
	guide(2, "nothing")
	guide(2, "--text", "1")
	guide(2, "disconnect", "--text", "9")
	guide(2, "disconnect", "--name", "claude")

	// It opens no mailbox and works with a broken configuration too.
	if files, _ := os.ReadDir(home); len(files) != 1 {
		t.Errorf("the directory has %d files", len(files))
	}
	if err := os.WriteFile(filepath.Join(home, "config.json"), []byte(`{`), 0o600); err != nil {
		t.Fatal(err)
	}
	guide(0, "update")
}
