package main

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"maps"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

const (
	repoPath = "/foobar-beer/agent-bridge"
	token    = "ghp_secretOfTheUser"
	storage  = "release-assets.githubusercontent.com"
)

// github plays the three hosts of GitHub that a download talks to. curl reads the address and the
// certificate from the .curlrc in the test's HOME, so the script runs unchanged with its real URLs
// and no connection can leave the machine.
type github struct {
	*httptest.Server
	private bool
	// cut breaks off the download of this file in the middle.
	cut string
	// newest is empty when there is no release or only a pre-release.
	newest   string
	releases map[string]map[string][]byte

	mu sync.Mutex
	// requests has "host path" of every request and authorized those that carried a token.
	requests, authorized []string
}

func (g *github) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	g.mu.Lock()
	g.requests = append(g.requests, r.Host+" "+r.URL.Path)
	if r.Header.Get("Authorization") != "" {
		g.authorized = append(g.authorized, r.Host+" "+r.URL.Path)
	}
	g.mu.Unlock()
	switch r.Host {
	case "github.com":
		g.website(w, r)
	case "api.github.com":
		g.api(w, r)
	case storage:
		g.store(w, r)
	default:
		http.Error(w, "unexpected host "+r.Host, http.StatusTeapot)
	}
}

func (g *github) website(w http.ResponseWriter, r *http.Request) {
	path, ok := strings.CutPrefix(r.URL.Path, repoPath+"/releases")
	if !ok || g.private {
		http.NotFound(w, r)
		return
	}
	if path == "/latest" {
		// Without a release, or with pre-releases only, the real website shows the list.
		if g.newest != "" {
			path = "/tag/" + g.newest
		} else {
			path = ""
		}
		http.Redirect(w, r, repoPath+"/releases"+path, http.StatusFound)
		return
	}
	if file, ok := strings.CutPrefix(path, "/download/"); ok {
		tag, name, _ := strings.Cut(file, "/")
		if g.releases[tag][name] == nil {
			http.NotFound(w, r)
			return
		}
		http.Redirect(w, r, "https://"+storage+"/"+file, http.StatusFound)
	}
}

// api answers like the REST API, in compact JSON and with the keys in the order of the real one.
func (g *github) api(w http.ResponseWriter, r *http.Request) {
	path, ok := strings.CutPrefix(r.URL.Path, "/repos"+repoPath+"/releases/")
	if !ok || r.Header.Get("Authorization") != "Bearer "+token {
		http.NotFound(w, r)
		return
	}
	var assets []string
	for _, tag := range slices.Sorted(maps.Keys(g.releases)) {
		for _, name := range slices.Sorted(maps.Keys(g.releases[tag])) {
			assets = append(assets, tag+"/"+name)
		}
	}
	if id, ok := strings.CutPrefix(path, "assets/"); ok {
		n, err := strconv.Atoi(id)
		if err != nil || n >= len(assets) || r.Header.Get("Accept") != "application/octet-stream" {
			http.NotFound(w, r)
			return
		}
		http.Redirect(w, r, "https://"+storage+"/"+assets[n], http.StatusFound)
		return
	}
	tag := g.newest
	if path != "latest" {
		tag = strings.TrimPrefix(path, "tags/")
	}
	if g.releases[tag] == nil {
		http.NotFound(w, r)
		return
	}
	type user struct {
		Login string `json:"login"`
		URL   string `json:"url"`
	}
	type asset struct {
		URL      string `json:"url"`
		ID       int    `json:"id"`
		Name     string `json:"name"`
		Label    string `json:"label"`
		Uploader user   `json:"uploader"`
		Browser  string `json:"browser_download_url"`
	}
	bot := user{"bot", "https://api.github.com/users/bot"}
	var list []asset
	for i, file := range assets {
		if name, ok := strings.CutPrefix(file, tag+"/"); ok {
			list = append(list, asset{"https://api.github.com/repos" + repoPath + "/releases/assets/" + strconv.Itoa(i), i, name, "", bot, "https://github.com/x"})
		}
	}
	json.NewEncoder(w).Encode(struct {
		URL    string  `json:"url"`
		Author user    `json:"author"`
		Tag    string  `json:"tag_name"`
		Name   string  `json:"name"`
		Assets []asset `json:"assets"`
		Body   string  `json:"body"`
	}{"https://api.github.com/x", bot, tag, "Release " + tag, list, `{"url": "https://example.com", "name": "checksums.txt"}`})
}

