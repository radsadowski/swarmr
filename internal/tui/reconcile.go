package tui

import (
	"sort"
	"time"

	"swarmr/internal/manifest"
	"swarmr/internal/status"
	"swarmr/internal/zellij"
)

// Row is one session in the dashboard: its manifest plus live pane state.
type Row struct {
	Manifest manifest.Manifest
	Live     bool
}

// Reconcile merges manifests with live zellij pane data. Sessions whose
// pane vanished are marked dead (and the manifest saved). It returns the
// rows sorted by project name, then slug.
func Reconcile(store *manifest.Store, driver zellij.Driver) ([]Row, error) {
	mfs, err := store.List()
	if err != nil {
		return nil, err
	}
	reservations, err := store.ListReviewReservations()
	if err != nil {
		return nil, err
	}
	reservationsByChild := make(map[string]manifest.ReviewReservation, len(reservations))
	for _, reservation := range reservations {
		reservationsByChild[reservation.ReviewSessionID] = reservation
	}

	// One list-panes call per distinct zellij session.
	panesBySession := map[string][]zellij.Pane{}
	for _, mf := range mfs {
		s := mf.Zellij.Session
		if s == "" {
			continue
		}
		if _, done := panesBySession[s]; done {
			continue
		}
		panes, err := driver.ListPanes(s)
		if err != nil {
			// Session gone or unreachable: every manifest in it is dead.
			panes = nil
		}
		panesBySession[s] = panes
	}

	rows := make([]Row, 0, len(mfs))
	for _, mf := range mfs {
		reservation, reserved := reservationsByChild[mf.SessionID]
		pendingLaunch := reserved && mf.Zellij.TabID == 0 && mf.Zellij.PaneID == "" && time.Since(reservation.CreatedAt) < manifest.ReviewReservationPendingTTL
		live := paneAlive(&mf, panesBySession[mf.Zellij.Session])
		if !pendingLaunch && status.ReconcileLiveness(&mf, live, time.Now()) {
			if err := store.Save(&mf); err != nil {
				return rows, err
			}
		}
		if mf.Status.State == manifest.StateDead && !pendingLaunch {
			if reservation, ok := reservationsByChild[mf.SessionID]; ok {
				if err := store.DeleteReviewReservation(reservation); err != nil {
					return rows, err
				}
			}
		}
		rows = append(rows, Row{Manifest: mf, Live: live})
	}

	sort.Slice(rows, func(i, j int) bool {
		a, b := rows[i].Manifest, rows[j].Manifest
		if a.Project.Name != b.Project.Name {
			return a.Project.Name < b.Project.Name
		}
		return a.Slug < b.Slug
	})
	return rows, nil
}

// paneAlive reports whether the session's pane still exists and has not
// exited. When the pane id is unknown (launch wrapper not yet run), the
// tab id decides.
func paneAlive(mf *manifest.Manifest, panes []zellij.Pane) bool {
	if mf.Zellij.Session == "" || len(panes) == 0 {
		return false
	}
	if mf.Zellij.PaneID != "" {
		num, err := zellij.ParsePaneID(mf.Zellij.PaneID)
		if err != nil {
			return false
		}
		for _, p := range panes {
			if p.ID == num && !p.IsPlugin && !p.Exited {
				return true
			}
		}
		return false
	}
	if mf.Zellij.TabID != 0 {
		for _, p := range panes {
			if p.TabID == mf.Zellij.TabID && !p.IsPlugin && !p.Exited {
				return true
			}
		}
	}
	return false
}
