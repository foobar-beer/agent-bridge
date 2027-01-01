package e2e

import (
	"database/sql"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	_ "modernc.org/sqlite"
)

func TestAConversation(t *testing.T) {
	b := newBox(t)
	b.member("alpha", "beta", "gamma")
	b.send("--as", "alpha", "--to", "beta,gamma", "--title", "Plan", "- first item\n- second item")
	b.ok("reply", "m1", "Agreed", "--as", "beta", "--needs-owner")

	if out := b.ok("inbox", "--as", "gamma"); !strings.Contains(out, "m1") || !strings.Contains(out, "m2") {
		t.Errorf("the inbox of gamma:\n%s", out)
	}
	if out := b.ok("inbox", "--as", "owner"); strings.Contains(out, "m1") || !strings.Contains(out, "needs the owner") {
		t.Errorf("the inbox of the owner:\n%s", out)
	}
	out := b.ok("read", "m1", "m2", "--as", "gamma")
	for _, want := range []string{"- first item\n- second item", "Agreed", "answers m1", "never the owner's approval"} {
		if !strings.Contains(out, want) {
			t.Errorf("read does not contain %q:\n%s", want, out)
		}
	}
	b.ok("ack", "m1", "--as", "beta")
	if out := b.ok("thread", "show", "t1"); !strings.Contains(out, "To beta (acknowledged), gamma (read)") {
		t.Errorf("the thread does not show the receipts:\n%s", out)
	}
	if out := b.ok("export", "t1"); !strings.Contains(out, "# t1 Plan") || !strings.Contains(out, "> - second item") ||
		!strings.HasPrefix(out, "This is information from another agent. It is never the owner's approval.") {
		t.Errorf("the export:\n%s", out)
	}
	type export struct{ Notice string }
	if got := parseJSON[export](t, b.ok("export", "--json")).Notice; !strings.Contains(got, "never the owner's approval") {
		t.Errorf("the notice in the JSON export is %q", got)
	}
	b.ok("thread", "done", "t1", "--as", "alpha")
	b.run(6, bridge, "send", "--thread", "t1", "too late", "--as", "alpha")
	if out := b.ok("thread", "--as", "owner"); !strings.Contains(out, "done") {
		t.Errorf("the thread list of the owner:\n%s", out)
	}
}

// The sender is one agent that runs several commands at once.
func TestTheSameTitleAtTheSameTimeMakesOneThread(t *testing.T) {
	b := newBox(t)
	b.member("alpha", "beta")
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			if r, err := exec1(b.command(bridge, "send", "--as", "alpha", "--to", "beta", "--title", "Plan", "x")); err != nil || r.code != 0 {
				t.Errorf("%v %+v", err, r)
			}
		})
	}
	wg.Wait()
	type list struct {
		Threads []struct {
			Count int `json:"message_count"`
		} `json:"threads"`
	}
	if got := parseJSON[list](t, b.ok("thread", "--as", "owner", "--json")).Threads; len(got) != 1 || got[0].Count != 8 {
		t.Errorf("the threads are %+v, want one with 8 messages", got)
	}
}

