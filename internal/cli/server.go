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

	"jove.run/jove/internal/server"
	"jove.run/jove/internal/store"
	"jove.run/jove/internal/web"
)

func serverCmd(g *globals) *cobra.Command {
	var addr, dbPath, devUser string
	var lease time.Duration
	var maxExpiries int
	var debug bool
	cmd := &cobra.Command{
		Use:   "server",
		Short: "Run the jove server",
		Long: `Run the jove server: the shared task board that runners connect to.

There is no sign-in yet: every request acts as --dev-user. The server
listens on localhost by default for that reason. To expose it, set an
access token (--access-token or JOVE_ACCESS_TOKEN); every client must then
send the same token.

The web board is served at the server's root URL.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			ctx, stop := signal.NotifyContext(cmd.Context(), os.Interrupt, syscall.SIGTERM)
			defer stop()
			level := slog.LevelInfo
			if debug {
				level = slog.LevelDebug
			}
			log := slog.New(slog.NewTextHandler(cmd.ErrOrStderr(), &slog.HandlerOptions{Level: level}))

			st, err := store.Open(ctx, dbPath)
			if err != nil {
				return err
			}
			defer st.Close()
			user, err := st.EnsureUser(ctx, devUser)
			if err != nil {
				return fmt.Errorf("dev user: %w", err)
			}

			ln, err := net.Listen("tcp", addr)
			if err != nil {
				return err
			}
			if tcp, ok := ln.Addr().(*net.TCPAddr); ok && !tcp.IP.IsLoopback() && g.accessToken == "" {
				log.Warn("no sign-in and no access token: anyone who can reach this address acts as "+devUser, "addr", ln.Addr().String())
			}
			api := server.New(server.Config{
				Store: st, DevUser: user, Version: Version, Log: log,
				Lease: lease, MaxExpiries: maxExpiries,
				AccessToken: g.accessToken,
				Web:         web.Handler(),
			})
			go api.Run(ctx)
			srv := &http.Server{
				Handler:           api,
				ReadHeaderTimeout: 10 * time.Second,
				// No WriteTimeout: runners hold long-poll requests open.
			}
			srv.RegisterOnShutdown(api.Stop)
			log.Info("jove server listening", "url", "http://"+ln.Addr().String(), "db", dbPath, "user", devUser,
				"lease", lease, "access_token", g.accessToken != "")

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
	cmd.Flags().StringVar(&addr, "addr", "127.0.0.1:7070", "address to listen on")
	cmd.Flags().StringVar(&dbPath, "db", "jove.db", "SQLite database file")
	cmd.Flags().StringVar(&devUser, "dev-user", "dev", "handle every request acts as, until sign-in exists")
	cmd.Flags().DurationVar(&lease, "lease", 60*time.Second, "how long a runner keeps a task without heartbeating")
	cmd.Flags().IntVar(&maxExpiries, "max-expiries", 3, "times a task's lease may run out before it fails")
	cmd.Flags().BoolVar(&debug, "debug", false, "also log runner polls and heartbeats")
	return cmd
}
