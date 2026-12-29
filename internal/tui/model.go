package tui

import (
	"os"
	"time"

	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"

	"swarmr/internal/config"
	"swarmr/internal/gc"
	"swarmr/internal/gitutil"
	"swarmr/internal/manifest"
	"swarmr/internal/prlink"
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
	// projectRoot is the repository new sessions belong to: the
	// directory the dashboard was started in.
	projectRoot string
	// prLookup resolves the remote PR link for a worktree directory.
	// A func field so tests can stub the gh call; nil disables lookups.
	prLookup func(dir string) string
	// openURL opens a URL in the web browser. A func field so tests
	// can stub the exec; nil disables the shortcut.
	openURL func(url string) error
}

// currentProjectRoot returns the repository new sessions belong to.
func (d deps) currentProjectRoot() string {
	if d.projectRoot != "" {
		return d.projectRoot
	}
	wd, err := os.Getwd()
	if err != nil {
		return ""
	}
	repo, err := openRepo(wd)
	if err != nil {
		return ""
	}
	return repo.Dir()
}

func findBySessionID(d deps, id string) (*manifest.Manifest, error) {
	all, err := d.store.List()
	if err != nil {
		return nil, err
	}
	for i := range all {
		if all[i].SessionID == id {
			return &all[i], nil
		}
	}
	return nil, errStr("no manifest for session " + id)
}

func newInput(placeholder string) textinput.Model {
	ti := textinput.New()
	ti.Placeholder = placeholder
	ti.Prompt = "> "
	return ti
}

// Model is the dashboard state.
type Model struct {
	deps deps

	rows     []Row
	selected string // selected session id, stable across refreshes
	selIndex int    // fallback index when the id is gone

	mode        mode
	createInput textinput.Model
	promptInput textinput.Model
	filterInput textinput.Model

	// create-form state: five fields (name, desc, project, mode, base).
	createDescInput textinput.Model
	createField     int
	createProjects  []string
	createProjIndex int
	// createBranches holds the local and the remote branches the form
	// offers. The default branch comes first.
	createBranches  []gitutil.BranchRef
	createBranchIdx int
	// createExisting is the branch mode: false cuts a new branch from
	// the base choice, true attaches to an existing branch.
	createExisting bool

	pickOpen     bool
	pickKind     int
	pickQuery    string
	pickChoices  []string
	pickFiltered []int
	pickCursor   int

	killIndex  int
	killTarget string
	gcItems    []gc.Item
	gcIndex    int

	reviewRows  []Row
	reviewIndex int

	inspectTarget string
	inspectScreen string
	inspectOffset int

	// output preview for the detail panel: the tail of the selected
	// session's pane screen. previewFor is the session id the stored
	// text belongs to; snapshots for other ids are dropped as stale.
	previewFor    string
	previewScreen string
	previewErr    error

	note    string // transient feedback line
	err     error
	filter  string
	widthC  int
	heightC int
	theme   theme

	// noticeText is the message the modeNotice modal shows.
	noticeText string

	// prLinks caches remote PR links keyed by session id. The detail
	// panel shows a session's link while it stays fresh.
	prLinks map[string]prEntry
}

// New builds the dashboard model. projectRoot is the repository new
// sessions are created in (empty: derive from the working directory).
func New(store *manifest.Store, driver zellij.Driver, mgr *session.Manager, cfg config.Config, projectRoot string) Model {
	return Model{
		deps:            deps{store: store, driver: driver, mgr: mgr, cfg: cfg, projectRoot: projectRoot, prLookup: prlink.Lookup, openURL: openBrowser},
		theme:           newTheme(cfg),
		prLinks:         map[string]prEntry{},
		createInput:     newInput("session name, e.g. fix-login"),
		createDescInput: newInput("what is this session for?"),
		promptInput:     newInput("prompt to send to the agent, Enter to send"),
		filterInput:     newInput("filter by slug or project"),
	}
}

// Messages.
type tickMsg time.Time
type refreshMsg struct {
	rows []Row
	err  error
}
type activityMsg struct{} // fsnotify or ticker fired
type errMsg struct{ err error }

// prMsg carries one remote PR link lookup result.
type prMsg struct {
	sessionID string
	url       string
	at        time.Time
}

// prEntry is one cached PR link lookup for a session. pending marks a
// lookup in flight so the refresh loop does not stack gh calls.
type prEntry struct {
	url     string
	at      time.Time
	pending bool
}

