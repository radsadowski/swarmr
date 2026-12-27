package cli

import (
	"fmt"
	"os"

	"github.com/spf13/cobra"
)

// version is set at build time via -ldflags; defaults to "dev".
var version = "dev"

// notYet returns a RunE stub for subcommands wired in later chunks.
func notYet(name string) func(cmd *cobra.Command, args []string) error {
	return func(cmd *cobra.Command, args []string) error {
		return fmt.Errorf("swarmr %s: not implemented in this build", name)
	}
}

func NewRootCmd() *cobra.Command {
	root := &cobra.Command{
		Use:          "swarmr",
		Short:        "Manage AI agent sessions in zellij tabs",
		Long:         "swarmr manages AI coding agent sessions (Kimchi first) as zellij tabs.\n" +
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
	)
	return root
}

func Execute() {
	if err := NewRootCmd().Execute(); err != nil {
		os.Exit(1)
	}
}
