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

	"jove.run/jove/internal/client"
	"jove.run/jove/internal/naming"
)

// Version is set at build time with -ldflags "-X jove.run/jove/internal/cli.Version=...".
var Version = "dev"

const defaultServer = "http://localhost:7070"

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
	return err.Error()
}

// globals holds flags shared by every command that talks to a server.
type globals struct {
	server      string
	accessToken string
	json        bool
}

func (g *globals) client() *client.Client {
	return client.New(g.server).WithAccessToken(g.accessToken)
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
	root.PersistentFlags().StringVar(&g.server, "server", envOr("JOVE_SERVER", defaultServer), "jove server URL (env JOVE_SERVER)")
	root.PersistentFlags().StringVar(&g.accessToken, "access-token", os.Getenv("JOVE_ACCESS_TOKEN"), "the server's access token (env JOVE_ACCESS_TOKEN)")
	root.PersistentFlags().BoolVar(&g.json, "json", false, "print JSON instead of text")
	root.AddCommand(
		serverCmd(g),
		groupCmd(g),
		projectCmd(g),
		taskCmd(g),
		boardCmd(g),
		runnerCmd(g),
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