// prTTL is how long a cached PR link stays fresh; the dashboard
// re-queries gh at most this often for the selected session.
const prTTL = 30 * time.Second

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

// prunePRLinks drops cached PR links for sessions that no longer exist.
func (m *Model) prunePRLinks() {
	if len(m.prLinks) == 0 {
		return
	}
	alive := make(map[string]bool, len(m.rows))
	for _, r := range m.rows {
		alive[r.Manifest.SessionID] = true
	}
	for id := range m.prLinks {
		if !alive[id] {
			delete(m.prLinks, id)
		}
	}
}

// prRefreshCmd starts a PR-link lookup for the selected session when no
// fresh result is cached and none is in flight. The lookup runs off the
// update loop; a branch without a PR (or a failed call) caches an empty
// link until the TTL expires, so gh is queried at most once per TTL.
func (m *Model) prRefreshCmd() tea.Cmd {
	if m.deps.prLookup == nil {
		return nil
	}
	row, ok := m.selectedRow()
	if !ok || row.Manifest.Worktree.Path == "" {
		return nil
	}
	id := row.Manifest.SessionID
	e := m.prLinks[id]
	if e.pending || time.Since(e.at) < prTTL {
		return nil
	}
	if m.prLinks == nil {
		m.prLinks = map[string]prEntry{}
	}
	m.prLinks[id] = prEntry{url: e.url, at: e.at, pending: true}
	wt := row.Manifest.Worktree.Path
	lookup := m.deps.prLookup
	return func() tea.Msg {
		return prMsg{sessionID: id, url: lookup(wt), at: time.Now()}
	}
}

