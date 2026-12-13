// Command cotask is the command-line client for the cotask task manager. It
// talks to the backend REST API over HTTP and renders Linear-style output.
package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"github.com/gump/cotask/server/internal/cli"
)

// The CLI release workflow reads this minimum version before it tags a build.
const releaseBase = "0.1.0"

// Release builds set this with -ldflags "-X main.version=...".
var version = "dev"

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	root := cli.NewRootCmd(version)
	if err := root.ExecuteContext(ctx); err != nil {
		fmt.Fprintln(os.Stderr, "error: "+err.Error())
		os.Exit(1)
	}
}