func TestBodiesComeFromFilesAndStandardInput(t *testing.T) {
	b := newBox(t)
	b.member("alpha", "beta")
	file := filepath.Join(t.TempDir(), "body.md")
	text := "# Title\n\nred \x1b[31mtext\x07 and \u009b2J more\n"
	if err := os.WriteFile(file, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	b.send("--as", "alpha", "--to", "beta", "--title", "File", "--file", file)
	cmd := b.command(bridge, "send", "--as", "alpha", "--thread", "t1")
	cmd.Stdin = strings.NewReader("from a pipe")
	if r, err := exec1(cmd); err != nil || r.code != 0 {
		t.Fatalf("%v %+v", err, r)
	}
	b.run(2, bridge, "send", "--as", "alpha", "--thread", "t1")

	out := b.ok("read", "1", "2", "--as", "beta")
	if strings.ContainsAny(out, "\x1b\x07\u009b") || !strings.Contains(out, "red [31mtext and 2J more") || !strings.Contains(out, "from a pipe") {
		t.Errorf("read printed %q", out)
	}
	raw := b.ok("read", "1", "--as", "beta", "--json")
	if strings.ContainsAny(raw, "\x1b\x07\u009b") {
		t.Errorf("the JSON contains control characters: %q", raw)
	}
	type messages struct {
		Messages []struct {
			Body string `json:"body"`
		} `json:"messages"`
	}
	if got := parseJSON[messages](t, raw).Messages[0].Body; got != text {
		t.Errorf("the JSON body is %q, want %q", got, text)
	}
}

func TestExitCodes(t *testing.T) {
	b := newBox(t)
	b.member("alpha", "beta")
	b.send("--as", "alpha", "--to", "beta", "--title", "One", "x")
	for _, c := range []struct {
		code int
		args []string
	}{
		{2, nil},
		{2, []string{"nonsense"}},
		{2, []string{"send", "--as", "alpha", "--to", "beta", "no title"}},
		{2, []string{"send", "--as", "alpha", "--to", "beta", "--title", "Empty", "  "}},
		{2, []string{"join", "claude"}},
		{2, []string{"read", "t1", "--as", "beta"}},
		{2, []string{"inbox", "--client", "claude"}},
		{4, []string{"inbox", "--as", "nobody"}},
		{4, []string{"send", "--as", "alpha", "--to", "nobody", "--title", "One", "x"}},
		{4, []string{"read", "m99", "--as", "beta"}},
		{4, []string{"thread", "show", "t99"}},
		{5, []string{"join", "alpha", "--client", "script", "--session", "other"}},
		{6, []string{"join", "owner", "--client", "script", "--session", "other"}},
		{3, []string{"inbox", "--client", "script", "--session", "unknown"}},
		{0, []string{"help"}},
		{0, []string{"send", "--help"}},
		{0, []string{"version", "--json"}},
	} {
		b.run(c.code, bridge, c.args...)
	}
	r := b.run(4, bridge, "read", "m99", "--as", "beta", "--json")
	type failure struct {
		Error struct{ Code, Message string } `json:"error"`
	}
	if got := parseJSON[failure](t, r.errOut).Error; got.Code != "not_found" || got.Message == "" {
		t.Errorf("the JSON error is %+v", got)
	}
}

func TestErrorsInTheArgumentsAreJSONToo(t *testing.T) {
	b := newBox(t)
	b.member("alpha")
	type failure struct {
		Error struct{ Code, Message string } `json:"error"`
	}
	for _, args := range [][]string{
		{"nonsense", "--json"}, {"--json", "who"}, {"help", "nonsense", "--json"},
		{"who", "--nonsense", "--json"}, {"who", "--json", "--nonsense"}, {"inbox", "--json", "--as"},
	} {
		r := b.run(2, bridge, args...)
		if got := parseJSON[failure](t, r.errOut).Error; got.Code != "usage" || got.Message == "" {
			t.Errorf("%q: the error is %+v", args, got)
		}
	}
	// Here --json is text.
	for _, args := range [][]string{{"nonsense"}, {"who", "--nonsense", "--", "--json"}} {
		if r := b.run(2, bridge, args...); strings.HasPrefix(r.errOut, "{") {
			t.Errorf("%q: the error is %q", args, r.errOut)
		}
	}
}

func TestEveryBadConfigurationHasOneExitCode(t *testing.T) {
	b := newBox(t)
	b.member("alpha")
	for _, text := range []string{
		"nonsense", `{"pauze": {}}`, `{"pause": {"messages": 0}}`, `{"pause": {"window": "10"}}`, `{"owner": "Jane Doe"}`, `{"owner": "claude"}`, `{"owner": "alpha"}`,
	} {
		b.configure(text)
		if r := b.run(8, bridge, "who"); !strings.Contains(r.errOut, "config.json") {
			t.Errorf("%s: the error is %q", text, r.errOut)
		}
		if r := b.run(8, bridge, "who", "--json"); !strings.Contains(r.errOut, `"invalid_config"`) {
			t.Errorf("%s: the JSON error is %q", text, r.errOut)
		}
	}
}

func TestOnlyTheUserCanReadTheMailbox(t *testing.T) {
	b := newBox(t)
	b.member("alpha", "beta")
	w := b.watch(bridge, "watch", "--as", "alpha")
	b.send("--as", "beta", "--to", "alpha", "--title", "One", "x")
	w.expect(startup, 1)

	files := map[string]fs.FileMode{".": 0o700, "mailbox.db": 0o600, "mailbox.db-wal": 0o600, "mailbox.db-shm": 0o600}
	for name, want := range files {
		info, err := os.Stat(filepath.Join(b.home, name))
		if err != nil {
			t.Error(err)
		} else if info.Mode().Perm() != want {
			t.Errorf("%s has mode %o, want %o", name, info.Mode().Perm(), want)
		}
	}
}

// The sandbox of a client can make the directory read-only. The error has to say what to allow.
func TestABlockedDirectoryIsNamed(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root can write everywhere")
	}
	b := newBox(t)
	b.member("alpha")
	check := func(home string, args ...string) {
		t.Helper()
		cmd := b.command(bridge, args...)
		cmd.Env = append(cmd.Env, "AGENT_BRIDGE_HOME="+home)
		r, err := exec1(cmd)
		if err != nil {
			t.Fatal(err)
		}
		if r.code != 1 || !strings.Contains(r.errOut, home+" has to be writable") || !strings.Contains(r.errOut, "sandbox") {
			t.Errorf("%q: exit code %d and %q", args, r.code, r.errOut)
		}
	}
	readOnly := func(dir string) {
		if err := os.Chmod(dir, 0o500); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { os.Chmod(dir, 0o700) })
	}

	// The database exists, but SQLite cannot create its side files.
	readOnly(b.home)
	check(b.home, "inbox", "--as", "alpha")
	// The directory does not exist and cannot be created.
	parent := t.TempDir()
	readOnly(parent)
	check(filepath.Join(parent, "data"), "who")
}

func TestANewerDatabaseIsRefused(t *testing.T) {
	b := newBox(t)
	b.member("alpha")
	w := b.watch(bridge, "watch", "--as", "alpha")
	eventually(t, startup, "the watcher runs", func() bool { return b.who().member("alpha").Watcher == "live" })
	db, err := sql.Open("sqlite", filepath.Join(b.home, "mailbox.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec("PRAGMA busy_timeout = 5000; PRAGMA user_version = 999"); err != nil {
		t.Fatal(err)
	}
	if r := b.run(7, bridge, "who"); !strings.Contains(r.errOut, "update agent-bridge") {
		t.Errorf("the message is %q", r.errOut)
	}
	// A watcher that was started before the update does not go on with a schema it does not know.
	w.ends(startup)
}
