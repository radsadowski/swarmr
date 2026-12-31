package session

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"swarmr/internal/config"
	"swarmr/internal/gitutil"
	"swarmr/internal/kimchi"
	"swarmr/internal/manifest"
	"swarmr/internal/zellij"
)

// CleanupAction is the worktree/branch choice after a session closes.
type CleanupAction int

const (
	// CleanupRemoveWorktree removes the worktree and keeps the branch.
	CleanupRemoveWorktree CleanupAction = iota
	// CleanupKeepWorktree keeps both worktree and branch.
	CleanupKeepWorktree
	// CleanupKeepDeleteBranch removes the worktree and deletes the branch
	// (only when git considers it merged).
	CleanupKeepDeleteBranch
	// CleanupDeleteRemoteBranch removes the worktree, deletes the local
	// branch (only when git considers it merged) and deletes the branch
	// on origin.
	CleanupDeleteRemoteBranch
)

// Manager creates, lists, and closes agent sessions.
type Manager struct {
	store        *manifest.Store
	driver       zellij.Driver
	cfg          config.Config
	lookPath     func(string) (string, error)
	exePath      func() (string, error)
	reviewForker ReviewForker
	reviewMu     sync.Mutex
}

func New(store *manifest.Store, driver zellij.Driver, cfg config.Config) *Manager {
	return &Manager{
		store:        store,
		driver:       driver,
		cfg:          cfg,
		lookPath:     exec.LookPath,
		exePath:      os.Executable,
		reviewForker: ReviewForkFunc(kimchi.Fork),
	}
}

// SetLookPath overrides PATH lookups. For tests.
func (m *Manager) SetLookPath(fn func(string) (string, error)) {
	m.lookPath = fn
}

// SetExePath overrides the running-binary path used for tab commands.
// For tests.
func (m *Manager) SetExePath(fn func() (string, error)) {
	m.exePath = fn
}

// SetReviewForker overrides the Kimchi conversation fork integration. For tests.
func (m *Manager) SetReviewForker(forker ReviewForker) {
	m.reviewForker = forker
}

// tabCmd builds the command the new tab runs: this exact binary running
// the launch wrapper. An absolute path means the tab never depends on
// swarmr being on PATH — no "command not found" panes.
func (m *Manager) tabCmd(sessionID string) ([]string, error) {
	exe, err := m.exePath()
	if err != nil {
		// Fall back to PATH lookup; bootstrap-style installs still work.
		if _, lookErr := m.lookPath("swarmr"); lookErr != nil {
			return nil, fmt.Errorf("cannot resolve the swarmr binary: %w", err)
		}
		exe = "swarmr"
	}
	return []string{exe, "launch", sessionID}, nil
}

var slugRe = regexp.MustCompile(`[^a-z0-9-]+`)
var dashRun = regexp.MustCompile(`-+`)

// Slug normalizes a free-form name into a slug: lowercase, alphanumeric
// and single dashes only.
func Slug(name string) string {
	s := strings.ToLower(strings.TrimSpace(name))
	s = slugRe.ReplaceAllString(s, "-")
	s = dashRun.ReplaceAllString(s, "-")
	s = strings.Trim(s, "-")
	if s == "" {
		s = "session"
	}
	if len(s) > 48 {
		s = s[:48]
	}
	return s
}

func (m *Manager) worktreePath(root, slug string) string {
	return filepath.Join(root, m.cfg.WorktreesDir, slug)
}

func (m *Manager) branchName(slug string) string {
	return m.cfg.BranchPrefix + "/" + slug
}

// Step names one stage of Create. CreateOpts.Progress reports each
// stage as it starts.
type Step string

const (
	// StepWorkspace resolves the branch and adds the worktree.
	StepWorkspace Step = "workspace"
	// StepZellij opens the zellij tab for the session.
	StepZellij Step = "zellij"
	// StepKimchi saves the manifest and starts the Kimchi session.
	StepKimchi Step = "kimchi"
)

