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

	"github.com/gentoomaniac/lanes/pkg/api"
	"github.com/gentoomaniac/lanes/pkg/cli"
	"github.com/gentoomaniac/lanes/pkg/config"
	"github.com/gentoomaniac/lanes/pkg/db"
	"github.com/gentoomaniac/lanes/pkg/logging"
	"github.com/gentoomaniac/lanes/pkg/mail/templates"
	"github.com/gentoomaniac/lanes/pkg/mcp"
	"github.com/gentoomaniac/lanes/pkg/storage"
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
	MCP     struct {
		URL   string `help:"Base URL of the Lanes instance, e.g. https://lanes.example.com." env:"LANES_URL" required:""`
		Token string `help:"API token (lanes_...), created in the profile dialog." env:"LANES_TOKEN" required:""`
	} `cmd:"" name:"mcp" help:"Run an MCP server on stdin and stdout that works with a Lanes instance through its API."`

	MailPreview struct {
		Dir string `help:"Folder to write the mails to." required:""`
		URL string `help:"Instance address shown in the mails; the logo is loaded from it." default:"https://lanes.example.com"`
	} `cmd:"" name:"mail-preview" help:"Write every email with sample data as HTML and text files, to look at a layout change."`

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

	if ctx.Command() == "mcp" {
		// Needs no database: it is a client of the API.
		ctx.FatalIfErrorf(mcp.RunStdio(runCtx, args.MCP.URL, args.MCP.Token))
		return
	}
	if ctx.Command() == "mail-preview" {
		ctx.FatalIfErrorf(templates.WritePreviews(args.MailPreview.Dir, templates.Site{URL: args.MailPreview.URL}))
		return
	}
	if args.DatabaseURL == "" {
		ctx.Fatalf("--database-url is required")
	}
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
