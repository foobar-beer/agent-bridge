package store

import (
	"regexp"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// MaxBody is the largest message in bytes.
const MaxBody = 1 << 20

const (
	maxName  = 64
	maxTitle = 200
	maxID    = 256
)

var (
	kebab = regexp.MustCompile(`^[a-z][a-z0-9]*(-[a-z0-9]+)*$`)
	// version matches 5, v4, r1, 4o and 70b. It leaves out words such as k8s, i18n and s3.
	version = regexp.MustCompile(`^([vr]?[0-9]+|[0-9]+[a-z])$`)
	// glued matches a version at the end of a word, as in llama3 or gpt4o.
	glued = regexp.MustCompile(`[0-9]+[a-z]?$`)
	// oSeries are the OpenAI models that are named only by a version.
	oSeries = regexp.MustCompile(`^o[0-9]$`)
)

// modelWords are models, vendors and their products. Several sessions run on each of them, so they
// do not say who a member is.
var modelWords = words(`claude anthropic opus sonnet haiku grok xai gpt chatgpt openai codex gemini
	google llama meta mistral deepseek qwen copilot cursor ollama`)

// plainWords add nothing to a model name: "claude-code" or "gpt-5-mini" is still only a model.
var plainWords = words(`build chat cli code fast flash latest lite mini nano preview pro turbo`)

func words(list string) map[string]bool {
	set := map[string]bool{}
	for _, w := range strings.Fields(list) {
		set[w] = true
	}
	return set
}

// CheckName accepts a kebab-case name that says more than which model is behind it.
func CheckName(name string) error {
	if len(name) > maxName || !kebab.MatchString(name) {
		return fail(KindInvalid, "%q is not a valid member name: use lower case words joined by hyphens, such as marketing-bot, at most %d characters", name, maxName)
	}
	model := false
	for _, w := range strings.Split(name, "-") {
		switch {
		case modelWords[w], modelWords[glued.ReplaceAllString(w, "")], oSeries.MatchString(w):
			model = true
		case plainWords[w], version.MatchString(w):
		default:
			return nil
		}
	}
	if model {
		return fail(KindInvalid, "%q only names a model or a vendor. Several sessions run on the same model, so pick a name for the role, such as marketing-bot", name)
	}
	return nil
}

// cleanTitle keeps a title on one line, because it is printed in lists and in watcher notices.
func cleanTitle(title string) (string, error) {
	if !utf8.ValidString(title) {
		return "", fail(KindInvalid, "the title is not valid UTF-8")
	}
	title = strings.Join(strings.Fields(strings.Map(func(r rune) rune {
		switch {
		case unicode.IsSpace(r):
			return ' '
		case unicode.IsControl(r):
			return -1
		}
		return r
	}, title)), " ")
	if title == "" {
		return "", fail(KindInvalid, "a new thread needs a title")
	}
	if utf8.RuneCountInString(title) > maxTitle {
		return "", fail(KindInvalid, "the title is longer than %d characters", maxTitle)
	}
	return title, nil
}

func checkBody(body string) error {
	switch {
	case !utf8.ValidString(body):
		return fail(KindInvalid, "the message is not valid UTF-8")
	case strings.TrimSpace(body) == "":
		return fail(KindInvalid, "the message is empty")
	case len(body) > MaxBody:
		return fail(KindInvalid, "the message is larger than %d bytes, send the path of a file instead", MaxBody)
	}
	return nil
}

// NewSessionID suggests a session id for a client that publishes none. With the time in it a new session
// under the same name is not taken for the one before.
func NewSessionID(name string, now time.Time) string { return name + "-" + now.Format("20060102-1504") }

func checkSession(key SessionKey) error {
	if len(key.Client) > maxName || !kebab.MatchString(key.Client) {
		return fail(KindInvalid, "%q is not a valid client name: use lower case words joined by hyphens", key.Client)
	}
	if key.ID == "" || len(key.ID) > maxID || strings.ContainsFunc(key.ID, func(r rune) bool { return !unicode.IsPrint(r) }) {
		return fail(KindInvalid, "%q is not a valid session id", key.ID)
	}
	return nil
}
