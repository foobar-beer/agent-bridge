package main

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"debug/buildinfo"
	"io"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	// The go command builds the program, which the test cache does not see. This import makes a change
	// of the program run these tests again.
	_ "github.com/foobar-beer/agent-bridge/internal/cli"
)

var host = runtime.GOOS + "-" + runtime.GOARCH

func TestTheArchiveHoldsTheProgramWithItsTag(t *testing.T) {
	t.Parallel()
	first, second := t.TempDir(), t.TempDir()
	const tag = "v1.2.3-rc.1"
	sum, err := build(tag, host, first)
	if err != nil {
		t.Fatal(err)
	}
	if again, err := build(tag, host, second); err != nil || again != sum {
		t.Errorf("a second build has the checksum %s, %v, the first has %s", again, err, sum)
	}

	archive := filepath.Join(first, "agent-bridge-"+tag+"-"+host+".tar.gz")
	files := untar(t, archive, first)
	dir := "agent-bridge-" + tag + "-" + host + "/"
	want := map[string]os.FileMode{dir + "agent-bridge": 0o755, dir + "LICENSE": 0o644, dir + "LICENSE-THIRD-PARTY.txt": 0o644, dir + "README.md": 0o644}
	if !maps.Equal(files, want) {
		t.Errorf("the archive has %v, want %v", files, want)
	}
	out, err := exec.Command(filepath.Join(first, dir, "agent-bridge"), "version").CombinedOutput()
	if string(out) != "agent-bridge "+tag+"\n" {
		t.Errorf("version printed %q, %v", out, err)
	}

	// The program itself says what was linked into it.
	info, err := buildinfo.ReadFile(filepath.Join(first, dir, "agent-bridge"))
	if err != nil {
		t.Fatal(err)
	}
	modules := []string{"Go standard library " + info.GoVersion}
	for _, m := range info.Deps {
		modules = append(modules, m.Path+" "+m.Version)
	}
	text, err := os.ReadFile(filepath.Join(first, dir, "LICENSE-THIRD-PARTY.txt"))
	if err != nil {
		t.Fatal(err)
	}
	var listed []string
	for _, section := range strings.Split(string(text), "\n"+strings.Repeat("=", 100)+"\n")[1:] {
		name, _, _ := strings.Cut(section, "\n")
		listed = append(listed, name)
	}
	slices.Sort(modules)
	modules = append(modules, "Unicode data")
	if !slices.Equal(listed, modules) {
		t.Errorf("there are licences for\n%s\nand the program contains\n%s", strings.Join(listed, "\n"), strings.Join(modules, "\n"))
	}
}

func TestEveryPlatformHasAllLicences(t *testing.T) {
	t.Parallel()
	for _, p := range platforms {
		packages, err := linkedPackages(p)
		if err != nil {
			t.Fatal(err)
		}
		text, err := licences("", packages)
		if err != nil {
			t.Errorf("%s: %v", p, err)
		}
		for _, want := range []string{"\nmodernc.org/sqlite v", "Copyright 2009 The Go Authors.", "UNICODE LICENSE V3"} {
			if !strings.Contains(text, want) {
				t.Errorf("the licences for %s have no %q", p, want)
			}
		}
	}
}

func TestLicencesAndNoticesOfAModuleAreCollected(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	for name, text := range map[string]string{
		"LICENSE.txt": "the licence", "NOTICE": "the notice", "license.go": "source", "README.md": "readme",
		"copied/COPYING": "another licence", "copied/x.go": "source", "unused/LICENSE": "unused licence",
	} {
		write(t, filepath.Join(root, name), text, 0o644)
	}
	m := "example.com/m v1.0.0"
	got, err := licences("The program", []linkedPackage{{m, root, filepath.Join(root, "copied")}})
	if err != nil {
		t.Fatal(err)
	}
	want := "The program contains the software below. Its own licence is in the file LICENSE.\n\n  " + m + "\n\n" +
		strings.Repeat("=", 100) + "\n" + m + "\n\n---- LICENSE.txt ----\n\nthe licence\n\n---- NOTICE ----\n\nthe notice\n" +
		"\n---- copied/COPYING ----\n\nanother licence\n"
	if got != want {
		t.Errorf("got\n%s\nwant\n%s", got, want)
	}
}

func TestTheUnicodeLicenceNamesOnlyLinkedModules(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	write(t, filepath.Join(root, "LICENSE"), "the licence", 0o644)
	for modules, want := range map[string]string{
		"example.com/m v1.0.0,github.com/rivo/uniseg v0.4.7": "for the Unicode data in github.com/rivo/uniseg v0.4.7.\n\nUNICODE LICENSE V3\n",
		"example.com/m v1.0.0":                               "",
	} {
		var packages []linkedPackage
		for m := range strings.SplitSeq(modules, ",") {
			packages = append(packages, linkedPackage{m, root, root})
		}
		text, err := licences("", packages)
		if err != nil {
			t.Fatal(err)
		}
		if want == "" && strings.Contains(strings.ToLower(text), "unicode") || !strings.Contains(text, want) {
			t.Errorf("%s: want %q in\n%s", modules, want, text)
		}
	}
}

