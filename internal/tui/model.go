package tui

import (
	"time"

	tea "charm.land/bubbletea/v2"

	"swarmr/internal/config"
	"swarmr/internal/manifest"
	"swarmr/internal/session"
	"swarmr/internal/zellij"
)

// deps bundles the collaborators the dashboard needs. It is a struct so
// tests can build a Model without any real zellij.
type deps struct {
	store  *manifest.Store
	driver zellij.Driver
	mgr    *session.Manager
	cfg    config.Config
}

// Model is the dashboard state.
type Model struct {
	deps deps

	rows        []Row
	selected    string // selected session id, stable across refreshes
	selIndex    int    // fallback index when the id is gone
	widthC, heightC int
	err         error
	filter      string // chunk 6: substring filter on slug/project
	theme       theme
}

// New builds the dashboard model.
func New(store *manifest.Store, driver zellij.Driver, mgr *session.Manager, cfg config.Config) Model {
	return Model{
		deps:  deps{store: store, driver: driver, mgr: mgr, cfg: cfg},
		theme: newTheme(cfg),
	}
}

// Messages.
type tickMsg time.Time
type refreshMsg struct {
	rows []Row
	err  error
}
type activityMsg struct{} // fsnotify or tick fired
type errMsg struct{ err error }

// Init starts the refresh loop.
func (m Model) Init() tea.Cmd {
	return tea.Batch(refreshCmd(m.deps), waitForActivity(m.deps))
}

// refreshCmd runs one reconcile pass off the update loop.
func refreshCmd(d deps) tea.Cmd {
	return func() tea.Msg {
		rows, err := Reconcile(d.store, d.driver)
		return refreshMsg{rows: rows, err: err}
	}
}

// waitForActivity coalesces fsnotify events and a 1s ticker into
// activityMsg. The ticker guarantees liveness checks even when no hook
// writes anything (dead panes, closed sessions).
func waitForActivity(d deps) tea.Cmd {
	ch := activityChan(d)
	return func() tea.Msg {
		<-ch
		return activityMsg{}
	}
}

// selectedRow returns the row under the cursor.
func (m Model) selectedRow() (Row, bool) {
	vis := m.visible()
	if len(vis) == 0 {
		return Row{}, false
	}
	idx := m.selectedIndex()
	if idx >= len(vis) {
		idx = len(vis) - 1
	}
	return vis[idx], true
}

// selectedIndex resolves the stable selected id to a row index.
func (m Model) selectedIndex() int {
	vis := m.visible()
	for i, row := range vis {
		if row.Manifest.SessionID == m.selected {
			return i
		}
	}
	if m.selIndex >= len(vis) {
		return maxInt(len(vis)-1, 0)
	}
	return m.selIndex
}

// visible applies the filter (chunk 6) and returns display order.
func (m Model) visible() []Row {
	if m.filter == "" {
		return m.rows
	}
	f := ""
	for _, r := range m.filter {
		f += string(r)
	}
	var out []Row
	for _, row := range m.rows {
		if containsFold(row.Manifest.Slug, f) || containsFold(row.Manifest.Project.Name, f) {
			out = append(out, row)
		}
	}
	return out
}

func containsFold(s, sub string) bool {
	return len(sub) == 0 || len(s) >= len(sub) && indexOfFold(s, sub) >= 0
}

func indexOfFold(s, sub string) int {
	ls, lsub := len(s), len(sub)
	if lsub == 0 {
		return 0
	}
	for i := 0; i+lsub <= ls; i++ {
		match := true
		for j := 0; j < lsub; j++ {
			a, b := s[i+j], sub[j]
			if 'A' <= a && a <= 'Z' {
				a += 32
			}
			if 'A' <= b && b <= 'Z' {
				b += 32
			}
			if a != b {
				match = false
				break
			}
		}
		if match {
			return i
		}
	}
	return -1
}

// selectAt moves the cursor to the row at index.
func (m *Model) selectAt(i int) {
	vis := m.visible()
	if len(vis) == 0 {
		m.selected = ""
		m.selIndex = 0
		return
	}
	if i < 0 {
		i = 0
	}
	if i >= len(vis) {
		i = len(vis) - 1
	}
	m.selIndex = i
	m.selected = vis[i].Manifest.SessionID
}

// Update implements tea.Model.
func (m Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.widthC, m.heightC = msg.Width, msg.Height
		return m, nil

	case tickMsg, activityMsg:
		return m, tea.Batch(refreshCmd(m.deps), waitForActivity(m.deps))

	case refreshMsg:
		m.rows = msg.rows
		m.err = msg.err
		// Keep the cursor on the same session across refreshes.
		if m.selected != "" {
			for i, row := range m.rows {
				if row.Manifest.SessionID == m.selected {
					m.selIndex = i
					break
				}
			}
		}
		return m, nil

	case errMsg:
		m.err = msg.err
		return m, nil

	case tea.KeyPressMsg:
		return m.handleKey(msg.String())
	}
	return m, nil
}

// View implements tea.Model.
func (m Model) View() tea.View {
	header := m.theme.header.Render(pad("swarmr · agent sessions", maxInt(m.widthC-2, 10)))
	if m.err != nil {
		header += "  " + m.theme.errText.Render(truncate(m.err.Error(), 60))
	}

	listWidth := m.listWidth()
	detailWidth := m.detailWidth()
	bodyHeight := maxInt(m.heightC-4, 4)
	list := m.renderList(listWidth, bodyHeight)
	detail := m.renderDetail(detailWidth, bodyHeight)
	body := lipglossJoinVerticalTop(list, detail, listWidth, detailWidth)

	footer := m.footer()
	content := header + "\n" + body + "\n" + footer
	return tea.View{Content: content, AltScreen: true, WindowTitle: "swarmr"}
}

func lipglossJoinVerticalTop(left, right string, lw, rw int) string {
	return joinHorizontalTop(left, right, lw, rw)
}

func (m Model) listWidth() int {
	if m.widthC < 60 {
		return maxInt(m.widthC, 10)
	}
	return m.widthC * 2 / 5
}

func (m Model) detailWidth() int {
	if m.widthC < 60 {
		return 0
	}
	return m.widthC - m.listWidth() - 1
}

func (m Model) footer() string {
	return m.theme.dim.Render("j/k move · enter focus · q quit")
}
