package cli

import (
	"fmt"
	"io"
	"strconv"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/spf13/cobra"

	"jove.run/jove/internal/api"
)

// memberCmds manage who is in a group: invite links, roles and removal.
func memberCmds(g *globals) []*cobra.Command {
	var role, expires string
	var uses int
	invite := &cobra.Command{
		Use:   "invite <group>",
		Short: "Make an invite link that lets people join a group",
		Long: `Make an invite link. Anyone who opens it and signs in joins the group with
the role you choose. The link is shown only once.

Owners can invite maintainers; owners and maintainers can invite members,
contributors (who run tasks) and requesters (who add them).`,
		Example: `  jove group invite weekend-hackers --role contributor
  jove group invite weekend-hackers --role member --expires 1d --uses 1`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ttl, err := parseExpiry(expires)
			if err != nil {
				return err
			}
			c := g.client()
			inv, err := c.CreateInvite(cmd.Context(), args[0], api.CreateInviteRequest{
				Role: role, ExpiresIn: int64(ttl / time.Second), MaxUses: uses,
			})
			if err != nil {
				return err
			}
			if strings.HasPrefix(inv.URL, "/") { // a server that doesn't know its public URL
				inv.URL = c.Server() + inv.URL
			}
			return g.print(cmd, inv, func(w io.Writer) {
				limit := "any number of times"
				if inv.MaxUses > 0 {
					limit = plural(inv.MaxUses, "use", "uses")
				}
				fmt.Fprintf(w, "✓ invite to %s as %s, valid until %s, %s\n", inv.Group, article(inv.Role), inv.ExpiresAt.Local().Format("Jan 2 15:04"), limit)
				fmt.Fprintf(w, "\n  %s\n\n", inv.URL)
				fmt.Fprintln(w, "  Anyone with this link can join. It won't be shown again.")
			})
		},
	}
	invite.Flags().StringVar(&role, "role", api.RoleMember, "role the invite gives: maintainer, member, contributor or requester")
	invite.Flags().StringVar(&expires, "expires", "7d", "how long the link works, e.g. 12h, 7d (at most 30d)")
	invite.Flags().IntVar(&uses, "uses", 0, "how many people can use the link (default no limit)")

	members := &cobra.Command{
		Use:   "members <group>",
		Short: "List a group's members",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c := g.client()
			grp, err := c.GetGroup(cmd.Context(), args[0])
			if err != nil {
				return err
			}
			list, err := c.GroupMembers(cmd.Context(), args[0])
			if err != nil {
				return err
			}
			return g.print(cmd, list, func(w io.Writer) {
				tw := tabwriter.NewWriter(w, 0, 0, 3, ' ', 0)
				fmt.Fprintln(tw, "HANDLE\tNAME\tROLE\tTASKS DONE\tJOINED")
				for _, m := range list {
					r := m.Role
					if m.Handle == grp.PrimaryOwner {
						r += " (primary)"
					}
					fmt.Fprintf(tw, "%s\t%s\t%s\t%d\t%s\n", m.Handle, orDash(m.DisplayName), r, m.Completed, ago(m.JoinedAt))
				}
				tw.Flush()
			})
		},
	}

	setRole := &cobra.Command{
		Use:   "role <group> <handle> <role>",
		Short: "Change a member's role",
		Long: `Change a member's role: owner, maintainer, member, contributor or requester.

Owners change anyone's role, except that the primary owner stays an owner.
Maintainers move people among member, contributor and requester.`,
		Example: `  jove group role weekend-hackers ben maintainer`,
		Args:    cobra.ExactArgs(3),
		RunE: func(cmd *cobra.Command, args []string) error {
			m, err := g.client().SetMemberRole(cmd.Context(), args[0], args[1], args[2])
			if err != nil {
				return err
			}
			return g.print(cmd, m, func(w io.Writer) {
				fmt.Fprintf(w, "✓ %s is now %s of %s\n", m.Handle, article(m.Role), args[0])
			})
		},
	}

	remove := &cobra.Command{
		Use:   "remove <group> <handle>",
		Short: "Remove someone from a group",
		Long: `Remove someone from a group. Their runners stop getting the group's tasks
at once, and tasks they were running go back to the queue.

Owners remove anyone but the primary owner; maintainers remove members,
contributors and requesters.`,
		Args: cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := g.client().RemoveMember(cmd.Context(), args[0], args[1]); err != nil {
				return err
			}
			out := map[string]string{"group": args[0], "removed": args[1]}
			return g.print(cmd, out, func(w io.Writer) {
				fmt.Fprintf(w, "✓ removed %s from %s\n", args[1], args[0])
			})
		},
	}

	return []*cobra.Command{invite, members, setRole, remove}
}

// parseExpiry reads durations like 30m, 12h, 7d or 2w.
func parseExpiry(s string) (time.Duration, error) {
	s = strings.TrimSpace(s)
	units := map[string]time.Duration{"d": 24 * time.Hour, "w": 7 * 24 * time.Hour}
	for suffix, unit := range units {
		if n, ok := strings.CutSuffix(s, suffix); ok {
			v, err := strconv.ParseFloat(n, 64)
			if err != nil || v <= 0 {
				break
			}
			return time.Duration(v * float64(unit)), nil
		}
	}
	d, err := time.ParseDuration(s)
	if err != nil || d <= 0 {
		return 0, fmt.Errorf("--expires %q should look like 12h, 7d or 2w", s)
	}
	return d, nil
}

// article puts "a" or "an" before a role: "an owner", "a member".
func article(role string) string {
	if role != "" && strings.ContainsRune("aeiou", rune(role[0])) {
		return "an " + role
	}
	return "a " + role
}

func plural(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return strconv.Itoa(n) + " " + many
}
