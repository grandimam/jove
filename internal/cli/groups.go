package cli

import (
	"fmt"
	"io"
	"text/tabwriter"

	"github.com/spf13/cobra"

	"jove.run/jove/internal/api"
	"jove.run/jove/internal/naming"
)

func groupCmd(g *globals) *cobra.Command {
	cmd := &cobra.Command{Use: "group", Short: "Create groups and manage who's in them"}

	var displayName string
	create := &cobra.Command{
		Use:   "create <handle>",
		Short: "Create a group; you become its owner",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			grp, err := g.client().CreateGroup(cmd.Context(), api.CreateGroupRequest{Handle: args[0], DisplayName: displayName})
			if err != nil {
				return err
			}
			return g.print(cmd, grp, func(w io.Writer) {
				fmt.Fprintf(w, "✓ created group %s\n", grp.Handle)
				fmt.Fprintf(w, "  next: jove project create %s/<name> --repo <git-url>\n", grp.Handle)
			})
		},
	}
	create.Flags().StringVar(&displayName, "name", "", `display name, e.g. "Weekend Hackers"`)

	list := &cobra.Command{
		Use:   "list",
		Short: "List the groups you belong to",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			groups, err := g.client().ListGroups(cmd.Context())
			if err != nil {
				return err
			}
			return g.print(cmd, groups, func(w io.Writer) {
				if len(groups) == 0 {
					fmt.Fprintln(w, "You're not in any groups yet. Create one: jove group create <handle>")
					return
				}
				tw := tabwriter.NewWriter(w, 0, 0, 3, ' ', 0)
				fmt.Fprintln(tw, "GROUP\tNAME\tROLE\tCREATED")
				for _, grp := range groups {
					fmt.Fprintf(tw, "%s\t%s\t%s\t%s\n", grp.Handle, orDash(grp.DisplayName), grp.Role, ago(grp.CreatedAt))
				}
				tw.Flush()
			})
		},
	}

	cmd.AddCommand(create, list)
	cmd.AddCommand(memberCmds(g)...)
	return cmd
}

func projectCmd(g *globals) *cobra.Command {
	cmd := &cobra.Command{Use: "project", Short: "Create and list projects"}

	var repo string
	create := &cobra.Command{
		Use:   "create <owner>/<name>",
		Short: "Create a project in a group (or under your own handle)",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			owner, name, err := naming.ParseProject(args[0])
			if err != nil {
				return err
			}
			p, err := g.client().CreateProject(cmd.Context(), api.CreateProjectRequest{Owner: owner, Name: name, RepoURL: repo})
			if err != nil {
				return err
			}
			return g.print(cmd, p, func(w io.Writer) {
				fmt.Fprintf(w, "✓ created project %s\n", p.Ref())
				fmt.Fprintf(w, "  next: jove task add \"<title>\" -p %s\n", p.Ref())
			})
		},
	}
	create.Flags().StringVar(&repo, "repo", "", "git URL of the project's repository")

	var owner string
	list := &cobra.Command{
		Use:   "list",
		Short: "List projects you can see",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			projects, err := g.client().ListProjects(cmd.Context(), owner)
			if err != nil {
				return err
			}
			return g.print(cmd, projects, func(w io.Writer) {
				if len(projects) == 0 {
					fmt.Fprintln(w, "No projects yet. Create one: jove project create <group>/<name>")
					return
				}
				tw := tabwriter.NewWriter(w, 0, 0, 3, ' ', 0)
				fmt.Fprintln(tw, "PROJECT\tREPO\tCREATED")
				for _, p := range projects {
					fmt.Fprintf(tw, "%s\t%s\t%s\n", p.Ref(), orDash(p.RepoURL), ago(p.CreatedAt))
				}
				tw.Flush()
			})
		},
	}
	list.Flags().StringVar(&owner, "owner", "", "only projects owned by this group or user")

	cmd.AddCommand(create, list)
	return cmd
}
