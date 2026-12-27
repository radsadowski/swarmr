package cli

import (
	"fmt"
	"os"

	"github.com/spf13/cobra"

	"swarmr/internal/config"
	"swarmr/internal/gitutil"
	"swarmr/internal/manifest"
	"swarmr/internal/session"
	"swarmr/internal/tui"
	"swarmr/internal/zellij"
)

func newTuiCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "tui",
		Short: "Run the dashboard inside the current pane",
		RunE: func(cmd *cobra.Command, args []string) error {
			cfg, err := config.Load()
			if err != nil {
				return err
			}
			store, err := manifest.NewStore()
			if err != nil {
				return err
			}
			driver := zellij.NewExecDriver()
			mgr := session.New(store, driver, cfg)
			root := ""
			if wd, err := os.Getwd(); err == nil {
				if repo, err := gitutil.Open(wd); err == nil {
					root = repo.Dir()
				}
			}
			return tui.Run(store, driver, mgr, cfg, root)
		},
	}
}

// bootstrap opens the dashboard in a new floating pane. Bare `swarmr`
// inside zellij runs this; the pane process itself runs `swarmr tui`.
func bootstrap() error {
	if os.Getenv("ZELLIJ_SESSION_NAME") == "" {
		return fmt.Errorf("not inside zellij: start a zellij session, or run `swarmr tui` directly")
	}
	// The pane must run this exact binary, not whatever `swarmr` resolves
	// to on PATH.
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	driver := zellij.NewExecDriver()
	if _, err := driver.NewFloatingPane("", []string{exe, "tui"}); err != nil {
		return fmt.Errorf("open dashboard pane: %w", err)
	}
	fmt.Println("dashboard opened in a floating pane")
	return nil
}
