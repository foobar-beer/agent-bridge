// Command release writes the files of a GitHub release into dist: one archive per platform, their
// checksums and the Homebrew formula. The same commit and Go version give the same bytes everywhere.
package main

import (
	"archive/tar"
	"compress/gzip"
	"crypto/sha256"
	_ "embed"
	"flag"
	"fmt"
	"io"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"text/template"
	"time"

	"github.com/foobar-beer/agent-bridge/internal/app"
)

const (
	module    = "github.com/foobar-beer/agent-bridge"
	checksums = "checksums.txt"
)

// Every platform is "os-arch", the way it appears in the name of an archive.
var platforms = []string{"darwin-amd64", "darwin-arm64", "linux-amd64", "linux-arm64"}

var validTag = regexp.MustCompile(`^v[0-9]+\.[0-9]+\.[0-9]+(-[0-9A-Za-z.-]+)?$`)

func main() {
	tag := flag.String("tag", "", "the `version` to build, for example v1.2.3")
	out := flag.String("out", "dist", "the `directory` for the files, which must be empty or missing")
	flag.Parse()
	if err := run(*tag, *out); err != nil {
		fmt.Fprintln(os.Stderr, "release:", err)
		os.Exit(1)
	}
}

func run(tag, out string) error {
	if !validTag.MatchString(tag) {
		return fmt.Errorf("%q is not a version such as v1.2.3", tag)
	}
	if err := os.MkdirAll(out, 0o755); err != nil {
		return err
	}
	if old, err := os.ReadDir(out); err != nil {
		return err
	} else if len(old) > 0 {
		return fmt.Errorf("%s is not empty", out)
	}
	sums := map[string]string{}
	for _, p := range platforms {
		sum, err := build(tag, p, out)
		if err != nil {
			return fmt.Errorf("%s: %w", p, err)
		}
		sums[archiveName(tag, p)] = sum
	}
	if err := os.WriteFile(filepath.Join(out, checksums), []byte(checksumFile(sums)), 0o644); err != nil {
		return err
	}
	formula, err := formula(tag, sums)
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(out, "agentbridge.rb"), []byte(formula), 0o644)
}

// baseName is the name of an archive without its suffix and of the only directory in it.
func baseName(tag, platform string) string { return app.Name + "-" + tag + "-" + platform }

func archiveName(tag, platform string) string { return baseName(tag, platform) + ".tar.gz" }

// build compiles the program for one platform, packs it and returns the checksum of the archive.
func build(tag, platform, out string) (string, error) {
	tmp, err := os.MkdirTemp("", "agent-bridge-release-")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(tmp)
	binary := filepath.Join(tmp, app.Name)
	cmd := exec.Command("go", "build", "-trimpath", "-buildvcs=true",
		"-ldflags", "-s -w -X "+module+"/internal/app.Version="+tag, "-o", binary, module)
	cmd.Env = buildEnv(platform)
	cmd.Stderr = os.Stderr
	if err := cmd.Run(); err != nil {
		return "", err
	}
	packages, err := linkedPackages(platform)
	if err != nil {
		return "", err
	}
	text, err := licences(app.Name+" "+tag+" for "+platform, packages)
	if err != nil {
		return "", err
	}
	thirdParty := filepath.Join(tmp, licencesName)
	if err := os.WriteFile(thirdParty, []byte(text), 0o644); err != nil {
		return "", err
	}
	root, err := output(nil, "go", "list", "-m", "-f", "{{.Dir}}")
	if err != nil {
		return "", err
	}
	commit, err := output(nil, "git", "-C", root, "log", "-1", "--format=%ct")
	if err != nil {
		return "", err
	}
	seconds, err := strconv.ParseInt(commit, 10, 64)
	if err != nil {
		return "", err
	}

	f, err := os.Create(filepath.Join(out, archiveName(tag, platform)))
	if err != nil {
		return "", err
	}
	defer f.Close()
	hash := sha256.New()
	files := []string{binary, filepath.Join(root, "LICENSE"), thirdParty, filepath.Join(root, "README.md")}
	if err := pack(io.MultiWriter(f, hash), baseName(tag, platform), time.Unix(seconds, 0), files); err != nil {
		return "", err
	}
	return fmt.Sprintf("%x", hash.Sum(nil)), f.Close()
}

// buildEnv is the environment of every go command that has to see the program as it is built.
func buildEnv(platform string) []string {
	goos, goarch, _ := strings.Cut(platform, "-")
	return append(os.Environ(), "CGO_ENABLED=0", "GOOS="+goos, "GOARCH="+goarch, "GOFLAGS=")
}

func output(env []string, name string, args ...string) (string, error) {
	cmd := exec.Command(name, args...)
	cmd.Env = env
	out, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("%s %s: %w", name, strings.Join(args, " "), err)
	}
	return strings.TrimSpace(string(out)), nil
}

// pack writes the files into one directory of a tar.gz. The first file is the program. Owner, mode
// and time are fixed, so nothing of the building machine gets into the archive.
func pack(w io.Writer, dir string, modified time.Time, files []string) error {
	gz, err := gzip.NewWriterLevel(w, gzip.BestCompression)
	if err != nil {
		return err
	}
	tw := tar.NewWriter(gz)
	for i, name := range files {
		data, err := os.ReadFile(name)
		if err != nil {
			return err
		}
		mode := int64(0o644)
		if i == 0 {
			mode = 0o755
		}
		h := &tar.Header{Name: dir + "/" + filepath.Base(name), Mode: mode, Size: int64(len(data)), ModTime: modified, Format: tar.FormatUSTAR}
		if err := tw.WriteHeader(h); err != nil {
			return err
		}
		if _, err := tw.Write(data); err != nil {
			return err
		}
	}
	if err := tw.Close(); err != nil {
		return err
	}
	return gz.Close()
}

// checksumFile has the format of sha256sum.
func checksumFile(sums map[string]string) string {
	var b strings.Builder
	for _, name := range slices.Sorted(maps.Keys(sums)) {
		fmt.Fprintf(&b, "%s  %s\n", sums[name], name)
	}
	return b.String()
}

//go:embed agentbridge.rb.tmpl
var formulaTemplate string

func formula(tag string, sums map[string]string) (string, error) {
	t, err := template.New("formula").Funcs(template.FuncMap{
		"version": func() string { return strings.TrimPrefix(tag, "v") },
		"url": func(platform string) string {
			return "https://" + module + "/releases/download/" + tag + "/" + archiveName(tag, platform)
		},
		"sha256": func(platform string) (string, error) {
			sum := sums[archiveName(tag, platform)]
			if sum == "" {
				return "", fmt.Errorf("no checksum for %s", platform)
			}
			return sum, nil
		},
	}).Parse(formulaTemplate)
	if err != nil {
		return "", err
	}
	var b strings.Builder
	err = t.Execute(&b, nil)
	return b.String(), err
}
