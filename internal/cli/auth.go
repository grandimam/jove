package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"jove.run/jove/internal/api"
	"jove.run/jove/internal/client"
)

// config is what `jove login` remembers: the server and this machine's
// token for it.
type config struct {
	Server string `json:"server"`
	Token  string `json:"token,omitempty"`
	Handle string `json:"handle,omitempty"`
}

func configPath() string {
	dir := os.Getenv("XDG_CONFIG_HOME")
	if dir == "" {
		home, _ := os.UserHomeDir()
		dir = filepath.Join(home, ".config")
	}
	return filepath.Join(dir, "jove", "config.json")
}

func loadConfig() (config, error) {
	var c config
	data, err := os.ReadFile(configPath())
	if err != nil {
		return c, err
	}
	return c, json.Unmarshal(data, &c)
}

func saveConfig(c config) error {
	path := configPath()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	data, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, append(data, '\n'), 0o600)
}

func sameServer(a, b string) bool { return strings.TrimRight(a, "/") == strings.TrimRight(b, "/") }

func loginCmd(g *globals) *cobra.Command {
	var noBrowser bool
	cmd := &cobra.Command{
		Use:   "login",
		Short: "Sign in to a jove server from this machine",
		Long: `Sign in to a jove server. jove shows a code; approve it in your browser,
signed in with GitHub, and this machine gets its own token. It's kept in
` + "`~/.config/jove/config.json`" + ` and can be signed out with ` + "`jove logout`" + `.`,
		Example: "  jove login --server http://localhost:7070",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			out := cmd.OutOrStdout()
			c := client.New(g.server)
			host, _ := os.Hostname()
			d, err := c.StartLogin(cmd.Context(), "jove CLI on "+strings.ToLower(strings.Split(host, ".")[0]))
			if err != nil {
				return err
			}
			// With --json, a program such as the desktop app reads two lines:
			// where to approve the code, then who signed in. The device code
			// itself, which claims the token, stays in this process.
			enc := json.NewEncoder(out)
			if g.json {
				enc.Encode(loginPending{VerificationURI: d.VerificationURI, VerificationURIComplete: d.VerificationURIComplete, UserCode: d.UserCode, ExpiresIn: d.ExpiresIn})
			} else {
				fmt.Fprintf(out, "Open this page and enter the code:\n\n    %s\n    code: %s\n\n", d.VerificationURI, d.UserCode)
			}
			if !noBrowser && os.Getenv("JOVE_NO_BROWSER") == "" {
				openBrowser(d.VerificationURIComplete)
			}
			if !g.json {
				fmt.Fprintln(out, "Waiting for approval…")
			}

			tok, err := pollLogin(cmd.Context(), c, d)
			if err != nil {
				return err
			}
			if err := saveConfig(config{Server: g.server, Token: tok.Token, Handle: tok.Handle}); err != nil {
				return fmt.Errorf("saving your sign-in: %w", err)
			}
			if g.json {
				return enc.Encode(loginDone{Server: g.server, Handle: tok.Handle})
			}
			fmt.Fprintf(out, "✓ Signed in to %s as %s\n", g.server, tok.Handle)
			return nil
		},
	}
	cmd.Flags().BoolVar(&noBrowser, "no-browser", false, "don't try to open the browser")
	return cmd
}

// loginPending and loginDone are what `jove login --json` prints.
type loginPending struct {
	VerificationURI         string `json:"verification_uri"`
	VerificationURIComplete string `json:"verification_uri_complete"`
	UserCode                string `json:"user_code"`
	ExpiresIn               int    `json:"expires_in"`
}

type loginDone struct {
	Server string `json:"server"`
	Handle string `json:"handle"`
}

func pollLogin(ctx context.Context, c *client.Client, d api.DeviceStart) (api.DeviceToken, error) {
	interval := time.Duration(max(d.Interval, 1)) * time.Second
	deadline := time.Now().Add(time.Duration(d.ExpiresIn) * time.Second)
	for time.Now().Before(deadline) {
		tok, err := c.FinishLogin(ctx, d.DeviceCode)
		if err == nil {
			return tok, nil
		}
		if !client.HasCode(err, api.CodePending) {
			return api.DeviceToken{}, err
		}
		select {
		case <-ctx.Done():
			return api.DeviceToken{}, ctx.Err()
		case <-time.After(interval):
		}
	}
	return api.DeviceToken{}, errors.New("the code expired before it was approved; run `jove login` again")
}

func logoutCmd(g *globals) *cobra.Command {
	return &cobra.Command{
		Use:   "logout",
		Short: "Sign this machine out",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			cfg, err := loadConfig()
			if err != nil || cfg.Token == "" {
				fmt.Fprintln(cmd.OutOrStdout(), "Not signed in.")
				return nil
			}
			// Sign the token out on the server too; if that fails (offline, already
			// signed out), forgetting it here still signs this machine out.
			client.New(cfg.Server).WithToken(cfg.Token).Logout(cmd.Context())
			cfg.Token, cfg.Handle = "", ""
			if err := saveConfig(cfg); err != nil {
				return err
			}
			fmt.Fprintf(cmd.OutOrStdout(), "✓ Signed out of %s\n", cfg.Server)
			return nil
		},
	}
}

func whoamiCmd(g *globals) *cobra.Command {
	return &cobra.Command{
		Use:   "whoami",
		Short: "Show who you're signed in as",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			me, err := g.client().Me(cmd.Context())
			if err != nil {
				return err
			}
			return g.print(cmd, me, func(w io.Writer) {
				fmt.Fprintf(w, "%s", me.Handle)
				if me.GitHubLogin != "" {
					fmt.Fprintf(w, " (GitHub: %s)", me.GitHubLogin)
				}
				fmt.Fprintf(w, " on %s\n", g.server)
			})
		},
	}
}

// openBrowser tries to open url; if it can't, the printed link is enough.
func openBrowser(url string) {
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		cmd = exec.Command("open", url)
	case "windows":
		cmd = exec.Command("rundll32", "url.dll,FileProtocolHandler", url)
	default:
		cmd = exec.Command("xdg-open", url)
	}
	cmd.Start()
}