func (g *github) store(w http.ResponseWriter, r *http.Request) {
	// The real storage refuses a request that carries a second authorization.
	if r.Header.Get("Authorization") != "" {
		http.Error(w, "only one auth mechanism allowed", http.StatusBadRequest)
		return
	}
	tag, name, _ := strings.Cut(strings.TrimPrefix(r.URL.Path, "/"), "/")
	data := g.releases[tag][name]
	w.Header().Set("Content-Length", strconv.Itoa(len(data)))
	if name == g.cut {
		data = data[:len(data)/2]
	}
	w.Write(data)
}

// machine is a user's computer: a HOME, a PATH with nothing but the tools the script needs and the
// GitHub it talks to.
type machine struct {
	t                     *testing.T
	home, tools, tmp, out string
	github                *github
	env                   []string
}

// tools is everything install.sh may use. The sysctl call may fail.
var tools = []string{"awk", "cat", "chmod", "curl", "cut", "gzip", "mkdir", "mktemp", "mv", "rm", "sha256sum", "shasum", "tar", "tr", "uname"}

func newMachine(t *testing.T) *machine {
	t.Helper()
	t.Parallel()
	dir := t.TempDir()
	m := &machine{t: t, home: filepath.Join(dir, "home"), tools: filepath.Join(dir, "tools"), tmp: filepath.Join(dir, "tmp")}
	for _, d := range []string{m.home, m.tools, m.tmp} {
		if err := os.Mkdir(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range tools {
		if path, err := exec.LookPath(name); err == nil {
			// The log of all command lines shows whether a token was on one of them.
			// The tool itself gets the PATH of the test run, because it may be a wrapper too.
			m.tool(name, "echo \""+name+" $*\" >>'"+dir+"/commands'\nPATH='"+os.Getenv("PATH")+"' exec '"+path+"' \"$@\"")
		}
	}
	m.github = &github{newest: "v1.2.3", releases: map[string]map[string][]byte{}}
	for _, tag := range []string{"v1.2.3", "v1.1.0"} {
		m.release(tag, func(platform string) string {
			return "#!/bin/sh\necho agent-bridge " + tag + " for " + platform + "\n"
		})
	}
	m.serve()
	return m
}

func (m *machine) tool(name, script string) {
	write(m.t, filepath.Join(m.tools, name), "#!/bin/sh\n"+script+"\n", 0o755)
}

// release puts a release with four archives on the server.
func (m *machine) release(tag string, program func(platform string) string) {
	files, sums := map[string][]byte{}, map[string]string{}
	for _, p := range platforms {
		data := stubArchive(m.t, tag, p, program(p))
		files[archiveName(tag, p)] = data
		sums[archiveName(tag, p)] = fmt.Sprintf("%x", sha256.Sum256(data))
	}
	files[checksums] = []byte(checksumFile(sums))
	m.github.releases[tag] = files
}

func (m *machine) serve() {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		m.t.Fatal(err)
	}
	template := &x509.Certificate{
		SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "github.com"},
		DNSNames:  []string{"github.com", "api.github.com", storage},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(24 * time.Hour),
		KeyUsage: x509.KeyUsageDigitalSignature | x509.KeyUsageCertSign, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		BasicConstraintsValid: true, IsCA: true,
	}
	cert, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		m.t.Fatal(err)
	}
	m.github.Server = httptest.NewUnstartedServer(m.github)
	m.github.TLS = &tls.Config{Certificates: []tls.Certificate{{Certificate: [][]byte{cert}, PrivateKey: key}}}
	m.github.StartTLS()
	m.t.Cleanup(m.github.Close)

	ca := filepath.Join(filepath.Dir(m.home), "ca.pem")
	write(m.t, ca, string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: cert})), 0o644)
	_, port, _ := net.SplitHostPort(m.github.Listener.Addr().String())
	// An empty host and port match every address.
	write(m.t, filepath.Join(m.home, ".curlrc"), "connect-to = \"::127.0.0.1:"+port+"\"\ncacert = \""+ca+"\"\n", 0o644)
}

