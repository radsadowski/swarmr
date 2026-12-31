package gitutil

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"swarmr/internal/cmdlog"
)

// Repo is a git repository rooted at dir. All commands run with -C dir.
type Repo struct {
	dir string
}

// Open verifies that dir sits inside a git work tree and returns a Repo
// rooted at the top level.
func Open(dir string) (*Repo, error) {
	top, err := git(dir, "rev-parse", "--show-toplevel")
	if err != nil {
		return nil, fmt.Errorf("not a git repository: %s: %w", dir, err)
	}
	return &Repo{dir: strings.TrimSpace(top)}, nil
}

// Dir returns the repository top level.
func (r *Repo) Dir() string { return r.dir }

func git(dir string, args ...string) (string, error) {
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	var out, errb bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &errb
	done := cmdlog.Default().Begin(cmd, dir)
	err := cmd.Run()
	done(cmdlog.ResultFrom(err, out.String(), errb.String()))
	if err != nil {
		msg := strings.TrimSpace(errb.String())
		if msg == "" {
			msg = err.Error()
		}
		return out.String(), fmt.Errorf("git %s: %s", strings.Join(args, " "), msg)
	}
	return out.String(), nil
}

func (r *Repo) git(args ...string) (string, error) {
	return git(r.dir, args...)
}

// gitExit runs a git command and returns its exit code. The output is
// captured so it never reaches the terminal. A command that cannot run
// returns an error.
func (r *Repo) gitExit(args ...string) (int, error) {
	cmd := exec.Command("git", append([]string{"-C", r.dir}, args...)...)
	var out, errb bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &errb
	done := cmdlog.Default().Begin(cmd, r.dir)
	err := cmd.Run()
	done(cmdlog.ResultFrom(err, out.String(), errb.String()))
	if err != nil {
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			return exitErr.ExitCode(), nil
		}
		return 0, fmt.Errorf("git %s: %w", strings.Join(args, " "), err)
	}
	return 0, nil
}

// DefaultBranch returns the branch new session branches cut from.
// Order: the remote HEAD, then main, then master, then the current branch.
func (r *Repo) DefaultBranch() (string, error) {
	if out, err := r.git("symbolic-ref", "refs/remotes/origin/HEAD", "--short"); err == nil {
		name := strings.TrimSpace(out)
		if i := strings.Index(name, "/"); i >= 0 {
			name = name[i+1:]
		}
		if name != "" {
			return name, nil
		}
	}
	current, _ := r.CurrentBranch()
	for _, candidate := range []string{"main", "master"} {
		if exists, err := r.BranchExists(candidate); err == nil && exists {
			return candidate, nil
		}
	}
	if current != "" && current != "HEAD" {
		return current, nil
	}
	return "", fmt.Errorf("cannot determine default branch in %s", r.dir)
}

// DefaultBranchRef returns the default branch as a branch ref. The
// branch is local when a local branch with that name exists. The branch
// is remote when only the remote holds it, which happens when the remote
// HEAD points at a branch that was never checked out.
func (r *Repo) DefaultBranchRef() (BranchRef, error) {
	name, err := r.DefaultBranch()
	if err != nil {
		return BranchRef{}, err
	}
	if exists, err := r.BranchExists(name); err == nil && exists {
		return BranchRef{Name: name}, nil
	}
	remote, err := r.RemoteBranches()
	if err != nil {
		return BranchRef{}, err
	}
	for _, ref := range remote {
		if ref.Name == name {
			return ref, nil
		}
	}
	return BranchRef{Name: name}, nil
}

// CurrentBranch returns the checked-out branch of this work tree.
func (r *Repo) CurrentBranch() (string, error) {
	out, err := r.git("rev-parse", "--abbrev-ref", "HEAD")
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(out), nil
}

// BranchRef names a branch that a session can use. The branch is local
// when Remote is empty.
type BranchRef struct {
	// Name is the branch name without a remote prefix, e.g. "feature".
	Name string
	// Remote is the remote that holds the branch, e.g. "origin".
	Remote string
}

// Label returns the branch name for a local branch and the remote-prefixed
// name for a remote branch, e.g. "origin/feature".
func (b BranchRef) Label() string {
	if b.Remote == "" {
		return b.Name
	}
	return b.Remote + "/" + b.Name
}

// Ref returns the full git ref for the branch.
func (b BranchRef) Ref() string {
	if b.Remote == "" {
		return "refs/heads/" + b.Name
	}
	return "refs/remotes/" + b.Remote + "/" + b.Name
}

// IsRemote reports whether the branch lives on a remote.
func (b BranchRef) IsRemote() bool { return b.Remote != "" }

// BranchExists reports whether a local branch exists. A missing branch
// is not an error.
func (r *Repo) BranchExists(name string) (bool, error) {
	return r.refExists("refs/heads/" + name)
}

