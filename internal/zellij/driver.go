package zellij

import "errors"

// Sentinel errors for driver operations. Callers test them with errors.Is.
var (
	// ErrPaneGone means the targeted pane no longer exists in the session.
	ErrPaneGone = errors.New("pane not found in session")
	// ErrWrongPane means the pane exists but its cwd does not belong to the
	// expected worktree. Refusing to type is the wrong-pane guard.
	ErrWrongPane = errors.New("pane cwd does not match expected worktree")
	// ErrTabGone means the targeted tab id no longer exists.
	ErrTabGone = errors.New("tab not found in session")
)

// Driver is the zellij control surface swarmr uses. Every session-taking
// method accepts a session name; empty means the session the process
// currently runs in. With a name set, the driver prefixes
// `zellij --session <name>`, which targets that session from anywhere.
type Driver interface {
	// ListSessions lists active (and exited) zellij sessions.
	ListSessions() ([]Session, error)
	// ListPanes lists panes of the given session with cwd and command info.
	ListPanes(session string) ([]Pane, error)
	// ListTabs lists tabs of the given session.
	ListTabs(session string) ([]Tab, error)
	// NewTab creates a named tab and returns its stable tab id.
	NewTab(o NewTabOpts) (int, error)
	// NewFloatingPane creates a floating pane running cmd and returns its pane id.
	NewFloatingPane(session string, cmd []string) (string, error)
	// WriteChars writes text to the pane's stdin without pressing Enter.
	WriteChars(session, paneID, text string) error
	// WriteCharsChecked is WriteChars behind the wrong-pane guard: it
	// re-queries the pane and refuses unless the pane's cwd equals
	// expectCwd or lies inside it.
	WriteCharsChecked(session, paneID, expectCwd, text string) error
	// SendKeys sends key names ("Enter", "Ctrl c") to the pane.
	SendKeys(session, paneID string, keys ...string) error
	// GoToTab focuses the tab with the stable tab id.
	GoToTab(session string, tabID int) error
	// ClosePane closes one pane.
	ClosePane(session, paneID string) error
	// CloseTabByID closes one tab by stable id.
	CloseTabByID(session string, tabID int) error
	// DumpScreen returns the pane's visible content (viewport only;
	// full=true includes scrollback). Read-only, works cross-session.
	DumpScreen(session, paneID string, full bool) (string, error)
}
