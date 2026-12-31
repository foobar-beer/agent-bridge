// Package app holds the name of the program. Everything that depends on the name (help texts, the
// data directory, environment variables) derives it from here, so a rename touches one line.
package app

import (
	"runtime/debug"
	"strings"
)

// Name is the program name as the user types it.
const Name = "agent-bridge"

// Version is the tag of a release, for example v1.2.3. The program in release/ sets it with -ldflags.
var Version = ""

// Env returns the full name of a program specific environment variable, for example
// AGENT_BRIDGE_HOME for "HOME".
func Env(suffix string) string {
	return strings.ToUpper(strings.ReplaceAll(Name, "-", "_")) + "_" + suffix
}

// Build describes the running binary.
type Build struct {
	Version string `json:"version"`
	Commit  string `json:"commit,omitempty"`
	Go      string `json:"go"`
}

// BuildInfo combines the release version with what the Go toolchain recorded. A build without a
// release version has the version that Go derives from the tag or the commit.
func BuildInfo() Build {
	b := Build{Version: Version}
	info, ok := debug.ReadBuildInfo()
	if ok {
		b.Go = info.GoVersion
		for _, s := range info.Settings {
			if s.Key == "vcs.revision" {
				b.Commit = s.Value
			}
		}
		if b.Version == "" && info.Main.Version != "(devel)" {
			b.Version = info.Main.Version
		}
	}
	if b.Version == "" {
		b.Version = "dev"
	}
	return b
}
