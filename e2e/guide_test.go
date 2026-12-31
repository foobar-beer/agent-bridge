package e2e

import (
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
var foreign = regexp.MustCompile(`^(gh api repos/|codex --|claude plugin |grok plugin |/plugin |/agent-bridge:join )`)

var quoted = regexp.MustCompile("`((?:echo 'URL' \\| )?agent-bridge [^`]*)`")

// Every command in the guide runs against the real program, so that the help stays right when a command
// changes. NAME is marketing-bot and OTHER is launch-bot.
func TestTheCommandsOfTheGuideWork(t *testing.T) {
	topics := parseJSON[struct {
		Topics []guideTopic `json:"topics"`
	}](t, newBox(t).ok("guide", "--name", "marketing-bot", "--json")).Topics
	used := map[string]bool{}
	for _, topic := range topics {
		for _, text := range topic.Texts {
			body := strings.ReplaceAll(text.Text, "OTHER", "launch-bot")
			var commands []string
			switch {
			case text.Kind == "say":
				for _, m := range quoted.FindAllStringSubmatch(body, -1) {
					commands = append(commands, m[1])
				}
			case text.Kind == "file" && strings.HasPrefix(body, "[{"):
				t.Run(topic.Topic, func(t *testing.T) {
					b := newBox(t)
					b.configure("{}")
					must(os.WriteFile(filepath.Join(b.home, "clients.json"), []byte(body), 0o600))
					b.ok("who")
				})
			case text.Kind == "file":
				if !strings.Contains(body, "[sandbox_workspace_write]\nwritable_roots = [\"/") {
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
			t.Run(topic.Topic, func(t *testing.T) { runGuide(newBox(t), topic.Topic, text.Kind == "say", commands) })
		}
	}
	for _, c := range []string{"join", "leave", "remove", "who", "send", "reply", "inbox", "read", "ack", "thread", "watch", "ui", "export", "version",
		"wake propose", "wake set", "wake test", "wake show", "wake off"} {
		if !used[c] {
			t.Errorf("the guide does not use %s any more or the test does not find it", c)
		}
	}
}

// runGuide runs the commands of one text one after the other. What the owner says to an agent runs inside
// of a client, the rest in a plain terminal. The wake URL is one of the test. On the page of Codex a
// command takes its place, which does nothing here.
func runGuide(b box, topic string, agent bool, commands []string) {
	b.t.Helper()
	b.member("launch-bot")
	var s *service
	if strings.Contains(strings.Join(commands, "\n"), "agent-bridge wake ") {
		s = b.newService()
	}
	run := func(line string) {
		b.t.Helper()
		if s != nil {
			line = strings.ReplaceAll(line, "'URL'", "'"+s.URL+hookPath+"'")
		}
		words := strings.Fields(line[strings.Index(line, "agent-bridge "):])
		switch words[1] {
		case "ui":
			p := b.pane(80, 24)
			p.press(line, "Enter")
			p.shows("Launch copy")
		case "watch":
			b.watch(bridge, words[1:]...).expect(startup, 1, 2)
		default:
			args := []string{"sh", "-c", "cd " + b.t.TempDir() + " && " + line}
			if agent {
				args = inClaude("c1", args...)
			}
			if topic == "codex" && strings.Contains(line, "wake set") {
				args[2] += " --yes"
			}
			cmd := b.command(args[0], args[1:]...)
			if words[1] == "wake" && words[2] == "set" && !strings.Contains(line, "--bearer") {
				cmd.Stdin = strings.NewReader(hookSecret)
			}
			if r, err := exec1(cmd); err != nil || r.code != 0 {
				b.t.Fatalf("%s: %v %+v", line, err, r)
			}
		}
	}
	if strings.HasPrefix(commands[0], "agent-bridge join ") {
		run(commands[0])
		commands = commands[1:]
	} else {
		b.runAll(0, inClaude("c1", bridge, "join", "marketing-bot"))
	}
	if s != nil && !agent {
		// The bot did its part. Only the first confirmation comes from the guide.
		if topic == "codex" {
			run("agent-bridge wake propose --as marketing-bot --command true")
		} else {
			run("echo 'URL' | agent-bridge wake propose --as marketing-bot")
		}
		if c := commands[0]; !strings.Contains(c, "wake set") || strings.Contains(c, "--bearer") {
			run("agent-bridge wake set marketing-bot --as owner")
		}
	}
	b.send("--as", "launch-bot", "--to", "marketing-bot,owner", "--title", "Launch copy", "x")
	b.send("--as", "launch-bot", "--thread", "t1", "y")
	for _, c := range commands {
		run(c)
	}
}

// The program below the app is a terminal that keeps what it gets for the clipboard.
func TestTheAppCopiesATextToTheClipboard(t *testing.T) {
	b := newBox(t)
	want := strings.TrimSpace(b.ok("guide", "grok-bot", "--text", "1"))
	if n := strings.Count(want, "\n"); n != 9 {
		t.Errorf("the text has %d line breaks, want the 9 of the page:\n%s", n, want)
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
