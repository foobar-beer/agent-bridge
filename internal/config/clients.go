package config

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/foobar-beer/agent-bridge/internal/identity"
)

// ClientsFile lists AI clients that the program does not know. It is a file of its own, because an older
// program refuses a new key in FileName.
const ClientsFile = "clients.json"

// Clients reads ClientsFile in dir. A missing file means none.
func Clients(dir string) ([]identity.Client, error) {
	path := filepath.Join(dir, ClientsFile)
	raw, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, &Error{err.Error()}
	}
	var file []struct {
		Name       string `json:"name"`
		Executable string `json:"executable"`
		SessionEnv string `json:"session_env"`
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&file); err != nil {
		return nil, &Error{fmt.Sprintf("%s: %v", path, err)}
	}
	var list []identity.Client
	for _, c := range file {
		if c.Name == "" || c.Executable == "" || strings.Contains(c.Executable, "/") {
			return nil, &Error{fmt.Sprintf("%s: every client needs a name and an executable, which is the name of its program without a path", path)}
		}
		list = append(list, identity.Client{Name: c.Name, Executable: c.Executable, SessionEnv: c.SessionEnv})
	}
	return list, nil
}
