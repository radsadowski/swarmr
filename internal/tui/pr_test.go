package tui

import (
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"swarmr/internal/config"
	"swarmr/internal/manifest"
	"swarmr/internal/session"
)

// prModel builds a dashboard with one selected session on a worktree.
// lookup is the PR-link resolver; nil disables lookups.
func prModel(t *testing.T, lookup func(string) string) Model {
	t.Helper()
	store := manifest.NewStoreAt(t.TempDir())
	drv := &fakeDriver{}
	cfg := config.Default()
	m := New(store, drv, session.New(store, drv, cfg), cfg, "")
	m.deps.prLookup = lookup
	mf := row("s1", "p", "one", "z", "terminal_1", 1)
	mf.Worktree = manifest.Worktree{Path: "/wt/one", Branch: "swarmr/one", Base: "main"}
	m.rows = []Row{{Manifest: mf}}
	m.selectAt(0)
	return m
}

func TestPRLinkInDetail(t *testing.T) {
	m := prModel(t, func(string) string { return "" })

	// No cached link yet: the pr field must not render.
	out := m.renderDetail(70, 24)
	if strings.Contains(out, "pr:") {
		t.Errorf("pr field must stay hidden without a link: %q", out)
	}

	// A prMsg caches the link; the field renders it.
	m2, _ := m.Update(prMsg{
		sessionID: "s1",
		url:       "https://github.com/acme/widgets/pull/42",
		at:        time.Now(),
	})
	out = m2.(Model).renderDetail(70, 24)
	if !strings.Contains(out, "pr:") || !strings.Contains(out, "pull/42") {
		t.Errorf("pr link missing from detail: %q", out)
	}

	// An empty lookup on a session with no known link keeps the field
	// hidden (detached from the map the copies above share).
	m.prLinks = map[string]prEntry{}
	m3, _ := m.Update(prMsg{sessionID: "s1", at: time.Now()})
	out = m3.(Model).renderDetail(70, 24)
	if strings.Contains(out, "pr:") {
		t.Errorf("empty lookup must hide the pr field: %q", out)
	}
}

func TestPRRefreshCadence(t *testing.T) {
	var calls int
	m := prModel(t, func(string) string {
		calls++
		return "https://github.com/acme/widgets/pull/42"
	})

	// First refresh starts a lookup; the pending flag blocks a second.
	m1, cmd := m.Update(refreshMsg{rows: m.rows})
	if cmd == nil {
		t.Fatal("first refresh must start a lookup")
	}
	if _, cmd2 := m1.(Model).Update(refreshMsg{rows: m.rows}); cmd2 != nil {
		t.Fatal("pending lookup must block a second")
	}

	// Executing the lookup caches the result for the session.
	msg, ok := cmd().(prMsg)
	if !ok {
		t.Fatalf("lookup must return a prMsg, got %T", msg)
	}
	if msg.url != "https://github.com/acme/widgets/pull/42" {
		t.Errorf("lookup url = %q", msg.url)
	}
	if calls != 1 {
		t.Errorf("lookup must run exactly once, got %d", calls)
	}
	m2, _ := m1.(Model).Update(msg)

	// A fresh cached link blocks new lookups.
	if _, cmd3 := m2.(Model).Update(refreshMsg{rows: m2.(Model).rows}); cmd3 != nil {
		t.Fatal("fresh cache must not start another lookup")
	}

	// After the TTL the link is queried again.
	m3 := m2.(Model)
	m3.prLinks["s1"] = prEntry{url: msg.url, at: time.Now().Add(-2 * prTTL)}
	if _, cmd4 := m3.Update(refreshMsg{rows: m3.rows}); cmd4 == nil {
		t.Fatal("stale cache must start a new lookup")
	}
}

func TestPRPruneGoneSessions(t *testing.T) {
	m := prModel(t, nil)
	m.prLinks = map[string]prEntry{
		"s1":   {url: "https://github.com/acme/widgets/pull/42", at: time.Now()},
		"gone": {url: "https://github.com/acme/widgets/pull/7", at: time.Now()},
	}
	m.Update(refreshMsg{rows: m.rows})
	if _, ok := m.prLinks["gone"]; ok {
		t.Error("links for gone sessions must be pruned")
	}
	if _, ok := m.prLinks["s1"]; !ok {
		t.Error("the live session's link must stay")
	}
}

