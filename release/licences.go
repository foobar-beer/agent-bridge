package main

import (
	_ "embed"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

// licencesName starts with LICENSE, because Homebrew keeps such a file with the installed program.
const licencesName = "LICENSE-THIRD-PARTY.txt"

var (
	licenceFile = regexp.MustCompile(`(?i)^(un)?(licen[cs]e|copying|copyright)([-_.].*)?$`)
	noticeFile  = regexp.MustCompile(`(?i)^(notice|patents)([-_.].*)?$`)
)

// unicodeData lists the modules with tables that were made from the data files of Unicode. Their own
// licence files do not contain the licence of that data.
var unicodeData = []string{
	"Go standard library",                  // unicode
	"github.com/clipperhouse/displaywidth", // trie.go
	"github.com/clipperhouse/uax29/v2",     // graphemes/trie.go
	"github.com/mattn/go-runewidth",        // runewidth_table.go
	"github.com/rivo/uniseg",               // *properties.go, eastasianwidth.go
	"modernc.org/sqlite",                   // the tokenizer of FTS5
}

// It comes from https://www.unicode.org/license.txt.
//
//go:embed UNICODE-LICENSE.txt
var unicodeLicence string

// linkedPackage is one package of the program that comes from somebody else.
type linkedPackage struct {
	// module is the name and the version of what the package belongs to and root its directory.
	module, root string
	dir          string
}

// linkedPackages lists what the program for one platform is built from. The build before has put all of
// it into the module cache, so this needs no network.
func linkedPackages(platform string) ([]linkedPackage, error) {
	env := append(buildEnv(platform), "GOPROXY=off")
	std, err := output(env, "go", "env", "GOVERSION", "GOROOT")
	if err != nil {
		return nil, err
	}
	version, goroot, _ := strings.Cut(std, "\n")
	list, err := output(env, "go", "list", "-deps", "-f",
		"{{if .Standard}}\t\t{{.Dir}}{{else if not .Module.Main}}{{.Module.Path}} {{.Module.Version}}\t{{.Module.Dir}}\t{{.Dir}}{{end}}", module)
	if err != nil {
		return nil, err
	}
	var packages []linkedPackage
	for line := range strings.Lines(list) {
		fields := strings.Split(strings.TrimSuffix(line, "\n"), "\t")
		if len(fields) != 3 {
			continue
		}
		p := linkedPackage{module: fields[0], root: fields[1], dir: fields[2]}
		if p.module == "" {
			p.module, p.root = "Go standard library "+version, goroot
		}
		packages = append(packages, p)
	}
	return packages, nil
}

// licences returns one text with the licences and notices of all packages. They are searched in the
// directory of each package and in every one above it up to the root of its module, because a
// directory with code from somewhere else can have a licence of its own.
func licences(title string, packages []linkedPackage) (string, error) {
	texts := map[string]map[string]string{}
	for _, p := range packages {
		if texts[p.module] == nil {
			texts[p.module] = map[string]string{}
		}
		licensed := false
		for dir := p.dir; ; dir = filepath.Dir(dir) {
			below, err := filepath.Rel(p.root, dir)
			if err != nil || !filepath.IsLocal(below) {
				return "", fmt.Errorf("%s is not in %s, the directory of %s", p.dir, p.root, p.module)
			}
			entries, err := os.ReadDir(dir)
			if err != nil {
				return "", err
			}
			for _, e := range entries {
				isLicence := licenceFile.MatchString(e.Name())
				if e.IsDir() || filepath.Ext(e.Name()) == ".go" || !isLicence && !noticeFile.MatchString(e.Name()) {
					continue
				}
				data, err := os.ReadFile(filepath.Join(dir, e.Name()))
				if err != nil {
					return "", err
				}
				text := strings.TrimSpace(string(data))
				if text == "" {
					continue
				}
				texts[p.module][filepath.ToSlash(filepath.Join(below, e.Name()))] = text
				licensed = licensed || isLicence
			}
			if below == "." {
				break
			}
		}
		if !licensed {
			return "", fmt.Errorf("%s has no licence file for %s", p.module, p.dir)
		}
	}

	var b strings.Builder
	fmt.Fprintf(&b, "%s contains the software below. Its own licence is in the file LICENSE.\n\n", title)
	modules := slices.Sorted(maps.Keys(texts))
	var withUnicode []string
	for _, m := range modules {
		fmt.Fprintf(&b, "  %s\n", m)
		if name := m[:strings.LastIndexByte(m, ' ')]; slices.Contains(unicodeData, name) {
			withUnicode = append(withUnicode, m)
		}
	}
	for _, m := range modules {
		fmt.Fprintf(&b, "\n%s\n%s\n", strings.Repeat("=", 100), m)
		for _, name := range slices.Sorted(maps.Keys(texts[m])) {
			fmt.Fprintf(&b, "\n---- %s ----\n\n%s\n", name, texts[m][name])
		}
	}
	if len(withUnicode) > 0 {
		fmt.Fprintf(&b, "\n%s\nUnicode data\n\nThe licence below is for the Unicode data in %s.\n\n%s\n",
			strings.Repeat("=", 100), strings.Join(withUnicode, ", "), strings.TrimSpace(unicodeLicence))
	}
	return b.String(), nil
}
