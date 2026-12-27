package gitutil

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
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
	if err := cmd.Run(); err != nil {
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

// CurrentBranch returns the checked-out branch of this work tree.
func (r *Repo) CurrentBranch() (string, error) {
	out, err := r.git("rev-parse", "--abbrev-ref", "HEAD")
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(out), nil
}

// BranchExists reports whether a local branch exists.
func (r *Repo) BranchExists(name string) (bool, error) {
	_, err := r.git("rev-parse", "--verify", "--quiet", "refs/heads/"+name)
	if err == nil {
		return true, nil
	}
	// --verify --quiet exits 1 without stderr for a missing ref; a real
	// failure prints to stderr. Distinguish by re-running without --quiet.
	if _, loud := r.git("rev-parse", "--verify", "refs/heads/"+name); loud != nil && strings.Contains(loud.Error(), "fatal:") && !strings.Contains(loud.Error(), "needed a single revision") {
		return false, loud
	}
	return false, nil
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

// WorktreeAdd creates a worktree at path on a new branch cut from base.
func (r *Repo) WorktreeAdd(path, branch, base string) error {
	_, err := r.git("worktree", "add", "-b", branch, path, base)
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