// RemoteRefExists reports whether a remote-tracking branch exists. A
// missing branch is not an error.
func (r *Repo) RemoteRefExists(ref BranchRef) (bool, error) {
	return r.refExists(ref.Ref())
}

// refExists reports whether a ref exists. `git show-ref --verify --quiet`
// exits 1 for a missing ref and prints nothing. Any other exit code means
// the check itself failed.
func (r *Repo) refExists(ref string) (bool, error) {
	code, err := r.gitExit("show-ref", "--verify", "--quiet", ref)
	if err != nil {
		return false, err
	}
	switch code {
	case 0:
		return true, nil
	case 1:
		return false, nil
	default:
		return false, fmt.Errorf("check ref %s in %s: git show-ref exited %d", ref, r.dir, code)
	}
}

// Branches returns the local branch names, sorted.
func (r *Repo) Branches() ([]string, error) {
	out, err := r.git("for-each-ref", "refs/heads", "--format=%(refname:short)", "--sort=refname")
	if err != nil {
		return nil, err
	}
	var names []string
	for _, line := range strings.Split(out, "\n") {
		if name := strings.TrimSpace(line); name != "" {
			names = append(names, name)
		}
	}
	return names, nil
}

// RemoteBranches returns the remote-tracking branches, sorted by label.
// The remote symbolic refs, such as origin/HEAD, are not branches and
// are left out.
//
// The remotes are listed first and each one is then queried on its own.
// A remote name can contain a slash, for example team/one. A single
// query over all remote refs cannot tell that remote from the remote
// named team.
func (r *Repo) RemoteBranches() ([]BranchRef, error) {
	out, err := r.git("remote")
	if err != nil {
		return nil, err
	}
	var refs []BranchRef
	for _, remote := range strings.Split(out, "\n") {
		remote = strings.TrimSpace(remote)
		if remote == "" {
			continue
		}
		list, err := r.git("for-each-ref", "refs/remotes/"+remote, "--format=%(refname)%09%(symref)")
		if err != nil {
			return nil, err
		}
		prefix := "refs/remotes/" + remote + "/"
		for _, line := range strings.Split(list, "\n") {
			line = strings.TrimSpace(line)
			if line == "" {
				continue
			}
			ref, symref, _ := strings.Cut(line, "\t")
			if symref != "" {
				// A symbolic ref, such as origin/HEAD.
				continue
			}
			name := strings.TrimPrefix(ref, prefix)
			if name == "" || name == ref {
				continue
			}
			refs = append(refs, BranchRef{Name: name, Remote: remote})
		}
	}
	sort.Slice(refs, func(i, j int) bool { return refs[i].Label() < refs[j].Label() })
	return refs, nil
}

// ResolveBranch finds the branch a name refers to. The name can be a
// local branch, a remote label such as origin/feature, or a plain branch
// name that one remote holds.
//
// A local branch wins over a remote branch with the same name. A plain
// name that several remotes hold is an error, because the choice would
// be a guess.
func (r *Repo) ResolveBranch(name string) (BranchRef, error) {
	if name == "" {
		return BranchRef{}, fmt.Errorf("no branch name given")
	}
	if exists, err := r.BranchExists(name); err == nil && exists {
		return BranchRef{Name: name}, nil
	}
	remote, err := r.RemoteBranches()
	if err != nil {
		return BranchRef{}, err
	}
	for _, ref := range remote {
		if ref.Label() == name {
			return ref, nil
		}
	}
	if strings.Contains(name, "/") {
		return BranchRef{}, fmt.Errorf("branch %q not found in %s", name, r.dir)
	}
	var matches []BranchRef
	for _, ref := range remote {
		if ref.Name == name {
			matches = append(matches, ref)
		}
	}
	switch len(matches) {
	case 0:
		return BranchRef{}, fmt.Errorf("branch %q not found in %s", name, r.dir)
	case 1:
		return matches[0], nil
	default:
		labels := make([]string, 0, len(matches))
		for _, m := range matches {
			labels = append(labels, m.Label())
		}
		return BranchRef{}, fmt.Errorf("branch %q is on several remotes: %s", name, strings.Join(labels, ", "))
	}
}

// CreateTrackingBranch creates a local branch that tracks a remote
// branch. The local branch gets the remote branch as its upstream.
func (r *Repo) CreateTrackingBranch(name string, remote BranchRef) error {
	_, err := r.git("branch", "--track", name, remote.Ref())
	return err
}

// fetchTimeout is how long a fetch may run before it is stopped.
const fetchTimeout = 30 * time.Second

// Fetch updates the remote-tracking refs of every remote. The fetch
// stops after fetchTimeout. The fetch never asks for credentials, so it
// cannot block a terminal that no user can answer.
func (r *Repo) Fetch() error {
	ctx, cancel := context.WithTimeout(context.Background(), fetchTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, "git", "-C", r.dir, "fetch", "--prune", "--all")
	cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0")
	var out, errb bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &errb
	done := cmdlog.Default().Begin(cmd, r.dir)
	err := cmd.Run()
	done(cmdlog.ResultFrom(err, out.String(), errb.String()))
	if err != nil {
		if ctx.Err() == context.DeadlineExceeded {
			return fmt.Errorf("fetch timed out after %s", fetchTimeout)
		}
		msg := strings.TrimSpace(errb.String())
		if msg == "" {
			msg = err.Error()
		}
		return fmt.Errorf("git fetch: %s", msg)
	}
	return nil
}

