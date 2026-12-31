package cli

import (
	"fmt"
	"os"
	"text/tabwriter"
	"time"

	"github.com/spf13/cobra"

	"swarmr/internal/config"
	"swarmr/internal/gitutil"
	"swarmr/internal/hooks"
	"swarmr/internal/launcher"
	"swarmr/internal/manifest"
	"swarmr/internal/session"
	"swarmr/internal/zellij"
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
			binPath, err := hooks.CommandPath()
			if err != nil {
				return err
			}
			zellijConfig, err := zellij.KeybindConfigPath()
			if err != nil {
				return err
			}
			keybindChanged, err := zellij.MergeKeybindConfig(zellijConfig, binPath)
			if err != nil {
				return err
			}
			if keybindChanged {
				fmt.Printf("Registered the Alt m dashboard keybind in %s\n", zellijConfig)
			} else {
				fmt.Printf("Zellij keybind Alt m already registered in %s\n", zellijConfig)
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
	cmd.AddCommand(newSessionListCmd(), newSessionNewCmd(), newSessionCloseCmd(), newSessionStopCmd(), newSessionResurrectCmd())
	return cmd
}

func newSessionListCmd() *cobra.Command {
	return &cobra.Command{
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
			fmt.Fprintln(w, "SLUG\tSTATE\tPROJECT\tBRANCH\tDESC\tAGE")
			for _, mf := range all {
				age := time.Since(mf.UpdatedAt).Round(time.Second)
				fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\t%s\n",
					mf.Slug, mf.Status.State, mf.Project.Name, mf.Worktree.Branch, mf.Description, age)
			}
			return w.Flush()
		},
	}
}

var (
	sessionSlug    string
	sessionProject string
	sessionAgent   string
	sessionBase    string
	sessionBranch  string
	sessionDesc    string
	cleanupChoice  string
)

func newSessionNewCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "new --slug <name>",
		Short: "Create a session: worktree, branch, zellij tab, agent",
		RunE: func(cmd *cobra.Command, args []string) error {
			if sessionBranch != "" && sessionBase != "" {
				return fmt.Errorf("--branch and --base are mutually exclusive")
			}
			root, err := resolveProject()
			if err != nil {
				return err
			}
			cfg, err := config.Load()
			if err != nil {
				return err
			}
			store, err := manifest.NewStore()
			if err != nil {
				return err
			}
			mgr := session.New(store, zellij.NewExecDriver(), cfg)
			// Resolve the branch names so a remote branch such as
			// origin/feature can be used as a base or an attach target.
			opts := session.CreateOpts{
				Root:        root,
				Slug:        sessionSlug,
				AgentKind:   sessionAgent,
				Description: sessionDesc,
			}
			repo, err := gitutil.Open(root)
			if err != nil {
				return err
			}
			if sessionBase != "" {
				ref, err := repo.ResolveBranch(sessionBase)
				if err != nil {
					return err
				}
				opts.Base = ref
			}
			if sessionBranch != "" {
				ref, err := repo.ResolveBranch(sessionBranch)
				if err != nil {
					return err
				}
				opts.ExistingBranch = ref
			}
			mf, err := mgr.Create(opts)
			if err != nil {
				return err
			}
			fmt.Printf("created session %s\n", mf.Slug)
			fmt.Printf("  branch:  %s\n", mf.Worktree.Branch)
			fmt.Printf("  worktree: %s\n", mf.Worktree.Path)
			fmt.Printf("  tab:     %d in zellij session %s\n", mf.Zellij.TabID, mf.Zellij.Session)
			return nil
		},
	}
	cmd.Flags().StringVar(&sessionSlug, "slug", "", "session name (slugified)")
	cmd.Flags().StringVar(&sessionProject, "project", "", "project root (default: current repository)")
	cmd.Flags().StringVar(&sessionAgent, "agent", "kimchi", "agent kind")
	cmd.Flags().StringVar(&sessionBase, "base", "", "base branch (default: the repository default)")
	cmd.Flags().StringVar(&sessionBranch, "branch", "", "attach to an existing branch instead of creating one")
	cmd.Flags().StringVar(&sessionDesc, "desc", "", "session description")
	_ = cmd.MarkFlagRequired("slug")
	return cmd
}

func newSessionCloseCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "close --slug <name>",
		Short: "Stop a session and apply a cleanup choice",
		RunE: func(cmd *cobra.Command, args []string) error {
			root, err := resolveProject()
			if err != nil {
				return err
			}
			action, err := parseCleanup(cleanupChoice)
			if err != nil {
				return err
			}
			cfg, err := config.Load()
			if err != nil {
				return err
			}
			store, err := manifest.NewStore()
			if err != nil {
				return err
			}
			mgr := session.New(store, zellij.NewExecDriver(), cfg)
			mf, err := findBySlugCLI(store, root, sessionSlug)
			if err != nil {
				return err
			}
			if err := mgr.Close(mf, action); err != nil {
				return err
			}
			fmt.Printf("closed %s (%s)\n", mf.Slug, cleanupChoice)
			return nil
		},
	}
	cmd.Flags().StringVar(&sessionSlug, "slug", "", "session slug")
	cmd.Flags().StringVar(&sessionProject, "project", "", "project root (default: current repository)")
	cmd.Flags().StringVar(&cleanupChoice, "cleanup", "keep", "remove | keep | keep-branch")
	_ = cmd.MarkFlagRequired("slug")
	return cmd
}

func newSessionStopCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "stop --slug <name>",
		Short: "Stop a session without touching the worktree or branch",
		RunE: func(cmd *cobra.Command, args []string) error {
			root, err := resolveProject()
			if err != nil {
				return err
			}
			cfg, err := config.Load()
			if err != nil {
				return err
			}
			store, err := manifest.NewStore()
			if err != nil {
				return err
			}
			mgr := session.New(store, zellij.NewExecDriver(), cfg)
			mf, err := findBySlugCLI(store, root, sessionSlug)
			if err != nil {
				return err
			}
			if err := mgr.Stop(mf); err != nil {
				return err
			}
			fmt.Printf("stopped %s (worktree kept)\n", mf.Slug)
			return nil
		},
	}
	cmd.Flags().StringVar(&sessionSlug, "slug", "", "session slug")
	cmd.Flags().StringVar(&sessionProject, "project", "", "project root (default: current repository)")
	_ = cmd.MarkFlagRequired("slug")
	return cmd
}

func newSessionResurrectCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "resurrect --slug <name>",
		Short: "Bring a dead session back: worktree, branch, tab, resumed agent",
		RunE: func(cmd *cobra.Command, args []string) error {
			root, err := resolveProject()
			if err != nil {
				return err
			}
			cfg, err := config.Load()
			if err != nil {
				return err
			}
			store, err := manifest.NewStore()
			if err != nil {
				return err
			}
			mgr := session.New(store, zellij.NewExecDriver(), cfg)
			mf, err := findBySlugCLI(store, root, sessionSlug)
			if err != nil {
				return err
			}
			mf, err = mgr.Resurrect(mf)
			if err != nil {
				return err
			}
			fmt.Printf("resurrected %s\n", mf.Slug)
			fmt.Printf("  branch:   %s\n", mf.Worktree.Branch)
			fmt.Printf("  worktree: %s\n", mf.Worktree.Path)
			fmt.Printf("  tab:      %d in zellij session %s\n", mf.Zellij.TabID, mf.Zellij.Session)
			fmt.Printf("  agent:    %s\n", mf.Agent.Cmd)
			return nil
		},
	}
	cmd.Flags().StringVar(&sessionSlug, "slug", "", "session slug")
	cmd.Flags().StringVar(&sessionProject, "project", "", "project root (default: current repository)")
	_ = cmd.MarkFlagRequired("slug")
	return cmd
}

func resolveProject() (string, error) {
	if sessionProject != "" {
		return sessionProject, nil
	}
	wd, err := os.Getwd()
	if err != nil {
		return "", err
	}
	repo, err := gitutil.Open(wd)
	if err != nil {
		return "", fmt.Errorf("--project not given and %s is not a git repository", wd)
	}
	return repo.Dir(), nil
}

func findBySlugCLI(store *manifest.Store, root, slug string) (*manifest.Manifest, error) {
	all, err := store.List()
	if err != nil {
		return nil, err
	}
	for i := range all {
		if all[i].Slug == session.Slug(slug) && all[i].Project.Root == root {
			return &all[i], nil
		}
	}
	return nil, fmt.Errorf("no session %q in %s", slug, root)
}

func parseCleanup(s string) (session.CleanupAction, error) {
	switch s {
	case "remove":
		return session.CleanupRemoveWorktree, nil
	case "keep":
		return session.CleanupKeepWorktree, nil
	case "keep-branch":
		return session.CleanupKeepDeleteBranch, nil
	case "delete-remote":
		return session.CleanupDeleteRemoteBranch, nil
	}
	return 0, fmt.Errorf("cleanup must be remove, keep, keep-branch, or delete-remote")
}
