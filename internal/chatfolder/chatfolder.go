// Package chatfolder reads a folder in which agents wrote to each other in Markdown files, before there
// was a mailbox. Every agent has a folder of its own in it with one file for each message:
//
//	# Title
//
//	Date: 2026-01-31
//	From: writer
//	To: tester, editor
//	Re: ~/.ai-chat/tester/2026-01-31-plan.md
//	Status: open
//
//	Text
package chatfolder

import (
	"fmt"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/foobar-beer/agent-bridge/internal/store"
)

// Remark says something about one file.
type Remark struct {
	File string `json:"file"`
	Text string `json:"text"`
}

// Folder is what was found.
type Folder struct {
	Conversations []store.History
	// LeftOut are the files that are no messages. Notes are about messages.
	LeftOut, Notes []Remark
}

// message is a file with a message.
type message struct {
	file  string // such as writer/2026-01-31-plan.md
	title string
	re    string
	past  store.PastMessage
	// index is the place in its conversation, or one of the two below.
	index int
}

const (
	waiting = -1 - iota
	// placing is a message that waits for the one that it answers.
	placing
)

var (
	field = regexp.MustCompile(`^([A-Za-z]+):[ \t]*(.*)$`)
	// target finds the file in a Re line. The path in front of it does not matter, because the folder may
	// have been moved. There can be backticks around it and words after it.
	target = regexp.MustCompile("([^/\\s`]+/[^/\\s`]+\\.md)")
	// round is what an answer adds to the name of the file that it answers.
	round = regexp.MustCompile(`(-(reply|addendum|correction)(-[0-9]+)?)+$`)
)

// Read reads the folder and changes nothing in it. Hidden files are passed over.
func Read(dir string) (Folder, error) {
	f := Folder{LeftOut: []Remark{}, Notes: []Remark{}}
	files, err := f.files(dir)
	if err != nil {
		return f, err
	}
	var list []*message
	byFile := map[string]*message{}
	for _, name := range files {
		m, reason, err := f.message(dir, name)
		if err != nil {
			return f, err
		}
		if reason != "" {
			f.LeftOut = append(f.LeftOut, Remark{name, reason})
			continue
		}
		list = append(list, m)
		byFile[name] = m
	}
	// The files are sorted by name, so that is the order of those with the same time.
	slices.SortStableFunc(list, func(a, b *message) int { return a.past.SentAt.Compare(b.past.SentAt) })

	groups := groups{}
	for _, m := range list {
		groups.join(m.file, topic(m.file))
		if re := target.FindString(m.re); re != "" {
			groups.join(m.file, re)
			groups.join(re, topic(re))
		}
	}
	conversations := map[string]int{}
	var add func(m *message)
	add = func(m *message) {
		if m.index != waiting {
			return
		}
		m.index = placing
		answered := byFile[target.FindString(m.re)]
		if answered != nil {
			add(answered)
		} else if m.re != "" {
			re := target.FindString(m.re)
			if re == "" {
				re = m.re
			}
			f.Notes = append(f.Notes, Remark{m.file, "answers " + re + ", which is not here"})
		}
		key := groups.of(m.file)
		at, ok := conversations[key]
		if !ok {
			at = len(f.Conversations)
			conversations[key] = at
			f.Conversations = append(f.Conversations, store.History{Title: m.title})
		}
		h := &f.Conversations[at]
		m.past.Answers = -1
		if answered != nil && answered.index >= 0 {
			m.past.Answers = answered.index
		}
		m.index = len(h.Messages)
		h.Messages = append(h.Messages, m.past)
	}
	for _, m := range list {
		add(m)
	}
	return f, nil
}

