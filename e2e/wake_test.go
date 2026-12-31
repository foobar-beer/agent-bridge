package e2e

import (
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

// Both parts contain a word that must not appear in any output.
const hookPath, hookSecret = "/hook/hidden-path", "hidden-secret"

// service is a web server that takes the pings of one mailbox.
type service struct {
	*httptest.Server
	box
	arrived chan *http.Request
	// answer is the status of the next answers. 0 gives no answer at all.
	mu     sync.Mutex
	status int
}

func (s *service) answer(status int) { s.mu.Lock(); s.status = status; s.mu.Unlock() }

// newService also makes the programs under test trust its certificate.
func (b *box) newService() *service {
	b.t.Helper()
	if runtime.GOOS != "linux" {
		b.t.Skip("only Linux takes the certificates of the test from a variable")
	}
	s := &service{arrived: make(chan *http.Request, 100), status: 200}
	s.Server = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		r.Header.Set("Test-Body", string(raw))
		s.arrived <- r
		s.mu.Lock()
		status := s.status
		s.mu.Unlock()
		if status == 0 {
			<-r.Context().Done()
			return
		}
		w.WriteHeader(status)
	}))
	b.t.Cleanup(func() {
		eventually(b.t, startup, "no process waits for a later ping any more", func() bool { return !stopIn(b.home) })
		s.Close()
	})
	file := filepath.Join(b.t.TempDir(), "certificate.pem")
	must(os.WriteFile(file, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: s.Certificate().Raw}), 0o600))
	b.env = append(b.env, "SSL_CERT_FILE="+file)
	s.box = *b
	return s
}

// stopIn ends the processes that send pings, which run in the data directory. It says whether there
// were any.
func stopIn(dir string) bool {
	found := false
	links, _ := filepath.Glob("/proc/[0-9]*/cwd")
	for _, link := range links {
		if at, _ := os.Readlink(link); at == dir {
			pid, _ := strconv.Atoi(filepath.Base(filepath.Dir(link)))
			syscall.Kill(pid, syscall.SIGTERM)
			found = true
		}
	}
	return found
}

func (s *service) set(name string) {
	s.t.Helper()
	cmd := s.command(bridge, "wake", "set", name, "--as", "owner")
	cmd.Stdin = strings.NewReader(s.URL + hookPath + "\n" + hookSecret + "\n")
	if r, err := exec1(cmd); err != nil || r.code != 0 || strings.Contains(r.out+r.errOut, "hidden") {
		s.t.Fatalf("%v %+v", err, r)
	}
}

// pinged says whether the sender heard that name gets a ping. On a busy machine the answer can take
// longer than the sender waits for it.
func pinged(out, name string) bool {
	return strings.Contains(out, name+" was pinged (HTTP 200)") || strings.Contains(out, name+" was pinged (the command worked)") ||
		strings.Contains(out, name+" is on its way")
}

// next returns the next request.
func (s *service) next() *http.Request {
	s.t.Helper()
	select {
	case r := <-s.arrived:
		return r
	case <-time.After(startup):
		s.t.Fatalf("no ping arrived within %s", startup)
		return nil
	}
}

func (s *service) pings(want int, within time.Duration) {
	s.t.Helper()
	for i := range want {
		select {
		case <-s.arrived:
		case <-time.After(within):
			s.t.Fatalf("%d pings arrived within %s, want %d", i, within, want)
		}
	}
}

// quiet checks that no ping arrives and that no process is left that could send one.
func (s *service) quiet(d time.Duration) {
	s.t.Helper()
	select {
	case <-s.arrived:
		s.t.Fatal("a ping arrived that nobody needs")
	case <-time.After(d):
	}
}

// change edits the stored state of a ping, so that a test does not have to wait for minutes.
func (s *service) change(name string, change func(state map[string]any)) {
	s.t.Helper()
	path := filepath.Join(s.home, "wake", name+".json")
	raw, err := os.ReadFile(path)
	must(err)
	file := parseJSON[map[string]map[string]any](s.t, string(raw))
	change(file["state"])
	raw, err = json.Marshal(file)
	must(err)
	must(os.WriteFile(path, raw, 0o600))
}

// settled waits until the result of the last ping is stored, so that it cannot overwrite a change.
func (s *service) settled(name string) {
	s.t.Helper()
	eventually(s.t, startup, "the result of the ping is stored", func() bool {
		raw, err := os.ReadFile(filepath.Join(s.home, "wake", name+".json"))
		must(err)
		_, open := parseJSON[map[string]map[string]any](s.t, string(raw))["state"]["by"]
		return !open
	})
}

