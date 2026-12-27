package manifest

import (
	"crypto/rand"
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"swarmr/internal/gitutil"
)

// Store persists manifests under <root>/projects/<project-key>/sessions/.
// Writes are atomic: a temp file in the target directory, then a rename.
type Store struct {
	root string
}

// StateDir returns the swarmr state directory: $XDG_STATE_HOME/swarmr,
// else ~/.local/state/swarmr.
func StateDir() (string, error) {
	if x := os.Getenv("XDG_STATE_HOME"); x != "" {
		return filepath.Join(x, "swarmr"), nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".local", "state", "swarmr"), nil
}

// NewStore creates the state directory tree if needed.
func NewStore() (*Store, error) {
	root, err := StateDir()
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(root, 0o755); err != nil {
		return nil, err
	}
	return &Store{root: root}, nil
}

// NewStoreAt returns a store rooted at dir. For tests.
func NewStoreAt(dir string) *Store {
	return &Store{root: dir}
}

// ProjectKey maps an absolute repo root to a stable directory key:
// the slugified path plus a short hash for uniqueness.
func ProjectKey(root string) string {
	abs := root
	if p, err := filepath.Abs(root); err == nil {
		abs = p
	}
	var b strings.Builder
	for _, r := range strings.ToLower(abs) {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9', r == '-':
			b.WriteRune(r)
		default:
			b.WriteRune('-')
		}
	}
	slug := strings.Trim(b.String(), "-")
	sum := sha1.Sum([]byte(abs))
	return fmt.Sprintf("%s-%x", slug, sum[:4])
}

// NewID returns a random 32-character hex session id.
func NewID() (string, error) {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

func (s *Store) sessionPath(projectKey, sessionID string) string {
	return filepath.Join(s.root, "projects", projectKey, "sessions", sessionID+".json")
}

func (s *Store) sessionsDir(projectKey string) string {
	return filepath.Join(s.root, "projects", projectKey, "sessions")
}

// Save writes the manifest atomically and stamps UpdatedAt. It also
// records the project root in a marker file, so gc can find a project's
// worktrees even when its last manifest is gone.
func (s *Store) Save(m *Manifest) error {
	m.UpdatedAt = time.Now().UTC()
	dir := s.sessionsDir(m.ProjectKey())
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	if err := s.recordRoot(m.ProjectKey(), m.Project.Root); err != nil {
		return err
	}
	data, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	tmp, err := os.CreateTemp(dir, ".tmp-"+m.SessionID+"-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		os.Remove(tmpName)
		return err
	}
	if err := tmp.Close(); err != nil {
		os.Remove(tmpName)
		return err
	}
	return os.Rename(tmpName, s.sessionPath(m.ProjectKey(), m.SessionID))
}

// recordRoot stores the project root in projects/<key>/root. A missing
// or unchanged root is a no-op.
func (s *Store) recordRoot(projectKey, root string) error {
	if root == "" {
		return nil
	}
	path := filepath.Join(s.root, "projects", projectKey, "root")
	if data, err := os.ReadFile(path); err == nil && strings.TrimSpace(string(data)) == root {
		return nil
	}
	return os.WriteFile(path, []byte(root+"\n"), 0o644)
}

// AddProject registers a repository as a known project so it appears
// in the create-form picker before any session exists. The path must
// be a git repository; the given path form is stored verbatim (only
// made absolute), so the picker shows what the user typed. Returns
// the project key.
func (s *Store) AddProject(root string) (string, error) {
	abs, err := filepath.Abs(root)
	if err != nil {
		return "", err
	}
	if _, err := gitutil.Open(abs); err != nil {
		return "", fmt.Errorf("%s is not a git repository", abs)
	}
	key := ProjectKey(abs)
	if err := os.MkdirAll(filepath.Join(s.root, "projects", key), 0o755); err != nil {
		return "", err
	}
	if err := s.recordRoot(key, abs); err != nil {
		return "", err
	}
	return key, nil
}

// RemoveProject drops the project marker so the picker stops offering
// it. The path matches through symlinks, so /tmp/x and /private/tmp/x
// remove the same marker. Existing manifests keep the project visible
// where it matters (session list, gc sweep).
func (s *Store) RemoveProject(root string) error {
	abs, err := filepath.Abs(root)
	if err != nil {
		return err
	}
	roots, err := s.ProjectRoots()
	if err != nil {
		return err
	}
	var target string
	for _, r := range roots {
		if r == abs || samePathResolved(r, abs) {
			target = r
			break
		}
	}
	if target == "" {
		return nil
	}
	return os.Remove(filepath.Join(s.root, "projects", ProjectKey(target), "root"))
}

// samePathResolved compares two paths after symlink resolution.
func samePathResolved(a, b string) bool {
	a, b = filepath.Clean(a), filepath.Clean(b)
	if ra, err := filepath.EvalSymlinks(a); err == nil {
		a = ra
	}
	if rb, err := filepath.EvalSymlinks(b); err == nil {
		b = rb
	}
	return a == b
}

// ProjectRoots returns the roots recorded by Save, one per project.
func (s *Store) ProjectRoots() ([]string, error) {
	projectsDir := filepath.Join(s.root, "projects")
	entries, err := os.ReadDir(projectsDir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	var roots []string
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		data, err := os.ReadFile(filepath.Join(projectsDir, e.Name(), "root"))
		if err != nil {
			continue
		}
		if root := strings.TrimSpace(string(data)); root != "" {
			roots = append(roots, root)
		}
	}
	return roots, nil
}

// Load reads one manifest. It returns an error wrapped with os.IsNotExist
// semantics when the file is absent.
func (s *Store) Load(projectKey, sessionID string) (*Manifest, error) {
	data, err := os.ReadFile(s.sessionPath(projectKey, sessionID))
	if err != nil {
		return nil, err
	}
	var m Manifest
	if err := json.Unmarshal(data, &m); err != nil {
		return nil, fmt.Errorf("parse manifest %s: %w", sessionID, err)
	}
	return &m, nil
}

// Delete removes one manifest. A missing file is not an error.
func (s *Store) Delete(projectKey, sessionID string) error {
	err := os.Remove(s.sessionPath(projectKey, sessionID))
	if err != nil && os.IsNotExist(err) {
		return nil
	}
	return err
}

// List returns every manifest on the machine, newest activity first.
// Corrupt files are skipped, not fatal: a broken manifest must not
// blind the dashboard to the healthy ones.
func (s *Store) List() ([]Manifest, error) {
	projectsDir := filepath.Join(s.root, "projects")
	entries, err := os.ReadDir(projectsDir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	var out []Manifest
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		files, err := os.ReadDir(s.sessionsDir(e.Name()))
		if err != nil {
			continue
		}
		for _, f := range files {
			if f.IsDir() || !strings.HasSuffix(f.Name(), ".json") {
				continue
			}
			data, err := os.ReadFile(filepath.Join(s.sessionsDir(e.Name()), f.Name()))
			if err != nil {
				continue
			}
			var m Manifest
			if err := json.Unmarshal(data, &m); err != nil {
				continue
			}
			out = append(out, m)
		}
	}
	return out, nil
}
