// Package guide holds the help for the owner: how agents join, how they leave and the everyday tasks.
// The command line and the terminal app show the same pages.
package guide

import (
	"embed"
	"fmt"
	"regexp"
	"strings"

	"github.com/charmbracelet/x/ansi"

	"github.com/foobar-beer/agent-bridge/internal/text"
)

// The pages are Markdown with a few rules. A paragraph is one line. A fenced block is a text to copy
// and says what it is: sh is a command for the owner's terminal, say is for the chat of an agent, claude
// is a command of Claude Code and file is for a file that the text before names. A line such as @not-found takes in another page. NAME is the agent
// that the page is about, OWNER is the owner, MAILBOX is the data directory and OTHER is another agent,
// which only the reader knows.
//
//go:embed pages/*.md
var pages embed.FS

// The placeholders that a page can contain.
const (
	Name    = "NAME"
	owner   = "OWNER"
	mailbox = "MAILBOX"
)

var placeholder = regexp.MustCompile(`\b(` + Name + `|` + owner + `|` + mailbox + `)\b`)

// Topic is one page.
type Topic struct {
	ID    string
	Group string
	Title string
	parts []part
}

// part is a paragraph, a heading or a text to copy. Only the last one has a kind.
type part struct{ kind, body string }

// Copy is a text that the owner pastes or runs. Kind is sh, say, claude or file.
type Copy struct {
	Number int    `json:"number"`
	Kind   string `json:"kind"`
	Text   string `json:"text"`
}

// The groups in the order of the pages.
const (
	agents   = "AGENTS"
	everyDay = "EVERY DAY"
)

var order = []struct{ group, id string }{
	{agents, "claude-code"}, {agents, "grok-build"}, {agents, "grok-bot"}, {agents, "codex"}, {agents, "other-agent"}, {agents, "disconnect"},
	{everyDay, "follow"}, {everyDay, "together"}, {everyDay, "needs-you"}, {everyDay, "paused"}, {everyDay, "clean-up"},
	{everyDay, "import"}, {everyDay, "export"}, {everyDay, "update"},
}

// Topics returns every page. An empty agent stays NAME. home is the data directory.
func Topics(agent, ownerName, home string) []Topic {
	if agent == "" {
		agent = Name
	}
	var list []Topic
	for _, o := range order {
		t := Topic{ID: o.id, Group: o.group}
		source := placeholder.ReplaceAllStringFunc(page(o.id), func(s string) string {
			switch s {
			case owner:
				return ownerName
			case mailbox:
				return home
			}
			return agent
		})
		t.Title, t.parts = parse(source)
		list = append(list, t)
	}
	return list
}

func page(id string) string {
	raw, err := pages.ReadFile("pages/" + id + ".md")
	if err != nil {
		panic(err) // the pages are part of the program
	}
	lines := strings.Split(strings.TrimSpace(string(raw)), "\n")
	for i, l := range lines {
		if name, ok := strings.CutPrefix(l, "@"); ok {
			lines[i] = page(name)
		}
	}
	return strings.Join(lines, "\n")
}

func parse(source string) (title string, parts []part) {
	kind, block := "", []string(nil)
	for _, l := range strings.Split(source, "\n") {
		mark, fence := strings.CutPrefix(l, "```")
		switch {
		case fence && kind == "":
			kind, block = mark, nil
		case fence:
			parts = append(parts, part{kind, strings.Join(block, "\n")})
			kind = ""
		case kind != "":
			block = append(block, l)
		case title == "":
			title = strings.TrimPrefix(l, "# ")
		case l != "":
			parts = append(parts, part{"", l})
		}
	}
	return title, parts
}

// Copies returns the texts to copy. They are numbered as on the page.
func (t Topic) Copies() []Copy {
	list := []Copy{}
	for _, p := range t.parts {
		if p.kind != "" {
			list = append(list, Copy{len(list) + 1, p.kind, p.body})
		}
	}
	return list
}

// Line is one line of a page on the screen.
type Line struct {
	// Label is the number in front of a text to copy, or the space below it.
	Label   string
	Text    string
	Heading bool
	Copy    bool
}

// Lines draws the page without its title.
func (t Topic) Lines(width int, m ansi.Method) []Line {
	var lines []Line
	n := 0
	for i, p := range t.parts {
		heading, isHeading := strings.CutPrefix(p.body, "## ")
		item := func(p part) bool { return p.kind == "" && strings.HasPrefix(p.body, "- ") }
		if i > 0 && !(item(p) && item(t.parts[i-1])) {
			lines = append(lines, Line{})
		}
		switch {
		case p.kind != "":
			n++
			label := fmt.Sprintf("[%d] ", n)
			for _, r := range text.Wrap(p.body, max(1, width-len(label)), m) {
				lines = append(lines, Line{Label: label, Text: r.Text, Copy: true})
				label = strings.Repeat(" ", len(label))
			}
		case isHeading:
			lines = append(lines, Line{Text: heading, Heading: true})
		default:
			for _, r := range text.Wrap(p.body, width, m) {
				lines = append(lines, Line{Text: r.Text})
			}
		}
	}
	return lines
}
