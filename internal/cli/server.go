package cli

import (
	"context"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/spf13/cobra"

	"jove.run/jove/internal/secrets"
	"jove.run/jove/internal/server"
	"jove.run/jove/internal/store"
	"jove.run/jove/internal/web"
)

func serverCmd() *cobra.Command {
	var addr, dbPath, keyFile, devUser, setupCodeFile string
	var dev, debug bool
	var lease time.Duration
	var maxExpiries int
	cmd := &cobra.Command{
		Use:   "server",
		Short: "Run the jove server",
		Long: `Run the jove server on this computer: the web app, the API, and the task
board your runners connect to. It listens only on a loopback address, so
nothing outside this computer can reach it. The jove desktop app starts one
for you; run this when you use jove from a terminal instead.

You sign in with GitHub. The first time it starts, the server prints a
one-time setup code; open http://localhost:7070, enter it, and connect your
own GitHub App with one click.

For trying the board without GitHub, --dev makes every request act as one
user.`,
		Example: `  jove server                    # http://localhost:7070, data in ./jove.db
  jove server --db ~/jove/jove.db
  jove server --dev              # look around without GitHub`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			ctx, stop := signal.NotifyContext(cmd.Context(), os.Interrupt, syscall.SIGTERM)
			defer stop()
			level := slog.LevelInfo
			if debug {
				level = slog.LevelDebug
			}
			log := slog.New(slog.NewTextHandler(cmd.ErrOrStderr(), &slog.HandlerOptions{Level: level}))
			if dev && devUser == "" {
				devUser = "dev"
			}

			ln, err := net.Listen("tcp", addr)
			if err != nil {
				return err
			}
			tcp, ok := ln.Addr().(*net.TCPAddr)
			if !ok || !tcp.IP.IsLoopback() {
				ln.Close()
				return fmt.Errorf("jove runs only on this computer: --addr must be a loopback address such as 127.0.0.1:7070, not %s", addr)
			}
			// localhost, not 127.0.0.1: the desktop app and the CLI use it,
			// and GitHub's sign-in returns, with its cookie, to this URL.
			publicURL := fmt.Sprintf("http://localhost:%d", tcp.Port)

			st, err := store.Open(ctx, dbPath)
			if err != nil {
				return err
			}
			defer st.Close()
			if keyFile == "" {
				keyFile = dbPath + ".key"
			}
			box, err := secrets.LoadOrCreate(keyFile)
			if err != nil {
				return err
			}
			var user store.User
			if devUser != "" {
				if user, err = st.EnsureUser(ctx, devUser); err != nil {
					return fmt.Errorf("dev user: %w", err)
				}
			}

			api := server.New(server.Config{
				Store: st, Version: Version, Log: log,
				PublicURL: publicURL, SetupCodeFile: setupCodeFile, Secrets: box, DevUser: user,
				Lease: lease, MaxExpiries: maxExpiries,
				Web: web.Handler(),
			})
			setupCode, err := api.Init(ctx)
			if err != nil {
				return err
			}
			go api.Run(ctx)
			srv := &http.Server{
				Handler:           api,
				ReadHeaderTimeout: 10 * time.Second,
				// No WriteTimeout: runners hold long-poll requests open.
			}
			srv.RegisterOnShutdown(api.Stop)
			log.Info("jove server listening", "url", publicURL, "listen", ln.Addr().String(), "db", dbPath, "dev_user", devUser)
			if setupCode != "" && devUser == "" {
				log.Warn("not connected to GitHub yet: open the server and enter the setup code", "url", publicURL, "setup_code", setupCode)
			}

			errc := make(chan error, 1)
			go func() { errc <- srv.Serve(ln) }()
			select {
			case err := <-errc:
				return err
			case <-ctx.Done():
			}
			log.Info("shutting down")
			shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			return srv.Shutdown(shutdownCtx)
		},
	}
	cmd.Flags().StringVar(&addr, "addr", "127.0.0.1:7070", "loopback address to listen on")
	cmd.Flags().StringVar(&dbPath, "db", "jove.db", "SQLite database file")
	cmd.Flags().StringVar(&keyFile, "secret-key-file", "", "key that encrypts stored secrets (default <db>.key; created if missing)")
	cmd.Flags().BoolVar(&dev, "dev", false, "local development: every request acts as the user \"dev\", no sign-in")
	cmd.Flags().StringVar(&setupCodeFile, "setup-code-file", "", "also write the one-time setup code to this file, removed once GitHub is connected (for the desktop app)")
	cmd.Flags().StringVar(&devUser, "dev-user", "", "like --dev, with this handle")
	cmd.Flags().DurationVar(&lease, "lease", 60*time.Second, "how long a runner keeps a task without heartbeating")
	cmd.Flags().IntVar(&maxExpiries, "max-expiries", 3, "times a task's lease may run out before it fails")
	cmd.Flags().BoolVar(&debug, "debug", false, "also log runner polls and heartbeats")
	return cmd
}
