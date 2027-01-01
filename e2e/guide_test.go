package e2e

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

type guideTopic struct {
	Topic string `json:"topic"`
	Texts []struct {
		Number int    `json:"number"`
		Kind   string `json:"kind"`
		Text   string `json:"text"`
	} `json:"texts"`
}

// foreign are the commands of other programs in the guide. They would change the machine.
var foreign = regexp.MustCompile(`^(curl -fsSL https://|brew upgrade |codex --|claude plugin |grok plugin |/plugin |/agent-bridge:join )`)

var quoted = regexp.MustCompile("`((?:echo 'URL' \\| )?agent-bridge [^`]*)`")

// Every command in the guide runs against the real program, so that the help stays right when a command
// changes. NAME is marketing-bot and OTHER is launch-bot. The texts of a page share a mailbox and run in
// their order, as the owner uses them.
func TestTheCommandsOfTheGuideWork(t *testing.T) {
	topics := parseJSON[struct {
		Topics []guideTopic `json:"topics"`
	}](t, newBox(t).ok("guide", "--name", "marketing-bot", "--json")).Topics
	used := map[string]bool{}
	for _, topic := range topics {
		var steps []func(*guidePage)
		for _, text := range topic.Texts {
			body := strings.ReplaceAll(text.Text, "OTHER", "launch-bot")
			var commands []string
			switch {
			case text.Kind == "say":
				for _, m := range quoted.FindAllStringSubmatch(body, -1) {
					commands = append(commands, m[1])
				}
			case text.Kind == "file" && strings.HasPrefix(body, "[{"):
				steps = append(steps, func(p *guidePage) {
					must(os.WriteFile(filepath.Join(p.home, "clients.json"), []byte(body), 0o600))
					p.ok("who")
				})
			case text.Kind == "file" && strings.HasPrefix(body, `{"pause"`):
				steps = append(steps, func(p *guidePage) {
					must(os.WriteFile(filepath.Join(p.home, "config.json"), []byte(body), 0o600))
					p.ok("who")
				})
			case text.Kind == "file":
				// These go into the configuration of Codex and of Grok Build.
				if !strings.Contains(body, "[sandbox_workspace_write]\nwritable_roots = [\"/") &&
					body != "[permission]\nallow = [\"Bash(agent-bridge *)\"]" {
					t.Errorf("%s: nobody checks this file: %s", topic.Topic, body)
				}
			case strings.HasPrefix(body, "agent-bridge "):
				commands = []string{body}
			case !foreign.MatchString(body):
				t.Errorf("%s: nobody checks this command: %s", topic.Topic, body)
			}
			if len(commands) == 0 {
				continue
			}
			for _, c := range commands {
				words := strings.Fields(c[strings.Index(c, "agent-bridge "):])
				used[words[1]] = true
				if words[1] == "wake" {
					used["wake "+words[2]] = true
				}
			}
			steps = append(steps, func(p *guidePage) { p.text(text.Kind == "say", commands) })
		}
		if len(steps) == 0 {
			continue
		}
		t.Run(topic.Topic, func(t *testing.T) {
			p := &guidePage{box: newBox(t), topic: topic.Topic}
			p.service = p.box.newService()
			p.member("launch-bot")
			for _, step := range steps {
				step(p)
			}
		})
	}
	for _, c := range []string{"join", "leave", "remove", "who", "send", "reply", "inbox", "read", "ack", "thread", "watch", "ui", "export", "import", "version",
		"wake propose", "wake set", "wake test", "wake show", "wake off"} {
		if !used[c] {
			t.Errorf("the guide does not use %s any more or the test does not find it", c)
		}
	}
}

// guidePage is the mailbox of one page. The wake URL is one of the test.
type guidePage struct {
	box
	service *service
	topic   string
	// joined says that marketing-bot has its name, woken that the owner confirmed how to wake it.
	joined, woken bool
	started       bool
}

