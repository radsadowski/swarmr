package manifest

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const ReviewReservationPendingTTL = 2 * time.Minute

var ErrReviewReservationExists = errors.New("review reservation already exists")

// ReviewReservation reserves one source session for one review child. Unlike
// Manifest, only review-aware swarmr versions read and write these records.
type ReviewReservation struct {
	ProjectKey      string    `json:"project_key"`
	SourceSessionID string    `json:"source_session_id"`
	ReviewSessionID string    `json:"review_session_id"`
	ReviewSlug      string    `json:"review_slug"`
	Worktree        string    `json:"worktree"`
	CreatedAt       time.Time `json:"created_at"`
}

func (s *Store) reviewsDir(projectKey string) (string, error) {
	if !safeReservationPart(projectKey) {
		return "", fmt.Errorf("invalid review project key %q", projectKey)
	}
	return filepath.Join(s.root, "projects", projectKey, "reviews"), nil
}

func (s *Store) reviewReservationPath(projectKey, sourceSessionID string) (string, error) {
	dir, err := s.reviewsDir(projectKey)
	if err != nil {
		return "", err
	}
	if !safeReservationPart(sourceSessionID) {
		return "", fmt.Errorf("invalid review source session ID %q", sourceSessionID)
	}
	return filepath.Join(dir, sourceSessionID+".json"), nil
}

func safeReservationPart(value string) bool {
	return value != "" && value != "." && value != ".." && filepath.Base(value) == value && !strings.ContainsAny(value, `/\\`)
}

// CreateReviewReservation atomically claims a source across swarmr processes.
// A complete temporary file is hard-linked into place so readers never see a
// partial reservation and two creators never share ownership.
func (s *Store) CreateReviewReservation(reservation ReviewReservation) error {
	if !safeReservationPart(reservation.ReviewSessionID) {
		return fmt.Errorf("invalid review session ID %q", reservation.ReviewSessionID)
	}
	path, err := s.reviewReservationPath(reservation.ProjectKey, reservation.SourceSessionID)
	if err != nil {
		return err
	}
	if reservation.CreatedAt.IsZero() {
		reservation.CreatedAt = time.Now().UTC()
	}
	data, err := json.MarshalIndent(reservation, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".review-reserve-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	writeErr := func() error {
		if _, err := tmp.Write(data); err != nil {
			return err
		}
		if err := tmp.Sync(); err != nil {
			return err
		}
		return tmp.Close()
	}()
	if writeErr != nil {
		_ = tmp.Close()
		return writeErr
	}
	if err := os.Link(tmpName, path); err != nil {
		if os.IsExist(err) {
			return fmt.Errorf("%w for source %s", ErrReviewReservationExists, reservation.SourceSessionID)
		}
		return err
	}
	return nil
}

func (s *Store) ReviewReservation(projectKey, sourceSessionID string) (ReviewReservation, error) {
	path, err := s.reviewReservationPath(projectKey, sourceSessionID)
	if err != nil {
		return ReviewReservation{}, err
	}
	return readReviewReservation(path)
}

func readReviewReservation(path string) (ReviewReservation, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return ReviewReservation{}, err
	}
	var reservation ReviewReservation
	if err := json.Unmarshal(data, &reservation); err != nil {
		return ReviewReservation{}, fmt.Errorf("parse review reservation %s: %w", path, err)
	}
	return reservation, nil
}

func (s *Store) ListReviewReservations() ([]ReviewReservation, error) {
	projectsDir := filepath.Join(s.root, "projects")
	entries, err := os.ReadDir(projectsDir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	var reservations []ReviewReservation
	for _, project := range entries {
		if !project.IsDir() {
			continue
		}
		reviewsDir := filepath.Join(projectsDir, project.Name(), "reviews")
		files, err := os.ReadDir(reviewsDir)
		if err != nil {
			if os.IsNotExist(err) {
				continue
			}
			return nil, err
		}
		for _, file := range files {
			if file.IsDir() || !strings.HasSuffix(file.Name(), ".json") {
				continue
			}
			reservation, err := readReviewReservation(filepath.Join(reviewsDir, file.Name()))
			if err != nil {
				return nil, err
			}
			reservations = append(reservations, reservation)
		}
	}
	return reservations, nil
}

func (s *Store) ReviewReservationByReviewID(reviewSessionID string) (ReviewReservation, error) {
	if reviewSessionID == "" {
		return ReviewReservation{}, errors.New("review session ID is required")
	}
	reservations, err := s.ListReviewReservations()
	if err != nil {
		return ReviewReservation{}, err
	}
	for _, reservation := range reservations {
		if reservation.ReviewSessionID == reviewSessionID {
			return reservation, nil
		}
	}
	return ReviewReservation{}, os.ErrNotExist
}

// ReviewReservationActive reports whether a reservation still protects work.
// A missing child remains pending briefly so a restart cannot duplicate an ACP
// call. A dead child releases its source immediately.
func (s *Store) ReviewReservationActive(reservation ReviewReservation, now time.Time) (bool, error) {
	child, err := s.Load(reservation.ProjectKey, reservation.ReviewSessionID)
	if err == nil {
		if child.Status.State != StateDead {
			return true, nil
		}
		pendingLaunch := child.Zellij.TabID == 0 && child.Zellij.PaneID == "" && now.Sub(reservation.CreatedAt) < ReviewReservationPendingTTL
		return pendingLaunch, nil
	}
	if !os.IsNotExist(err) {
		return false, err
	}
	return now.Sub(reservation.CreatedAt) < ReviewReservationPendingTTL, nil
}

func (s *Store) DeleteReviewReservation(expected ReviewReservation) error {
	current, err := s.ReviewReservation(expected.ProjectKey, expected.SourceSessionID)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	if current.ReviewSessionID != expected.ReviewSessionID {
		return nil
	}
	path, err := s.reviewReservationPath(expected.ProjectKey, expected.SourceSessionID)
	if err != nil {
		return err
	}
	if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}
