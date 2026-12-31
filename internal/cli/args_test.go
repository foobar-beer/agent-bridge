package cli

import (
	"flag"
	"slices"
	"testing"
)

func TestParse(t *testing.T) {
	for _, c := range []struct {
		args []string
		rest []string
		as   string
		json bool
		to   names
	}{
		{args: []string{"m1", "text", "--as", "me", "--json"}, rest: []string{"m1", "text"}, as: "me", json: true},
		{args: []string{"--json", "text"}, rest: []string{"text"}, json: true},
		{args: []string{"-as=me", "--to", "a,b", "--to=c"}, as: "me", to: names{"a", "b", "c"}},
		{args: []string{"- item\n- item"}, rest: []string{"- item\n- item"}},
		{args: []string{"---\ntitle"}, rest: []string{"---\ntitle"}},
		{args: []string{"--as", "me", "--", "--json"}, rest: []string{"--json"}, as: "me"},
		{args: []string{"-"}, rest: []string{"-"}},
	} {
		fs := flag.NewFlagSet("", flag.ContinueOnError)
		as, json := fs.String("as", "", ""), fs.Bool("json", false, "")
		var to names
		fs.Var(&to, "to", "")
		rest, err := parse(fs, c.args)
		if err != nil || !slices.Equal(rest, c.rest) || *as != c.as || *json != c.json || !slices.Equal(to, c.to) {
			t.Errorf("%q: got %q, as %q, json %v, to %v and %v", c.args, rest, *as, *json, to, err)
		}
	}
	for _, args := range [][]string{{"--nonsense"}, {"--as"}, {"--json=maybe"}} {
		fs := flag.NewFlagSet("", flag.ContinueOnError)
		fs.String("as", "", "")
		fs.Bool("json", false, "")
		if _, err := parse(fs, args); err == nil {
			t.Errorf("%q is accepted", args)
		}
	}
}
