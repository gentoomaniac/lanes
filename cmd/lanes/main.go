package main

import (
	"context"
	"os/signal"
	"syscall"

	"github.com/alecthomas/kong"
	"github.com/rs/zerolog/log"

	"github.com/gentoomaniac/trello/pkg/cli"
	"github.com/gentoomaniac/trello/pkg/config"
	"github.com/gentoomaniac/trello/pkg/db"
	"github.com/gentoomaniac/trello/pkg/logging"
)

var (
	version = "unknown"
	commit  = "unknown"
	binName = "unknown"
	builtBy = "unknown"
	date    = "unknown"
)

var args struct {
	logging.LoggingConfig
	config.Config

	Serve   struct{} `cmd:"" help:"Run the HTTP server (default)." default:"withargs"`
	Migrate struct{} `cmd:"" help:"Apply database migrations and exit."`

	Version cli.VersionFlag `short:"V" help:"Display version."`
}

func main() {
	ctx := kong.Parse(&args, kong.UsageOnError(), kong.Vars{
		"version": version,
		"commit":  commit,
		"binName": binName,
		"builtBy": builtBy,
		"date":    date,
	})
	logging.Setup(&args.LoggingConfig)

	runCtx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	pool, err := db.Connect(runCtx, args.DatabaseURL)
	ctx.FatalIfErrorf(err)
	defer pool.Close()
	ctx.FatalIfErrorf(db.Migrate(runCtx, pool))

	switch ctx.Command() {
	case "migrate":
		log.Info().Msg("migrations are up to date")
	default:
		log.Info().Msg("serve: not implemented yet")
	}
}