// prPersistCmd records a discovered PR link on the session manifest.
// The manifest is the durable cache: the link survives dashboard
// restarts and is re-seeded from there on the next refresh. It is
// replaced only by a new PR, never cleared.
func prPersistCmd(d deps, sessionID, url string) tea.Cmd {
	return func() tea.Msg {
		mf, err := findBySessionID(d, sessionID)
		if err != nil {
			return nil // the session is gone; nothing to cache
		}
		if mf.PullRequestURL == url {
			return nil
		}
		mf.PullRequestURL = url
		if err := d.store.Save(mf); err != nil {
			return errMsg{err: err}
		}
		return nil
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

// visible applies the filter and returns display order.
func (m Model) visible() []Row {
	if m.filter == "" {
		return m.rows
	}
	var out []Row
	for _, row := range m.rows {
		if containsFold(row.Manifest.Slug, m.filter) || containsFold(row.Manifest.Project.Name, m.filter) {
			out = append(out, row)
		}
	}
	return out
}

func containsFold(s, sub string) bool {
	return len(sub) == 0 || (len(s) >= len(sub) && indexOfFold(s, sub) >= 0)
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
		batch := []tea.Cmd{refreshCmd(m.deps), waitForActivity(m.deps)}
		if m.mode == modeInspect {
			batch = append(batch, m.inspectCmd())
		} else if cmd := m.previewFetchCmd(); cmd != nil {
			batch = append(batch, cmd)
		}
		return m, tea.Batch(batch...)

	case refreshMsg:
		m.rows = msg.rows
		m.err = msg.err
		if m.selected != "" {
			for i, row := range m.rows {
				if row.Manifest.SessionID == m.selected {
					m.selIndex = i
					break
				}
			}
		}
		// Seed the PR-link cache from the manifests: stored links show
		// immediately, before gh has been queried this run.
		for i := range m.rows {
			id := m.rows[i].Manifest.SessionID
			if _, ok := m.prLinks[id]; ok {
				continue
			}
			if url := m.rows[i].Manifest.PullRequestURL; url != "" {
				if m.prLinks == nil {
					m.prLinks = map[string]prEntry{}
				}
				m.prLinks[id] = prEntry{url: url, at: time.Now()}
			}
		}
		m.prunePRLinks()
		// First rows or a selection the preview has not followed yet:
		// load the output preview for the newly selected session.
		if r, ok := m.selectedRow(); ok && r.Manifest.SessionID != m.previewFor {
			if cmd := m.previewFetchCmd(); cmd != nil {
				return m, cmd
			}
		}
		return m, m.prRefreshCmd()

	case prMsg:
		if m.prLinks == nil {
			m.prLinks = map[string]prEntry{}
		}
		// A merged or closed PR stops resolving on gh; the last known
		// link stays cached so it keeps showing and opening.
		url := msg.url
		if url == "" {
			url = m.prLinks[msg.sessionID].url
		}
		m.prLinks[msg.sessionID] = prEntry{url: url, at: msg.at}
		if msg.url != "" {
			return m, prPersistCmd(m.deps, msg.sessionID, msg.url)
		}
		return m, nil

	case previewMsg:
		// Stale guard: accept only the snapshot the preview currently
		// targets; anything else belongs to an abandoned selection.
		if msg.sessionID != m.previewFor {
			return m, nil
		}
		if msg.err != nil {
			m.previewErr = msg.err
			m.previewScreen = ""
		} else {
			m.previewErr = nil
			m.previewScreen = msg.screen
		}
		return m, nil

	case actionMsg:
		if msg.err != nil {
			m.err = msg.err
			m.note = ""
		} else {
			m.err = nil
			m.note = msg.note
		}
		return m, nil

	case killDoneMsg:
		if msg.err != nil {
			m.err = msg.err
		} else {
			m.note = "session stopped"
		}
		return m, refreshCmd(m.deps)

	case createDoneMsg:
		if msg.err != nil {
			m.err = msg.err
			return m, refreshCmd(m.deps)
		}
		m.note = "created " + msg.mf.Slug
		return m, refreshCmd(m.deps)

	case fetchDoneMsg:
		if msg.err != nil {
			m.note = "fetch failed: " + msg.err.Error()
			return m, nil
		}
		// The branch list is only refreshed for the project the fetch
		// ran for. A result for a project the user has left is dropped.
		if m.mode != modeCreate || msg.root != m.createRoot() {
			return m, nil
		}
		m.loadCreateBranches()
		if m.pickOpen && m.pickKind == fieldBase {
			// The picker shows the branches, so its rows must be
			// rebuilt with the new list.
			m.pickChoices = m.createBranchLabels()
			m.recomputeFiltered()
		}
		m.note = "fetched"
		return m, nil

	case reviewDoneMsg:
		if msg.mf != nil {
			m.selected = msg.mf.SessionID
		}
		if msg.err != nil {
			m.err = msg.err
			m.note = ""
		} else {
			m.err = nil
			m.note = "review started " + msg.mf.Slug
		}
		return m, refreshCmd(m.deps)

	case inspectMsg:
		if msg.err != nil {
			m.err = msg.err
		} else {
			m.err = nil
			m.inspectScreen = msg.screen
		}
		return m, nil

	case errMsg:
		m.err = msg.err
		return m, nil

	case tea.KeyPressMsg:
		return m.handleModeKey(msg)
	}
	return m, nil
}

// handleModeKey routes key presses per mode.
func (m Model) handleModeKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	key := msg.String()
	switch m.mode {
	case modeCreate:
		if m.pickOpen {
			return m.pickerKey(msg, key)
		}
		switch key {
		case "enter":
			return m.submitCreate()
		case "esc":
			return m.cancelToModeList()
		}
		return m.createFormKey(msg, key)

	case modePrompt:
		switch key {
		case "enter":
			return m.submitPrompt()
		case "esc":
			return m.cancelToModeList()
		}
		var cmd tea.Cmd
		m.promptInput, cmd = m.promptInput.Update(msg)
		return m, cmd

	case modeFilter:
		switch key {
		case "enter":
			m.filter = m.filterInput.Value()
			return m.cancelToModeList()
		case "esc":
			m.filter = ""
			return m.cancelToModeList()
		}
		var cmd tea.Cmd
		m.filterInput, cmd = m.filterInput.Update(msg)
		return m, cmd

	case modeKill:
		switch key {
		case "j", "down":
			return m.killMove(1)
		case "k", "up":
			return m.killMove(-1)
		case "enter":
			return m.confirmKill()
		case "esc", "q":
			return m.cancelToModeList()
		}
		return m, nil

	case modeGC:
		switch key {
		case "j", "down":
			return m.gcMove(1)
		case "k", "up":
			return m.gcMove(-1)
		case "enter":
			return m.confirmGC()
		case "esc", "q":
			return m.cancelToModeList()
		}
		return m, nil

	case modeReview:
		return m.reviewKey(key)

	case modeInspect:
		switch key {
		case "j", "down":
			return m.inspectScroll(1)
		case "k", "up":
			return m.inspectScroll(-1)
		case "g":
			return m.inspectScroll(-m.inspectMaxOffset())
		case "G":
			return m.inspectScroll(m.inspectMaxOffset())
		case "esc", "q", "i":
			m.mode = modeList
			return m, nil
		}
		return m, nil

	case modeHelp:
		m.mode = modeList
		return m, nil

	case modeNotice:
		m.mode = modeList
		return m, nil

	default:
		return m.handleKey(key)
	}
}

