// Command agent-bridge is a local mailbox for AI sessions on one machine.
package main

import (
	"context"
	"os"

	"github.com/foobar-beer/agent-bridge/internal/cli"
)

func main() {
	os.Exit(cli.Run(context.Background(), os.Args[1:], cli.System()))
}