// earlier moves the times of a ping into the past.
func (s *service) earlier(name string, d time.Duration) {
	s.change(name, func(state map[string]any) {
		for _, k := range []string{"pinged_at", "failed_at"} {
			if at, ok := state[k].(float64); ok {
				state[k] = int64(at) - d.Milliseconds()
			}
		}
	})
}

func inGrokBot(command ...string) []string { return slices.Concat([]string{grokBot, "--"}, command) }

// The way Grok Bot uses the mailbox: a name that it repeats in every command, no session id and no
// watcher.
func TestGrokBotIsWokenAndAnswers(t *testing.T) {
	b := newBox(t)
	s := b.newService()
	s.runAll(0, inGrokBot(bridge, "join", "marketing-bot", "--client", "grok-bot", "--session", "marketing-bot"))
	s.runAll(0, inClaude("c1", bridge, "join", "writer"))
	write := func(args ...string) string {
		t.Helper()
		return s.runAll(0, inClaude("c1", append([]string{bridge}, args...)...)).out
	}

	write("send", "--to", "marketing-bot", "--title", "Before", "a private text")
	s.quiet(300 * time.Millisecond)
	s.set("marketing-bot")

	if out := write("send", "--to", "marketing-bot", "--title", "Launch", "a private text"); !pinged(out, "marketing-bot") {
		t.Errorf("the sender reads:\n%s", out)
	}
	r := s.next()
	if r.URL.Path != hookPath || r.Method != "POST" || r.Header.Get("Test-Body") != "{}" || r.Header.Get("Authorization") != "Bearer "+hookSecret || r.Header.Get("X-Hub-Signature-256") != "" {
		t.Errorf("the request is %s %s %v", r.Method, r.URL.Path, r.Header)
	}
	r.Header.Del("Authorization")
	if all := fmt.Sprint(r.Header); strings.Contains(all, "private") || strings.Contains(all, "writer") || strings.Contains(all, "marketing") || strings.Contains(all, "Launch") || strings.Contains(all, hookSecret) {
		t.Errorf("the request tells too much: %s", all)
	}
	s.settled("marketing-bot")
	for range 3 {
		if out := write("send", "--thread", "t2", "more"); !strings.Contains(out, "already and has not looked") {
			t.Errorf("the sender reads:\n%s", out)
		}
	}

	// The bot wakes up, reads and answers.
	in := parseJSON[inboxOutput](t, s.runAll(0, inGrokBot(bridge, "inbox", "--as", "marketing-bot", "--json")).out)
	if len(in.Messages) != 5 || in.Messages[1].From != "writer" {
		t.Fatalf("the inbox of the bot is %+v", in)
	}
	if out := s.runAll(0, inGrokBot(bridge, "read", "m2", "--as", "marketing-bot")).out; !strings.Contains(out, "a private text") {
		t.Errorf("the bot reads:\n%s", out)
	}
	s.runAll(0, inGrokBot(bridge, "reply", "m2", "Done", "--as", "marketing-bot"))
	if out := write("read", "m6"); !strings.Contains(out, "answers m2") || !strings.Contains(out, "Done") {
		t.Errorf("the answer of the bot is:\n%s", out)
	}

	// The next message comes soon after the ping. A process waits until two minutes have passed.
	s.change("marketing-bot", func(state map[string]any) { state["pinged_at"] = time.Now().Add(-110 * time.Second).UnixMilli() })
	if out := write("send", "--thread", "t2", "one more"); !strings.Contains(out, "is planned for") {
		t.Errorf("the sender reads:\n%s", out)
	}
	s.pings(1, 2*startup)
	s.quiet(300 * time.Millisecond)

	files := 0
	filepath.WalkDir(s.home, func(path string, d os.DirEntry, err error) error {
		if raw, _ := os.ReadFile(path); strings.Contains(string(raw), "hidden-secret") {
			files++
		}
		return nil
	})
	if files != 1 {
		t.Errorf("%d files contain the secret, want 1", files)
	}
}

