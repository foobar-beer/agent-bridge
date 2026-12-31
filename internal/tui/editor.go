package tui

import (
	"strings"

	"charm.land/bubbles/v2/textarea"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
)

// maxEditorLines is what the text area holds. It drops the rest of a longer paste without a word.
const maxEditorLines = 10000

const maxUndo = 500

// editor is a text area that can undo.
type editor struct {
	area textarea.Model
	// past holds the text before every change and future what undo took back.
	past, future []moment
	typing       bool
	// drawn is the size of the last view.
	drawn [2]int
}

type moment struct {
	text     string
	row, col int
}

func newEditor(text string) *editor {
	area := textarea.New()
	area.Prompt = ""
	area.ShowLineNumbers = false
	area.MaxHeight, area.MaxWidth = 0, 0
	// The cursor of the terminal and its own colours work on every background.
	area.SetVirtualCursor(false)
	plain := textarea.StyleState{Selection: lipgloss.NewStyle().Reverse(true), Placeholder: faint}
	area.SetStyles(textarea.Styles{Focused: plain, Blurred: plain})
	area.SetValue(text)
	area.Focus()
	return &editor{area: area}
}

func (e *editor) text() string { return e.area.Value() }

func (e *editor) now() moment { return moment{e.text(), e.area.Line(), e.area.Column()} }

// update handles a key or a paste. It returns a message for the owner when the text was refused.
func (e *editor) update(msg tea.Msg) (tea.Cmd, string) {
	typed := false
	switch msg := msg.(type) {
	case tea.KeyPressMsg:
		switch msg.String() {
		case "ctrl+z":
			e.travel(&e.past, &e.future)
			return nil, ""
		case "ctrl+y":
			e.travel(&e.future, &e.past)
			return nil, ""
		}
		// One undo takes back about one word.
		typed = msg.Text != "" && msg.Text != " " && !e.area.HasSelection()
	case tea.PasteMsg:
		if e.area.LineCount()+strings.Count(msg.Content, "\n") > maxEditorLines {
			return nil, "This is too long to paste. Send the path of a file instead."
		}
	}
	before := e.now()
	var cmd tea.Cmd
	e.area.Err = nil
	e.area, cmd = e.area.Update(msg)
	if e.text() != before.text {
		if !typed || !e.typing {
			e.past = append(e.past[max(0, len(e.past)-maxUndo):], before)
		}
		e.typing, e.future = typed, nil
	} else {
		e.typing = false
	}
	if e.area.Err != nil {
		return cmd, "The clipboard cannot be read: " + e.area.Err.Error()
	}
	return cmd, ""
}

func (e *editor) travel(from, to *[]moment) {
	if len(*from) == 0 {
		return
	}
	*to = append(*to, e.now())
	target := (*from)[len(*from)-1]
	*from = (*from)[:len(*from)-1]
	e.typing, e.drawn = false, [2]int{}
	e.area.SetValue(target.text)
	for e.area.Line() > target.row {
		e.area.CursorUp()
	}
	e.area.SetCursorColumn(target.col)
}

// view draws the text in the given size.
func (e *editor) view(width, height int) []string {
	if size := [2]int{width, height}; size != e.drawn {
		e.area.SetWidth(width)
		e.area.SetHeight(height)
		// The area can only scroll to the cursor in what it has drawn before.
		e.area.View()
		e.area.SetHeight(height)
		e.drawn = size
	}
	return strings.Split(e.area.View(), "\n")
}

// cursor returns the place of the cursor when the text starts at x and y. It is only right after view.
func (e *editor) cursor(x, y int) *tea.Cursor {
	c := e.area.Cursor()
	if c != nil {
		c.X += x
		c.Y += y
	}
	return c
}
