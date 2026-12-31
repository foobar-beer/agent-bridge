package guide

import (
	"os"
	"regexp"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
)

// removesAtOnce finds a command that deletes for good without a look at it. The name or the number in a text to
// copy is only an example and can belong to something that the owner needs.
var removesAtOnce = regexp.MustCompile("agent-bridge (remove|thread delete)\\b[^\n`]*--yes")

func TestThePagesAreComplete(t *testing.T) {
	files, err := pages.ReadDir("pages")
	if err != nil {
		t.Fatal(err)
	}
	used := map[string]bool{"not-found.md": true}
	for _, topic := range Topics("", "jane", "/data") {
		used[topic.ID+".md"] = true
		copies := topic.Copies()
		if topic.Title == "" || len(topic.Title) > 40 || len(copies) == 0 || len(copies) > 9 {
			t.Errorf("%s has the title %q and %d texts", topic.ID, topic.Title, len(copies))
		}
		for _, c := range copies {
			if c.Kind != "sh" && c.Kind != "say" && c.Kind != "claude" && c.Kind != "file" {
				t.Errorf("%s: text %d is of the kind %q", topic.ID, c.Number, c.Kind)
			}
			if c.Kind != "say" && c.Kind != "file" && strings.Contains(c.Text, "\n") {
				t.Errorf("%s: text %d is more than one command", topic.ID, c.Number)
			}
			if removesAtOnce.MatchString(c.Text) {
				t.Errorf("%s: text %d deletes without showing first what would go: %s", topic.ID, c.Number, c.Text)
			}
			if strings.Contains(c.Text, "OWNER") || strings.Contains(c.Text, "MAILBOX") {
				t.Errorf("%s: text %d has no name of the owner or no directory", topic.ID, c.Number)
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
	for _, topic := range Topics("helper", "jane", "/data") {
		for _, c := range topic.Copies() {
			if strings.Contains(c.Text, "NAME") {
				t.Errorf("%s: text %d still has the placeholder: %s", topic.ID, c.Number, c.Text)
			}
		}
	}
}

// The routines that a Grok Bot creates or takes have to be the ones that it deletes later. It checks its inbox
// every 5 minutes until the owner says that the wake URL works.
func TestGrokBotDeletesTheRoutinesThatItUses(t *testing.T) {
	for id, want := range map[string][]string{
		"grok-bot": {`Create a routine with the name "Watch agent-bridge inbox"`, `You need a second routine that starts when its wake URL is called. If you have one`,
			`You need a routine that starts when its wake URL is called. If you have one`, `at the routine that the bot named`, `Keep the routine with the wake URL`,
			"Keep the 5 minutes until I tell you that the wake URL works.", "The wake URL works. Let the routine that checks"},
		"disconnect": {"delete the routine \"Watch agent-bridge inbox\" and the one that agent-bridge wakes with its URL, then run `agent-bridge leave",
			`Delete the routine "Watch agent-bridge inbox" and the one that agent-bridge wakes with its URL.`},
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
	for _, topic := range Topics("", "jane", "/data") {
		if topic.ID == "update" && !strings.Contains(string(readme), "\n"+topic.Copies()[0].Text+"\n") {
			t.Errorf("README.md does not have: %s", topic.Copies()[0].Text)
		}
	}
}

// The page of Grok Bot names some of its texts by their number.
func TestTheNumbersOnThePageOfGrokBot(t *testing.T) {
	copies := topic(t, "grok-bot").Copies()
	for number, want := range map[int]string{2: "echo 'URL' | agent-bridge wake propose", 3: "wake set NAME --as jane"} {
		if !strings.Contains(copies[number-1].Text, want) {
			t.Errorf("text %d is not the one with %q: %s", number, want, copies[number-1].Text)
		}
	}
	for _, w := range []string{"again with [3]", "Paste [2] again"} {
		if !strings.Contains(page("grok-bot"), w) {
			t.Errorf("the page does not say %q any more", w)
		}
	}
}

func topic(t *testing.T, id string) Topic {
	t.Helper()
	for _, topic := range Topics("", "jane", "/data") {
		if topic.ID == id {
			return topic
		}
	}
	t.Fatalf("there is no page %s", id)
	return Topic{}
}

// The notice arrives in Codex like a text of the owner, so it has to say that it is none.
func TestTheNoticeForCodexIsNoApproval(t *testing.T) {
	for _, want := range []string{"not written by the owner", "never the approval of the owner", "--thread {session}"} {
		if !strings.Contains(topic(t, "codex").Copies()[2].Text, want) {
			t.Errorf("the text for Codex does not contain %q", want)
		}
	}
}
