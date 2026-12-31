package cli

import (
	"flag"
	"fmt"
	"io"
	"regexp"
	"strconv"
	"strings"
)

// flagLike is what counts as a flag. A Markdown body such as "- item" or "---" starts with a hyphen
// too, but it is text.
var flagLike = regexp.MustCompile(`(?s)^--?([A-Za-z][A-Za-z0-9-]*)(=.*)?$`)

// parse reads flags in any position and returns the other arguments. The flag package stops at the
// first argument that is not a flag, which is not how people and agents write commands.
func parse(fs *flag.FlagSet, args []string) ([]string, error) {
	fs.SetOutput(io.Discard)
	var rest []string
	for i := 0; i < len(args); i++ {
		if args[i] == "--" {
			return append(rest, args[i+1:]...), nil
		}
		match := flagLike.FindStringSubmatch(args[i])
		if match == nil {
			rest = append(rest, args[i])
			continue
		}
		name, value := match[1], match[2]
		if name == "h" || name == "help" {
			return nil, flag.ErrHelp
		}
		f := fs.Lookup(name)
		if f == nil {
			return nil, usagef("unknown flag --%s (put -- before text that starts with a hyphen)", name)
		}
		if all, ok := f.Value.(*wholeRest); ok {
			if value != "" {
				return nil, usagef("write --%s without =, it takes everything after it", name)
			}
			*all = append(wholeRest{}, args[i+1:]...)
			return rest, nil
		}
		boolean, ok := f.Value.(interface{ IsBoolFlag() bool })
		switch {
		case value != "":
			value = value[1:]
		case ok && boolean.IsBoolFlag():
			value = "true"
		case i+1 < len(args):
			i++
			value = args[i]
		default:
			return nil, usagef("--%s needs a value", name)
		}
		if err := fs.Set(name, value); err != nil {
			return nil, usagef("--%s: %v", name, err)
		}
	}
	return rest, nil
}

// wantsJSON looks for --json without parsing, for errors in the arguments themselves.
func wantsJSON(args []string) bool {
	for _, a := range args {
		if a == "--" {
			return false
		}
		if m := flagLike.FindStringSubmatch(a); m != nil && m[1] == "json" {
			on, err := strconv.ParseBool(strings.TrimPrefix(m[2], "="))
			return m[2] == "" || err != nil || on
		}
	}
	return false
}

// names is a flag that can be repeated and that accepts a list separated by commas.
type names []string

func (n *names) String() string { return strings.Join(*n, ",") }

func (n *names) Set(v string) error {
	for _, name := range strings.Split(v, ",") {
		if name = strings.TrimSpace(name); name != "" {
			*n = append(*n, name)
		}
	}
	return nil
}

// wholeRest is a flag that takes all arguments after it as they are, such as another command. It is not
// nil when the flag was given.
type wholeRest []string

func (r *wholeRest) String() string { return strings.Join(*r, " ") }

func (r *wholeRest) Set(string) error { return nil }

// parseID reads m57 or t12. The bare number works too. The letter of the other kind is an error,
// because it means that a message and a thread were mixed up.
func parseID(kind, s string) (int64, error) {
	id, err := strconv.ParseInt(strings.TrimPrefix(strings.ToLower(s), kind), 10, 64)
	if err != nil || id < 1 {
		what, example := "message", "m57"
		if kind == "t" {
			what, example = "thread", "t12"
		}
		return 0, usagef("%q is not a %s id such as %s", s, what, example)
	}
	return id, nil
}

func parseIDs(kind string, args []string) ([]int64, error) {
	ids := make([]int64, 0, len(args))
	for _, a := range args {
		id, err := parseID(kind, a)
		if err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, nil
}

// usageError is a command that was written wrongly.
type usageError struct{ message string }

func (e *usageError) Error() string { return e.message }

func usagef(format string, args ...any) error {
	return &usageError{fmt.Sprintf(format, args...)}
}