// gh puts a GitHub command line on the PATH that knows the same releases.
func (m *machine) gh(loggedIn bool) {
	dir := filepath.Join(filepath.Dir(m.home), "gh")
	for tag, files := range m.github.releases {
		for name, data := range files {
			write(m.t, filepath.Join(dir, tag, name), string(data), 0o644)
		}
	}
	login := ""
	if !loggedIn {
		login = "echo 'To get started with GitHub CLI, please run:  gh auth login' >&2; exit 4"
	}
	m.tool("gh", `echo "gh $*" >>'`+filepath.Dir(m.home)+`/commands'
`+login+`
case "$*" in
"api --hostname github.com repos`+repoPath+`/releases/latest --jq .tag_name")
	if [ -z "`+m.github.newest+`" ]; then
		echo '{"message":"Not Found","status":"404"}'
		echo 'gh: Not Found (HTTP 404)' >&2
		exit 1
	fi
	echo `+m.github.newest+` ;;
"release download "*)
	tag=$3 found=1; shift 3
	while [ $# -gt 0 ]; do
		case $1 in
		--repo) [ "$2" = github.com`+repoPath+` ] || exit 1 ;;
		--dir) to=$2 ;;
		--pattern) if [ -f "`+dir+`/$tag/$2" ]; then cat "`+dir+`/$tag/$2" >"$to/$2"; found=0; fi ;;
		*) exit 2 ;;
		esac
		shift 2
	done
	[ $found = 0 ] || echo 'release not found' >&2
	exit $found ;;
*) exit 2 ;;
esac`)
}

func (m *machine) target() string { return filepath.Join(m.home, ".local", "bin", "agent-bridge") }

func script(t *testing.T) string {
	t.Helper()
	data, err := os.ReadFile("../install.sh")
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// sh runs a script the way "curl ... | sh" does and returns its exit code. The output is in m.out.
func (m *machine) sh(shell []string, script string, args ...string) int {
	m.t.Helper()
	cmd := exec.Command(shell[0], append(append(shell[1:len(shell):len(shell)], "-s", "--"), args...)...)
	cmd.Stdin = strings.NewReader(script)
	cmd.Dir = m.home
	cmd.Env = append([]string{"HOME=" + m.home, "PATH=" + m.tools, "TMPDIR=" + m.tmp}, m.env...)
	out, err := cmd.CombinedOutput()
	m.out = string(out)
	if cmd.ProcessState == nil {
		m.t.Fatal(err)
	}
	if left, _ := os.ReadDir(m.tmp); len(left) > 0 {
		m.t.Errorf("%d temporary files are left", len(left))
	}
	return cmd.ProcessState.ExitCode()
}

func (m *machine) install(args ...string) int {
	m.t.Helper()
	return m.sh([]string{"/bin/sh"}, script(m.t), args...)
}

// installed checks that the program is in place, works and is the only new file in its directory.
func (m *machine) installed(path, want string) {
	m.t.Helper()
	out, err := exec.Command(path, "version").CombinedOutput()
	if string(out) != want+"\n" {
		m.t.Errorf("%s printed %q, %v, want %q\nthe installer printed\n%s", path, out, err, want, m.out)
		return
	}
	if info, _ := os.Stat(path); info.Mode().Perm() != 0o755 {
		m.t.Errorf("the program has mode %v", info.Mode())
	}
	if files, _ := os.ReadDir(filepath.Dir(path)); len(files) != 1 {
		m.t.Errorf("%d files are in the directory", len(files))
	}
	if !strings.Contains(m.out, "Installed "+want) {
		m.t.Errorf("the installer printed\n%s", m.out)
	}
}

func TestInstallARealBuild(t *testing.T) {
	m := newMachine(t)
	out := t.TempDir()
	const tag = "v2.0.0"
	sum, err := build(tag, host, out)
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(out, archiveName(tag, host)))
	if err != nil {
		t.Fatal(err)
	}
	m.github.newest = tag
	m.github.releases[tag] = map[string][]byte{
		archiveName(tag, host): data, checksums: []byte(checksumFile(map[string]string{archiveName(tag, host): sum})),
	}
	if code := m.install(); code != 0 {
		t.Fatalf("exit code %d\n%s", code, m.out)
	}
	m.installed(m.target(), "agent-bridge "+tag)
	if _, err := os.Stat(filepath.Join(m.home, ".local", "share")); err == nil {
		t.Error("the installer created a data directory")
	}
}

func TestInstallFromAPublicRepositoryNeedsNoLogin(t *testing.T) {
	m := newMachine(t)
	m.gh(true)
	m.env = []string{"GH_TOKEN=" + token}
	if code := m.install(); code != 0 {
		t.Fatalf("exit code %d\n%s", code, m.out)
	}
	m.installed(m.target(), "agent-bridge v1.2.3 for "+host)
	if len(m.github.authorized) > 0 || strings.Contains(m.commands(), "gh ") {
		t.Errorf("the login was used: %q\n%s", m.github.authorized, m.commands())
	}
	if !strings.Contains(m.out, "is not on your PATH") {
		t.Errorf("nothing about the PATH in\n%s", m.out)
	}
}

