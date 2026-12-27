package cli

import (
	"os"

	"github.com/spf13/cobra"
)

// version is set at build time via -ldflags; defaults to "dev".
var version = "dev"

func NewRootCmd() *cobra.Command {
	root := &cobra.Command{
		Use:   "swarmr",
		Short: "Manage AI agent sessions in zellij tabs",
		Long: "swarmr manages AI coding agent sessions (Kimchi first) as zellij tabs.\n" +
			"Each session gets a git worktree and its own branch. A floating dashboard\n" +
			"shows every session on this machine with its live status.",
		SilenceUsage: true,
		Version:      version,
		RunE: func(cmd *cobra.Command, args []string) error {
			// Bare `swarmr` opens the dashboard in a floating pane.
			return bootstrap()
		},
	}
	root.AddCommand(
		newTuiCmd(),
		newHookCmd(),
		newLaunchCmd(),
		newSessionCmd(),
		newGcCmd(),
		newInitCmd(),
		newDoctorCmd(),
		newProjectCmd(),
	)
	return root
}

func Execute() {
	if err := NewRootCmd().Execute(); err != nil {
		os.Exit(1)
	}
}
