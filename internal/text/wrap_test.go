package text

import (
	"slices"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
)

func TestWrapping(t *testing.T) {
	plain := func(rows []Row) []string {
		var l []string
		for _, r := range rows {
			mark := " "
			if r.Code {
				mark = "|"
			}
			l = append(l, mark+r.Text)
		}
		return l
	}
	for _, c := range []struct {
		name, body string
		want       []string
	}{
		{"prose breaks at spaces", "one two three four", []string{" one two", " three four"}},
		{"a list item continues under its text", "- one two three", []string{" - one two", "   three"}},
		{"a long word breaks at the edge", "see 0123456789abcdef", []string{" see", " 0123456789", " abcdef"}},
		{"code keeps its spaces", "```\na  b  c  d  e\n\tx\n```\nend", []string{"|```", "|a  b  c  d", "|  e", "|    x", "|```", " end"}},
		{"a shorter fence inside does not end code", "````\n```\n````\nend", []string{"|````", "|```", "|````", " end"}},
		{"wide characters", "漢字漢字漢字", []string{" 漢字漢字漢", " 字"}},
		{"empty lines and control characters", "a\n\nb\x1b[31m\r\n\n", []string{" a", " ", " b[31m"}},
	} {
		if got := plain(Wrap(c.body, 10, ansi.WcWidth)); !slices.Equal(got, c.want) {
			t.Errorf("%s: got %q, want %q", c.name, got, c.want)
		}
	}
	// Nothing but spaces may be lost.
	body := "A paragraph with several words.\n\n1. first item that is long\n  - `code` and  two spaces\n> a quote that goes on and on\n        deep indentation that is wide\nhttps://example.com/" + strings.Repeat("path/", 9)
	squeeze := func(s string) string { return strings.Join(strings.Fields(s), "") }
	for width := 4; width < 90; width++ {
		var b strings.Builder
		for _, r := range Wrap(body, width, ansi.GraphemeWidth) {
			if ansi.StringWidth(r.Text) > width {
				t.Fatalf("width %d: %q is too long", width, r.Text)
			}
			b.WriteString(r.Text)
		}
		if squeeze(b.String()) != squeeze(body) {
			t.Fatalf("width %d lost text:\n%s", width, b.String())
		}
	}
}
