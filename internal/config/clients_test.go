package config

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/foobar-beer/agent-bridge/internal/identity"
)

func TestClients(t *testing.T) {
	dir := t.TempDir()
	if list, err := Clients(dir); list != nil || err != nil {
		t.Errorf("without a file: %v, %v", list, err)
	}
	for content, ok := range map[string]bool{
		`[{"name": "helper-ai", "executable": "helper", "session_env": "HELPER_SESSION"}]`: true,
		`[{"name": "helper-ai"}]`:                                   false,
		`[{"name": "helper-ai", "executable": "/usr/bin/helper"}]`:  false,
		`[{"name": "helper-ai", "executable": "helper", "x": "y"}]`: false,
		`{`: false,
	} {
		if err := os.WriteFile(filepath.Join(dir, ClientsFile), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		list, err := Clients(dir)
		if ok && (err != nil || len(list) != 1 || list[0] != (identity.Client{Name: "helper-ai", Executable: "helper", SessionEnv: "HELPER_SESSION"})) {
			t.Errorf("%s: %+v, %v", content, list, err)
		}
		var bad *Error
		if !ok && !errors.As(err, &bad) {
			t.Errorf("%s: the error is %v", content, err)
		}
	}
}
