package config

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestHome(t *testing.T) {
	for _, c := range []struct {
		env  map[string]string
		want string
	}{
		{map[string]string{"AGENT_BRIDGE_HOME": "/a", "XDG_DATA_HOME": "/x", "HOME": "/h"}, "/a"},
		{map[string]string{"XDG_DATA_HOME": "/x", "HOME": "/h"}, "/x/agent-bridge"},
		{map[string]string{"XDG_DATA_HOME": "relative", "HOME": "/h"}, "/h/.local/share/agent-bridge"},
		{map[string]string{"HOME": "/h"}, "/h/.local/share/agent-bridge"},
		{nil, ""},
	} {
		got, err := Home(func(k string) string { return c.env[k] })
		if got != c.want || (err != nil) != (c.want == "") {
			t.Errorf("%v: got %q and %v, want %q", c.env, got, err, c.want)
		}
	}
}

func TestLoad(t *testing.T) {
	load := func(text string) (Config, error) {
		dir := t.TempDir()
		if text != "" {
			if err := os.WriteFile(filepath.Join(dir, FileName), []byte(text), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		return Load(dir)
	}
	pause := func(enabled bool, n int, window time.Duration) Pause { return Pause{enabled, n, window} }
	for text, want := range map[string]Config{
		"":   {"owner", pause(true, 20, 10*time.Minute)},
		"{}": {"owner", pause(true, 20, 10*time.Minute)},
		`{"owner": "jane", "pause": {"messages": 5}}`: {"jane", pause(true, 5, 10*time.Minute)},
		`{"pause": {"window": "90s"}}`:                {"owner", pause(true, 20, 90*time.Second)},
		`{"pause": {"enabled": false}}`:               {"owner", pause(false, 20, 10*time.Minute)},
	} {
		if got, err := load(text); err != nil || got != want {
			t.Errorf("%s: got %+v and %v, want %+v", text, got, err, want)
		}
	}
	for _, text := range []string{
		`{"pauze": {}}`, `{"pause": {"messages": 0}}`, `{"pause": {"window": "10"}}`, `{"pause": {"window": "-1m"}}`, `{} {}`, `nonsense`,
	} {
		if _, err := load(text); err == nil {
			t.Errorf("%s is accepted", text)
		}
	}
}
