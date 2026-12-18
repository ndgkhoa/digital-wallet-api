// Command wallet runs the digital wallet service and its operational tasks.
package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	// Embeds zone data for images without zone files.
	_ "time/tzdata"
)

var version = "dev"

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	err := newRootCommand().ExecuteContext(ctx)
	stop()
	if err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
}