// WorktreeAdd creates a worktree at path on a new branch cut from base.
// The new branch gets no upstream, so a push from the worktree cannot
// reach the branch that it was cut from.
func (r *Repo) WorktreeAdd(path, branch, base string) error {
	_, err := r.git("worktree", "add", "--no-track", "-b", branch, path, base)
	return err
}

// WorktreeAddExisting creates a worktree at path checking out an existing branch.
func (r *Repo) WorktreeAddExisting(path, branch string) error {
	_, err := r.git("worktree", "add", path, branch)
	return err
}

// WorktreeRemove removes a worktree. It refuses when the work tree is
// dirty; callers surface that to the user.
func (r *Repo) WorktreeRemove(path string) error {
	_, err := r.git("worktree", "remove", path)
	return err
}

// WorktreeRemoveForce removes a dirty worktree and drops its admin entry.
func (r *Repo) WorktreeRemoveForce(path string) error {
	_, err := r.git("worktree", "remove", "--force", path)
	return err
}

// WorktreePrune drops stale worktree administrative entries.
func (r *Repo) WorktreePrune() error {
	_, err := r.git("worktree", "prune")
	return err
}

// WorktreeInfo is one entry of `git worktree list --porcelain`.
type WorktreeInfo struct {
	Path   string
	Head   string
	Branch string
	Bare   bool
}

// Worktrees lists all work trees of the repository.
func (r *Repo) Worktrees() ([]WorktreeInfo, error) {
	out, err := r.git("worktree", "list", "--porcelain")
	if err != nil {
		return nil, err
	}
	var infos []WorktreeInfo
	var cur *WorktreeInfo
	flush := func() {
		if cur != nil {
			infos = append(infos, *cur)
			cur = nil
		}
	}
	for _, line := range strings.Split(out, "\n") {
		switch {
		case strings.HasPrefix(line, "worktree "):
			flush()
			cur = &WorktreeInfo{Path: strings.TrimPrefix(line, "worktree ")}
		case cur == nil:
			continue
		case strings.HasPrefix(line, "HEAD "):
			cur.Head = strings.TrimPrefix(line, "HEAD ")
		case strings.HasPrefix(line, "branch "):
			cur.Branch = strings.TrimPrefix(strings.TrimPrefix(line, "branch "), "refs/heads/")
		case line == "bare":
			cur.Bare = true
		}
	}
	flush()
	return infos, nil
}

// DeleteBranch deletes a local branch. git refuses to delete unmerged
// branches; that refusal returns as an error, which callers treat as
// "committed work would be lost".
func (r *Repo) DeleteBranch(name string) error {
	_, err := r.git("branch", "-d", name)
	return err
}

// RemoteBranchExists reports whether name exists on the remote.
func (r *Repo) RemoteBranchExists(remote, name string) (bool, error) {
	out, err := r.git("ls-remote", "--heads", remote, name)
	if err != nil {
		return false, err
	}
	return strings.TrimSpace(out) != "", nil
}

// DeleteRemoteBranch deletes name on the remote with `git push
// --delete`. A branch that is not on the remote is a no-op, so the
// cleanup stays usable when the branch was never pushed. A remote that
// cannot be reached returns an error.
func (r *Repo) DeleteRemoteBranch(remote, name string) error {
	exists, err := r.RemoteBranchExists(remote, name)
	if err != nil {
		return fmt.Errorf("check %s on remote %s: %w", name, remote, err)
	}
	if !exists {
		return nil
	}
	if _, err := r.git("push", remote, "--delete", name); err != nil {
		return fmt.Errorf("delete %s on remote %s: %w", name, remote, err)
	}
	return nil
}

// EnsureGitignoreEntry appends entry to the top-level .gitignore when no
// line equals it. It returns whether the file changed.
func (r *Repo) EnsureGitignoreEntry(entry string) (bool, error) {
	path := filepath.Join(r.dir, ".gitignore")
	data, err := os.ReadFile(path)
	if err != nil && !os.IsNotExist(err) {
		return false, err
	}
	for _, line := range strings.Split(string(data), "\n") {
		if strings.TrimSpace(line) == entry {
			return false, nil
		}
	}
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return false, err
	}
	defer f.Close()
	var b strings.Builder
	if len(data) > 0 && !strings.HasSuffix(string(data), "\n") {
		b.WriteString("\n")
	}
	b.WriteString(entry + "\n")
	if _, err := f.WriteString(b.String()); err != nil {
		return false, err
	}
	return true, nil
}
