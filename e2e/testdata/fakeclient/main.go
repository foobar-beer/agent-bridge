// Command fakeclient stands in for an AI client in the tests. It is installed under the name of a
// real one, sets environment variables for its child and runs it.
//
//	claude CLAUDE_CODE_SESSION_ID=1 -- agent-bridge who
package main

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
)

func main() {
	args := os.Args[1:]
	for len(args) > 0 && args[0] != "--" {
		os.Setenv(cut(args[0]))
		args = args[1:]
	}
	cmd := exec.Command(args[1], args[2:]...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	err := cmd.Run()
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		os.Exit(exit.ExitCode())
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "fakeclient:", err)
		os.Exit(99)
	}
}

func cut(s string) (string, string) {
	for i := range s {
		if s[i] == '=' {
			return s[:i], s[i+1:]
		}
	}
	return s, ""
}
