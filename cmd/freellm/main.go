// Command freellm exposes an OpenAI/Anthropic-compatible OpenCode gateway
// backed by a pool of Clash subscription nodes.
package main

import (
	"context"
	"flag"
	"log"
	"os"
	"os/signal"
	"syscall"

	"github.com/zhuweiyou/freellm/internal/app"
)

func main() {
	configPath := flag.String("config", "config.json", "path to freellm config.json")
	flag.Parse()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := app.Run(ctx, *configPath); err != nil {
		log.Fatalf("freellm: %v", err)
	}
}