// CreateOpts configures Create.
type CreateOpts struct {
	// Root is the project's main checkout.
	Root string
	// Slug is the session name, normalized with Slug.
	Slug string
	// AgentKind is the agent to launch. Day 1: "kimchi".
	AgentKind string
	// Base is the branch to cut the session branch from. An empty Base
	// means the repository's default branch.
	Base gitutil.BranchRef
	// ExistingBranch, when set, attaches the session to this branch that
	// already exists. swarmr cuts no new branch and ignores Base.
	ExistingBranch gitutil.BranchRef
	// Description is the user-given purpose, stored on the manifest.
	Description string
	// Progress, when set, receives each step as it starts. The steps
	// come in this order: StepWorkspace, StepZellij, StepKimchi.
	Progress func(Step)
}

// step reports a creation step to the Progress callback, when one is set.
func (o CreateOpts) step(s Step) {
	if o.Progress != nil {
		o.Progress(s)
	}
}

// Create prepares a session: worktree, branch, zellij tab, manifest.
// It returns the manifest. The tab runs `swarmr launch <session-id>`,
// which stamps zellij identity and starts the agent.
//
// Re-creating a slug that has a closed (dead) manifest in the same
// project resumes the stored agent conversation and reuses the worktree.
func (m *Manager) Create(o CreateOpts) (*manifest.Manifest, error) {
	if o.AgentKind == "" {
		o.AgentKind = "kimchi"
	}
	slug := Slug(o.Slug)
	root, err := filepath.Abs(o.Root)
	if err != nil {
		return nil, err
	}
	repo, err := gitutil.Open(root)
	if err != nil {
		return nil, err
	}
	if o.AgentKind != "kimchi" {
		return nil, fmt.Errorf("unknown agent kind %q (day 1 supports kimchi)", o.AgentKind)
	}
	// Preflight: the tab will run the agent; fail before opening anything.
	if _, err := m.lookPath("kimchi"); err != nil {
		return nil, fmt.Errorf("kimchi not found on PATH: %w", err)
	}

	// Find an existing manifest for this slug in this project.
	existing, err := m.findBySlug(root, slug)
	if err != nil {
		return nil, err
	}
	resume := existing != nil && existing.Status.State == manifest.StateDead
	if existing != nil && !resume {
		return nil, fmt.Errorf("session %q already exists and is active", slug)
	}

	// Worktree: reuse when it exists, create when missing.
	o.step(StepWorkspace)
	wtPath := m.worktreePath(root, slug)
	branch := m.branchName(slug)
	// baseRef is the git commit-ish the session branch is cut from.
	// baseLabel is the name shown on the manifest and in the detail panel.
	baseRef := ""
	baseLabel := ""
	if o.ExistingBranch.Name != "" {
		// Attach mode: the session checks out a branch that already
		// exists. No new branch is cut and no base is recorded.
		attach := o.ExistingBranch
		if attach.IsRemote() {
			// The branch lives on a remote. The worktree needs a local
			// branch, so a local branch that tracks the remote one is
			// created. An existing local branch is used as it is.
			exists, berr := repo.BranchExists(attach.Name)
			if berr != nil {
				return nil, berr
			}
			if !exists {
				present, perr := repo.RemoteRefExists(attach)
				if perr != nil {
					return nil, perr
				}
				if !present {
					return nil, fmt.Errorf("branch %q not found in %s", attach.Label(), root)
				}
				if err := repo.CreateTrackingBranch(attach.Name, attach); err != nil {
					return nil, fmt.Errorf("create branch %s from %s: %w", attach.Name, attach.Label(), err)
				}
			}
			branch = attach.Name
		} else {
			branch = attach.Name
			exists, berr := repo.BranchExists(branch)
			if berr != nil {
				return nil, berr
			}
			if !exists {
				return nil, fmt.Errorf("branch %q not found in %s", branch, root)
			}
		}
	} else {
		// Resolve the base once: an explicit choice first, then the default.
		chosen := o.Base
		if chosen.Name == "" {
			def, derr := repo.DefaultBranchRef()
			if derr != nil {
				return nil, derr
			}
			chosen = def
		}
		if chosen.IsRemote() {
			// The base lives on a remote. The remote-tracking ref must
			// exist before the worktree is cut from it.
			present, perr := repo.RemoteRefExists(chosen)
			if perr != nil {
				return nil, perr
			}
			if !present {
				return nil, fmt.Errorf("base branch %q not found in %s", chosen.Label(), root)
			}
			baseRef = chosen.Ref()
		} else {
			exists, berr := repo.BranchExists(chosen.Name)
			if berr != nil {
				return nil, berr
			}
			if !exists {
				return nil, fmt.Errorf("base branch %q not found in %s", chosen.Label(), root)
			}
			baseRef = chosen.Name
		}
		baseLabel = chosen.Label()
	}
	attachMode := o.ExistingBranch.Name != ""
	if _, err := os.Stat(wtPath); err != nil {
		if attachMode {
			if err := repo.WorktreeAddExisting(wtPath, branch); err != nil {
				return nil, fmt.Errorf("attach branch %s: %w", branch, err)
			}
		} else if branchExists, berr := repo.BranchExists(branch); berr == nil && branchExists {
			if err := repo.WorktreeAddExisting(wtPath, branch); err != nil {
				return nil, fmt.Errorf("reuse branch %s: %w", branch, err)
			}
		} else {
			if err := repo.WorktreeAdd(wtPath, branch, baseRef); err != nil {
				return nil, fmt.Errorf("create worktree: %w", err)
			}
		}
	} else if attachMode {
		// The worktree exists; attach requires it to sit on the branch.
		wtRepo, rerr := gitutil.Open(wtPath)
		if rerr != nil {
			return nil, fmt.Errorf("attach: %s is not a git worktree: %w", wtPath, rerr)
		}
		cur, cerr := wtRepo.CurrentBranch()
		if cerr != nil {
			return nil, cerr
		}
		if cur != branch {
			return nil, fmt.Errorf("worktree %s is on branch %s, want %s", wtPath, cur, branch)
		}
	}
	if _, err := repo.EnsureGitignoreEntry(m.cfg.WorktreesDir + "/"); err != nil {
		return nil, fmt.Errorf("update .gitignore: %w", err)
	}

	// Manifest: reuse the dead one (keeps the agent conversation id for
	// resume) or start a fresh one.
	mf := existing
	if mf == nil {
		id, err := manifest.NewID()
		if err != nil {
			return nil, err
		}
		mf = &manifest.Manifest{SessionID: id}
		mf.CreatedAt = time.Now().UTC()
	}
	mf.Slug = slug
	mf.Project = manifest.Project{Name: filepath.Base(root), Root: root}
	mf.Worktree = manifest.Worktree{Path: wtPath, Branch: branch, Base: baseLabel}
	mf.Description = o.Description
	// Keep the stored KimchiSessionID: it is what makes resume possible.
	mf.Agent.Kind = o.AgentKind
	mf.Status = manifest.Status{State: manifest.StateIdle, Reason: "created", Since: time.Now().UTC()}

	// Launch command stored for the wrapper.
	cmd := m.agentCmd(mf)
	mf.Agent.Cmd = cmd

	// Tab: named, cwd at the worktree, running the launch wrapper with
	// the absolute binary path (never a bare `swarmr` PATH lookup).
	zjSession := os.Getenv("ZELLIJ_SESSION_NAME")
	tabCmd, err := m.tabCmd(mf.SessionID)
	if err != nil {
		return nil, err
	}
	o.step(StepZellij)
	tabID, err := m.driver.NewTab(zellij.NewTabOpts{
		Session: zjSession,
		Name:    slug,
		Cwd:     wtPath,
		Cmd:     tabCmd,
	})
	if err != nil {
		return nil, fmt.Errorf("open tab: %w", err)
	}
	mf.Zellij = manifest.Zellij{Session: zjSession, TabID: tabID}

	// The saved manifest is what the launch wrapper reads to start the
	// agent, so the Kimchi session starts here.
	o.step(StepKimchi)
	if err := m.store.Save(mf); err != nil {
		return nil, err
	}
	return mf, nil
}