func TestPRLinkSeededFromManifest(t *testing.T) {
	// Lookups disabled: the stored link alone must show the field.
	m := prModel(t, nil)
	m.rows[0].Manifest.PullRequestURL = "https://github.com/acme/widgets/pull/42"
	m2, _ := m.Update(refreshMsg{rows: m.rows})
	out := m2.(Model).renderDetail(70, 24)
	if !strings.Contains(out, "pr:") || !strings.Contains(out, "pull/42") {
		t.Errorf("stored link must seed the cache and render: %q", out)
	}
}

func TestPRLinkPersistedToManifest(t *testing.T) {
	m := prModel(t, nil)
	if err := m.deps.store.Save(&m.rows[0].Manifest); err != nil {
		t.Fatal(err)
	}
	key := m.rows[0].Manifest.ProjectKey()

	// A discovered link returns a persist command that stores it.
	m2, cmd := m.Update(prMsg{
		sessionID: "s1",
		url:       "https://github.com/acme/widgets/pull/42",
		at:        time.Now(),
	})
	if cmd == nil {
		t.Fatal("a discovered link must return a persist command")
	}
	cmd()
	mf, err := m2.(Model).deps.store.Load(key, "s1")
	if err != nil {
		t.Fatal(err)
	}
	if mf.PullRequestURL != "https://github.com/acme/widgets/pull/42" {
		t.Errorf("manifest PullRequestURL = %q, want the discovered link", mf.PullRequestURL)
	}

	// An empty lookup keeps the stored link and persists nothing.
	m3, cmd2 := m2.(Model).Update(prMsg{sessionID: "s1", at: time.Now()})
	if cmd2 != nil {
		t.Error("an empty lookup must not persist")
	}
	out := m3.(Model).renderDetail(70, 24)
	if !strings.Contains(out, "pull/42") {
		t.Errorf("the last known link must stay cached: %q", out)
	}
	mf2, _ := m3.(Model).deps.store.Load(key, "s1")
	if mf2.PullRequestURL != "https://github.com/acme/widgets/pull/42" {
		t.Errorf("stored link must not be cleared, got %q", mf2.PullRequestURL)
	}
}

func TestPRRefreshNeedsWorktree(t *testing.T) {
	m := prModel(t, func(string) string { return "https://github.com/acme/widgets/pull/42" })
	mf := row("s2", "p", "two", "z", "terminal_2", 2) // no worktree path
	m.rows = []Row{{Manifest: mf}}
	m.selectAt(0)
	if _, cmd := m.Update(refreshMsg{rows: m.rows}); cmd != nil {
		t.Fatal("sessions without a worktree must not start a lookup")
	}
}

func TestOpenPRKey(t *testing.T) {
	var opened []string
	m := prModel(t, nil)
	m.deps.openURL = func(u string) error {
		opened = append(opened, u)
		return nil
	}
	m.prLinks["s1"] = prEntry{url: "https://github.com/acme/widgets/pull/42", at: time.Now()}

	_, cmd := m.handleKey("o")
	if cmd == nil {
		t.Fatal("o must return a command")
	}
	msg, ok := cmd().(actionMsg)
	if !ok {
		t.Fatalf("want actionMsg, got %T", msg)
	}
	if msg.err != nil {
		t.Errorf("open must not fail: %v", msg.err)
	}
	if !strings.Contains(msg.note, "pull/42") {
		t.Errorf("note must carry the opened link: %q", msg.note)
	}
	if len(opened) != 1 || opened[0] != "https://github.com/acme/widgets/pull/42" {
		t.Errorf("browser must open the cached link once, got %v", opened)
	}
}

func TestOpenPRKeyWithoutLink(t *testing.T) {
	var opened int
	m := prModel(t, nil)
	m.deps.openURL = func(string) error {
		opened++
		return nil
	}

	// Pressing o without a link opens the notice modal instead.
	m2, _ := m.handleKey("o")
	mm := m2.(Model)
	if mm.mode != modeNotice {
		t.Fatalf("pressing o without a link must open the notice modal, mode = %d", mm.mode)
	}
	if !strings.Contains(mm.noticeText, "one") {
		t.Errorf("notice must name the session: %q", mm.noticeText)
	}
	out := mm.renderNotice(80, 24)
	if !strings.Contains(out, "no pull request") || !strings.Contains(out, "one") {
		t.Errorf("modal must say there is no remote PR: %q", out)
	}
	if opened != 0 {
		t.Errorf("nothing to open, but the browser was called %d times", opened)
	}

	// Any key closes the modal and returns to the list.
	m3, _ := mm.handleModeKey(tea.KeyPressMsg{Code: tea.KeyEscape})
	mmm := m3.(Model)
	if mmm.mode != modeList {
		t.Errorf("any key must close the notice modal, mode = %d", mmm.mode)
	}
}
