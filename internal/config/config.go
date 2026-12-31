// Package config finds the data directory and reads the optional configuration file in it.
package config

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"time"

	"github.com/foobar-beer/agent-bridge/internal/app"
)

// FileName is the configuration file inside the data directory.
const FileName = "config.json"

// Error is a configuration that cannot be used.
type Error struct{ Message string }

func (e *Error) Error() string { return e.Message }

// Errorf describes what is wrong with the configuration file in dir.
func Errorf(dir, format string, args ...any) error {
	return &Error{fmt.Sprintf("%s: %s", filepath.Join(dir, FileName), fmt.Sprintf(format, args...))}
}

// Config is what the owner can set.
type Config struct {
	// Owner is the member name of the human owner.
	Owner string
	// Pause is the runaway protection.
	Pause Pause
}

// Pause says when a thread without the owner stops waking its participants.
type Pause struct {
	Enabled  bool
	Messages int
	Window   time.Duration
}

// Default is the configuration without a file.
func Default() Config {
	return Config{
		Owner: "owner",
		Pause: Pause{Enabled: true, Messages: 20, Window: 10 * time.Minute},
	}
}

// Home returns the data directory: the program's own variable, then XDG_DATA_HOME, then
// ~/.local/share. A relative XDG_DATA_HOME is ignored, as the XDG specification asks.
func Home(getenv func(string) string) (string, error) {
	if dir := getenv(app.Env("HOME")); dir != "" {
		return filepath.Abs(dir)
	}
	if dir := getenv("XDG_DATA_HOME"); filepath.IsAbs(dir) {
		return filepath.Join(dir, app.Name), nil
	}
	home := getenv("HOME")
	if !filepath.IsAbs(home) {
		return "", fmt.Errorf("cannot find the data directory: set HOME or %s", app.Env("HOME"))
	}
	return filepath.Join(home, ".local", "share", app.Name), nil
}

// Load reads the configuration file in dir. A missing file means the defaults. An unknown key is an
// error, because a misspelled limit that is silently ignored would look like it works.
func Load(dir string) (Config, error) {
	cfg := Default()
	raw, err := os.ReadFile(filepath.Join(dir, FileName))
	if errors.Is(err, fs.ErrNotExist) {
		return cfg, nil
	}
	if err != nil {
		return cfg, Errorf(dir, "cannot be read: %v", err)
	}

	var file struct {
		Owner *string `json:"owner"`
		Pause *struct {
			Enabled  *bool   `json:"enabled"`
			Messages *int    `json:"messages"`
			Window   *string `json:"window"`
		} `json:"pause"`
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&file); err != nil {
		return cfg, Errorf(dir, "%v", err)
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return cfg, Errorf(dir, "unexpected text after the configuration")
	}

	if file.Owner != nil {
		cfg.Owner = *file.Owner
	}
	if p := file.Pause; p != nil {
		if p.Enabled != nil {
			cfg.Pause.Enabled = *p.Enabled
		}
		if p.Messages != nil {
			if *p.Messages < 1 {
				return cfg, Errorf(dir, `pause.messages must be at least 1, use "enabled": false to switch the limit off`)
			}
			cfg.Pause.Messages = *p.Messages
		}
		if p.Window != nil {
			d, err := time.ParseDuration(*p.Window)
			if err != nil || d <= 0 {
				return cfg, Errorf(dir, `pause.window %q is not a duration such as "10m"`, *p.Window)
			}
			cfg.Pause.Window = d
		}
	}
	return cfg, nil
}
