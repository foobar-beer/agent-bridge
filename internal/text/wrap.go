package text

import (
	"regexp"
	"strings"

	"github.com/charmbracelet/x/ansi"
)

// Row is one line on the screen. Code keeps its spaces and has its own colour.
type Row struct {
	Text string
	Code bool
}

var (
	fence = regexp.MustCompile("^ {0,3}(`{3,}|~{3,})(.*)$")
	// lead is the part of a line that its continuation is indented by: spaces, quotes and the sign of
	// a list item.
	lead = regexp.MustCompile(`^[ >]*([-*+] +|[0-9]{1,3}[.)] +)?`)
)

// Wrap breaks a Markdown body into lines that fit. Prose breaks at spaces, code breaks exactly at
// the edge. Nothing is left out except the spaces at a break in prose.
func Wrap(body string, width int, m ansi.Method) []Row {
	var rows []Row
	open := ""
	for _, line := range strings.Split(strings.TrimRight(Clean(body), "\n"), "\n") {
		line = expandTabs(line, m)
		mark := fence.FindStringSubmatch(line)
		code := open != "" || mark != nil
		switch {
		case mark == nil:
		case open == "":
			open = mark[1]
		case strings.HasPrefix(mark[1], open) && strings.TrimSpace(mark[2]) == "":
			open = ""
		}
		if code {
			for _, part := range BreakLine(line, width, m, false) {
				rows = append(rows, Row{part, true})
			}
			continue
		}
		indent := lead.FindString(line)
		if n := m.StringWidth(indent); n == 0 || n > width/2 {
			indent = ""
		}
		hang := strings.Repeat(" ", len(indent))
		for i, part := range BreakLine(line[len(indent):], width-len(indent), m, true) {
			if i == 0 {
				part = indent + part
			} else {
				part = hang + part
			}
			rows = append(rows, Row{part, false})
		}
	}
	return rows
}

func expandTabs(s string, m ansi.Method) string {
	if !strings.Contains(s, "\t") {
		return s
	}
	var b strings.Builder
	for i, part := range strings.Split(s, "\t") {
		if i > 0 {
			b.WriteString(strings.Repeat(" ", 4-m.StringWidth(b.String())%4))
		}
		b.WriteString(part)
	}
	return b.String()
}

// BreakLine breaks one line. With words it prefers to break at spaces.
func BreakLine(s string, width int, m ansi.Method, words bool) []string {
	var parts []string
	start, space, used, sinceSpace := 0, -1, 0, 0
	for i := 0; i < len(s); {
		cluster, w := ansi.FirstGraphemeCluster(s[i:], m)
		if used+w > width && i > start {
			if words && cluster == " " {
				// The space that does not fit is the break.
				parts = append(parts, s[start:i])
				for i < len(s) && s[i] == ' ' {
					i++
				}
				start, space, used, sinceSpace = i, -1, 0, 0
				continue
			}
			if words && space >= start {
				parts = append(parts, strings.TrimRight(s[start:space], " "))
				start, used = space+1, sinceSpace
			} else {
				parts = append(parts, s[start:i])
				start, used, sinceSpace = i, 0, 0
			}
			space = -1
			continue
		}
		used += w
		sinceSpace += w
		if cluster == " " {
			space, sinceSpace = i, 0
		}
		i += len(cluster)
	}
	if start < len(s) || len(parts) == 0 {
		parts = append(parts, s[start:])
	}
	return parts
}
