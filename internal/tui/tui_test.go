package tui

import (
	"fmt"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"swarmr/internal/config"
	"swarmr/internal/manifest"
	"swarmr/internal/session"
	"swarmr/internal/zellij"
)

// initGitRepo runs git in a temp dir, returning the repo path.
func initGitRepo(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	gitRun := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
		cmd.Env = append(os.Environ(),
			"GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@t",
			"GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@t",
		)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
	}
	gitRun("init", "-b", "main")
	os.WriteFile(dir+"/a.txt", []byte("hello\n"), 0o644)
	gitRun("add", ".")
	gitRun("commit", "-m", "init")
	return dir
}

// fakeDriver serves canned pane lists per session and records calls.
type fakeDriver struct {
	panels      map[string][]zellij.Pane
	panes       map[string][]zellij.Pane
	errFor      map[string]error
	focused     []string // GoToTab calls: "session/tabid"
	newTabCalls []zellij.NewTabOpts
	nextTabID   int
	writes      []string // WriteCharsChecked: "paneID:text"
	keysSent    []string
	closedPanes []string // ClosePane: paneID
	closedTabs  []int
	dumps       []string
	dumpText    string
}

func (f *fakeDriver) ListSessions() ([]zellij.Session, error) { return nil, nil }
func (f *fakeDriver) ListTabs(string) ([]zellij.Tab, error)   { return nil, nil }
func (f *fakeDriver) NewFloatingPane(string, []string) (string, error) {
	return "", nil
}
func (f *fakeDriver) WriteChars(string, string, string) error { return nil }
func (f *fakeDriver) WriteCharsChecked(sessionName, paneID, expectCwd, text string) error {
	panes, err := f.ListPanes(sessionName)
	if err != nil {
		return err
	}
	num, err := zellij.ParsePaneID(paneID)
	if err != nil {
		return err
	}
	for _, p := range panes {
		if p.ID == num && !p.IsPlugin {
			if !zellij.CwdBelongs(p.PaneCwd, expectCwd) {
				return zellij.ErrWrongPane
			}
			f.writes = append(f.writes, paneID+":"+text)
			return nil
		}
	}
	return zellij.ErrPaneGone
}
func (f *fakeDriver) SendKeys(_, _ string, keys ...string) error {
	f.keysSent = append(f.keysSent, keys...)
	return nil
}
func (f *fakeDriver) ClosePane(_, paneID string) error {
	f.closedPanes = append(f.closedPanes, paneID)
	return nil
}
func (f *fakeDriver) CloseTabByID(_ string, tabID int) error {
	f.closedTabs = append(f.closedTabs, tabID)
	return nil
}
func (f *fakeDriver) DumpScreen(sessionName, paneID string, full bool) (string, error) {
	f.dumps = append(f.dumps, sessionName+"/"+paneID)
	return f.dumpText, nil
}
func (f *fakeDriver) GoToTab(s string, tabID int) error {
	f.focused = append(f.focused, s+"/"+itoa(tabID))
	return nil
}
func (f *fakeDriver) ListPanes(session string) ([]zellij.Pane, error) {
	if err := f.errFor[session]; err != nil {
		return nil, err
	}
	if f.panes != nil {
		return f.panes[session], nil
	}
	return f.panels[session], nil
}
func (f *fakeDriver) NewTab(o zellij.NewTabOpts) (int, error) {
	f.newTabCalls = append(f.newTabCalls, o)
	f.nextTabID++
	return f.nextTabID, nil
}

// initRepoDir creates a temp git repo with one commit on main.
func initRepoDir(t *testing.T) string {
	t.Helper()
	return initGitRepo(t)
}

func itoa(i int) string {
	if i == 0 {
		return "0"
	}
	var b []byte
	for i > 0 {
		b = append([]byte{byte('0' + i%10)}, b...)
		i /= 10
	}
	return string(b)
}

func row(id, project, slug, zSession, paneID string, tabID int) manifest.Manifest {
	return manifest.Manifest{
		SessionID: id,
		Slug:      slug,
		Project:   manifest.Project{Name: project, Root: "/p/" + project},
		Agent:     manifest.Agent{Kind: "kimchi"},
		Zellij:    manifest.Zellij{Session: zSession, TabID: tabID, PaneID: paneID},
	}
}

func pane(id int, zSession string, tabID int, exited bool) zellij.Pane {
	return zellij.Pane{ID: id, TabID: tabID, Exited: exited}
}