func TestAModuleWithoutALicenceStopsTheBuild(t *testing.T) {
	t.Parallel()
	for name, text := range map[string]string{"NOTICE": "only a notice", "LICENSE": " \n"} {
		root := t.TempDir()
		write(t, filepath.Join(root, name), text, 0o644)
		_, err := licences("", []linkedPackage{{"example.com/m v1.0.0", root, root}})
		if err == nil || !strings.Contains(err.Error(), "example.com/m v1.0.0 has no licence") {
			t.Errorf("with %s %q the error is %v", name, text, err)
		}
	}
}

// untar unpacks an archive into dir and returns the names and modes in it.
func untar(t *testing.T, archive, dir string) map[string]os.FileMode {
	t.Helper()
	data, err := os.ReadFile(archive)
	if err != nil {
		t.Fatal(err)
	}
	gz, err := gzip.NewReader(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	files := map[string]os.FileMode{}
	for tr := tar.NewReader(gz); ; {
		h, err := tr.Next()
		if err == io.EOF {
			return files
		}
		if err != nil {
			t.Fatal(err)
		}
		files[h.Name] = h.FileInfo().Mode()
		body, err := io.ReadAll(tr)
		if err != nil {
			t.Fatal(err)
		}
		write(t, filepath.Join(dir, h.Name), string(body), files[h.Name])
	}
}

func write(t *testing.T, name, content string, mode os.FileMode) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(name), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(name, []byte(content), mode); err != nil {
		t.Fatal(err)
	}
}

func TestATagThatIsNoVersionIsRefused(t *testing.T) {
	t.Parallel()
	for _, tag := range []string{"", "1.2.3", "v1", "v1.2", "v1.2.3/x", "vnext"} {
		out := filepath.Join(t.TempDir(), "dist")
		if err := run(tag, out); err == nil {
			t.Errorf("%q was accepted", tag)
		}
		if _, err := os.Stat(out); err == nil {
			t.Errorf("%q created files", tag)
		}
	}
}

func TestOldFilesAreNotMixedIntoARelease(t *testing.T) {
	t.Parallel()
	out := t.TempDir()
	write(t, filepath.Join(out, "old.tar.gz"), "", 0o644)
	if err := run("v1.2.3", out); err == nil || !strings.Contains(err.Error(), "not empty") {
		t.Errorf("run returned %v", err)
	}
}

func TestTheFormulaInstallsTheCommandFromTheRelease(t *testing.T) {
	t.Parallel()
	sums := map[string]string{}
	for i, p := range platforms {
		sums[archiveName("v1.2.3", p)] = strings.Repeat(string(rune('a'+i)), 64)
	}
	f, err := formula("v1.2.3", sums)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"class Agentbridge < Formula\n", "  version \"1.2.3\"\n", `bin.install "agent-bridge"`} {
		if !strings.Contains(f, want) {
			t.Errorf("the formula has no %s", want)
		}
	}

	// Every address stands in the block of its system and processor, followed by its checksum.
	block := regexp.MustCompile(`on_(macos|linux|arm|intel) do|url "(.*)"\n\s*sha256 "(.*)"`)
	names := map[string]string{"macos": "darwin", "linux": "linux", "arm": "arm64", "intel": "amd64"}
	var system string
	var seen []string
	for _, m := range block.FindAllStringSubmatch(f, -1) {
		switch m[1] {
		case "macos", "linux":
			system = names[m[1]]
		case "arm", "intel":
			seen = append(seen, system+"-"+names[m[1]])
		default:
			archive := "agent-bridge-v1.2.3-" + seen[len(seen)-1] + ".tar.gz"
			if want := "https://github.com/foobar-beer/agent-bridge/releases/download/v1.2.3/" + archive; m[2] != want || m[3] != sums[archive] {
				t.Errorf("%s has %s with %s", seen[len(seen)-1], m[2], m[3])
			}
		}
	}
	slices.Sort(seen)
	if !slices.Equal(seen, platforms) {
		t.Errorf("the formula covers %v, want %v", seen, platforms)
	}

	if ruby, err := exec.LookPath("ruby"); err == nil {
		cmd := exec.Command(ruby, "-c")
		cmd.Stdin = strings.NewReader(f)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Errorf("ruby -c: %v\n%s", err, out)
		}
	}

	delete(sums, archiveName("v1.2.3", "linux-arm64"))
	if _, err := formula("v1.2.3", sums); err == nil {
		t.Error("a formula without a checksum was written")
	}
}

func TestChecksumsAreReadBySha256sum(t *testing.T) {
	t.Parallel()
	got := checksumFile(map[string]string{"b.tar.gz": "22", "a.tar.gz": "11"})
	if want := "11  a.tar.gz\n22  b.tar.gz\n"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

// stubArchive is a small archive with the layout of a real one. Its program is a script.
func stubArchive(t *testing.T, tag, platform, script string) []byte {
	t.Helper()
	dir := t.TempDir()
	var files []string
	for name, content := range map[string]string{"agent-bridge": script, "README.md": "readme\n"} {
		write(t, filepath.Join(dir, name), content, 0o755)
		files = append(files, filepath.Join(dir, name))
	}
	slices.Sort(files)
	slices.Reverse(files)
	var b bytes.Buffer
	if err := pack(&b, baseName(tag, platform), time.Unix(0, 0), files); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}
