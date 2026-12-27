package cli

import "github.com/spf13/cobra"

func newTuiCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "tui",
		Short: "Run the dashboard inside the current pane",
		RunE:  notYet("tui"),
	}
}

func newGcCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "gc",
		Short: "Sweep stale manifests and orphaned worktrees",
		RunE:  notYet("gc"),
	}
}

func newDoctorCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "doctor",
		Short: "Check the environment: zellij, kimchi, hook config, state dir",
		RunE:  notYet("doctor"),
	}
}