// Resurrect brings a dead session back. It opens a new zellij tab in the
// session worktree and resumes the stored agent conversation. The
// worktree and the branch are reused when they still exist. A missing
// worktree is recreated on its branch. A missing branch is recreated
// from its remote copy, or from the recorded base branch, or from the
// repository default branch.
//
// Only a dead session can be resurrected. A live session is an error.
func (m *Manager) Resurrect(mf *manifest.Manifest) (*manifest.Manifest, error) {
	if mf.Status.State != manifest.StateDead {
		return nil, fmt.Errorf("session %q is %s, not dead", mf.Slug, mf.Status.State)
	}
	root := mf.Project.Root
	if root == "" {
		return nil, fmt.Errorf("session %q has no project root", mf.Slug)
	}
	repo, err := gitutil.Open(root)
	if err != nil {
		return nil, fmt.Errorf("project %s: %w", root, err)
	}
	if _, err := m.lookPath("kimchi"); err != nil {
		return nil, fmt.Errorf("kimchi not found on PATH: %w", err)
	}
	if mf.Agent.Kind == "" {
		mf.Agent.Kind = "kimchi"
	}
	if mf.Agent.Kind != "kimchi" {
		return nil, fmt.Errorf("unknown agent kind %q (day 1 supports kimchi)", mf.Agent.Kind)
	}

	wtPath := mf.Worktree.Path
	if wtPath == "" {
		wtPath = m.worktreePath(root, mf.Slug)
	}
	branch := mf.Worktree.Branch
	if branch == "" {
		branch = m.branchName(mf.Slug)
	}

	reason := "resurrected"
	created := false
	if _, err := os.Stat(wtPath); err != nil {
		// The worktree is gone. Reattach the branch when it exists.
		switch yes, berr := repo.BranchExists(branch); {
		case berr != nil:
			return nil, berr
		case yes:
			if err := repo.WorktreeAddExisting(wtPath, branch); err != nil {
				return nil, fmt.Errorf("recreate worktree on %s: %w", branch, err)
			}
		default:
			// No local branch. A remote branch restores the history.
			remote, ok, rerr := remoteBranchRef(repo, branch)
			if rerr != nil {
				return nil, rerr
			}
			if ok {
				if err := repo.CreateTrackingBranch(branch, remote); err != nil {
					return nil, fmt.Errorf("restore branch %s from %s: %w", branch, remote.Label(), err)
				}
				if err := repo.WorktreeAddExisting(wtPath, branch); err != nil {
					return nil, fmt.Errorf("recreate worktree on %s: %w", branch, err)
				}
				break
			}
			// No branch anywhere: cut a fresh one from the recorded
			// base, or from the default branch.
			baseRef, baseLabel, ferr := fallbackBase(repo, mf.Worktree.Base)
			if ferr != nil {
				return nil, ferr
			}
			if err := repo.WorktreeAdd(wtPath, branch, baseRef); err != nil {
				return nil, fmt.Errorf("recreate branch %s from %s: %w", branch, baseLabel, err)
			}
			mf.Worktree.Base = baseLabel
			reason = "resurrected (new branch from " + baseLabel + ")"
		}
		created = true
	} else if ok, werr := isWorktree(repo, wtPath); werr != nil {
		return nil, werr
	} else if !ok {
		return nil, fmt.Errorf("worktree path %s is not a git worktree: move that directory away first", wtPath)
	}
	if created {
		if _, err := repo.EnsureGitignoreEntry(m.cfg.WorktreesDir + "/"); err != nil {
			return nil, fmt.Errorf("update .gitignore: %w", err)
		}
	}
	mf.Worktree.Path = wtPath
	mf.Worktree.Branch = branch
	// Keep the stored KimchiSessionID: it is what makes resume possible.
	mf.Agent.Cmd = m.agentCmd(mf)
	mf.Status = manifest.Status{State: manifest.StateIdle, Reason: reason, Since: time.Now().UTC()}

	// Reopen the tab in this zellij session, or in the session the
	// manifest recorded when swarmr runs outside zellij.
	zjSession := os.Getenv("ZELLIJ_SESSION_NAME")
	if zjSession == "" {
		zjSession = mf.Zellij.Session
	}
	tabCmd, err := m.tabCmd(mf.SessionID)
	if err != nil {
		return nil, err
	}
	tabID, err := m.driver.NewTab(zellij.NewTabOpts{
		Session: zjSession,
		Name:    mf.Slug,
		Cwd:     wtPath,
		Cmd:     tabCmd,
	})
	if err != nil {
		return nil, fmt.Errorf("open tab: %w", err)
	}
	mf.Zellij = manifest.Zellij{Session: zjSession, TabID: tabID}
	if err := m.store.Save(mf); err != nil {
		return nil, err
	}
	return mf, nil
}

