package zellij

import (
	"fmt"
)

// FocusWorktree focuses the zellij tab that currently hosts a live pane
// working inside worktree.
//
// The stored identity (session name, pane id, tab id) is a hint recorded
// when the session was created. Zellij reissues tab ids when a session
// is killed and resurrected, and reuses a freed id for the next new tab,
// so the stored tab id can name another worktree's tab — or none. Focus
// therefore re-resolves the identity live:
//
//  1. Scan candidate sessions for a live, non-plugin pane whose cwd
//     lies inside worktree. The stored session is scanned first, then
//     every other active session. Focus the tab that pane lives on.
//  2. Else, in the stored session only, look for the stored pane id
//     itself: it may still run with its shell cd'ed elsewhere. Focus
//     its live tab.
//  3. Never focus the stored tab id blind: a tab is only focused when
//     a live pane of this session was found on it.
func FocusWorktree(d Driver, worktree, storedSession, storedPaneID string, storedTabID int) error {
	if worktree == "" {
		// No worktree to scan for: the stored identity is all there is.
		if storedSession == "" || storedTabID == 0 {
			return fmt.Errorf("session has no zellij tab yet")
		}
		return d.GoToTab(storedSession, storedTabID)
	}

	storedPaneNum := 0
	if storedPaneID != "" {
		if n, err := ParsePaneID(storedPaneID); err == nil {
			storedPaneNum = n
		}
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
		// cwdMatch: a live pane still working in the worktree.
		// paneMatch: the stored pane itself, cd'ed away but alive; its
		// id is only meaningful in the session that recorded it.
		var cwdMatch, paneMatch *Pane
		for i := range panes {
			p := &panes[i]
			if p.IsPlugin || p.Exited {
				continue
			}
			if CwdBelongs(p.PaneCwd, worktree) {
				// Prefer the pane on the stored tab: several panes can sit
				// in one worktree (an extra shell in another tab).
				if cwdMatch == nil || (storedTabID != 0 && p.TabID == storedTabID) {
					cwdMatch = p
				}
			} else if s == storedSession && storedPaneNum != 0 && p.ID == storedPaneNum {
				paneMatch = p
			}
		}
		if cwdMatch != nil {
			return d.GoToTab(s, cwdMatch.TabID)
		}
		if paneMatch != nil {
			return d.GoToTab(s, paneMatch.TabID)
		}
	}

	// No live pane anywhere. Do not focus the stored tab id blind: a
	// freed id is reused for the next new tab, so it can name another
	// worktree's tab now. Refuse and say so.
	if storedSession != "" && storedTabID != 0 {
		return fmt.Errorf("no live pane for worktree %q (stored zellij tab %d of session %q is stale or gone); restart the session", worktree, storedTabID, storedSession)
	}
	return fmt.Errorf("no pane for worktree %q in any active zellij session", worktree)
}