func TestReconcile(t *testing.T) {
	store := manifest.NewStoreAt(t.TempDir())
	m1 := row("s1", "alpha", "one", "zeta", "terminal_7", 3)
	m2 := row("s2", "alpha", "two", "zeta", "terminal_8", 4)
	m3 := row("s3", "beta", "three", "gone", "terminal_9", 5)
	for _, mf := range []*manifest.Manifest{&m1, &m2, &m3} {
		if err := store.Save(mf); err != nil {
			t.Fatal(err)
		}
	}
	// Give m3 a non-dead state so liveness reconciliation must fire.
	m3.Status.State = manifest.StateRunning
	m3.Status.Since = time.Now()
	if err := store.Save(&m3); err != nil {
		t.Fatal(err)
	}

	driver := &fakeDriver{
		panes: map[string][]zellij.Pane{
			"zeta": {pane(7, "zeta", 3, false), pane(8, "zeta", 4, false)},
		},
		errFor: map[string]error{"gone": errStr("session not found")},
	}

	rows, err := Reconcile(store, driver)
	if err != nil {
		t.Fatalf("Reconcile: %v", err)
	}
	if len(rows) != 3 {
		t.Fatalf("got %d rows, want 3", len(rows))
	}
	// Sorted by project then slug: alpha/one, alpha/two, beta/three.
	if rows[0].Manifest.Slug != "one" || rows[2].Manifest.Slug != "three" {
		t.Errorf("sort wrong: %s, %s, %s", rows[0].Manifest.Slug, rows[1].Manifest.Slug, rows[2].Manifest.Slug)
	}
	if !rows[0].Live || !rows[1].Live {
		t.Error("live panes must report Live")
	}
	if rows[2].Live {
		t.Error("missing pane must not be Live")
	}

	// The missing pane marked its session dead and persisted it.
	saved, err := store.Load(m3.ProjectKey(), "s3")
	if err != nil {
		t.Fatal(err)
	}
	if saved.Status.State != manifest.StateDead {
		t.Errorf("s3 state = %s, want dead", saved.Status.State)
	}
	if saved.Status.Reason != "pane gone" {
		t.Errorf("reason = %q", saved.Status.Reason)
	}
}

func TestReconcileExitedPane(t *testing.T) {
	store := manifest.NewStoreAt(t.TempDir())
	mf := row("s1", "p", "one", "z", "terminal_2", 1)
	if err := store.Save(&mf); err != nil {
		t.Fatal(err)
	}
	driver := &fakeDriver{panes: map[string][]zellij.Pane{
		"z": {pane(2, "z", 1, true)},
	}}
	rows, _ := Reconcile(store, driver)
	if rows[0].Live {
		t.Error("exited pane must not be Live")
	}
}

func TestGrouping(t *testing.T) {
	store := manifest.NewStoreAt(t.TempDir())
	a := row("s1", "alpha", "one", "z", "terminal_1", 1)
	b := row("s2", "alpha", "two", "z", "terminal_2", 2)
	c := row("s3", "beta", "three", "z", "terminal_3", 3)
	drv := &fakeDriver{panes: map[string][]zellij.Pane{"z": {
		pane(1, "z", 1, false), pane(2, "z", 2, false), pane(3, "z", 3, false),
	}}}
	for _, mf := range []*manifest.Manifest{&c, &a, &b} {
		store.Save(mf)
	}
	rows, _ := Reconcile(store, drv)
	cfg := config.Default()
	m := New(store, drv, session.New(store, drv, cfg), cfg, "")
	m.rows = rows
	out := m.renderList(80, 24)

	if got := strings.Count(out, "alpha"); got < 1 {
		t.Errorf("project header alpha missing: %q", out)
	}
	if got := strings.Count(out, "beta"); got < 1 {
		t.Errorf("project header beta missing")
	}
	// Order: alpha group before beta group.
	if strings.Index(out, "one") > strings.Index(out, "three") {
		t.Errorf("alpha rows must render before beta rows: %q", out)
	}
}

