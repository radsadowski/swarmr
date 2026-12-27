package hooks

import (
	"path/filepath"
	"testing"

	"swarmr/internal/manifest"
)

// newTestStore returns a store rooted in a temp dir.
func newTestStore(t *testing.T) *manifest.Store {
	t.Helper()
	return manifest.NewStoreAt(filepath.Join(t.TempDir(), "state"))
}
