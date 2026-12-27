package zellij

import (
	"errors"
	"fmt"
)

// FocusWorktree focuses the zellij tab that currently hosts a live pane
// working inside worktree.
//
// The stored identity (session name, tab id) is a hint recorded when the
// session was created. Zellij reissues tab ids when a session is killed
// and resurrected, so the stored id can name a different tab — or none.
// Focus therefore re-resolves the identity live:
//
//  1. Scan candidate sessions for a live, non-plugin pane whose cwd
//     lies inside worktree. The stored session is scanned first, then
//     every other active session.
//  2. Focus the tab the pane lives on, by its live tab id.
//  3. When no pane matches by cwd — the pane shell cd'ed elsewhere —
//     fall back to the stored identity if it still resolves.
func FocusWorktree(d Driver, worktree, storedSession string, storedTabID int) error {
	if worktree == "" {
		// No worktree to scan for: the stored identity is all there is.
		if storedSession == "" || storedTabID == 0 {
			return fmt.Errorf("session has no zellij tab yet")
		}
		return d.GoToTab(storedSession, storedTabID)
	}

	candidates := []string{}
	if storedSession != "" {
		candidates = append(candidates, storedSession)
	}
	if sessions, err := d.ListSessions(); err == nil {
		for _, s := range sessions {
			if s.Exited || s.Name == storedSession {
				continue
			}
			candidates = append(candidates, s.Name)
		}
	}

	for _, s := range candidates {
		panes, err := d.ListPanes(s)
		if err != nil {
			// Unreachable or gone; try the next session.
			continue
		}
		var match *Pane
		for i := range panes {
			p := &panes[i]
			if p.IsPlugin || p.Exited || !CwdBelongs(p.PaneCwd, worktree) {
				continue
			}
			// Prefer the pane on the stored tab: several panes can sit
			// in one worktree (an extra shell in another tab).
			if match == nil || (storedTabID != 0 && p.TabID == storedTabID) {
				match = p
			}
		}
		if match != nil {
			return d.GoToTab(s, match.TabID)
		}
	}

	if storedSession != "" && storedTabID != 0 {
		err := d.GoToTab(storedSession, storedTabID)
		if !errors.Is(err, ErrTabGone) {
			return err
		}
		return fmt.Errorf("no pane for worktree %q in any active zellij session: %w", worktree, err)
	}
	return fmt.Errorf("no pane for worktree %q in any active zellij session", worktree)
}
