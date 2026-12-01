// Package cli defines the jove command line: one binary for the server,
// runners (soon) and the people adding work.
package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/spf13/cobra"

	"jove.run/jove/internal/api"
	"jove.run/jove/internal/client"
	"jove.run/jove/internal/naming"
)

// Version is set at build time with -ldflags "-X jove.run/jove/internal/cli.Version=...".
var Version = "dev"

// DefaultServer is used when neither --server, JOVE_SERVER nor a saved
// login says otherwise. Release builds set it to http://localhost:7070.
var DefaultServer = "http://localhost:7070"

// Main runs the CLI and returns the process exit code.
func Main() int {
	if err := NewRoot().ExecuteContext(context.Background()); err != nil {
		fmt.Fprintln(os.Stderr, "jove:", describe(err))
		return 1
	}
	return 0
}

func describe(err error) string {
	var unreachable *client.UnreachableError
	if errors.As(err, &unreachable) {
		return fmt.Sprintf("can't reach the jove server at %s\n  Start one with `jove server`, or point --server / JOVE_SERVER at a running one.", unreachable.Server)
	}
	if client.HasCode(err, api.CodeSignInRequired) {
		return err.Error() + "\n  Run `jove login` to sign in from this machine."
	}
	return err.Error()
}

// globals holds flags shared by every command that talks to a server.
type globals struct {
	server string
	json   bool
}

// client talks to the chosen server as the signed-in person: JOVE_TOKEN if
// set, else the token `jove login` saved for this server.
func (g *globals) client() *client.Client {
	token := os.Getenv("JOVE_TOKEN")
	if token == "" {
		if cfg, err := loadConfig(); err == nil && sameServer(cfg.Server, g.server) {
			token = cfg.Token
		}
	}
	return client.New(g.server).WithToken(token)
}

// defaultServerURL is JOVE_SERVER, else the server you last signed in to.
func defaultServerURL() string {
	if v := os.Getenv("JOVE_SERVER"); v != "" {
		return v
	}
	if cfg, err := loadConfig(); err == nil && cfg.Server != "" {
		return cfg.Server
	}
	return DefaultServer
}

// print writes v as JSON when --json is set, and calls text otherwise.
func (g *globals) print(cmd *cobra.Command, v any, text func(w io.Writer)) error {
	w := cmd.OutOrStdout()
	if g.json {
		enc := json.NewEncoder(w)
		enc.SetIndent("", "  ")
		return enc.Encode(v)
	}
	text(w)
	return nil
}

func NewRoot() *cobra.Command {
	g := &globals{}
	root := &cobra.Command{
		Use:   "jove",
		Short: "Pool your group's agents to work on shared projects",
		Long: `jove lets a group share the work on a project. Everyone runs their own
agent on their own subscription; jove hands out the tasks.

Pool the work, never the credentials.`,
		SilenceUsage:  true,
		SilenceErrors: true,
	}
	root.PersistentFlags().StringVar(&g.server, "server", defaultServerURL(), "jove server URL (env JOVE_SERVER; defaults to where you last signed in)")
	root.PersistentFlags().BoolVar(&g.json, "json", false, "print JSON instead of text")
	root.AddCommand(
		loginCmd(g),
		logoutCmd(g),
		whoamiCmd(g),
		serverCmd(),
		groupCmd(g),
		projectCmd(g),
		taskCmd(g),
		boardCmd(g),
		runnerCmd(g),
		updateCmd(),
		versionCmd(),
	)
	return root
}

func versionCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "version",
		Short: "Print the jove version",
		Args:  cobra.NoArgs,
		Run: func(cmd *cobra.Command, _ []string) {
			fmt.Fprintln(cmd.OutOrStdout(), "jove", Version)
		},
	}
}

func envOr(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

// addProjectFlag adds -p/--project, defaulting to $JOVE_PROJECT.
func addProjectFlag(cmd *cobra.Command, ref *string) {
	cmd.Flags().StringVarP(ref, "project", "p", os.Getenv("JOVE_PROJECT"), "project as owner/name (env JOVE_PROJECT)")
}

func requireProject(ref string) (owner, project string, err error) {
	if ref == "" {
		return "", "", errors.New("which project? Pass -p owner/project or set JOVE_PROJECT")
	}
	return naming.ParseProject(ref)
}

// resolveTask accepts "owner/project#42", or "42" / "#42" with a project flag.
func resolveTask(arg, projectRef string) (owner, project string, number int64, err error) {
	if strings.Contains(arg, "/") {
		return naming.ParseTask(arg)
	}
	if owner, project, err = requireProject(projectRef); err != nil {
		return "", "", 0, err
	}
	number, err = naming.ParseTaskNumber(arg)
	return owner, project, number, err
}
