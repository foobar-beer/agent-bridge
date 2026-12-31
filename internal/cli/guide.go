package cli

import (
	"context"
	"flag"
	"fmt"
	"strings"

	"github.com/charmbracelet/x/ansi"

	"github.com/foobar-beer/agent-bridge/internal/app"
	"github.com/foobar-beer/agent-bridge/internal/config"
	"github.com/foobar-beer/agent-bridge/internal/guide"
	"github.com/foobar-beer/agent-bridge/internal/store"
)

const guideWidth = 80

func guideCommand(fs *flag.FlagSet) runner {
	name := fs.String("name", "", "`name` of the agent, it goes into the texts instead of "+guide.Name)
	number := fs.Int("text", 0, "print only the text with this `number`, to copy it")
	return func(_ context.Context, c *call, args []string) error {
		if *name != "" {
			if err := store.CheckName(*name); err != nil {
				return err
			}
		}
		topics := guide.Topics(*name, c.ownerName(), c.mailbox())
		if len(args) > 1 {
			return usagef("guide shows one topic at a time")
		}
		if len(args) == 0 {
			if *number != 0 {
				return usagef("--text needs a topic")
			}
			return c.listTopics(topics)
		}
		for _, t := range topics {
			if t.ID == args[0] {
				return c.showTopic(t, *number)
			}
		}
		return usagef("there is no topic %q, see: %s guide", args[0], app.Name)
	}
}

// ownerName reads only the configuration. The help has to work without a mailbox and also when the
// configuration has a mistake.
func (c *call) ownerName() string {
	home, err := config.Home(c.Getenv)
	if err == nil {
		if cfg, err := config.Load(home); err == nil {
			return cfg.Owner
		}
	}
	return config.Default().Owner
}

// mailbox is the data directory for the texts, also when there is none yet.
func (c *call) mailbox() string {
	home, err := config.Home(c.Getenv)
	if err != nil {
		return "~/.local/share/" + app.Name
	}
	return home
}

type topicObject struct {
	Topic string       `json:"topic"`
	Title string       `json:"title"`
	Texts []guide.Copy `json:"texts"`
}

func (c *call) listTopics(topics []guide.Topic) error {
	if c.json {
		list := []topicObject{}
		for _, t := range topics {
			list = append(list, topicObject{t.ID, t.Title, t.Copies()})
		}
		return writeJSON(c.Stdout, map[string]any{"topics": list})
	}
	group := ""
	for _, t := range topics {
		if t.Group != group {
			if group != "" {
				fmt.Fprintln(c.Stdout)
			}
			group = t.Group
			fmt.Fprintln(c.Stdout, group)
		}
		fmt.Fprintf(c.Stdout, "  %-12s %s\n", t.ID, t.Title)
	}
	fmt.Fprintf(c.Stdout, "\nShow one with: %s guide TOPIC\n", app.Name)
	return nil
}

func (c *call) showTopic(t guide.Topic, number int) error {
	copies := t.Copies()
	switch {
	case number < 0 || number > len(copies):
		return usagef("%s has the texts 1 to %d", t.ID, len(copies))
	case c.json:
		if number > 0 {
			copies = copies[number-1 : number]
		}
		return writeJSON(c.Stdout, topicObject{t.ID, t.Title, copies})
	case number > 0:
		fmt.Fprintln(c.Stdout, copies[number-1].Text)
		return nil
	}
	fmt.Fprintf(c.Stdout, "%s\n%s\n\n", t.Title, strings.Repeat("=", len(t.Title)))
	for _, l := range t.Lines(guideWidth, ansi.WcWidth) {
		fmt.Fprintln(c.Stdout, strings.TrimRight(l.Label+l.Text, " "))
		if l.Heading {
			fmt.Fprintln(c.Stdout, strings.Repeat("-", len(l.Text)))
		}
	}
	fmt.Fprintf(c.Stdout, "\nPrint a text alone to copy it: %s guide %s --text 1\n", app.Name, t.ID)
	return nil
}