// View implements tea.Model.
func (m Model) View() tea.View {
	header := m.theme.header.Render(pad("swarmr · agent sessions", maxInt(m.widthC-2, 10)))
	if m.err != nil {
		header += "  " + m.theme.errText.Render(truncate(m.err.Error(), 60))
	} else if m.note != "" {
		header += "  " + m.theme.dim.Render(truncate(m.note, 60))
	}

	bodyHeight := maxInt(m.heightC-4, 4)
	var body string
	extraLine := ""
	switch m.mode {
	case modeKill:
		body = m.renderKill(bodyHeight)
	case modeGC:
		body = m.renderGC(bodyHeight)
	case modeReview:
		body = m.renderReview(bodyHeight)
	case modeHelp:
		body = m.renderHelp(bodyHeight)
	case modeNotice:
		body = m.renderNotice(m.widthC, bodyHeight)
	case modeInspect:
		body = m.renderInspect(bodyHeight)
	case modeCreate:
		if m.pickOpen {
			body = m.renderPicker(bodyHeight)
		} else {
			body = m.renderCreateForm(bodyHeight)
		}
	case modePrompt:
		body = m.renderPromptForm(bodyHeight)
	case modeFilter:
		list := m.renderList(m.listWidth(), maxInt(bodyHeight-1, 2))
		detail := m.renderDetail(m.detailWidth(), maxInt(bodyHeight-1, 2))
		body = joinHorizontalTop(list, detail, m.listWidth(), m.detailWidth())
		extraLine = m.renderFilterBar()
	default:
		list := m.renderList(m.listWidth(), bodyHeight)
		detail := m.renderDetail(m.detailWidth(), bodyHeight)
		body = joinHorizontalTop(list, detail, m.listWidth(), m.detailWidth())
	}

	content := header + "\n" + body
	if extraLine != "" {
		content += "\n" + extraLine
	}
	content += "\n" + m.footer()

	v := tea.View{Content: content, AltScreen: true, WindowTitle: "swarmr"}
	// The text inputs draw their cursor through the new cursor API; it
	// only renders when the View carries it.
	switch {
	case m.mode == modeCreate && m.createField == fieldName:
		v.Cursor = m.createInput.Cursor()
	case m.mode == modeCreate && m.createField == fieldDesc:
		v.Cursor = m.createDescInput.Cursor()
	case m.mode == modePrompt:
		v.Cursor = m.promptInput.Cursor()
	case m.mode == modeFilter:
		v.Cursor = m.filterInput.Cursor()
	}
	return v
}

func (m Model) footer() string {
	switch m.mode {
	case modeCreate:
		if m.pickOpen {
			return m.theme.dim.Render("type to filter · ↑↓ choose · Enter pick · ctrl+r fetch · Esc cancel")
		}
		return m.theme.dim.Render("name/desc text · ↑↓ field · space picks project/branch · ←→ mode · ctrl+r fetch · Enter create · Esc cancel")
	case modePrompt:
		return m.theme.dim.Render("text + Enter send · Esc cancel")
	case modeFilter:
		return m.theme.dim.Render("filter + Enter apply · Esc clear")
	case modeKill:
		return m.theme.dim.Render("j/k choose cleanup · Enter confirm kill · Esc cancel")
	case modeGC:
		return m.theme.dim.Render("j/k select item · Enter remove · Esc cancel")
	case modeReview:
		return m.theme.dim.Render("j/k choose source · Enter start review · Esc cancel")
	case modeHelp:
		return m.theme.dim.Render("any key closes help")
	case modeNotice:
		return m.theme.dim.Render("any key closes")
	case modeInspect:
		return m.theme.dim.Render("j/k scroll · esc back · updates every second")
	default:
		return m.theme.dim.Render("j/k move · enter focus · n new · r review · s prompt · x kill · o open pr · G gc · / filter · ? help · q quit")
	}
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
	// The detail box adds 2 border columns on top of its Width, so the
	// joined body must stay within the terminal: listWidth + box = widthC-1.
	return m.widthC - m.listWidth() - 3
}