func TestNavKeys(t *testing.T) {
	store := manifest.NewStoreAt(t.TempDir())
	drv := &fakeDriver{panes: map[string][]zellij.Pane{"z": {
		pane(1, "z", 1, false), pane(2, "z", 2, false), pane(3, "z", 3, false),
	}}}
	r1, r2, r3 := row("s1", "p", "one", "z", "terminal_1", 1), row("s2", "p", "two", "z", "terminal_2", 2), row("s3", "p", "three", "z", "terminal_3", 3)
	for _, mf := range []*manifest.Manifest{&r1, &r2, &r3} {
		store.Save(mf)
	}
	rows, _ := Reconcile(store, drv)
	cfg := config.Default()
	m := New(store, drv, session.New(store, drv, cfg), cfg, "")
	m.rows = rows
	m.selectAt(0)

	if row, ok := m.selectedRow(); !ok || row.Manifest.SessionID != "s1" {
		t.Fatalf("initial selection wrong: %s", m.selected)
	}

	rowOf := func(m Model) string {
		r, ok := m.selectedRow()
		if !ok {
			return ""
		}
		return r.Manifest.SessionID
	}

	// Rows sort by slug: one (s1), three (s3), two (s2).
	m2, _ := m.handleKey("j")
	mm := m2.(Model)
	if rowOf(mm) != "s3" {
		t.Errorf("j must move down: %s", mm.selected)
	}
	m3m, _ := mm.handleKey("j")
	mm = m3m.(Model)
	if rowOf(mm) != "s2" {
		t.Errorf("second j must reach s2: %s", mm.selected)
	}
	m4m, _ := mm.handleKey("j")
	mm = m4m.(Model)
	if rowOf(mm) != "s2" {
		t.Error("j must clamp at the last row")
	}
	m5m, _ := mm.handleKey("k")
	mm = m5m.(Model)
	if rowOf(mm) != "s3" {
		t.Errorf("k must move up: %s", mm.selected)
	}
	m6m, _ := mm.handleKey("end")
	mm = m6m.(Model)
	if rowOf(mm) != "s2" {
		t.Errorf("end must jump to last: %s", mm.selected)
	}
	m7m, _ := mm.handleKey("g")
	mm = m7m.(Model)
	if rowOf(mm) != "s1" {
		t.Errorf("g must jump to first: %s", mm.selected)
	}

	// enter issues a focus command; q issues quit.
	_, cmd := mm.handleKey("enter")
	if cmd == nil {
		t.Error("enter must return a focus command")
	}
	_, cmd = mm.handleKey("q")
	if cmd == nil {
		t.Error("q must return a quit command")
	}
}

func TestFocusCmdCrossSession(t *testing.T) {
	store := manifest.NewStoreAt(t.TempDir())
	drv := &fakeDriver{}
	row := Row{Manifest: row("s1", "p", "one", "remote-session", "terminal_4", 9)}
	cmd := focusCmd(deps{store: store, driver: drv}, row)
	if msg := cmd(); msg != nil {
		if em, ok := msg.(errMsg); ok {
			t.Fatalf("focus failed: %v", em.err)
		}
	}
	if len(drv.focused) != 1 || drv.focused[0] != "remote-session/9" {
		t.Errorf("focus must target the session's tab: %+v", drv.focused)
	}
}

func TestVisibleFilter(t *testing.T) {
	m := Model{rows: []Row{
		{Manifest: row("s1", "alpha", "fix-login", "z", "terminal_1", 1)},
		{Manifest: row("s2", "beta", "api-2", "z", "terminal_2", 2)},
	}}
	m.filter = "FIX"
	if len(m.visible()) != 1 || m.visible()[0].Manifest.Slug != "fix-login" {
		t.Errorf("filter failed: %+v", m.visible())
	}
	m.filter = ""
	if len(m.visible()) != 2 {
		t.Errorf("empty filter must show all")
	}
}

func TestDetailPreviewShowsTail(t *testing.T) {
	store := manifest.NewStoreAt(t.TempDir())
	drv := &fakeDriver{}
	cfg := config.Default()
	m := New(store, drv, session.New(store, drv, cfg), cfg, "")
	mf := row("s1", "p", "one", "z", "terminal_1", 1)
	m.rows = []Row{{Manifest: mf, Live: true}}
	m.selected = "s1"
	m.previewFor = "s1"
	var lines []string
	for i := 1; i <= 20; i++ {
		lines = append(lines, fmt.Sprintf("line-%02d", i))
	}
	m.previewScreen = strings.Join(lines, "\n")
	m.widthC, m.heightC = 100, 30

	out := m.renderDetail(60, 30)
	if !strings.Contains(out, "output") {
		t.Error("detail panel must label the output section")
	}
	if !strings.Contains(out, "line-20") {
		t.Error("preview must show the newest dump line")
	}
	if strings.Contains(out, "line-01") {
		t.Error("preview must clip to the tail, oldest lines must not render")
	}
}

func TestListWindowFollowsSelection(t *testing.T) {
	var rows []Row
	for i := 0; i < 30; i++ {
		slug := fmt.Sprintf("sess-%02d", i)
		rows = append(rows, Row{Manifest: row(fmt.Sprintf("s%d", i), "p", slug, "z", "terminal_1", 1)})
	}
	th := newTheme(config.Default())

	// The cursor at the bottom must stay inside the window: the early
	// rows scroll out instead of the selection disappearing below the
	// fold, which the old clip-based list allowed.
	m := Model{theme: th, rows: rows}
	m.selectAt(29)
	out := m.renderList(60, 6)
	if !strings.Contains(out, "sess-29") {
		t.Errorf("bottom selection must stay visible: %q", out)
	}
	if strings.Contains(out, "sess-00") {
		t.Errorf("early rows must scroll out of the window: %q", out)
	}
	if got := len(strings.Split(strings.TrimRight(out, "\n"), "\n")); got > 6 {
		t.Errorf("window must not exceed its height: %d lines", got)
	}

	// The cursor at the top sees the first rows.
	m.selectAt(0)
	out = m.renderList(60, 6)
	if !strings.Contains(out, "sess-00") || strings.Contains(out, "sess-29") {
		t.Errorf("top selection must show the first rows: %q", out)
	}
}

