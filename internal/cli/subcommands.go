package cli

import "github.com/spf13/cobra"

func newTuiCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "tui",
		Short: "Run the dashboard inside the current pane",
		RunE:  notYet("tui"),
	}
}

func newHookCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "hook",
		Short: "Ingest an agent lifecycle hook event from stdin (installed by swarmr init)",
		RunE:  notYet("hook"),
	}
}

func newLaunchCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "launch <session-id>",
		Short: "Stamp zellij identity into a session manifest, then exec the agent",
		Args:  cobra.ExactArgs(1),
		RunE:  notYet("launch"),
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
		RunE:  notYet("session list"),
	})
	return cmd
}

func newGcCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "gc",
		Short: "Sweep stale manifests and orphaned worktrees",
		RunE:  notYet("gc"),
	}
}

func newInitCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "init",
		Short: "Install the agent hook integration",
		RunE:  notYet("init"),
	}
}

func newDoctorCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "doctor",
		Short: "Check the environment: zellij, kimchi, hook config, state dir",
		RunE:  notYet("doctor"),
	}
}