// text runs the commands of one text one after the other. What the owner says to an agent runs inside of
// a client, the rest in a plain terminal. Before that it does what the reader of the text has done already.
func (p *guidePage) text(agent bool, commands []string) {
	p.t.Helper()
	first, all := commands[0], strings.Join(commands, "\n")
	if strings.HasPrefix(first, "agent-bridge join ") {
		p.run(agent, first)
		commands = commands[1:]
	} else if !p.joined {
		p.runAll(0, inClaude("c1", bridge, "join", "marketing-bot"))
	}
	p.joined = true
	if !p.started {
		p.started = true
		p.send("--as", "launch-bot", "--to", "marketing-bot,owner", "--title", "Launch copy", "x")
		p.send("--as", "launch-bot", "--thread", "t1", "y")
	}
	if !agent && strings.Contains(all, "agent-bridge wake ") {
		// The agent has proposed something. On the page of Codex it is a command that does nothing here.
		sets := strings.Contains(all, "wake set") && !strings.Contains(all, "--command")
		if p.woken && sets {
			p.ok("wake", "off", "marketing-bot", "--as", "owner")
			p.woken = false
		}
		if !p.woken {
			if p.topic == "codex" {
				p.run(false, "agent-bridge wake propose --as marketing-bot --command true")
			} else {
				p.run(false, "echo 'URL' | agent-bridge wake propose --as marketing-bot")
			}
			if !sets {
				p.run(false, "agent-bridge wake set marketing-bot --as owner")
			}
			p.woken = true
		}
	}
	for _, c := range commands {
		p.run(agent, c)
	}
	if strings.Contains(all, "agent-bridge leave") || strings.Contains(all, "agent-bridge remove") {
		p.joined, p.woken = false, false
	}
}

func (p *guidePage) run(agent bool, line string) {
	p.t.Helper()
	line = strings.ReplaceAll(line, "'URL'", "'"+p.service.URL+hookPath+"'")
	words := strings.Fields(line[strings.Index(line, "agent-bridge "):])
	switch words[1] {
	case "ui":
		pane := p.pane(80, 24)
		pane.press(line, "Enter")
		pane.shows("Launch copy")
	case "watch":
		w := p.watch(bridge, words[1:]...)
		// The agent may have closed the first thread.
		m := p.box.send("--as", "launch-bot", "--to", "marketing-bot,owner", "--title", "More", "z")
		for !strings.HasPrefix(w.next(startup), fmt.Sprintf("m%d ", m.ID)) {
		}
	default:
		if words[1] == "import" {
			p.oldChat(filepath.Join(filepath.Dir(p.home), ".ai-chat"))
		}
		args := []string{"sh", "-c", "cd " + p.t.TempDir() + " && " + line}
		if agent {
			args = inClaude("c1", args...)
		}
		if p.topic == "codex" && strings.Contains(line, "wake set") {
			args[2] += " --yes"
		}
		cmd := p.command(args[0], args[1:]...)
		if words[1] == "wake" && words[2] == "set" {
			cmd.Stdin = strings.NewReader(hookSecret)
		}
		if r, err := exec1(cmd); err != nil || r.code != 0 {
			p.t.Fatalf("%s: %v %+v", line, err, r)
		}
	}
}

// The program below the app is a terminal that keeps what it gets for the clipboard.
func TestTheAppCopiesATextToTheClipboard(t *testing.T) {
	b := newBox(t)
	want := strings.TrimSpace(b.ok("guide", "grok-bot", "--text", "1"))
	if n := strings.Count(want, "\n"); n != 10 {
		t.Errorf("the text has %d line breaks, want the 10 of the page:\n%s", n, want)
	}
	for _, c := range []struct{ name, setting, start string }{
		{"in tmux with its defaults", "external", "agent-bridge ui"},
		{"in a terminal that knows OSC 52", "on", "env -u TMUX agent-bridge ui"},
	} {
		t.Run(c.name, func(t *testing.T) {
			p := newBox(t).pane(80, 24)
			p.tmux("set-option", "-s", "set-clipboard", c.setting)
			p.press(c.start, "Enter")
			p.shows("There are no threads yet")
			p.press("?", "j", "j", "Enter")
			p.shows("[1] You share")
			p.press("1")
			p.shows("Copied. Not there?")
			eventually(t, startup, "the text is in the clipboard", func() bool {
				r, err := exec1(p.command("tmux", "-S", p.socket, "show-buffer"))
				return err == nil && strings.TrimSpace(r.out) == want
			})
		})
	}
}