func TestSendersAtTheSameTimeCauseOnePing(t *testing.T) {
	b := newBox(t)
	b.configure(`{"pause": {"enabled": false}}`)
	s := b.newService()
	s.member("receiver")
	for i := range 12 {
		s.member(fmt.Sprintf("sender-%d", i))
	}
	s.set("receiver")
	var wg sync.WaitGroup
	for i := range 12 {
		wg.Go(func() {
			for range 3 {
				r, err := exec1(s.command(bridge, "send", "--as", fmt.Sprintf("sender-%d", i), "--to", "receiver", "--title", "x", "x"))
				if err != nil || r.code != 0 {
					t.Errorf("%v %+v", err, r)
				}
			}
		})
	}
	wg.Wait()
	s.pings(1, startup)
	s.quiet(2 * time.Second)
}

func TestSendingNeverFailsOrWaitsLongBecauseOfAPing(t *testing.T) {
	b := newBox(t)
	s := b.newService()
	s.member("sender", "receiver")
	s.set("receiver")
	type output struct {
		Pings []struct{ Member, State, Detail string }
	}
	send := func(state, detail string) time.Duration {
		t.Helper()
		start := time.Now()
		out := s.ok("send", "--json", "--as", "sender", "--to", "receiver", "--title", "x", "x")
		p := parseJSON[output](t, out).Pings
		// On a busy machine the sender ends before it knows of a failure. The owner still reads it.
		late := len(p) == 1 && p[0].State == "started" && state == "failed"
		if len(p) != 1 || p[0].Member != "receiver" || !late && (p[0].State != state || !strings.Contains(p[0].Detail, detail)) {
			t.Errorf("the sender is told %+v, want %s %s", p, state, detail)
		}
		if strings.Contains(out, "hidden") {
			t.Errorf("the output contains a secret: %s", out)
		}
		return time.Since(start)
	}

	// The service refuses.
	s.answer(401)
	send("failed", "HTTP 401")
	s.pings(1, startup)
	shows := func(result string) {
		t.Helper()
		var out string
		for start := time.Now(); !strings.Contains(out, result); time.Sleep(50 * time.Millisecond) {
			if time.Since(start) > startup {
				t.Fatalf("the owner does not read %q but\n%s", result, out)
			}
			out = s.ok("wake", "show", "--as", "owner")
		}
	}
	shows("HTTP 401")
	if out := s.ok("wake", "show", "--as", "owner"); !strings.Contains(out, "failed at") || !strings.Contains(out, "HTTP 401") || strings.Contains(out, "hidden") {
		t.Errorf("the owner reads:\n%s", out)
	}
	// The answer names the command that sends the secret itself. It needs nothing else.
	hint := bridge + " wake set receiver --as owner --bearer"
	if r := s.run(1, bridge, "wake", "test", "receiver", "--as", "owner"); !strings.Contains(r.errOut, strings.TrimPrefix(hint, filepath.Dir(bridge)+"/")) {
		t.Errorf("the owner reads %q", r.errOut)
	}
	s.pings(1, startup)
	s.runAll(0, strings.Fields(hint))
	if r := s.run(1, bridge, "wake", "test", "receiver", "--as", "owner"); strings.Contains(r.errOut, "--bearer") ||
		!strings.Contains(r.errOut, "The secret is probably wrong. This asks for it again and keeps the URL: agent-bridge wake set receiver --as owner") {
		t.Errorf("the owner reads %q", r.errOut)
	}
	if r := s.next(); r.Header.Get("Authorization") != "Bearer "+hookSecret || r.URL.Path != hookPath {
		t.Errorf("after the change the request is %s %v", r.URL.Path, r.Header)
	}

	// The service does not answer. The process that sends the ping goes on after the sender ended.
	s.answer(0)
	s.set("receiver")
	if d := send("started", ""); d > promised(4*time.Second) {
		t.Errorf("the sender waited %s", d)
	}
	s.pings(1, startup)
	out, err := exec.Command("ps", "-eo", "args").Output()
	must(err)
	if !slices.Contains(strings.Split(string(out), "\n"), bridge+" wake run") {
		t.Error("the process list has no process with exactly these arguments")
	}
	shows("no answer")
	send("pinged_before", "")

	// The service is gone.
	s.Close()
	s.set("receiver")
	s.earlier("receiver", time.Hour)
	send("failed", "no connection")
	shows("no connection")
}