// files lists the files of the folder and of the folders of the agents in it.
func (f *Folder) files(dir string) ([]string, error) {
	var files []string
	visible := func(sub string, each func(name string, isDir bool)) error {
		entries, err := os.ReadDir(filepath.Join(dir, sub))
		if err != nil {
			return err
		}
		for _, e := range entries {
			if !strings.HasPrefix(e.Name(), ".") {
				each(path.Join(sub, e.Name()), e.IsDir())
			}
		}
		return nil
	}
	var agents []string
	err := visible("", func(name string, isDir bool) {
		if isDir {
			agents = append(agents, name)
		} else {
			files = append(files, name)
		}
	})
	for _, agent := range agents {
		if err != nil {
			break
		}
		err = visible(agent, func(name string, isDir bool) {
			if isDir {
				f.LeftOut = append(f.LeftOut, Remark{name, "a folder inside the folder of an agent"})
			} else {
				files = append(files, name)
			}
		})
	}
	return files, err
}

// message reads one file. The reason says why it is none.
func (f *Folder) message(dir, name string) (m *message, reason string, err error) {
	if path.Ext(name) != ".md" {
		return nil, "no Markdown file", nil
	}
	full := filepath.Join(dir, filepath.FromSlash(name))
	info, err := os.Stat(full)
	if err != nil {
		return nil, "", err
	}
	if info.Size() > store.MaxBody {
		return nil, fmt.Sprintf("larger than %d bytes", store.MaxBody), nil
	}
	raw, err := os.ReadFile(full)
	if err != nil {
		return nil, "", err
	}
	if !utf8.Valid(raw) {
		return nil, "not valid UTF-8", nil
	}

	title, fields := head(string(raw))
	from, to := names(fields["from"]), names(fields["to"])
	day, _, _ := strings.Cut(fields["date"], " ")
	date, dateErr := time.ParseInLocation(time.DateOnly, day, time.Local)
	var missing []string
	for _, v := range []struct {
		what string
		ok   bool
	}{{"title", title != ""}, {"Date", dateErr == nil}, {"From", len(from) == 1}, {"To", len(to) > 0}} {
		if !v.ok {
			missing = append(missing, v.what)
		}
	}
	if len(missing) > 0 {
		return nil, "no message, it has no valid " + strings.Join(missing, ", "), nil
	}

	// Date has only the day. The time of the file is better as long as nobody changed the file later.
	at := info.ModTime()
	if at.Local().Format(time.DateOnly) != day {
		at = date
		f.Notes = append(f.Notes, Remark{name, "gets the day " + day + " without a time, because the file was changed on another day"})
	}
	return &message{file: name, title: title, re: fields["re"], index: waiting,
		past: store.PastMessage{From: from[0], To: to, SentAt: at, Body: string(raw)}}, "", nil
}

// head returns the title and the lines below it up to the text. The first line of a kind counts.
func head(s string) (title string, fields map[string]string) {
	fields = map[string]string{}
	for line := range strings.Lines(s) {
		line = strings.TrimSpace(line)
		match := field.FindStringSubmatch(line)
		switch {
		case title == "" && line != "":
			after, ok := strings.CutPrefix(line, "# ")
			if !ok {
				return "", fields
			}
			title = strings.TrimSpace(after)
		case match != nil:
			if key := strings.ToLower(match[1]); fields[key] == "" {
				fields[key] = strings.TrimSpace(match[2])
			}
		case line != "" || len(fields) > 0:
			return title, fields
		}
	}
	return title, fields
}

// names reads the names in a From or To line. The model in parentheses does not belong to a name. The
// names of the folder are lower case, so Grok is the agent grok.
func names(s string) []string {
	var list []string
	for _, name := range strings.Split(s, ",") {
		name, _, _ = strings.Cut(name, "(")
		name = strings.ToLower(strings.Join(strings.Fields(strings.ReplaceAll(name, "`", "")), " "))
		if name != "" && !slices.Contains(list, name) {
			list = append(list, name)
		}
	}
	return list
}

// topic is the part of a file name that all messages of a conversation share.
func topic(file string) string {
	return "topic " + round.ReplaceAllString(strings.TrimSuffix(path.Base(file), ".md"), "")
}

// groups joins what belongs together. A value points to another one of its group, the last one to nothing.
type groups map[string]string

func (g groups) of(v string) string {
	for g[v] != "" {
		v = g[v]
	}
	return v
}

func (g groups) join(a, b string) {
	if a, b = g.of(a), g.of(b); a != b {
		g[a] = b
	}
}
