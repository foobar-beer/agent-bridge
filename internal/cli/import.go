package cli

import (
	"bufio"
	"context"
	"flag"
	"fmt"
	"io"
	"path/filepath"
	"strings"

	"github.com/charmbracelet/x/term"

	"github.com/foobar-beer/agent-bridge/internal/app"
	"github.com/foobar-beer/agent-bridge/internal/chatfolder"
	"github.com/foobar-beer/agent-bridge/internal/store"
	"github.com/foobar-beer/agent-bridge/internal/text"
)

func importFolder(fs *flag.FlagSet) runner {
	yes := fs.Bool("yes", false, "import without a question")
	return func(ctx context.Context, c *call, args []string) error {
		if len(args) != 1 {
			return usagef("import needs one folder")
		}
		m, err := c.member(ctx)
		if err != nil {
			return err
		}
		dir, err := filepath.Abs(args[0])
		if err != nil {
			return err
		}
		folder, err := chatfolder.Read(dir)
		if err != nil {
			return usagef("%v", err)
		}
		// The list comes from the real import, which is taken back.
		threads, err := c.store.Import(ctx, m, folder.Conversations, true)
		if err != nil {
			return err
		}
		if !c.json {
			printImport(c.Stdout, dir, folder, threads)
		}
		done := false
		if added(threads) > 0 {
			agreed := *yes
			if !agreed && !c.json {
				if !term.IsTerminal(c.Stdin.Fd()) {
					fmt.Fprintln(c.Stdout, "\nNothing was imported yet. Add --yes to do it.")
					return nil
				}
				fmt.Fprint(c.Stderr, "\nImport this? [y/N] ")
				answer, _ := bufio.NewReader(c.Stdin).ReadString('\n')
				answer = strings.ToLower(strings.TrimSpace(answer))
				if agreed = answer == "y" || answer == "yes"; !agreed {
					fmt.Fprintln(c.Stdout, "Nothing was imported.")
				}
			}
			if agreed {
				if threads, err = c.store.Import(ctx, m, folder.Conversations, false); err != nil {
					return err
				}
				done = true
			}
		}
		if c.json {
			return writeJSON(c.Stdout, map[string]any{"folder": dir, "imported": done, "threads": threads, "left_out": folder.LeftOut, "notes": folder.Notes})
		}
		if done {
			fmt.Fprintf(c.Stdout, "\nImported %s:\n", text.Count(added(threads), "message"))
			for _, t := range threads {
				if t.New > 0 {
					fmt.Fprintf(c.Stdout, "  t%d %s\n", t.ID, text.Clean(t.Title))
				}
			}
			fmt.Fprintf(c.Stdout, "They are in the app now. This prints one: %s thread show t%d\n", app.Name, firstNew(threads))
		}
		return nil
	}
}

func added(threads []store.ImportedThread) int {
	n := 0
	for _, t := range threads {
		n += t.New
	}
	return n
}

func firstNew(threads []store.ImportedThread) int64 {
	for _, t := range threads {
		if t.New > 0 {
			return t.ID
		}
	}
	return 0
}

// printImport says what is in the folder and what of it is new.
func printImport(w io.Writer, dir string, f chatfolder.Folder, threads []store.ImportedThread) {
	if len(threads) == 0 {
		fmt.Fprintf(w, "There is no message in %s.\n", text.Clean(dir))
	} else {
		total := 0
		for _, t := range threads {
			total += t.MessageCount
		}
		fmt.Fprintf(w, "%s has %s in %s:\n", text.Clean(dir), text.Count(total, "message"), text.Count(len(threads), "conversation"))
		for _, t := range threads {
			count := text.Count(t.MessageCount, "message")
			switch t.New {
			case t.MessageCount:
			case 0:
				count += ", nothing new"
			default:
				count += fmt.Sprintf(", %d new", t.New)
			}
			fmt.Fprintf(w, "\n  %s\n    %s\n    by %s\n", text.Clean(t.Title), count, text.Clean(strings.Join(t.Authors, ", ")))
		}
	}
	for _, part := range []struct {
		title, gap string
		list       []chatfolder.Remark
	}{{"Left out:", " ", f.LeftOut}, {"Notes:", "\n    ", f.Notes}} {
		if len(part.list) == 0 {
			continue
		}
		fmt.Fprintf(w, "\n%s\n", part.title)
		for _, r := range part.list {
			fmt.Fprintf(w, "  %s:%s%s\n", text.Clean(r.File), part.gap, text.Clean(r.Text))
		}
	}
	switch {
	case len(threads) == 0:
	case added(threads) == 0:
		fmt.Fprintln(w, "\nAll of it is in the mailbox already.")
	default:
		fmt.Fprintln(w, "\nIt arrives as history: it wakes nobody and nothing in it is unread.\n\"(imported)\" says that it is not the member with the same name.")
	}
}
