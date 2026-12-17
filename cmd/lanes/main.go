package main

import (
	"context"
	"errors"
	"net"
	"net/http"
	"os"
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
	"github.com/gentoomaniac/lanes/pkg/webpush"
)

var (
	version = "unknown"
	commit  = "unknown"
	binName = "unknown"
	builtBy = "unknown"
	date    = "unknown"
)

// shutdownTimeout is the whole stop: it matches podman's default stop timeout, after which
// podman kills the container anyway.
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

	Files struct {
		Delete bool `help:"Delete the orphan files; without it the command only lists them."`
	} `cmd:"" help:"List files in the file store that no database row refers to, and rows whose file is missing. Run it with the server stopped: a file that a running upload has stored but not recorded yet looks like an orphan."`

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
	args.BuildVersion, args.BuildCommit = version, commit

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
	if args.MinFreeDiskMB < 0 {
		ctx.Fatalf("--min-free-disk-mb must not be negative")
	}
	if args.DatabaseURL == "" {
		ctx.Fatalf("--database-url is required")
	}
	ctx.FatalIfErrorf(args.CheckTLS())
	_, err := webpush.ParseExtraHosts(args.PushExtraHosts)
	ctx.FatalIfErrorf(err, "--push-extra-hosts")
	pool, err := db.Connect(runCtx, args.DatabaseURL)
	ctx.FatalIfErrorf(err)
	defer pool.Close()

	if ctx.Command() == "files" {
		// Read only: no migration, and nothing is deleted without --delete.
		store, err := storage.NewFilesystem(args.AttachmentsDir, 0)
		ctx.FatalIfErrorf(err)
		ctx.FatalIfErrorf(runFiles(runCtx, os.Stdout, pool, store, args.Files.Delete))
		return
	}
	ctx.FatalIfErrorf(db.Migrate(runCtx, pool))

	switch ctx.Command() {
	case "migrate":
		log.Info().Msg("migrations are up to date")
	default:
		store, err := storage.NewFilesystem(args.AttachmentsDir, uint64(args.MinFreeDiskMB)<<20)
		ctx.FatalIfErrorf(err)
		listener, err := listen(args.Config, time.Now())
		ctx.FatalIfErrorf(err)
		err = serve(runCtx, pool, store, listener)
		if errors.Is(err, errShutdownDeadline) {
			os.Exit(1) // already logged
		}
		ctx.FatalIfErrorf(err)
	}
}

// serve runs the HTTP server until the process is asked to stop, then shuts down (lifecycle.go).
func serve(stopped context.Context, pool *pgxpool.Pool, store storage.Store, listener net.Listener) error {
	// The jobs get a context of their own so that the shutdown, not the signal, decides when they
	// are cancelled.
	jobsCtx, cancelJobs := context.WithCancel(context.WithoutCancel(stopped))
	defer cancelJobs()
	app := api.New(jobsCtx, pool, args.Config, store)

	log.Info().Str("addr", args.ListenAddr).Bool("tls", args.ServesTLS()).Msg("listening")
	return lifecycle{
		server: &http.Server{
			Handler:           app,
			ReadHeaderTimeout: 10 * time.Second,
			ConnContext: func(ctx context.Context, conn net.Conn) context.Context {
				return api.WithConnection(ctx, conn)
			},
		},
		stopped:     stopped,
		cancelJobs:  cancelJobs,
		waitForJobs: app.Wait,
		closePool:   pool.Close,
		timeout:     shutdownTimeout,
	}.runUntilStopped(listener)
}