func TestLiveFilter(t *testing.T) {
	m := Model{theme: newTheme(config.Default()), mode: modeFilter, rows: []Row{
		{Manifest: row("s1", "alpha", "fix-login", "z", "terminal_1", 1)},
		{Manifest: row("s2", "beta", "api-2", "z", "terminal_2", 2)},
	}}
	m.filterInput = newInput("")
	m.filterInput.Focus()

	updated, _ := m.handleModeKey(tea.KeyPressMsg{Code: 'f', Text: "f"})
	mm := updated.(Model)
	if mm.filter != "f" {
		t.Fatalf("filter must follow the input live, got %q", mm.filter)
	}
	if len(mm.visible()) != 1 || mm.visible()[0].Manifest.Slug != "fix-login" {
		t.Errorf("live filter must narrow the list: %+v", mm.visible())
	}

	// Enter keeps the filter, esc clears it.
	kept, _ := mm.handleModeKey(tea.KeyPressMsg{Code: tea.KeyEnter})
	mk := kept.(Model)
	if mk.mode != modeList || mk.filter != "f" {
		t.Errorf("enter must close the filter and keep it: mode=%v filter=%q", mk.mode, mk.filter)
	}
	mk.mode = modeFilter
	cleared, _ := mk.handleModeKey(tea.KeyPressMsg{Code: tea.KeyEscape})
	mc := cleared.(Model)
	if mc.filter != "" || len(mc.visible()) != 2 {
		t.Errorf("esc must clear the filter: filter=%q visible=%d", mc.filter, len(mc.visible()))
	}
}

func TestToastLifecycle(t *testing.T) {
	m := Model{theme: newTheme(config.Default()), widthC: 80}

	m.note = "created fix-login"
	m.noteAt = time.Now()
	if got := m.toastLine(); !strings.Contains(got, "created fix-login") {
		t.Errorf("fresh note must toast: %q", got)
	}
	m.noteAt = time.Now().Add(-2 * noteTTL)
	if got := m.toastLine(); got != "" {
		t.Errorf("stale note must be gone: %q", got)
	}

	// Errors outrank notes on the same line.
	m.err = errStr("boom")
	m.errAt = time.Now()
	m.noteAt = time.Now()
	if got := m.toastLine(); !strings.Contains(got, "boom") {
		t.Errorf("errors must outrank notes: %q", got)
	}
	if got := m.footer(); !strings.Contains(got, "boom") {
		t.Errorf("the toast must replace the footer chips: %q", got)
	}

	// Once the toast expires, the keybinding chips return.
	m.errAt = time.Now().Add(-2 * errTTL)
	m.noteAt = time.Now().Add(-2 * noteTTL)
	if got := ansi.Strip(m.footer()); !strings.Contains(got, "n new") {
		t.Errorf("footer must return to chips: %q", got)
	}
}

func TestDetailPreviewPlaceholders(t *testing.T) {
	store := manifest.NewStoreAt(t.TempDir())
	drv := &fakeDriver{dumpText: "should not appear"}
	cfg := config.Default()
	m := New(store, drv, session.New(store, drv, cfg), cfg, "")
	m.widthC, m.heightC = 100, 30

	live := row("s1", "p", "one", "z", "terminal_1", 1)
	m.rows = []Row{{Manifest: live, Live: true}}
	m.selected = "s1"
	m.previewFor = "s1"

	// Dump error renders inside the panel, not as a global error.
	m.previewErr = errStr("pane not found in session")
	if out := m.renderDetail(60, 30); !strings.Contains(out, "output unavailable: pane not found in session") {
		t.Error("dump error must render in the preview area")
	}

	// Dead pane shows the closed placeholder.
	dead := row("s2", "p", "two", "z", "terminal_2", 2)
	m.previewErr = nil
	m.previewScreen = "should not appear"
	m.rows = []Row{{Manifest: dead, Live: false}}
	m.selected = "s2"
	m.previewFor = "s2"
	if out := m.renderDetail(60, 30); !strings.Contains(out, "pane closed") || strings.Contains(out, "should not appear") {
		t.Error("dead pane must show a placeholder and no dump text")
	}

	// Manifest without a pane id shows the not-launched placeholder.
	noPane := row("s3", "p", "three", "z", "", 3)
	m.rows = []Row{{Manifest: noPane, Live: true}}
	m.selected = "s3"
	m.previewFor = "s3"
	if out := m.renderDetail(60, 30); !strings.Contains(out, "no pane yet") {
		t.Error("session without a pane id must show a placeholder")
	}
}