// isWorktree reports whether path is a registered worktree of repo.
// A plain directory at the path is not a worktree, even when it sits
// inside the repository tree.
func isWorktree(repo *gitutil.Repo, path string) (bool, error) {
	infos, err := repo.Worktrees()
	if err != nil {
		return false, err
	}
	want := resolvePath(path)
	for _, info := range infos {
		if resolvePath(info.Path) == want {
			return true, nil
		}
	}
	return false, nil
}

// resolvePath cleans a path and follows symlinks when it can.
func resolvePath(path string) string {
	path = filepath.Clean(path)
	if resolved, err := filepath.EvalSymlinks(path); err == nil {
		return resolved
	}
	return path
}

// remoteBranchRef finds the remote copy of a branch. ok is false when no
// remote holds the branch. Several remotes with the same branch name is
// an error, because the choice would be a guess.
func remoteBranchRef(repo *gitutil.Repo, branch string) (gitutil.BranchRef, bool, error) {
	refs, err := repo.RemoteBranches()
	if err != nil {
		return gitutil.BranchRef{}, false, err
	}
	var matches []gitutil.BranchRef
	for _, ref := range refs {
		if ref.Name == branch {
			matches = append(matches, ref)
		}
	}
	switch len(matches) {
	case 0:
		return gitutil.BranchRef{}, false, nil
	case 1:
		return matches[0], true, nil
	default:
		labels := make([]string, 0, len(matches))
		for _, ref := range matches {
			labels = append(labels, ref.Label())
		}
		return gitutil.BranchRef{}, false, fmt.Errorf("branch %q is on several remotes: %s", branch, strings.Join(labels, ", "))
	}
}

