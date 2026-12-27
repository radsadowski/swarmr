package cli

import (
	"fmt"
	"path/filepath"

	"github.com/spf13/cobra"

	"swarmr/internal/manifest"
)

func newProjectCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "project",
		Short: "Register repositories so the create-form picker offers them",
	}
	cmd.AddCommand(newProjectAddCmd(), newProjectListCmd(), newProjectRemoveCmd())
	return cmd
}

func newProjectAddCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "add [path]",
		Short: "Add a project path (default: current directory)",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			path := "."
			if len(args) == 1 {
				path = args[0]
			}
			store, err := manifest.NewStore()
			if err != nil {
				return err
			}
			key, err := store.AddProject(path)
			if err != nil {
				return err
			}
			abs, _ := filepath.Abs(path)
			fmt.Printf("added project %s (%s)\n", abs, key)
			return nil
		},
	}
}

func newProjectListCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "list",
		Short: "List registered projects with their session counts",
		RunE: func(cmd *cobra.Command, args []string) error {
			store, err := manifest.NewStore()
			if err != nil {
				return err
			}
			roots, err := store.ProjectRoots()
			if err != nil {
				return err
			}
			all, _ := store.List()
			counts := map[string]int{}
			for _, mf := range all {
				counts[mf.Project.Root]++
			}
			if len(roots) == 0 {
				fmt.Println("no projects registered — run `swarmr project add <path>`")
				return nil
			}
			for _, r := range roots {
				fmt.Printf("%s (%d sessions)\n", r, counts[r])
			}
			return nil
		},
	}
}

func newProjectRemoveCmd() *cobra.Command {
	return &cobra.Command{
		Use:     "remove <path>",
		Aliases: []string{"rm"},
		Short:   "Remove a project from the picker (sessions are kept)",
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			store, err := manifest.NewStore()
			if err != nil {
				return err
			}
			if err := store.RemoveProject(args[0]); err != nil {
				return err
			}
			fmt.Printf("removed project %s from the picker\n", args[0])
			return nil
		},
	}
}