func (m *machine) commands() string {
	data, _ := os.ReadFile(filepath.Join(filepath.Dir(m.home), "commands"))
	return string(data)
}

func TestInstallReplacesAnOlderVersion(t *testing.T) {
	m := newMachine(t)
	write(t, m.target(), "old", 0o755)
	m.env = []string{"PATH=" + m.tools + ":" + filepath.Dir(m.target())}
	if code := m.install(); code != 0 {
		t.Fatalf("exit code %d\n%s", code, m.out)
	}
	m.installed(m.target(), "agent-bridge v1.2.3 for "+host)
	if strings.Contains(m.out, "PATH") {
		t.Errorf("the directory is on the PATH, but the output is\n%s", m.out)
	}
}

func TestInstallAGivenVersionIntoAGivenDirectory(t *testing.T) {
	for _, version := range []string{"v1.1.0", "1.1.0"} {
		t.Run(version, func(t *testing.T) {
			m := newMachine(t)
			if code := m.install("--version", version, "--dir", "my tools/bin"); code != 0 {
				t.Fatalf("exit code %d\n%s", code, m.out)
			}
			m.installed(filepath.Join(m.home, "my tools", "bin", "agent-bridge"), "agent-bridge v1.1.0 for "+host)
			if _, err := os.Stat(m.target()); err == nil {
				t.Error("the default directory was used too")
			}
		})
	}
}

func TestInstallFromAPrivateRepository(t *testing.T) {
	for _, c := range []struct {
		name string
		gh   func(*machine)
		env  []string
	}{
		{"gh", func(m *machine) { m.gh(true) }, nil},
		{"GH_TOKEN", func(*machine) {}, []string{"GH_TOKEN=" + token}},
		{"GITHUB_TOKEN", func(*machine) {}, []string{"GITHUB_TOKEN=" + token}},
		{"token and gh without login", func(m *machine) { m.gh(false) }, []string{"GH_TOKEN=" + token}},
	} {
		for _, args := range [][]string{nil, {"--version", "v1.1.0"}} {
			t.Run(c.name+strings.Join(args, " "), func(t *testing.T) {
				m := newMachine(t)
				m.github.private = true
				c.gh(m)
				m.env = c.env
				want := "agent-bridge v1.2.3 for " + host
				if args != nil {
					want = "agent-bridge v1.1.0 for " + host
				}
				// The trace shows every command with its arguments.
				if code := m.sh([]string{"/bin/sh", "-x"}, script(t), args...); code != 0 {
					t.Fatalf("exit code %d\n%s", code, m.out)
				}
				m.installed(m.target(), want)
				if strings.Contains(m.out, token) || strings.Contains(m.commands(), token) {
					t.Errorf("the token shows up in the output or in a command line\n%s\n%s", m.out, m.commands())
				}
			})
		}
	}
}