// fallbackBase resolves the branch a new session branch is cut from: the
// recorded base branch when it still exists, the repository default
// branch otherwise. It returns the git ref and the label for the manifest.
func fallbackBase(repo *gitutil.Repo, recorded string) (string, string, error) {
	if recorded != "" {
		if ref, err := repo.ResolveBranch(recorded); err == nil {
			if ref.IsRemote() {
				return ref.Ref(), ref.Label(), nil
			}
			return ref.Name, ref.Label(), nil
		}
	}
	def, err := repo.DefaultBranchRef()
	if err != nil {
		return "", "", err
	}
	if def.IsRemote() {
		return def.Ref(), def.Label(), nil
	}
	return def.Name, def.Label(), nil
}

// agentCmd resolves the agent command line for a manifest from config.
func (m *Manager) agentCmd(mf *manifest.Manifest) string {
	if mf.Agent.Kind == "kimchi" && mf.Agent.KimchiSessionID != "" {
		return strings.ReplaceAll(m.cfg.Agents.Kimchi.ResumeCmd, "{session_id}", mf.Agent.KimchiSessionID)
	}
	return m.cfg.Agents.Kimchi.Cmd
}

func (m *Manager) findBySlug(root, slug string) (*manifest.Manifest, error) {
	all, err := m.store.List()
	if err != nil {
		return nil, err
	}
	root = filepath.Clean(root)
	for _, mf := range all {
		if filepath.Clean(mf.Project.Root) == root && mf.Slug == slug {
			out := mf
			return &out, nil
		}
	}
	return nil, nil
}

// Get returns one manifest by project key and session id.
func (m *Manager) Get(projectKey, sessionID string) (*manifest.Manifest, error) {
	return m.store.Load(projectKey, sessionID)
}

// List returns all manifests on the machine.
func (m *Manager) List() ([]manifest.Manifest, error) {
	return m.store.List()
}

// Stop closes the agent's pane (or tab) without any cleanup. The manifest
// stays on disk marked dead until gc or a close dialog handles it.
func (m *Manager) Stop(mf *manifest.Manifest) error {
	m.reviewMu.Lock()
	defer m.reviewMu.Unlock()
	err := m.closePanes(mf)
	mf.MarkState(manifest.StateDead, "stopped", time.Now().UTC())
	saveErr := m.store.Save(mf)
	reservation, reservationErr := m.reviewReservationByReviewID(mf.SessionID)
	if reservationErr == nil && reservation != nil {
		reservationErr = m.store.DeleteReviewReservation(*reservation)
	}
	return errors.Join(err, saveErr, reservationErr)
}

func (m *Manager) closePanes(mf *manifest.Manifest) error {
	var err error
	if mf.Zellij.PaneID != "" {
		err = m.driver.ClosePane(mf.Zellij.Session, mf.Zellij.PaneID)
	}
	if err == nil && mf.Zellij.TabID != 0 {
		err = m.driver.CloseTabByID(mf.Zellij.Session, mf.Zellij.TabID)
	}
	return err
}