// A sandbox without a network misses the ping. The watcher of somebody else sends it.
func TestAWatcherCatchesUpWithAMissedPing(t *testing.T) {
	b := newBox(t)
	s := b.newService()
	if _, err := exec.LookPath("bwrap"); err != nil {
		t.Skip("bwrap is not installed")
	}
	isolated := func(command ...string) []string {
		return slices.Concat([]string{"bwrap", "--dev-bind", "/", "/", "--unshare-pid", "--unshare-net", "--proc", "/proc", "--as-pid-1"}, command)
	}
	if out, err := exec.Command("bwrap", isolated("true")[1:]...).CombinedOutput(); err != nil {
		t.Skipf("this machine allows no sandbox: %s", out)
	}
	s.member("sender", "other", "receiver")
	s.set("receiver")
	if out := s.runAll(0, isolated(bridge, "send", "--as", "sender", "--to", "receiver", "--title", "x", "x")).out; !strings.Contains(out, "could not be pinged: no connection") {
		t.Errorf("the sender reads:\n%s", out)
	}
	s.quiet(300 * time.Millisecond)
	s.watch(bridge, "watch", "--as", "other")
	s.earlier("receiver", 15*time.Second)
	s.pings(1, startup)
	s.quiet(3 * time.Second)
}

func TestContinuingAThreadPings(t *testing.T) {
	b := newBox(t)
	b.configure(`{"pause": {"messages": 2}}`)
	s := b.newService()
	s.member("sender", "receiver")
	s.ok("send", "--as", "sender", "--to", "receiver", "--title", "x", "x")
	s.set("receiver")
	if out := s.ok("send", "--as", "sender", "--thread", "t1", "x"); strings.Contains(out, "ping") || !strings.Contains(out, "receiver has no watcher now") {
		t.Errorf("the sender reads:\n%s", out)
	}
	s.quiet(300 * time.Millisecond)
	if out := s.ok("thread", "continue", "t1", "--as", "owner"); !pinged(out, "receiver") {
		t.Errorf("the owner reads:\n%s", out)
	}
	s.pings(1, startup)
}

func TestTheTerminalHidesWhatIsTyped(t *testing.T) {
	b := newBox(t)
	s := b.newService()
	s.member("receiver", "sender")
	p := s.pane(100, 24)
	p.press("echo ECHO=$(stty -a | grep -c ' echo ')", "Enter")
	p.shows("ECHO=1")

	// Ctrl+C at the question leaves a terminal that shows what is typed.
	command := "clear; agent-bridge wake set receiver --as owner"
	p.press(command, "Enter")
	p.shows("Wake URL")
	p.write(s.URL + hookPath)
	p.press("C-c")
	p.shows("Nothing was changed")
	p.press("clear; echo ECHO=$(stty -a | grep -c ' echo ')", "Enter")
	p.shows("ECHO=1")

	p.press(command, "Enter")
	p.shows("Wake URL")
	p.write(s.URL + hookPath)
	p.press("Enter")
	p.shows("The host is https://127.0.0.1:")
	p.write(hookSecret)
	p.press("Enter")
	p.shows("wake test receiver --as owner")
	p.press("agent-bridge wake test receiver --as owner", "Enter")
	p.shows("the service answered HTTP 200")
	s.pings(1, startup)

	// The URL stays. A new secret is the only question, a change of the way to use it asks nothing.
	p.press(command, "Enter")
	p.shows("The URL at https://127.0.0.1:")
	p.shows("Secret for receiver")
	p.write("second-" + hookSecret)
	p.press("Enter")
	p.shows("It is signed with the secret")
	p.press(command+" --bearer", "Enter")
	p.shows("It carries the secret itself")
	p.press("clear; agent-bridge wake test receiver --as owner", "Enter")
	p.shows("the service answered HTTP 200")
	if r := s.next(); r.URL.Path != hookPath || r.Header.Get("Authorization") != "Bearer second-"+hookSecret {
		t.Errorf("the request is %s %v", r.URL.Path, r.Header)
	}
	if screen := p.screen(); strings.Contains(screen, "hidden") {
		t.Errorf("the terminal shows a secret:\n%s", screen)
	}

	// The app says what became of the ping.
	p.press("clear; agent-bridge ui", "Enter")
	p.shows("Threads")
	p.press("n")
	p.shows("New thread")
	p.press("Space", "Tab")
	p.write("Hello")
	p.press("Tab")
	p.write("text")
	p.press("C-s")
	eventually(t, startup, "the app says what became of the ping", func() bool { return pinged(p.screen(), "receiver") })
	s.pings(1, startup)
	p.press("Escape")
	p.shows("m members")
	p.press("m")
	p.shows("Members")
	p.shows("maybe live  ping")
}

