package main

import (
	"context"
	"errors"
	"net/http"
	"os/signal"
	"syscall"
	"time"

	"github.com/alecthomas/kong"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/rs/zerolog/log"

	"github.com/gentoomaniac/trello/pkg/api"
	"github.com/gentoomaniac/trello/pkg/cli"
	"github.com/gentoomaniac/trello/pkg/config"
	"github.com/gentoomaniac/trello/pkg/db"
	"github.com/gentoomaniac/trello/pkg/logging"
	"github.com/gentoomaniac/trello/pkg/storage"
)

var (
	version = "unknown"
	commit  = "unknown"
	binName = "unknown"
	builtBy = "unknown"
	date    = "unknown"
)

const shutdownTimeout = 10 * time.Second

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
		store, err := storage.NewFilesystem(args.AttachmentsDir)
		ctx.FatalIfErrorf(err)
		ctx.FatalIfErrorf(serve(runCtx, pool, store))
	}
}

// serve runs the HTTP server until the context is cancelled, then lets requests finish.
func serve(ctx context.Context, pool *pgxpool.Pool, store storage.Store) error {
	server := &http.Server{
		Addr:              args.ListenAddr,
		Handler:           api.New(ctx, pool, args.Config, store),
		ReadHeaderTimeout: 10 * time.Second,
	}
	go func() {
		<-ctx.Done()
		shutdownCtx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
		defer cancel()
		if err := server.Shutdown(shutdownCtx); err != nil {
			log.Error().Err(err).Msg("shutdown")
		}
	}()

	log.Info().Str("addr", args.ListenAddr).Msg("listening")
	if err := server.ListenAndServe(); !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}
