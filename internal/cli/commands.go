package cli

import (
	"fmt"
	"os"
	"text/tabwriter"
	"time"

	"github.com/spf13/cobra"

	"swarmr/internal/config"
	"swarmr/internal/hooks"
	"swarmr/internal/launcher"
	"swarmr/internal/manifest"
)

// newHookCmd must never fail the agent: it always exits 0 and prints
// nothing. Any problem goes to stderr at most.
func newHookCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "hook",
		Short: "Ingest an agent lifecycle hook event from stdin (installed by swarmr init)",
		RunE: func(cmd *cobra.Command, args []string) error {
			store, err := manifest.NewStore()
			if err != nil {
				fmt.Fprintln(os.Stderr, "swarmr hook:", err)
				return nil
			}
			if err := hooks.Handle(store, os.Stdin, os.Getenv); err != nil {
				fmt.Fprintln(os.Stderr, "swarmr hook:", err)
			}
			return nil
		},
	}
}

var minimal bool

func newInitCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "init",
		Short: "Install the agent hook integration",
		RunE: func(cmd *cobra.Command, args []string) error {
			events := hooks.DefaultEvents
			if minimal {
				events = hooks.MinimalEvents
			}
			changed, path, err := hooks.Install(events)
			if err != nil {
				return err
			}
			if changed {
				fmt.Printf("Installed %d hook events in %s (backup: %s.bak)\n", len(events), path, path)
			} else {
				fmt.Printf("Hooks already installed in %s\n", path)
			}
			fmt.Println()
			fmt.Println("One manual step: enable Kimchi's Claude hook adapter, then restart Kimchi:")
			fmt.Println()
			fmt.Println("  kimchi resources enable extensions.claude-code-hook-adapter")
			fmt.Println()
			fmt.Println("Sessions created with swarmr report their status automatically.")
			return nil
		},
	}
	cmd.Flags().BoolVar(&minimal, "minimal", false, "write only the events Claude Code itself understands")
	return cmd
}

func newLaunchCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "launch <session-id>",
		Short: "Stamp zellij identity into a session manifest, then exec the agent",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			cfg, err := config.Load()
			if err != nil {
				return err
			}
			store, err := manifest.NewStore()
			if err != nil {
				return err
			}
			return launcher.Run(store, cfg, args[0])
		},
	}
}

func newSessionCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "session",
		Short: "List and manage agent sessions",
	}
	cmd.AddCommand(&cobra.Command{
		Use:   "list",
		Short: "List known sessions",
		RunE: func(cmd *cobra.Command, args []string) error {
			store, err := manifest.NewStore()
			if err != nil {
				return err
			}
			all, err := store.List()
			if err != nil {
				return err
			}
			w := tabwriter.NewWriter(os.Stdout, 2, 4, 2, ' ', 0)
			fmt.Fprintln(w, "SLUG\tSTATE\tPROJECT\tBRANCH\tAGE")
			for _, mf := range all {
				age := time.Since(mf.UpdatedAt).Round(time.Second)
				fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\n",
					mf.Slug, mf.Status.State, mf.Project.Name, mf.Worktree.Branch, age)
			}
			return w.Flush()
		},
	})
	return cmd
}
