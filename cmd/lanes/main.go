package main

import (
	"github.com/alecthomas/kong"

	"github.com/gentoomaniac/trello/pkg/cli"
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

	ctx.Exit(0)
}
