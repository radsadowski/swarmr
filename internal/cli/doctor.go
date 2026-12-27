package cli

import (
	"fmt"

	"github.com/spf13/cobra"

	"swarmr/internal/config"
	"swarmr/internal/doctor"
	"swarmr/internal/gc"
	"swarmr/internal/manifest"
	"swarmr/internal/session"
	"swarmr/internal/zellij"
)

// collectGCSummary lists gc items for the CLI.
func collectGCSummary() ([]string, error) {
	cfg, err := config.Load()
	if err != nil {
		return nil, err
	}
	store, err := manifest.NewStore()
	if err != nil {
		return nil, err
	}
	mgr := session.New(store, zellij.NewExecDriver(), cfg)
	items, err := gc.Collect(store, mgr, cfg)
	if err != nil {
		return nil, err
	}
	out := make([]string, 0, len(items))
	for _, it := range items {
		out = append(out, it.Label)
	}
	return out, nil
}

func newDoctorCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "doctor",
		Short: "Check the environment: zellij, kimchi, hook config, state dir",
		RunE: func(cmd *cobra.Command, args []string) error {
			checks := doctor.Run(doctor.Deps{})
			ok := doctor.Print(checks)
			if !ok {
				fmt.Println()
				return fmt.Errorf("environment has problems; fix the FAIL lines above")
			}
			return nil
		},
	}
}

// newGcCmd lists what the gc view would sweep. Removal stays in the TUI,
// behind the per-item confirmation.
func newGcCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "gc",
		Short: "List stale manifests and orphaned worktrees (removal runs in the TUI)",
		RunE: func(cmd *cobra.Command, args []string) error {
			items, err := collectGCSummary()
			if err != nil {
				return err
			}
			if len(items) == 0 {
				fmt.Println("nothing to clean")
				return nil
			}
			for _, it := range items {
				fmt.Println("- " + it)
			}
			fmt.Println()
			fmt.Println("run `swarmr` inside zellij and press G to remove them")
			return nil
		},
	}
}