// Close stops the session and applies the chosen cleanup action.
func (m *Manager) Close(mf *manifest.Manifest, action CleanupAction) error {
	m.reviewMu.Lock()
	defer m.reviewMu.Unlock()
	childReservation, err := m.reviewReservationByReviewID(mf.SessionID)
	if err != nil {
		return fmt.Errorf("check review ownership before close: %w", err)
	}
	if mf.ReviewOfSessionID == "" {
		all, err := m.store.List()
		if err != nil {
			return fmt.Errorf("check open reviews before close: %w", err)
		}
		for i := range all {
			if all[i].ReviewOfSessionID == mf.SessionID && all[i].Status.State != manifest.StateDead {
				return fmt.Errorf("close review %q before closing source session %q", all[i].Slug, mf.Slug)
			}
		}
		if childReservation == nil {
			sourceReservation, err := m.store.ReviewReservation(mf.ProjectKey(), mf.SessionID)
			if err == nil {
				active, activeErr := m.store.ReviewReservationActive(sourceReservation, time.Now())
				if activeErr != nil {
					return fmt.Errorf("check review reservation before close: %w", activeErr)
				}
				if active {
					return fmt.Errorf("close review %q before closing source session %q", sourceReservation.ReviewSlug, mf.Slug)
				}
				if err := m.store.DeleteReviewReservation(sourceReservation); err != nil {
					return fmt.Errorf("release stale review reservation: %w", err)
				}
			} else if !os.IsNotExist(err) {
				return fmt.Errorf("load review reservation before close: %w", err)
			}
		}
	}
	if err := m.closePanes(mf); err != nil {
		return fmt.Errorf("close panes: %w", err)
	}
	mf.MarkState(manifest.StateDead, "closed", time.Now().UTC())
	if err := m.store.Save(mf); err != nil {
		return err
	}
	if mf.ReviewOfSessionID != "" || childReservation != nil {
		// A review child never owns its shared worktree or branch.
		if childReservation != nil {
			if err := m.store.DeleteReviewReservation(*childReservation); err != nil {
				return fmt.Errorf("release review reservation: %w", err)
			}
		}
		return nil
	}
	repo, err := gitutil.Open(mf.Project.Root)
	if err != nil {
		// The project checkout may be gone; the panes are closed either way.
		return nil
	}
	switch action {
	case CleanupRemoveWorktree, CleanupKeepDeleteBranch, CleanupDeleteRemoteBranch:
		if err := repo.WorktreeRemove(mf.Worktree.Path); err != nil {
			return fmt.Errorf("remove worktree (uncommitted changes?): %w", err)
		}
		if action == CleanupKeepDeleteBranch || action == CleanupDeleteRemoteBranch {
			if err := repo.DeleteBranch(mf.Worktree.Branch); err != nil {
				return fmt.Errorf("delete branch %s (unmerged?): %w", mf.Worktree.Branch, err)
			}
		}
		if action == CleanupDeleteRemoteBranch {
			if err := repo.DeleteRemoteBranch("origin", mf.Worktree.Branch); err != nil {
				return fmt.Errorf("delete remote branch: %w", err)
			}
		}
	case CleanupKeepWorktree:
		// Nothing to do.
	}
	return nil
}

// GCFlags describes what gc found.
type GCItem struct {
	Manifest *manifest.Manifest
	Reason   string
}

// FindStale returns manifests with no hook activity for longer than the
// configured stale window. Liveness (dead panes) is handled in the TUI
// reconcile step; this sweep covers silent decay.
func (m *Manager) FindStale(now time.Time) ([]GCItem, error) {
	all, err := m.store.List()
	if err != nil {
		return nil, err
	}
	var out []GCItem
	for i := range all {
		mf := &all[i]
		if mf.Status.State == manifest.StateDead {
			out = append(out, GCItem{Manifest: mf, Reason: "closed"})
			continue
		}
		last := mf.Status.LastEventAt
		if last.IsZero() {
			last = mf.UpdatedAt
		}
		if !last.IsZero() && now.Sub(last) > m.cfg.StaleAfter {
			out = append(out, GCItem{Manifest: mf, Reason: "no activity for " + now.Sub(last).Round(time.Minute).String()})
		}
	}
	return out, nil
}