func TestAFailedInstallChangesNothing(t *testing.T) {
	archive := archiveName("v1.2.3", host)
	const noRelease = "there is no release yet or only a pre-release, which needs --version"
	for _, c := range []struct {
		name, message string
		args          []string
		break_        func(*machine)
	}{
		{"wrong checksum", "has the checksum", nil, func(m *machine) {
			m.github.releases["v1.2.3"][archive] = m.github.releases["v1.1.0"][archiveName("v1.1.0", host)]
		}},
		{"archive not in the checksums", "does not list", nil, func(m *machine) {
			m.github.releases["v1.2.3"][checksums] = []byte("\n")
		}},
		{"missing checksums", "there is no release v1.2.3 with a checksums.txt", nil, func(m *machine) {
			delete(m.github.releases["v1.2.3"], checksums)
		}},
		{"missing archive", "has no " + archive, nil, func(m *machine) {
			delete(m.github.releases["v1.2.3"], archive)
		}},
		{"missing archive with gh", "has no " + archive, nil, func(m *machine) {
			delete(m.github.releases["v1.2.3"], archive)
			m.github.private = true
			m.gh(true)
		}},
		{"missing archive with a token", "has no " + archive, nil, func(m *machine) {
			delete(m.github.releases["v1.2.3"], archive)
			m.github.private = true
			m.env = []string{"GH_TOKEN=" + token}
		}},
		{"cut download", "the download of " + archive + " failed", nil, func(m *machine) { m.github.cut = archive }},
		{"unknown version", "there is no release v9.9.9", []string{"--version", "v9.9.9"}, func(*machine) {}},
		{"unknown version with gh", "there is no release v9.9.9", []string{"--version", "v9.9.9"}, func(m *machine) {
			m.github.private = true
			m.gh(true)
		}},
		{"unknown version with a token", "there is no release v9.9.9", []string{"--version", "v9.9.9"}, func(m *machine) {
			m.github.private = true
			m.env = []string{"GH_TOKEN=" + token}
		}},
		{"no release", noRelease, nil, func(m *machine) { m.github.newest = "" }},
		{"no release with gh", noRelease, nil, func(m *machine) {
			m.github.private, m.github.newest = true, ""
			m.gh(true)
		}},
		{"no release with a token", noRelease, nil, func(m *machine) {
			m.github.private, m.github.newest = true, ""
			m.env = []string{"GH_TOKEN=" + token}
		}},
		{"private without a login", "gh auth login", nil, func(m *machine) { m.github.private = true }},
		{"unsupported system", "no build for FreeBSD", nil, func(m *machine) { m.uname("FreeBSD", "amd64") }},
		{"unsupported processor", "no build for riscv64", nil, func(m *machine) { m.uname("Linux", "riscv64") }},
		{"program that does not run", "does not run on this system", nil, func(m *machine) {
			m.release("v1.2.3", func(string) string { return "#!/bin/sh\nexit 1\n" })
		}},
		{"unknown argument", "unknown argument --force", []string{"--force"}, func(*machine) {}},
	} {
		t.Run(c.name, func(t *testing.T) {
			m := newMachine(t)
			write(t, m.target(), "#!/bin/sh\necho old\n", 0o755)
			c.break_(m)
			if code := m.install(c.args...); code != 1 {
				t.Errorf("exit code %d", code)
			}
			if !strings.Contains(m.out, c.message) || strings.Contains(m.out, "Installed") {
				t.Errorf("the output has no %q\n%s", c.message, m.out)
			}
			if data, _ := os.ReadFile(m.target()); string(data) != "#!/bin/sh\necho old\n" {
				t.Errorf("the old program became %q", data)
			}
			if files, _ := os.ReadDir(filepath.Dir(m.target())); len(files) != 1 {
				t.Errorf("%d files are in the directory", len(files))
			}
		})
	}
}

func (m *machine) uname(system, processor string) {
	m.tool("uname", "case $1 in -s) echo "+system+" ;; -m) echo "+processor+" ;; esac")
}

func TestInstallPicksTheArchiveOfThePlatform(t *testing.T) {
	for _, c := range []struct{ system, processor, rosetta, want string }{
		{"Linux", "x86_64", "", "linux-amd64"},
		{"Linux", "aarch64", "", "linux-arm64"},
		{"Darwin", "x86_64", "0", "darwin-amd64"},
		{"Darwin", "arm64", "0", "darwin-arm64"},
		{"Darwin", "x86_64", "1", "darwin-arm64"},
	} {
		t.Run(c.want+c.rosetta, func(t *testing.T) {
			m := newMachine(t)
			m.uname(c.system, c.processor)
			m.tool("sysctl", "echo "+c.rosetta)
			if code := m.install(); code != 0 {
				t.Fatalf("exit code %d\n%s", code, m.out)
			}
			m.installed(m.target(), "agent-bridge v1.2.3 for "+c.want)
		})
	}
}

func TestInstallRunsInEveryShell(t *testing.T) {
	for _, shell := range [][]string{{"dash"}, {"bash"}, {"zsh"}, {"busybox", "sh"}} {
		t.Run(shell[0], func(t *testing.T) {
			path, err := exec.LookPath(shell[0])
			if err != nil {
				t.Skip(err)
			}
			m := newMachine(t)
			if code := m.sh(append([]string{path}, shell[1:]...), script(t)); code != 0 {
				t.Fatalf("exit code %d\n%s", code, m.out)
			}
			m.installed(m.target(), "agent-bridge v1.2.3 for "+host)
		})
	}
}

func TestACutScriptRunsNothing(t *testing.T) {
	m := newMachine(t)
	whole := strings.TrimSpace(script(t))
	last := strings.LastIndexByte(whole, '\n') + 1
	cuts := []int{len(whole) / 4, len(whole) / 2, last}
	for i := last + 1; i < len(whole); i++ {
		cuts = append(cuts, i)
	}
	for _, n := range cuts {
		m.sh([]string{"/bin/sh"}, whole[:n])
		if _, err := os.Stat(filepath.Join(m.home, ".local")); err == nil {
			t.Fatalf("the script cut after %q installed something", whole[max(0, n-20):n])
		}
	}
	if len(m.github.requests) > 0 {
		t.Errorf("a cut script asked for %q", m.github.requests)
	}
}
