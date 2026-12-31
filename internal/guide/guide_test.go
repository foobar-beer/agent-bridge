package guide

import (
	"os"
	"regexp"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
)

func TestThePagesAreComplete(t *testing.T) {
	files, err := pages.ReadDir("pages")
	if err != nil {
		t.Fatal(err)
	}
	used := map[string]bool{"not-found.md": true}
	for _, topic := range Topics("", "jane") {
		used[topic.ID+".md"] = true
		copies := topic.Copies()
		if topic.Title == "" || len(topic.Title) > 40 || len(copies) == 0 || len(copies) > 9 {
			t.Errorf("%s has the title %q and %d texts", topic.ID, topic.Title, len(copies))
		}
		for _, c := range copies {
			if c.Kind != "sh" && c.Kind != "say" && c.Kind != "claude" {
				t.Errorf("%s: text %d is of the kind %q", topic.ID, c.Number, c.Kind)
			}
			if c.Kind != "say" && strings.Contains(c.Text, "\n") {
				t.Errorf("%s: text %d is more than one command", topic.ID, c.Number)
			}
			if strings.Contains(c.Text, "OWNER") {
				t.Errorf("%s: text %d has no name of the owner", topic.ID, c.Number)
			}
		}
		for _, p := range topic.parts {
			// The test in e2e runs only the commands in the texts to copy.
			if p.kind == "" && regexp.MustCompile("(^| )agent-bridge [a-z]|`|^@").MatchString(p.body) {
				t.Errorf("%s: a command outside of the texts to copy: %s", topic.ID, p.body)
			}
			if regexp.MustCompile(`[–—]|, and `).MatchString(p.body) {
				t.Errorf("%s: wrong punctuation: %s", topic.ID, p.body)
			}
		}
		for _, l := range topic.Lines(50, ansi.WcWidth) {
			if ansi.StringWidth(l.Label+l.Text) > 50 {
				t.Errorf("%s: too long: %q", topic.ID, l.Label+l.Text)
			}
		}
	}
	for _, f := range files {
		if !used[f.Name()] {
			t.Errorf("%s is on no list", f.Name())
		}
	}
}

func TestTheNameGoesIntoTheTexts(t *testing.T) {
	for _, topic := range Topics("helper", "jane") {
		for _, c := range topic.Copies() {
			if strings.Contains(c.Text, "NAME") {
				t.Errorf("%s: text %d still has the placeholder: %s", topic.ID, c.Number, c.Text)
			}
		}
	}
}

// The routine that a Grok Bot creates has to be the one that it deletes later.
func TestTheRoutineOfGrokBotHasOneName(t *testing.T) {
	for id, want := range map[string][]string{
		"grok-bot":   {`Create a routine with the name "Watch agent-bridge inbox"`},
		"disconnect": {"delete your routine \"Watch agent-bridge inbox\", then run `agent-bridge leave", `Delete your routine "Watch agent-bridge inbox".`},
	} {
		for _, w := range want {
			if !strings.Contains(page(id), w) {
				t.Errorf("%s does not say: %s", id, w)
			}
		}
	}
}

// Nothing runs the installer in a test, so at least there is only one way to call it.
func TestTheInstallCommandIsTheOneOfTheReadme(t *testing.T) {
	readme, err := os.ReadFile("../../README.md")
	if err != nil {
		t.Fatal(err)
	}
	for _, topic := range Topics("", "jane") {
		if topic.ID == "update" && !strings.Contains(string(readme), "\n"+topic.Copies()[0].Text+"\n") {
			t.Errorf("README.md does not have: %s", topic.Copies()[0].Text)
		}
	}
}