// Every bot brings its own URL and the owner adds its secret. A bot whose service is gone changes nothing
// for the other one.
func TestTwoGrokBotsHaveTheirOwnPings(t *testing.T) {
	b := newBox(t)
	gone, s := b.newService(), b.newService()
	pipe := func(input, want string, command ...string) {
		t.Helper()
		cmd := s.command(command[0], command[1:]...)
		cmd.Stdin = strings.NewReader(input)
		r, err := exec1(cmd)
		if err != nil || r.code != 0 || !strings.Contains(r.out, want) || strings.Contains(r.out+r.errOut, "hidden") {
			t.Fatalf("%q: %v %+v", command, err, r)
		}
	}
	for name, url := range map[string]string{"news-bot": gone.URL, "shop-bot": s.URL} {
		s.runAll(0, inGrokBot(bridge, "join", name, "--client", "grok-bot", "--session", name+"-1"))
		pipe(url+hookPath+"/"+name+"\n", "waits for the owner", inGrokBot(bridge, "wake", "propose", "--as", name)...)
	}
	s.member("writer")
	s.ok("send", "--as", "writer", "--to", "news-bot,shop-bot", "--title", "Early", "x")
	s.quiet(300 * time.Millisecond)

	// The app says that something waits.
	p := s.pane(100, 24)
	p.press("agent-bridge ui", "Enter")
	p.shows("A ping waits for you, m shows it")
	p.press("m")
	p.shows("agent-bridge wake set news-bot --as owner")
	p.press("m", "q")
	p.prompt()
	p.press("clear; agent-bridge wake set news-bot --as owner", "Enter")
	p.shows("news-bot proposed a wake URL at https://127.0.0.1:")
	p.shows("Secret for news-bot")
	p.write("hidden-of-news")
	p.press("Enter")
	p.shows("news-bot is pinged at")
	pipe("hidden-of-shop\n", "shop-bot is pinged at", bridge, "wake", "set", "shop-bot", "--as", "owner")

	has := func(r *http.Request, secret string) bool { return r.Header.Get("Authorization") == "Bearer "+secret }
	out := s.ok("send", "--as", "writer", "--to", "news-bot,shop-bot", "--title", "Both", "x")
	if !pinged(out, "news-bot") || !pinged(out, "shop-bot") {
		t.Errorf("the sender reads:\n%s", out)
	}
	if r := gone.next(); r.URL.Path != hookPath+"/news-bot" || !has(r, "hidden-of-news") {
		t.Errorf("news-bot got %s %v", r.URL.Path, r.Header)
	}
	if r := s.next(); r.URL.Path != hookPath+"/shop-bot" || !has(r, "hidden-of-shop") {
		t.Errorf("shop-bot got %s %v", r.URL.Path, r.Header)
	}

	for _, name := range []string{"news-bot", "shop-bot"} {
		s.settled(name)
		s.ok("inbox", "--as", name)
		s.earlier(name, time.Hour)
	}
	gone.answer(0)
	start := time.Now()
	out = s.ok("send", "--as", "writer", "--to", "news-bot,shop-bot", "--title", "Again", "x")
	if !strings.Contains(out, "news-bot is on its way") || !pinged(out, "shop-bot") || time.Since(start) > promised(4*time.Second) {
		t.Errorf("after %s the sender reads:\n%s", time.Since(start), out)
	}

	// A new session takes the name shop-bot. The URL of the old one is not called any more.
	s.pings(1, startup)
	s.settled("shop-bot")
	s.earlier("shop-bot", time.Hour)
	if out := s.runAll(0, inGrokBot(bridge, "join", "shop-bot", "--client", "grok-bot", "--session", "shop-bot-2", "--take-over")).out; !strings.Contains(out, "The ping of shop-bot is stopped") {
		t.Errorf("the new session reads:\n%s", out)
	}
	s.ok("send", "--as", "writer", "--to", "shop-bot", "--title", "New", "x")
	s.quiet(300 * time.Millisecond)
	pipe(s.URL+hookPath+"/second\n", "waits for the owner", inGrokBot(bridge, "wake", "propose", "--as", "shop-bot")...)
	pipe("hidden-of-second", "shop-bot is pinged at", bridge, "wake", "set", "shop-bot", "--as", "owner")
	s.ok("send", "--as", "writer", "--to", "shop-bot", "--title", "Newer", "x")
	if r := s.next(); r.URL.Path != hookPath+"/second" || !has(r, "hidden-of-second") {
		t.Errorf("the new session got %s %v", r.URL.Path, r.Header)
	}
}
