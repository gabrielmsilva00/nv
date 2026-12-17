package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
)

const (
	doubleClickWindow     = 400 * time.Millisecond
	maxInitialPreviewDirs = 25
	wheelScrollLines      = 3

	// Dracula-inspired ANSI background sequences for full-width row highlight.
	headerBgSeq   = "\x1b[48;2;40;42;54m" // #282A36
	selectedBgSeq = "\x1b[48;2;68;71;90m" // #44475A
	hoverBgSeq    = "\x1b[48;2;49;51;66m" // #313342
	subBarBgSeq   = "\x1b[48;2;33;34;44m" // #21222C
)

func init() {
	// Dracula palette uses explicit colors; skip termenv OSC 11 background query
	// so late terminal responses never leak into filter or command input.
	lipgloss.SetHasDarkBackground(true)
}

type dirExpandState int

const (
	expandCollapsed dirExpandState = iota
	expandPreview
	expandFull
)

// RowKind distinguishes tree row types for rendering and mouse/key handling.
type RowKind int

const (
	RowParent RowKind = iota
	RowEntry
	RowMore
	RowEmpty
)

// TreeRow is a flattened display line inside the interactive viewport.
type TreeRow struct {
	Kind        RowKind
	Path        string
	ParentDir   string
	Name        string
	Display     string
	Prefix      string
	Chevron     string
	IsDir       bool
	Depth       int
	ChevronEndX int
	MoreCount   int
}

type headerHitKind int

const (
	hitUp headerHitKind = iota
	hitCrumb
	hitPreview
	hitDotfiles
	hitSort
	hitReverse
	hitSettings
	hitBack
	hitFwd
	hitFilter
	hitFilterClear
	hitRun
	hitHelp
	hitQuit
	hitCancel
	hitFooterOpen
	hitFooterCopy
	hitFooterExpand
	hitFooterGoDir
	hitSearchDepth
	hitCmdRun
	hitCmdTab
	hitCmdCancel
)

type dragRegion int

const (
	dragNone dragRegion = iota
	dragList
	dragModal
)

type headerHit struct {
	Kind   headerHitKind
	Path   string
	Label  string
	StartX int
	EndX   int
}

type childrenLoadedMsg struct {
	gen     int
	results map[string][]Entry
	errs    map[string]error
}

type clearToastMsg struct {
	id int
}

type searchIndexLoadedMsg struct {
	gen       int
	dir       string
	depth     int
	dotfiles  bool
	skipHeavy bool
	entries   []SearchEntry
	truncated bool
}

// Model implements the interactive Bubble Tea file navigator.
type Model struct {
	cwd             string
	startDir        string
	opts            ListOptions
	full            bool
	depth           int
	dirPreview      bool
	printOnExit     bool
	authPref        string
	searchFirst     bool
	searchDepth     int
	searchSkipHeavy bool
	savePrefs       func(Prefs) error

	entries     []Entry
	children    map[string][]Entry
	childErr    map[string]error
	expandState map[string]dirExpandState
	rows        []TreeRow

	searchGen            int
	searchIndexing       bool
	searchIndexDir       string
	searchIndexDepth     int
	searchIndexDotfiles  bool
	searchIndexSkipHeavy bool
	searchIndex          []SearchEntry
	searchTruncated      bool
	searchTotalMatches   int

	cursor       int
	offset       int
	hoverRow     int
	hoverCrumb   int
	hoverToolbar int
	hoverFooter  int

	dragKind   dragRegion
	dragStartX int
	dragStartY int
	dragLastY  int
	dragMoved  bool
	dragRowIdx int
	dragPressX int

	width  int
	height int

	headerParts []headerPiece
	headerHits  []headerHit

	lastClickTime time.Time
	lastClickPath string
	lastClickKind RowKind

	backStack []string
	fwdStack  []string

	filterActive bool
	filter       string

	toastText  string
	toastIsErr bool
	toastID    int

	loadGen int

	metaCachePath string
	metaCacheText string

	committed bool
	cancelled bool

	jobs         []*job // newest first
	jobSeq       int
	jobOffset    int
	jobTicking   bool
	spinnerIdx   int
	hoverJobLine int
	cmdActive    bool
	cmdInput     string
	cmdCursor    int
	cmdHistory   []string
	cmdHistIdx   int
	cmdDraft     string

	modal         modalKind
	modalScroll   int
	settingsIdx   int
	hoverModalRow int
	hoverModalBtn int
	logJobID      int
	logLines      []string
	logScroll     int

	listDirFn     func(string, ListOptions) ([]Entry, error)
	walkSearchFn  func(context.Context, string, int, bool, bool) ([]SearchEntry, bool)
	openFn        func(string) error
	copyFn        func(string) error
	nowFn         func() time.Time
	privEnvFn     func() privEnv
	sudoAskpassFn func(context.Context) error
}

type headerPiece struct {
	text   string
	hitIdx int // -1 if non-interactive
	kind   headerHitKind
	active bool
}

var (
	styleGutterSelected = lipgloss.NewStyle().Foreground(lipgloss.Color("#8BE9FD")).Bold(true)
	styleParentRow      = lipgloss.NewStyle().Foreground(lipgloss.Color("#BD93F9")).Bold(true)
	styleMoreRow        = lipgloss.NewStyle().Foreground(lipgloss.Color("#6272A4")).Italic(true)
	styleEmptyRow       = lipgloss.NewStyle().Foreground(lipgloss.Color("#6272A4")).Italic(true)
	styleChevron        = lipgloss.NewStyle().Foreground(lipgloss.Color("#6272A4"))

	styleHeaderBar    = lipgloss.NewStyle().Foreground(lipgloss.Color("#F8F8F2"))
	styleCrumb        = lipgloss.NewStyle().Foreground(lipgloss.Color("#8BE9FD"))
	styleCrumbCurrent = lipgloss.NewStyle().Foreground(lipgloss.Color("#F8F8F2")).Bold(true)
	styleCrumbHover   = lipgloss.NewStyle().Foreground(lipgloss.Color("#50FA7B")).Underline(true)
	styleCrumbSep     = lipgloss.NewStyle().Foreground(lipgloss.Color("#6272A4"))
	stylePill         = lipgloss.NewStyle().Foreground(lipgloss.Color("#BFBFBF"))
	stylePillActive   = lipgloss.NewStyle().Foreground(lipgloss.Color("#50FA7B")).Bold(true)
	stylePillHover    = lipgloss.NewStyle().Foreground(lipgloss.Color("#8BE9FD")).Underline(true)
	styleFilterBar    = lipgloss.NewStyle().Foreground(lipgloss.Color("#F1FA8C")).Bold(true)
	styleFooterPath   = lipgloss.NewStyle().Foreground(lipgloss.Color("#F8F8F2"))
	styleFooterMeta   = lipgloss.NewStyle().Foreground(lipgloss.Color("#6272A4"))
	styleToastSuccess = lipgloss.NewStyle().Foreground(lipgloss.Color("#50FA7B")).Bold(true)
	styleToastError   = lipgloss.NewStyle().Foreground(lipgloss.Color("#FF5555")).Bold(true)
	styleHintBar      = lipgloss.NewStyle().Foreground(lipgloss.Color("#A9AEC9"))
	styleHintKey      = lipgloss.NewStyle().Foreground(lipgloss.Color("#8BE9FD")).Bold(true)
)

// NewModel initializes an interactive nv TUI rooted at startDir using default preferences.
func NewModel(startDir string, opts ListOptions, full bool, depth int) Model {
	return NewModelWithPrefs(startDir, opts, full, depth, true, DefaultPrefs(), nil)
}

// NewModelWithPrefs initializes an interactive nv TUI with persisted preferences and save hook.
func NewModelWithPrefs(startDir string, opts ListOptions, full bool, depth int, dirPreview bool, prefs Prefs, saveFn func(Prefs) error) Model {
	if depth <= 0 {
		depth = 2
	}
	absStart := filepath.Clean(startDir)
	if abs, err := filepath.Abs(absStart); err == nil {
		absStart = abs
	}
	authPref := prefs.Auth
	if authPref == "" {
		authPref = "auto"
	}
	histCopy := append([]string(nil), prefs.CmdHistory...)

	m := Model{
		cwd:             absStart,
		startDir:        absStart,
		opts:            opts,
		full:            full,
		depth:           depth,
		dirPreview:      dirPreview,
		printOnExit:     prefs.PrintOnExit,
		authPref:        authPref,
		searchFirst:     prefs.SearchFirst,
		searchDepth:     prefs.SearchDepth,
		searchSkipHeavy: prefs.SearchSkipHeavy,
		savePrefs:       saveFn,
		children:        make(map[string][]Entry),
		childErr:        make(map[string]error),
		expandState:     make(map[string]dirExpandState),
		hoverRow:        -1,
		hoverCrumb:      -1,
		hoverToolbar:    -1,
		hoverFooter:     -1,
		hoverJobLine:    -1,
		hoverModalRow:   -1,
		hoverModalBtn:   -1,
		dragRowIdx:      -1,
		cmdHistIdx:      -1,
		cmdHistory:      histCopy,
		width:           80,
		height:          24,
		listDirFn:       ListDir,
		walkSearchFn:    WalkSearchIndex,
		openFn:          OpenWithSystem,
		copyFn:          CopyToClipboard,
		nowFn:           time.Now,
		privEnvFn:       detectPrivEnv,
		sudoAskpassFn:   runSudoAskpassValidate,
	}

	_ = m.loadInitialDir()
	return m
}

func (m *Model) persistPrefs() {
	if m.savePrefs == nil {
		return
	}
	_ = m.savePrefs(Prefs{
		Dotfiles:        m.opts.Dotfiles,
		SortBy:          m.opts.SortBy,
		Reverse:         m.opts.Reverse,
		DirPreview:      m.dirPreview,
		Full:            m.full,
		Depth:           m.depth,
		PrintOnExit:     m.printOnExit,
		Auth:            m.authPref,
		SearchFirst:     m.searchFirst,
		SearchDepth:     m.searchDepth,
		SearchSkipHeavy: m.searchSkipHeavy,
		CmdHistory:      m.cmdHistory,
	})
}

func (m Model) hasValidSearchIndex() bool {
	return m.searchIndexDir == m.cwd &&
		m.searchIndexDepth == m.searchDepth &&
		m.searchIndexDotfiles == m.opts.Dotfiles &&
		m.searchIndexSkipHeavy == m.searchSkipHeavy
}

func (m *Model) invalidateSearchIndex() {
	m.searchGen++
	m.searchIndexing = false
	m.searchIndexDir = ""
	m.searchIndex = nil
	m.searchTruncated = false
}

func (m *Model) ensureRecursiveSearchCmd() tea.Cmd {
	if m.searchDepth <= 0 || strings.TrimSpace(m.filter) == "" {
		return nil
	}
	if m.hasValidSearchIndex() || m.searchIndexing {
		return nil
	}
	m.searchGen++
	m.searchIndexing = true
	gen := m.searchGen
	dir := m.cwd
	depth := m.searchDepth
	dotfiles := m.opts.Dotfiles
	skipHeavy := m.searchSkipHeavy
	walkFn := m.walkSearchFn
	if walkFn == nil {
		walkFn = WalkSearchIndex
	}
	return func() tea.Msg {
		entries, truncated := walkFn(nil, dir, depth, dotfiles, skipHeavy)
		return searchIndexLoadedMsg{
			gen:       gen,
			dir:       dir,
			depth:     depth,
			dotfiles:  dotfiles,
			skipHeavy: skipHeavy,
			entries:   entries,
			truncated: truncated,
		}
	}
}

func (m *Model) cycleSearchDepth(dir int) tea.Cmd {
	steps := []int{0, 2, 4, 6, 8, 10}
	curIdx := 0
	for i, v := range steps {
		if v == m.searchDepth {
			curIdx = i
			break
		}
		if v < m.searchDepth {
			curIdx = i
		}
	}
	next := (curIdx + dir + len(steps)) % len(steps)
	m.searchDepth = steps[next]
	m.persistPrefs()
	m.invalidateSearchIndex()
	m.rebuildRows()
	m.ensureCursorVisible()
	lbl := "local only"
	if m.searchDepth > 0 {
		lbl = fmt.Sprintf("depth %d", m.searchDepth)
	}
	return tea.Batch(m.ensureRecursiveSearchCmd(), m.showToast("Recursive search: "+lbl, false))
}

func (m *Model) toggleSearchFirst() tea.Cmd {
	m.searchFirst = !m.searchFirst
	if !m.searchFirst {
		m.filterActive = false
	}
	m.persistPrefs()
	m.ensureCursorVisible()
	mode := "Shortcut / Nav"
	if m.searchFirst {
		mode = "Search-First"
	}
	return m.showToast("Input mode: "+mode, false)
}

func (m *Model) jumpToSelectedParent() tea.Cmd {
	if m.cursor < 0 || m.cursor >= len(m.rows) {
		return nil
	}
	row := m.rows[m.cursor]
	if row.Kind != RowEntry || row.ParentDir == "" || row.ParentDir == m.cwd {
		return nil
	}
	return m.navigateTo(row.ParentDir, true, row.Path)
}

func (m *Model) toggleDirPreview() tea.Cmd {
	m.dirPreview = !m.dirPreview
	m.persistPrefs()
	selectedPath := m.selectedRowPath()
	selectedKind := m.selectedRowKind()
	m.initExpandStates()
	m.rebuildRows()
	if selectedPath != "" {
		m.restoreCursorByTarget(selectedPath, selectedKind)
	}
	m.ensureCursorVisible()
	m.rebuildHeaderLayout()
	label := "Directory previews: OFF"
	if m.dirPreview {
		label = "Directory previews: ON"
	}
	return tea.Batch(m.loadPendingChildrenCmd(), m.showToast(label, false))
}

func (m *Model) loadInitialDir() error {
	entries, err := m.listDirFn(m.cwd, m.opts)
	if err != nil {
		m.entries = nil
		m.toastText = "Error: " + err.Error()
		m.toastIsErr = true
	} else {
		m.entries = entries
	}
	m.initExpandStates()
	m.rebuildRows()
	m.selectFirstEntry()
	m.ensureCursorVisible()
	m.rebuildHeaderLayout()
	m.refreshMetaCache()
	return err
}

func (m *Model) initExpandStates() {
	m.expandState = make(map[string]dirExpandState)
	if !m.dirPreview && !m.full {
		for _, e := range m.entries {
			if e.IsDir {
				m.expandState[e.Path] = expandCollapsed
			}
		}
		return
	}
	dirCount := 0
	for _, e := range m.entries {
		if !e.IsDir {
			continue
		}
		if dirCount < maxInitialPreviewDirs {
			if m.full {
				m.expandState[e.Path] = expandFull
			} else {
				m.expandState[e.Path] = expandPreview
			}
			dirCount++
		} else {
			m.expandState[e.Path] = expandCollapsed
		}
	}
}

// Init kicks off initial background loading of child directory previews.
func (m Model) Init() tea.Cmd {
	return m.loadPendingChildrenCmd()
}

func (m *Model) loadPendingChildrenCmd() tea.Cmd {
	var dirs []string
	for _, e := range m.entries {
		if !e.IsDir {
			continue
		}
		st := m.expandState[e.Path]
		if st == expandPreview || st == expandFull {
			if _, ok := m.children[e.Path]; !ok {
				if _, hasErr := m.childErr[e.Path]; !hasErr {
					dirs = append(dirs, e.Path)
				}
			}
		}
	}
	if len(dirs) == 0 {
		return nil
	}

	gen := m.loadGen
	opts := m.opts
	listFn := m.listDirFn

	return func() tea.Msg {
		results := make(map[string][]Entry, len(dirs))
		errs := make(map[string]error)
		var mu sync.Mutex
		var wg sync.WaitGroup
		sem := make(chan struct{}, 8)

		for _, d := range dirs {
			wg.Add(1)
			go func(dirPath string) {
				defer wg.Done()
				sem <- struct{}{}
				sub, err := listFn(dirPath, opts)
				<-sem
				mu.Lock()
				if err != nil {
					errs[dirPath] = err
				} else {
					results[dirPath] = sub
				}
				mu.Unlock()
			}(d)
		}
		wg.Wait()
		return childrenLoadedMsg{
			gen:     gen,
			results: results,
			errs:    errs,
		}
	}
}

func (m *Model) loadSingleChildCmd(dirPath string) tea.Cmd {
	gen := m.loadGen
	opts := m.opts
	listFn := m.listDirFn
	return func() tea.Msg {
		sub, err := listFn(dirPath, opts)
		results := make(map[string][]Entry)
		errs := make(map[string]error)
		if err != nil {
			errs[dirPath] = err
		} else {
			results[dirPath] = sub
		}
		return childrenLoadedMsg{
			gen:     gen,
			results: results,
			errs:    errs,
		}
	}
}

// Update handles terminal resize, async child loading, mouse, and key events.
func (m Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		prevTier := m.treeConnectorTier()
		m.width = msg.Width
		m.height = msg.Height
		if m.width < 10 {
			m.width = 10
		}
		if m.height < 4 {
			m.height = 4
		}
		if m.treeConnectorTier() != prevTier {
			m.rebuildRows()
		}
		m.scrollJobs(0)
		m.ensureCursorVisible()
		m.rebuildHeaderLayout()
		return m, nil

	case childrenLoadedMsg:
		if msg.gen != m.loadGen {
			return m, nil
		}
		selectedPath := m.selectedRowPath()
		selectedKind := m.selectedRowKind()
		for k, v := range msg.results {
			m.children[k] = v
		}
		for k, e := range msg.errs {
			m.childErr[k] = e
		}
		m.rebuildRows()
		if selectedPath != "" {
			m.restoreCursorByTarget(selectedPath, selectedKind)
		}
		m.ensureCursorVisible()
		m.metaCachePath = ""
		m.refreshMetaCache()
		return m, nil

	case searchIndexLoadedMsg:
		if msg.gen != m.searchGen || msg.dir != m.cwd {
			return m, nil
		}
		m.searchIndexing = false
		m.searchIndexDir = msg.dir
		m.searchIndexDepth = msg.depth
		m.searchIndexDotfiles = msg.dotfiles
		m.searchIndexSkipHeavy = msg.skipHeavy
		m.searchIndex = msg.entries
		m.searchTruncated = msg.truncated
		if strings.TrimSpace(m.filter) != "" {
			prevPath := m.selectedRowPath()
			m.rebuildRows()
			if prevPath != "" {
				m.restoreCursorByTarget(prevPath, RowEntry)
			} else {
				m.selectFirstEntry()
			}
			m.ensureCursorVisible()
			m.metaCachePath = ""
			m.refreshMetaCache()
		}
		return m, nil

	case jobTickMsg:
		cmd := m.handleJobTick()
		return m, cmd

	case jobDoneMsg:
		cmd := m.handleJobDone(msg)
		m.ensureCursorVisible()
		return m, cmd

	case jobViewedMsg:
		var toast tea.Cmd
		if msg.err != nil {
			toast = m.showToast("less failed: "+msg.err.Error(), true)
		}
		return m, tea.Batch(tea.EnableMouseAllMotion, toast)

	case sudoAuthDoneMsg:
		var cmds []tea.Cmd
		if msg.fromTTY {
			cmds = append(cmds, tea.EnableMouseAllMotion)
		}
		if msg.err != nil {
			cmds = append(cmds, m.showToast("Sudo authentication failed or cancelled", true))
			return m, tea.Sequence(cmds...)
		}
		cmds = append(cmds, m.startJobNow(msg.displayCmd, msg.execCmd, msg.dir))
		return m, tea.Sequence(cmds...)

	case clearToastMsg:
		if msg.id == m.toastID {
			m.toastText = ""
			m.toastIsErr = false
		}
		return m, nil

	case tea.MouseMsg:
		cmd := m.handleMouse(msg)
		m.ensureCursorVisible()
		m.refreshMetaCache()
		return m, cmd

	case tea.KeyMsg:
		cmd := m.handleKey(msg)
		m.ensureCursorVisible()
		m.refreshMetaCache()
		return m, cmd
	}

	return m, nil
}

// selectFirstEntry selects the first real row, skipping the ".." parent row.
func (m *Model) selectFirstEntry() {
	m.cursor = 0
	if len(m.rows) > 1 && m.rows[0].Kind == RowParent {
		m.cursor = 1
	}
}

func (m *Model) selectedRowPath() string {
	if m.cursor >= 0 && m.cursor < len(m.rows) {
		return m.rows[m.cursor].Path
	}
	return ""
}

func (m *Model) selectedRowKind() RowKind {
	if m.cursor >= 0 && m.cursor < len(m.rows) {
		return m.rows[m.cursor].Kind
	}
	return RowEmpty
}

func (m *Model) restoreCursorByTarget(path string, kind RowKind) {
	for i, r := range m.rows {
		if r.Path == path && r.Kind == kind {
			m.cursor = i
			return
		}
	}
	for i, r := range m.rows {
		if r.Path == path {
			m.cursor = i
			return
		}
	}
	if m.cursor >= len(m.rows) {
		m.cursor = maxInt(0, len(m.rows)-1)
	}
}

func (m Model) showToolbar() bool {
	return m.width < 76 && m.height >= 9
}

func (m Model) showSearchBar() bool {
	return m.searchFirst || m.filterActive || m.filter != ""
}

func (m Model) toolbarY() int {
	if !m.showToolbar() {
		return -1
	}
	return 1
}

func (m Model) filterBarY() int {
	if !m.showSearchBar() {
		return -1
	}
	if m.showToolbar() {
		return 2
	}
	return 1
}

func (m *Model) headerLines() int {
	n := 1
	if m.showToolbar() {
		n++
	}
	if m.showSearchBar() {
		n++
	}
	return n
}

func (m Model) treeConnectorTier() int {
	switch {
	case m.width > 0 && m.width < 38:
		return 2 // ultra-compact 2-col connectors ("├ ", "└ ", "│ ")
	case m.width > 0 && m.width < 52:
		return 1 // compact 3-col connectors ("├─ ", "└─ ", "│  ")
	default:
		return 0 // standard 4-col connectors ("├── ", "└── ", "│   ")
	}
}

func (m Model) treeConnectors() (branch, last, subPipe, subSpace string) {
	switch m.treeConnectorTier() {
	case 2:
		return "├ ", "└ ", "│ ", "  "
	case 1:
		return "├─ ", "└─ ", "│  ", "   "
	default:
		return "├── ", "└── ", "│   ", "    "
	}
}

// isTerminalColorReport detects leaked OSC 10/11/12 color replies.
func isTerminalColorReport(s string) bool {
	return strings.Contains(s, ";rgb:") || strings.Contains(s, ";rgba:")
}

// tailWindow returns the rightmost runes of s fitting within maxCols, prefixed
// with "…" when truncated, so live input cursors remain visible on narrow screens.
func tailWindow(s string, maxCols int) string {
	if maxCols <= 0 {
		return ""
	}
	if ansi.StringWidth(s) <= maxCols {
		return s
	}
	if maxCols == 1 {
		return "…"
	}
	runes := []rune(s)
	budget := maxCols - 1
	w := 0
	start := len(runes)
	for start > 0 {
		rw := ansi.StringWidth(string(runes[start-1]))
		if w+rw > budget {
			break
		}
		w += rw
		start--
	}
	return "…" + string(runes[start:])
}

// leftTruncatePath truncates a filesystem path from the left ("…/dir/file")
// so narrow mobile footers always keep the basename visible.
func leftTruncatePath(p string, maxCols int) string {
	if maxCols <= 0 || ansi.StringWidth(p) <= maxCols {
		return p
	}
	return tailWindow(p, maxCols)
}

// hintItem renders one legend entry: highlighted key followed by its label.
func hintItem(key, label string) string {
	return styleHintKey.Render(key) + " " + styleHintBar.Render(label)
}

func (m *Model) footerLines() int {
	if m.height < 10 {
		return 1
	}
	return 2
}

func (m Model) footerActionY() int {
	if m.height < 10 {
		return -1
	}
	return m.height - 1
}

func (m *Model) listHeight() int {
	h := m.height - m.headerLines() - m.footerLines() - m.jobPanelLines()
	if h < 1 {
		return 1
	}
	return h
}

func (m *Model) maxOffset() int {
	maxOff := len(m.rows) - m.listHeight()
	if maxOff < 0 {
		return 0
	}
	return maxOff
}

func (m *Model) ensureCursorVisible() {
	if len(m.rows) == 0 {
		m.cursor = 0
		m.offset = 0
		return
	}
	if m.cursor < 0 {
		m.cursor = 0
	}
	if m.cursor >= len(m.rows) {
		m.cursor = len(m.rows) - 1
	}
	lh := m.listHeight()
	if m.cursor < m.offset {
		m.offset = m.cursor
	}
	if m.cursor >= m.offset+lh {
		m.offset = m.cursor - lh + 1
	}
	maxOff := m.maxOffset()
	if m.offset > maxOff {
		m.offset = maxOff
	}
	if m.offset < 0 {
		m.offset = 0
	}
}

func (m *Model) clampCursorIntoViewport() {
	if len(m.rows) == 0 {
		m.cursor = 0
		return
	}
	lh := m.listHeight()
	if m.cursor < m.offset {
		m.cursor = m.offset
	}
	if m.cursor >= m.offset+lh {
		m.cursor = m.offset + lh - 1
	}
	if m.cursor >= len(m.rows) {
		m.cursor = len(m.rows) - 1
	}
	if m.cursor < 0 {
		m.cursor = 0
	}
}

func (m *Model) showToast(text string, isErr bool) tea.Cmd {
	m.toastID++
	m.toastText = text
	m.toastIsErr = isErr
	id := m.toastID
	return tea.Tick(3*time.Second, func(time.Time) tea.Msg {
		return clearToastMsg{id: id}
	})
}

func (m *Model) copyPath(path string) tea.Cmd {
	if path == "" {
		return nil
	}
	if err := m.copyFn(path); err != nil {
		return m.showToast("Copy failed: "+err.Error(), true)
	}
	return m.showToast("Copied: "+path, false)
}

func (m *Model) openPath(path string) tea.Cmd {
	if path == "" {
		return nil
	}
	if err := m.openFn(path); err != nil {
		return m.showToast("Open failed: "+err.Error(), true)
	}
	return m.showToast("Opened: "+filepath.Base(path), false)
}

func (m *Model) navigateTo(dir string, recordHistory bool, selectChild string) tea.Cmd {
	cleanDir := filepath.Clean(dir)
	entries, err := m.listDirFn(cleanDir, m.opts)
	if err != nil {
		return m.showToast("Cannot open "+cleanDir+": "+err.Error(), true)
	}

	if recordHistory && cleanDir != m.cwd {
		m.backStack = append(m.backStack, m.cwd)
		m.fwdStack = nil
	}

	m.cwd = cleanDir
	m.entries = entries
	m.children = make(map[string][]Entry)
	m.childErr = make(map[string]error)
	m.filterActive = false
	m.filter = ""
	m.invalidateSearchIndex()
	m.hoverRow = -1
	m.hoverCrumb = -1
	m.lastClickPath = ""
	m.metaCachePath = ""
	m.metaCacheText = ""
	m.offset = 0
	m.loadGen++

	m.initExpandStates()
	m.rebuildRows()

	if selectChild != "" {
		m.restoreCursorByTarget(selectChild, RowEntry)
	} else {
		m.selectFirstEntry()
	}
	m.ensureCursorVisible()
	m.rebuildHeaderLayout()
	m.refreshMetaCache()
	return m.loadPendingChildrenCmd()
}

func (m *Model) reloadCwdPreserveSelection() tea.Cmd {
	prevPath := m.selectedRowPath()
	prevKind := m.selectedRowKind()

	entries, err := m.listDirFn(m.cwd, m.opts)
	if err != nil {
		return m.showToast("Reload failed: "+err.Error(), true)
	}

	m.entries = entries
	m.children = make(map[string][]Entry)
	m.childErr = make(map[string]error)
	m.invalidateSearchIndex()
	m.metaCachePath = ""
	m.metaCacheText = ""
	m.loadGen++

	m.initExpandStates()
	m.rebuildRows()
	if prevPath != "" {
		m.restoreCursorByTarget(prevPath, prevKind)
	}
	m.ensureCursorVisible()
	m.rebuildHeaderLayout()
	m.refreshMetaCache()
	return tea.Batch(m.loadPendingChildrenCmd(), m.ensureRecursiveSearchCmd())
}

func (m *Model) goHistoryBack() tea.Cmd {
	if len(m.backStack) == 0 {
		return m.showToast("No previous directory in history", false)
	}
	target := m.backStack[len(m.backStack)-1]
	m.backStack = m.backStack[:len(m.backStack)-1]
	m.fwdStack = append(m.fwdStack, m.cwd)
	return m.navigateTo(target, false, "")
}

func (m *Model) goHistoryForward() tea.Cmd {
	if len(m.fwdStack) == 0 {
		return m.showToast("No forward directory in history", false)
	}
	target := m.fwdStack[len(m.fwdStack)-1]
	m.fwdStack = m.fwdStack[:len(m.fwdStack)-1]
	m.backStack = append(m.backStack, m.cwd)
	return m.navigateTo(target, false, "")
}

func (m *Model) toggleExpand(dirPath string) tea.Cmd {
	st := m.expandState[dirPath]
	if st == expandCollapsed {
		if m.full {
			m.expandState[dirPath] = expandFull
		} else {
			m.expandState[dirPath] = expandPreview
		}
		m.rebuildRows()
		if _, ok := m.children[dirPath]; !ok {
			if _, hasErr := m.childErr[dirPath]; !hasErr {
				return m.loadSingleChildCmd(dirPath)
			}
		}
		return nil
	}

	m.expandState[dirPath] = expandCollapsed
	m.rebuildRows()
	return nil
}

func (m *Model) activateRow(rowIdx int) tea.Cmd {
	if rowIdx < 0 || rowIdx >= len(m.rows) {
		return nil
	}
	row := m.rows[rowIdx]
	switch row.Kind {
	case RowParent:
		return m.navigateTo(row.Path, true, m.cwd)
	case RowMore:
		m.expandState[row.ParentDir] = expandFull
		m.rebuildRows()
		return nil
	case RowEntry:
		if row.IsDir {
			return m.navigateTo(row.Path, true, "")
		}
		return m.openPath(row.Path)
	}
	return nil
}

func (m *Model) rebuildRows() {
	var rows []TreeRow

	if m.cwd != "/" {
		parent := filepath.Dir(m.cwd)
		rows = append(rows, TreeRow{
			Kind:        RowParent,
			Path:        parent,
			ParentDir:   parent,
			Name:        "..",
			Display:     styleParentRow.Render(".."),
			Chevron:     "  ",
			IsDir:       true,
			Depth:       0,
			ChevronEndX: 4,
		})
	}

	q := strings.ToLower(strings.TrimSpace(m.filter))
	if q != "" {
		rows = append(rows, m.buildFilteredRows(q)...)
		m.rows = rows
		return
	}

	if len(m.entries) == 0 {
		rows = append(rows, TreeRow{
			Kind:    RowEmpty,
			Display: styleEmptyRow.Render("(empty directory)"),
			Chevron: "  ",
		})
		m.rows = rows
		return
	}

	sLim := AdaptiveSubLimit(len(m.entries))
	branchConn, lastConn, subPipe, subSpace := m.treeConnectors()
	for i, e := range m.entries {
		isLast := i == len(m.entries)-1
		conn := branchConn
		subPrefix := subPipe
		if isLast {
			conn = lastConn
			subPrefix = subSpace
		}

		chevron := "  "
		if e.IsDir {
			st := m.expandState[e.Path]
			if st == expandPreview || st == expandFull {
				chevron = "▾ "
			} else {
				chevron = "▸ "
			}
		}

		rows = append(rows, TreeRow{
			Kind:        RowEntry,
			Path:        e.Path,
			ParentDir:   m.cwd,
			Name:        e.Name,
			Display:     e.Display,
			Prefix:      conn,
			Chevron:     chevron,
			IsDir:       e.IsDir,
			Depth:       0,
			ChevronEndX: maxInt(6, 2+ansi.StringWidth(conn)+ansi.StringWidth(chevron)),
		})

		if !e.IsDir {
			continue
		}

		st := m.expandState[e.Path]
		if st != expandPreview && st != expandFull {
			continue
		}

		if err := m.childErr[e.Path]; err != nil {
			rows = append(rows, TreeRow{
				Kind:      RowEmpty,
				ParentDir: e.Path,
				Prefix:    subPrefix + lastConn,
				Display:   styleEmptyRow.Render("(unreadable)"),
				Depth:     1,
			})
			continue
		}

		sub, ok := m.children[e.Path]
		if !ok || len(sub) == 0 {
			continue
		}

		dispCnt := len(sub)
		if st == expandPreview && dispCnt > sLim {
			dispCnt = sLim
		}
		moreCount := len(sub) - dispCnt

		for j := 0; j < dispCnt; j++ {
			subConn := branchConn
			if j == dispCnt-1 && moreCount == 0 {
				subConn = lastConn
			}
			rows = append(rows, TreeRow{
				Kind:      RowEntry,
				Path:      sub[j].Path,
				ParentDir: e.Path,
				Name:      sub[j].Name,
				Display:   sub[j].Display,
				Prefix:    subPrefix + subConn,
				IsDir:     sub[j].IsDir,
				Depth:     1,
			})
		}

		if moreCount > 0 {
			rows = append(rows, TreeRow{
				Kind:      RowMore,
				Path:      e.Path + "#more",
				ParentDir: e.Path,
				Prefix:    subPrefix + lastConn,
				Display:   styleMoreRow.Render(fmt.Sprintf("... (%d more)", moreCount)),
				Depth:     1,
				MoreCount: moreCount,
			})
		}
	}

	m.rows = rows
}

func (m *Model) buildFilteredRows(q string) []TreeRow {
	if m.searchDepth > 0 && m.hasValidSearchIndex() {
		matches, total := RankSearchEntries(m.searchIndex, q, maxSearchResultRows)
		m.searchTotalMatches = total
		if len(matches) == 0 {
			return []TreeRow{{
				Kind:    RowEmpty,
				Display: styleEmptyRow.Render(fmt.Sprintf("(no recursive matches for %q)", m.filter)),
				Chevron: "  ",
			}}
		}
		narrow := m.width > 0 && m.width < 56
		rows := make([]TreeRow, 0, len(matches))
		for _, mt := range matches {
			e := mt.Entry
			namePart := styleFooterPath.Render(e.Name)
			if e.IsDir {
				namePart = styleCrumb.Render(e.Name + "/")
			}
			relDir := filepath.ToSlash(filepath.Dir(e.RelPath))
			disp := namePart
			if relDir != "." && relDir != "" {
				if narrow {
					// On narrow mobile screens, lead with filename so it is never truncated off.
					disp = namePart + " " + styleFooterMeta.Render(relDir)
				} else {
					disp = styleFooterMeta.Render(relDir+"/") + namePart
				}
			}
			rows = append(rows, TreeRow{
				Kind:      RowEntry,
				Path:      e.Path,
				ParentDir: e.ParentDir,
				Name:      e.Name,
				Display:   disp,
				Prefix:    "",
				Chevron:   "  ",
				IsDir:     e.IsDir,
				Depth:     e.Depth,
			})
		}
		return rows
	}

	type matchedGroup struct {
		entry    Entry
		children []Entry
	}

	var matched []matchedGroup
	localCount := 0
	for _, e := range m.entries {
		topMatch := strings.Contains(strings.ToLower(e.Name), q)
		var subMatches []Entry
		if e.IsDir {
			for _, sub := range m.children[e.Path] {
				if strings.Contains(strings.ToLower(sub.Name), q) {
					subMatches = append(subMatches, sub)
				}
			}
		}
		if topMatch || len(subMatches) > 0 {
			if topMatch {
				localCount++
			}
			localCount += len(subMatches)
			matched = append(matched, matchedGroup{
				entry:    e,
				children: subMatches,
			})
		}
	}
	m.searchTotalMatches = localCount

	if len(matched) == 0 {
		msg := fmt.Sprintf("(no matches for %q)", m.filter)
		if m.searchIndexing {
			msg = fmt.Sprintf("(%s searching recursively for %q…)", spinnerFrames[m.spinnerIdx], m.filter)
		}
		return []TreeRow{{
			Kind:    RowEmpty,
			Display: styleEmptyRow.Render(msg),
			Chevron: "  ",
		}}
	}

	var rows []TreeRow
	branchConn, lastConn, subPipe, subSpace := m.treeConnectors()
	for i, grp := range matched {
		isLast := i == len(matched)-1
		conn := branchConn
		subPrefix := subPipe
		if isLast {
			conn = lastConn
			subPrefix = subSpace
		}

		chevron := "  "
		if grp.entry.IsDir {
			if len(grp.children) > 0 || m.expandState[grp.entry.Path] != expandCollapsed {
				chevron = "▾ "
			} else {
				chevron = "▸ "
			}
		}

		rows = append(rows, TreeRow{
			Kind:        RowEntry,
			Path:        grp.entry.Path,
			ParentDir:   m.cwd,
			Name:        grp.entry.Name,
			Display:     grp.entry.Display,
			Prefix:      conn,
			Chevron:     chevron,
			IsDir:       grp.entry.IsDir,
			Depth:       0,
			ChevronEndX: maxInt(6, 2+ansi.StringWidth(conn)+ansi.StringWidth(chevron)),
		})

		for j, sub := range grp.children {
			subConn := branchConn
			if j == len(grp.children)-1 {
				subConn = lastConn
			}
			rows = append(rows, TreeRow{
				Kind:      RowEntry,
				Path:      sub.Path,
				ParentDir: grp.entry.Path,
				Name:      sub.Name,
				Display:   sub.Display,
				Prefix:    subPrefix + subConn,
				IsDir:     sub.IsDir,
				Depth:     1,
			})
		}
	}
	return rows
}

type crumbSegment struct {
	label string
	path  string
}

func buildBreadcrumbSegments(dir string) []crumbSegment {
	clean := filepath.Clean(dir)
	home, err := os.UserHomeDir()
	var segs []crumbSegment

	if err == nil && home != "" && (clean == home || strings.HasPrefix(clean, home+"/")) {
		segs = append(segs, crumbSegment{label: "~", path: home})
		rel := strings.TrimPrefix(clean, home)
		rel = strings.TrimPrefix(rel, "/")
		if rel != "" {
			cur := home
			for _, part := range strings.Split(rel, "/") {
				cur = filepath.Join(cur, part)
				segs = append(segs, crumbSegment{label: part, path: cur})
			}
		}
		return segs
	}

	segs = append(segs, crumbSegment{label: "/", path: "/"})
	trimmed := strings.TrimPrefix(clean, "/")
	if trimmed != "" {
		cur := "/"
		for _, part := range strings.Split(trimmed, "/") {
			cur = filepath.Join(cur, part)
			segs = append(segs, crumbSegment{label: part, path: cur})
		}
	}
	return segs
}

func (m *Model) rebuildHeaderLayout() {
	m.headerParts = nil
	m.headerHits = nil

	width := m.width
	if width <= 0 {
		width = 80
	}

	// Right-side controls adapt to viewport width:
	// Wide (>=76): all pills fit on Row 0 (single-row desktop header).
	// Narrow (<76): toggles move to Row 1 Touch Toolbar; Row 0 keeps [⚙] [✓] so
	// breadcrumbs stay spacious and Settings + Quit are always 1 tap away.
	type rightItem struct {
		kind   headerHitKind
		label  string
		active bool
	}

	var rightPieces []rightItem
	if !m.showToolbar() {
		sortLabel := "[sort:name]"
		switch m.opts.SortBy {
		case "size":
			sortLabel = "[sort:size]"
		case "extension":
			sortLabel = "[sort:ext]"
		}
		if m.opts.Reverse {
			sortLabel += "↓"
		}
		rightPieces = []rightItem{
			{kind: hitPreview, label: "[prev]", active: m.dirPreview},
			{kind: hitDotfiles, label: "[.*]", active: m.opts.Dotfiles},
			{kind: hitSort, label: sortLabel, active: m.opts.SortBy != "" || m.opts.Reverse},
			{kind: hitSettings, label: "[⚙]", active: m.modal == modalSettings},
		}
		if width >= 92 {
			rightPieces = append(rightPieces,
				rightItem{kind: hitHelp, label: "[?]", active: m.modal == modalHelp},
				rightItem{kind: hitQuit, label: "[✓]", active: false},
			)
		}
	} else {
		if width >= 30 {
			rightPieces = append(rightPieces, rightItem{kind: hitSettings, label: "[⚙]", active: m.modal == modalSettings})
		}
		if width >= 22 {
			rightPieces = append(rightPieces, rightItem{kind: hitQuit, label: "[✓]", active: false})
		}
	}

	calcRightW := func(items []rightItem) int {
		w := 0
		for i, rp := range items {
			if i > 0 {
				w++
			}
			w += ansi.StringWidth(rp.label)
		}
		return w
	}

	rightWidth := calcRightW(rightPieces)
	for len(rightPieces) > 0 && width < rightWidth+10 {
		rightPieces = rightPieces[1:]
		rightWidth = calcRightW(rightPieces)
	}
	showRight := len(rightPieces) > 0 && width >= rightWidth+8

	availLeft := width
	if showRight {
		availLeft = width - rightWidth - 1
	}

	var leftParts []headerPiece
	var leftPaths []string
	leftWidth := 0

	addLeftBtn := func(label string, kind headerHitKind, path string, active bool) {
		lw := ansi.StringWidth(label)
		if leftWidth+lw+2 <= availLeft {
			leftParts = append(leftParts,
				headerPiece{text: label, kind: kind, active: active, hitIdx: 1},
				headerPiece{text: " ", hitIdx: -1},
			)
			leftPaths = append(leftPaths, path)
			leftWidth += lw + 1
		}
	}

	if len(m.backStack) > 0 {
		addLeftBtn("[‹]", hitBack, "", true)
	}
	if len(m.fwdStack) > 0 && width >= 44 {
		addLeftBtn("[›]", hitFwd, "", true)
	}
	if m.cwd != "/" {
		addLeftBtn("[↑]", hitUp, filepath.Dir(m.cwd), false)
	}

	segs := buildBreadcrumbSegments(m.cwd)
	sep := " › "
	if width < 48 {
		sep = "›"
	}
	sepW := ansi.StringWidth(sep)

	visible := fitBreadcrumbSegments(segs, availLeft-leftWidth, sepW)
	for i, seg := range visible {
		if i > 0 {
			leftParts = append(leftParts, headerPiece{text: sep, hitIdx: -1})
			leftWidth += sepW
		}
		if seg.path == "" {
			leftParts = append(leftParts, headerPiece{text: seg.label, hitIdx: -1})
			leftWidth += ansi.StringWidth(seg.label)
			continue
		}
		isCurrent := i == len(visible)-1
		leftParts = append(leftParts, headerPiece{
			text:   seg.label,
			kind:   hitCrumb,
			active: isCurrent,
			hitIdx: 1,
		})
		leftPaths = append(leftPaths, seg.path)
		leftWidth += ansi.StringWidth(seg.label)
	}

	x := 0
	var pieces []headerPiece
	var hits []headerHit
	pathIdx := 0

	for _, p := range leftParts {
		pw := ansi.StringWidth(p.text)
		if p.hitIdx >= 0 {
			hIdx := len(hits)
			path := ""
			if pathIdx < len(leftPaths) {
				path = leftPaths[pathIdx]
				pathIdx++
			}
			hits = append(hits, headerHit{
				Kind:   p.kind,
				Path:   path,
				Label:  p.text,
				StartX: x,
				EndX:   min(width, x+pw),
			})
			p.hitIdx = hIdx
		}
		pieces = append(pieces, p)
		x += pw
	}

	if showRight {
		gap := width - x - rightWidth
		if gap < 1 {
			gap = 1
		}
		pieces = append(pieces, headerPiece{text: strings.Repeat(" ", gap), hitIdx: -1})
		x += gap

		for idx, rp := range rightPieces {
			if idx > 0 {
				pieces = append(pieces, headerPiece{text: " ", hitIdx: -1})
				x++
			}
			pw := ansi.StringWidth(rp.label)
			hIdx := len(hits)
			hits = append(hits, headerHit{
				Kind:   rp.kind,
				Label:  rp.label,
				StartX: x,
				EndX:   min(width, x+pw),
			})
			pieces = append(pieces, headerPiece{
				text:   rp.label,
				kind:   rp.kind,
				active: rp.active,
				hitIdx: hIdx,
			})
			x += pw
		}
	} else if x < width {
		pieces = append(pieces, headerPiece{text: strings.Repeat(" ", width-x), hitIdx: -1})
	}

	m.headerParts = pieces
	m.headerHits = hits
}

// computeToolbar builds the compact mobile/narrow Row 1 Touch Toolbar and its exact X hits.
func (m Model) computeToolbar() (string, []headerHit) {
	ultra := m.width < 46
	sortShort := "name"
	switch m.opts.SortBy {
	case "size":
		sortShort = "size"
	case "extension":
		sortShort = "ext"
	}
	if ultra {
		switch m.opts.SortBy {
		case "size":
			sortShort = "sz"
		case "extension":
			sortShort = "ex"
		default:
			sortShort = "nm"
		}
	}

	type tbItem struct {
		label  string
		kind   headerHitKind
		active bool
	}

	filterLbl := "[/ Filter]"
	runLbl := "[$ Run]"
	prevLbl := "[prev]"
	sortLbl := "[sort:" + sortShort + "]"
	if ultra {
		filterLbl = "[/]"
		runLbl = "[$]"
		prevLbl = "[p]"
		sortLbl = "[s:" + sortShort + "]"
	} else if m.width < 60 {
		filterLbl = "[/]"
		runLbl = "[$]"
	}
	revLbl := "[⇅]"
	if m.opts.Reverse {
		revLbl = "[↓]"
	}

	items := []tbItem{
		{label: filterLbl, kind: hitFilter, active: m.filterActive || m.filter != ""},
		{label: runLbl, kind: hitRun, active: m.cmdActive},
		{label: prevLbl, kind: hitPreview, active: m.dirPreview},
		{label: "[.*]", kind: hitDotfiles, active: m.opts.Dotfiles},
		{label: sortLbl, kind: hitSort, active: m.opts.SortBy != ""},
		{label: revLbl, kind: hitReverse, active: m.opts.Reverse},
		{label: "[?]", kind: hitHelp, active: m.modal == modalHelp},
	}

	var b strings.Builder
	var hits []headerHit
	x := 0
	if m.width >= 34 {
		b.WriteByte(' ')
		x = 1
	}
	for _, it := range items {
		pw := ansi.StringWidth(it.label)
		sep := 0
		if len(hits) > 0 {
			sep = 1
		}
		if x+sep+pw > m.width {
			break
		}
		if sep > 0 {
			b.WriteByte(' ')
			x++
		}
		idx := len(hits)
		hits = append(hits, headerHit{Kind: it.kind, Label: it.label, StartX: x, EndX: x + pw})
		switch {
		case idx == m.hoverToolbar:
			b.WriteString(stylePillHover.Render(it.label))
		case it.active:
			b.WriteString(stylePillActive.Render(it.label))
		default:
			b.WriteString(stylePill.Render(it.label))
		}
		x += pw
	}
	return renderHighlightedLine(b.String(), m.width, subBarBgSeq), hits
}

// computeFilterBar builds the always-ready Search-First / Filter bar with
// clickable recursive depth pill ([d:4]) and [×] Clear pill.
func (m Model) computeFilterBar() (string, []headerHit) {
	typingActive := m.searchFirst || m.filterActive
	cursorStr := ""
	if typingActive {
		cursorStr = "█"
	}

	depthLbl := "[d:0]"
	if m.searchDepth > 0 {
		depthLbl = fmt.Sprintf("[d:%d]", m.searchDepth)
	}
	if m.searchIndexing {
		depthLbl = "[" + spinnerFrames[m.spinnerIdx] + "d]"
	}

	var rightParts []struct {
		text   string
		hit    bool
		kind   headerHitKind
		style  lipgloss.Style
		active bool
	}
	if m.filter != "" {
		count := m.searchTotalMatches
		if count == 0 && len(m.rows) > 0 && m.rows[len(m.rows)-1].Kind != RowEmpty {
			count = len(m.rows)
			if m.rows[0].Kind == RowParent {
				count--
			}
		}
		countLbl := fmt.Sprintf("%d", count)
		if m.width >= 54 {
			countLbl = fmt.Sprintf("%d matches", count)
		}
		if m.searchTruncated && m.width >= 60 {
			countLbl += "+"
		}
		rightParts = append(rightParts,
			struct {
				text   string
				hit    bool
				kind   headerHitKind
				style  lipgloss.Style
				active bool
			}{text: countLbl + " ", style: styleHintBar},
			struct {
				text   string
				hit    bool
				kind   headerHitKind
				style  lipgloss.Style
				active bool
			}{text: "[×]", hit: true, kind: hitFilterClear, style: styleToastError},
			struct {
				text   string
				hit    bool
				kind   headerHitKind
				style  lipgloss.Style
				active bool
			}{text: " ", style: styleHintBar},
		)
	}
	depthStyle := stylePill
	if m.searchDepth > 0 {
		depthStyle = stylePillActive
	}
	rightParts = append(rightParts,
		struct {
			text   string
			hit    bool
			kind   headerHitKind
			style  lipgloss.Style
			active bool
		}{text: depthLbl, hit: true, kind: hitSearchDepth, style: depthStyle, active: m.searchDepth > 0},
		struct {
			text   string
			hit    bool
			kind   headerHitKind
			style  lipgloss.Style
			active bool
		}{text: " ", style: styleHintBar},
	)

	rightW := 0
	for _, rp := range rightParts {
		rightW += ansi.StringWidth(rp.text)
	}

	prefix := " > "
	if !m.searchFirst {
		prefix = " / "
	}

	var leftStyled string
	var lw int
	if m.filter != "" {
		avail := maxInt(2, m.width-ansi.StringWidth(prefix)-ansi.StringWidth(cursorStr)-rightW-1)
		vis := tailWindow(m.filter, avail)
		plain := prefix + vis + cursorStr
		lw = ansi.StringWidth(plain)
		leftStyled = styleFilterBar.Render(plain)
	} else {
		ph := "Type to search files…"
		if !m.searchFirst {
			ph = "Press / to search…"
		} else if m.width < 46 {
			ph = "Search…"
		} else if m.width >= 64 && m.searchDepth > 0 {
			ph = fmt.Sprintf("Type to search files (depth %d)…", m.searchDepth)
		}
		avail := maxInt(4, m.width-ansi.StringWidth(prefix)-ansi.StringWidth(cursorStr)-rightW-1)
		ph = truncateModalText(ph, avail)
		plain := prefix + ph + cursorStr
		lw = ansi.StringWidth(plain)
		if typingActive {
			leftStyled = styleHintBar.Render(plain)
		} else {
			leftStyled = styleFooterMeta.Render(plain)
		}
	}

	gap := maxInt(1, m.width-lw-rightW)
	var rb strings.Builder
	var hits []headerHit
	x := lw + gap
	for _, rp := range rightParts {
		pw := ansi.StringWidth(rp.text)
		if rp.hit && x < m.width {
			hits = append(hits, headerHit{
				Kind:   rp.kind,
				Label:  rp.text,
				StartX: x,
				EndX:   min(m.width, x+pw),
			})
		}
		rb.WriteString(rp.style.Render(rp.text))
		x += pw
	}

	return renderHighlightedLine(leftStyled+strings.Repeat(" ", gap)+rb.String(), m.width, subBarBgSeq), hits
}

func fitBreadcrumbSegments(segs []crumbSegment, maxWidth, sepW int) []crumbSegment {
	if len(segs) == 0 || maxWidth <= 0 {
		return nil
	}

	totalWidth := func(list []crumbSegment) int {
		w := 0
		for i, s := range list {
			if i > 0 {
				w += sepW
			}
			w += ansi.StringWidth(s.label)
		}
		return w
	}

	if totalWidth(segs) <= maxWidth {
		return segs
	}

	if len(segs) == 1 {
		only := segs[0]
		if maxWidth > 3 {
			only.label = ansi.Truncate(only.label, maxWidth, "...")
		} else {
			only.label = ansi.Truncate(only.label, maxWidth, "")
		}
		return []crumbSegment{only}
	}

	// Keep root (segs[0]), insert "…", and include as many trailing segments as fit.
	for startTail := 1; startTail < len(segs); startTail++ {
		candidate := make([]crumbSegment, 0, 2+len(segs)-startTail)
		candidate = append(candidate, segs[0], crumbSegment{label: "…", path: ""})
		candidate = append(candidate, segs[startTail:]...)
		if totalWidth(candidate) <= maxWidth {
			return candidate
		}
	}

	// Even "root › … › current" doesn't fit; show truncated current directory only.
	last := segs[len(segs)-1]
	if maxWidth > 3 {
		last.label = ansi.Truncate(last.label, maxWidth, "...")
	} else {
		last.label = ansi.Truncate(last.label, maxWidth, "")
	}
	return []crumbSegment{last}
}

func (m *Model) activateChromeHit(kind headerHitKind, path string, rightClick bool) tea.Cmd {
	switch kind {
	case hitBack:
		return m.goHistoryBack()
	case hitFwd:
		return m.goHistoryForward()
	case hitUp, hitCrumb:
		if rightClick {
			return m.copyPath(path)
		}
		return m.navigateTo(path, true, "")
	case hitPreview:
		return m.toggleDirPreview()
	case hitDotfiles:
		m.opts.Dotfiles = !m.opts.Dotfiles
		m.persistPrefs()
		return m.reloadCwdPreserveSelection()
	case hitSort:
		if rightClick {
			m.opts.Reverse = !m.opts.Reverse
		} else {
			switch m.opts.SortBy {
			case "":
				m.opts.SortBy = "size"
			case "size":
				m.opts.SortBy = "extension"
			default:
				m.opts.SortBy = ""
			}
		}
		m.persistPrefs()
		return m.reloadCwdPreserveSelection()
	case hitReverse:
		m.opts.Reverse = !m.opts.Reverse
		m.persistPrefs()
		return m.reloadCwdPreserveSelection()
	case hitSettings:
		m.modalScroll = 0
		m.modal = modalSettings
	case hitHelp:
		m.modalScroll = 0
		m.modal = modalHelp
	case hitFilter:
		if m.searchFirst {
			if m.filter != "" {
				m.filter = ""
				m.rebuildRows()
				m.selectFirstEntry()
			} else {
				return m.cycleSearchDepth(1)
			}
		} else if m.filterActive {
			m.filterActive = false
		} else {
			m.filterActive = true
		}
	case hitFilterClear:
		m.filterActive = false
		m.filter = ""
		m.rebuildRows()
		m.selectFirstEntry()
	case hitSearchDepth:
		return m.cycleSearchDepth(1)
	case hitFooterGoDir:
		return m.jumpToSelectedParent()
	case hitRun:
		if m.cmdActive {
			m.cmdActive = false
			m.cmdInput = ""
			m.cmdCursor = 0
		} else {
			m.openCommandPrompt()
		}
	case hitQuit:
		m.committed = true
		return tea.Quit
	case hitCancel:
		m.cancelled = true
		m.committed = false
		return tea.Quit
	case hitFooterOpen:
		return m.activateRow(m.cursor)
	case hitFooterCopy:
		if m.cursor >= 0 && m.cursor < len(m.rows) {
			row := m.rows[m.cursor]
			if row.Kind != RowEmpty && row.Kind != RowMore {
				return m.copyPath(row.Path)
			}
		}
		return m.copyPath(m.cwd)
	case hitFooterExpand:
		if m.cursor >= 0 && m.cursor < len(m.rows) {
			row := m.rows[m.cursor]
			if row.Kind == RowEntry && row.IsDir && row.Depth == 0 {
				return m.toggleExpand(row.Path)
			}
			if row.Kind == RowMore {
				m.expandState[row.ParentDir] = expandFull
				m.rebuildRows()
			}
		}
	}
	return nil
}

func (m *Model) handleMouse(msg tea.MouseMsg) tea.Cmd {
	if m.modal != modalNone {
		if msg.Action == tea.MouseActionRelease {
			m.dragKind = dragNone
		}
		return m.handleModalMouse(msg)
	}

	// Touch-drag vertical scrolling and horizontal swipe detection inside tree list.
	if msg.Action == tea.MouseActionMotion && msg.Button == tea.MouseButtonLeft && m.dragKind == dragList {
		dy := m.dragLastY - msg.Y
		if dy != 0 {
			m.dragMoved = true
			m.dragLastY = msg.Y
			m.offset += dy
			if m.offset < 0 {
				m.offset = 0
			}
			if maxOff := m.maxOffset(); m.offset > maxOff {
				m.offset = maxOff
			}
			m.clampCursorIntoViewport()
		}
		if dx := msg.X - m.dragStartX; dx >= 4 || dx <= -4 {
			m.dragMoved = true
		}
		return nil
	}

	// Release completes either a drag/swipe gesture or a clean single/double tap on the pressed row.
	if msg.Action == tea.MouseActionRelease {
		if m.dragKind == dragList {
			moved := m.dragMoved
			dx := msg.X - m.dragStartX
			totalDY := msg.Y - m.dragStartY
			if totalDY < 0 {
				totalDY = -totalDY
			}
			pressedIdx := m.dragRowIdx
			pressX := m.dragPressX
			m.dragKind = dragNone
			m.dragMoved = false
			m.dragRowIdx = -1

			if moved {
				// Horizontal swipe: right = history back (or parent dir), left = history forward.
				if dx >= 4 && totalDY <= 2 {
					if len(m.backStack) > 0 {
						return m.goHistoryBack()
					}
					if m.cwd != "/" {
						return m.navigateTo(filepath.Dir(m.cwd), true, m.cwd)
					}
				} else if dx <= -4 && totalDY <= 2 {
					if len(m.fwdStack) > 0 {
						return m.goHistoryForward()
					}
				}
				return nil
			}
			if pressedIdx >= 0 && pressedIdx < len(m.rows) {
				return m.completeRowTap(pressedIdx, pressX)
			}
		}
		m.dragKind = dragNone
		m.dragMoved = false
		m.dragRowIdx = -1
		return nil
	}

	panelLine := msg.Y - m.jobPanelTop()
	inPanel := panelLine >= 0 && panelLine < m.jobPanelLines()
	m.hoverJobLine = -1
	if inPanel && panelLine < m.visibleJobCount() {
		m.hoverJobLine = panelLine
	}
	if inPanel && msg.Action != tea.MouseActionMotion {
		return m.handleJobPanelMouse(msg, panelLine)
	}

	switch msg.Action {
	case tea.MouseActionMotion:
		m.hoverCrumb = -1
		m.hoverToolbar = -1
		m.hoverFooter = -1
		m.hoverRow = -1
		if msg.Y == 0 {
			m.hoverCrumb = m.hitTestHeader(msg.X)
		} else if tbY := m.toolbarY(); tbY >= 0 && msg.Y == tbY {
			_, hits := m.computeToolbar()
			for i, h := range hits {
				if msg.X >= h.StartX && msg.X < h.EndX {
					m.hoverToolbar = i
					break
				}
			}
		} else if fy := m.footerActionY(); fy >= 0 && msg.Y == fy {
			_, hits := m.computeFooterBar()
			for i, h := range hits {
				if msg.X >= h.StartX && msg.X < h.EndX {
					m.hoverFooter = i
					break
				}
			}
		} else if msg.Y >= m.headerLines() && msg.Y < m.headerLines()+m.listHeight() {
			rowIdx := m.offset + (msg.Y - m.headerLines())
			if rowIdx >= 0 && rowIdx < len(m.rows) {
				m.hoverRow = rowIdx
			}
		}
		return nil
	}

	if tea.MouseEvent(msg).IsWheel() {
		switch msg.Button {
		case tea.MouseButtonWheelUp:
			m.offset -= wheelScrollLines
			if m.offset < 0 {
				m.offset = 0
			}
			m.clampCursorIntoViewport()
		case tea.MouseButtonWheelDown:
			m.offset += wheelScrollLines
			maxOff := m.maxOffset()
			if m.offset > maxOff {
				m.offset = maxOff
			}
			m.clampCursorIntoViewport()
		}
		return nil
	}

	if msg.Action != tea.MouseActionPress {
		return nil
	}

	switch msg.Button {
	case tea.MouseButtonBackward:
		return m.goHistoryBack()
	case tea.MouseButtonForward:
		return m.goHistoryForward()
	}

	// Row 0: Header bar clicks (history, up, breadcrumbs, desktop pills, settings/quit).
	if msg.Y == 0 {
		hIdx := m.hitTestHeader(msg.X)
		if hIdx < 0 {
			return nil
		}
		hit := m.headerHits[hIdx]
		isRight := (msg.Button == tea.MouseButtonLeft && msg.Ctrl) || msg.Button == tea.MouseButtonRight
		if msg.Button == tea.MouseButtonLeft || isRight {
			return m.activateChromeHit(hit.Kind, hit.Path, isRight)
		}
		return nil
	}

	// Row 1 (mobile/compact): Touch toolbar clicks.
	if tbY := m.toolbarY(); tbY >= 0 && msg.Y == tbY {
		_, hits := m.computeToolbar()
		for _, h := range hits {
			if msg.X >= h.StartX && msg.X < h.EndX {
				isRight := msg.Button == tea.MouseButtonRight
				if msg.Button == tea.MouseButtonLeft || isRight {
					return m.activateChromeHit(h.Kind, h.Path, isRight)
				}
				break
			}
		}
		return nil
	}

	// Search / Filter bar clicks ([×] clear button, [d:N] depth pill, or tap to focus filter).
	if fbY := m.filterBarY(); fbY >= 0 && msg.Y == fbY && msg.Button == tea.MouseButtonLeft {
		_, hits := m.computeFilterBar()
		for _, h := range hits {
			if msg.X >= h.StartX && msg.X < h.EndX {
				return m.activateChromeHit(h.Kind, "", false)
			}
		}
		if !m.searchFirst {
			m.filterActive = true
		}
		return nil
	}

	// Bottom row: clickable footer action/hint bar.
	if fy := m.footerActionY(); fy >= 0 && msg.Y == fy && msg.Button == tea.MouseButtonLeft {
		_, hits := m.computeFooterBar()
		for _, h := range hits {
			if msg.X >= h.StartX && msg.X < h.EndX {
				return m.activateChromeHit(h.Kind, "", false)
			}
		}
		return nil
	}

	// Tree viewport clicks.
	top := m.headerLines()
	bottom := top + m.listHeight()
	if msg.Y < top || msg.Y >= bottom {
		return nil
	}

	rowIdx := m.offset + (msg.Y - top)
	if rowIdx < 0 || rowIdx >= len(m.rows) {
		if msg.Button == tea.MouseButtonLeft {
			m.dragKind = dragList
			m.dragStartX = msg.X
			m.dragStartY = msg.Y
			m.dragLastY = msg.Y
			m.dragMoved = false
			m.dragRowIdx = -1
		}
		return nil
	}
	row := m.rows[rowIdx]

	if msg.Button == tea.MouseButtonLeft && msg.Ctrl {
		m.cursor = rowIdx
		m.lastClickPath = ""
		if row.Kind == RowEmpty || row.Kind == RowMore {
			return nil
		}
		return m.copyPath(row.Path)
	}

	if msg.Button == tea.MouseButtonLeft && msg.Alt {
		m.cursor = rowIdx
		m.lastClickPath = ""
		if row.Kind == RowEmpty || row.Kind == RowMore {
			return nil
		}
		rel, err := filepath.Rel(m.cwd, row.Path)
		if err != nil {
			rel = row.Path
		}
		return m.copyPath(rel)
	}

	if msg.Button == tea.MouseButtonRight {
		m.cursor = rowIdx
		m.lastClickPath = ""
		if row.Kind == RowEmpty || row.Kind == RowMore {
			return nil
		}
		return m.copyPath(row.Path)
	}

	if msg.Button == tea.MouseButtonMiddle {
		m.cursor = rowIdx
		m.lastClickPath = ""
		if row.Kind == RowEmpty || row.Kind == RowMore {
			return nil
		}
		return m.openPath(row.Path)
	}

	if msg.Button == tea.MouseButtonLeft && !msg.Ctrl && !msg.Alt && !msg.Shift {
		// Defer activation to Release so touch-drag scrolling and horizontal swipes
		// work smoothly even when starting on directory rows.
		m.cursor = rowIdx
		m.dragKind = dragList
		m.dragStartX = msg.X
		m.dragStartY = msg.Y
		m.dragLastY = msg.Y
		m.dragMoved = false
		m.dragRowIdx = rowIdx
		m.dragPressX = msg.X
	}

	return nil
}

func (m *Model) completeRowTap(rowIdx, pressX int) tea.Cmd {
	if rowIdx < 0 || rowIdx >= len(m.rows) {
		return nil
	}
	row := m.rows[rowIdx]
	if row.Kind == RowMore {
		m.cursor = rowIdx
		m.lastClickPath = ""
		m.expandState[row.ParentDir] = expandFull
		m.rebuildRows()
		return nil
	}

	if row.Kind == RowEntry && row.IsDir && row.Depth == 0 && strings.TrimSpace(m.filter) == "" && pressX < row.ChevronEndX {
		m.cursor = rowIdx
		m.lastClickPath = ""
		return m.toggleExpand(row.Path)
	}

	if row.Kind == RowParent || (row.Kind == RowEntry && row.IsDir) {
		m.cursor = rowIdx
		m.lastClickPath = ""
		return m.activateRow(rowIdx)
	}

	now := m.nowFn()
	if row.Kind != RowEmpty &&
		row.Path == m.lastClickPath &&
		row.Kind == m.lastClickKind &&
		now.Sub(m.lastClickTime) <= doubleClickWindow {
		m.lastClickPath = ""
		m.lastClickTime = time.Time{}
		m.cursor = rowIdx
		return m.activateRow(rowIdx)
	}

	m.cursor = rowIdx
	m.lastClickPath = row.Path
	m.lastClickKind = row.Kind
	m.lastClickTime = now
	return nil
}

func (m *Model) hitTestHeader(x int) int {
	for i, h := range m.headerHits {
		if x >= h.StartX && x < h.EndX {
			return i
		}
	}
	return -1
}

func (m *Model) handleCommonModifierKey(msg tea.KeyMsg) (tea.Cmd, bool) {
	switch msg.String() {
	case "alt+left":
		return m.goHistoryBack(), true
	case "alt+right":
		return m.goHistoryForward(), true
	case "alt+up":
		if m.cwd != "/" {
			return m.navigateTo(filepath.Dir(m.cwd), true, m.cwd), true
		}
		return nil, true
	case "alt+enter", "ctrl+right":
		return m.jumpToSelectedParent(), true
	case "alt+/":
		return m.toggleSearchFirst(), true
	case "alt+d":
		return m.cycleSearchDepth(1), true
	case "ctrl+p", "alt+p":
		return m.toggleDirPreview(), true
	case "alt+.", "alt+a":
		m.opts.Dotfiles = !m.opts.Dotfiles
		m.persistPrefs()
		return m.reloadCwdPreserveSelection(), true
	case "alt+s":
		return m.activateChromeHit(hitSort, "", false), true
	case "alt+r":
		return m.activateChromeHit(hitReverse, "", false), true
	case "ctrl+r":
		return m.reloadCwdPreserveSelection(), true
	case "ctrl+y":
		return m.activateChromeHit(hitFooterCopy, "", false), true
	case "alt+y":
		if m.cursor >= 0 && m.cursor < len(m.rows) {
			row := m.rows[m.cursor]
			if row.Kind != RowEmpty && row.Kind != RowMore {
				rel, err := filepath.Rel(m.cwd, row.Path)
				if err != nil {
					rel = row.Path
				}
				return m.copyPath(rel), true
			}
		}
		return nil, true
	case "ctrl+o", "alt+o":
		if m.cursor >= 0 && m.cursor < len(m.rows) {
			row := m.rows[m.cursor]
			if row.Kind != RowEmpty && row.Kind != RowMore {
				return m.openPath(row.Path), true
			}
		}
		return nil, true
	case "ctrl+g", "alt+t", "f2":
		m.openCommandPrompt()
		return nil, true
	case "ctrl+,", "alt+,", "f10":
		m.modalScroll = 0
		m.modal = modalSettings
		return nil, true
	case "f1", "alt+?":
		m.modalScroll = 0
		m.modal = modalHelp
		return nil, true
	case "ctrl+l":
		if len(m.jobs) > 0 {
			m.openLogModal(m.jobs[0])
		}
		return nil, true
	case "ctrl+q", "alt+q":
		m.committed = true
		return tea.Quit, true
	}
	return nil, false
}

func (m *Model) handleKey(msg tea.KeyMsg) tea.Cmd {
	if msg.String() == "ctrl+c" {
		m.cancelled = true
		m.committed = false
		return tea.Quit
	}

	if m.modal != modalNone {
		return m.handleModalKey(msg)
	}

	if m.cmdActive {
		return m.handleCommandKey(msg)
	}

	// Modifier shortcuts work consistently in both Search-First and Shortcut/Nav modes.
	if cmd, handled := m.handleCommonModifierKey(msg); handled {
		return cmd
	}

	// Search-First mode (default): printable characters always filter live,
	// with recursive depth search and full keyboard navigation.
	if m.searchFirst {
		return m.handleSearchFirstKey(msg)
	}

	if m.filterActive {
		switch msg.String() {
		case "ctrl+k":
			if m.filter != "" {
				m.filter = ""
				m.rebuildRows()
				m.selectFirstEntry()
			}
			return nil
		case "ctrl+w":
			if m.filter != "" {
				r := []rune(strings.TrimRight(m.filter, " "))
				for len(r) > 0 && r[len(r)-1] != ' ' {
					r = r[:len(r)-1]
				}
				m.filter = string(r)
				m.rebuildRows()
				m.selectFirstEntry()
				return m.ensureRecursiveSearchCmd()
			}
			return nil
		}
		switch msg.Type {
		case tea.KeyEsc:
			m.filterActive = false
			m.filter = ""
			m.rebuildRows()
			m.selectFirstEntry()
			return nil
		case tea.KeyEnter:
			m.filterActive = false
			return nil
		case tea.KeyBackspace:
			runes := []rune(m.filter)
			if len(runes) > 0 {
				m.filter = string(runes[:len(runes)-1])
				m.rebuildRows()
				m.selectFirstEntry()
				return m.ensureRecursiveSearchCmd()
			}
			return nil
		case tea.KeyUp:
			m.moveCursor(-1)
			return nil
		case tea.KeyDown:
			m.moveCursor(1)
			return nil
		case tea.KeyPgUp:
			m.moveCursor(-m.listHeight())
			return nil
		case tea.KeyPgDown:
			m.moveCursor(m.listHeight())
			return nil
		case tea.KeyRunes:
			s := string(msg.Runes)
			if isTerminalColorReport(s) {
				return nil
			}
			m.filter += s
			m.rebuildRows()
			m.selectFirstEntry()
			return m.ensureRecursiveSearchCmd()
		case tea.KeySpace:
			m.filter += " "
			m.rebuildRows()
			m.selectFirstEntry()
			return m.ensureRecursiveSearchCmd()
		}
		return nil
	}

	switch msg.String() {
	case "q":
		m.committed = true
		return tea.Quit
	case "esc":
		if m.filter != "" {
			m.filter = ""
			m.rebuildRows()
			m.selectFirstEntry()
			return nil
		}
		m.committed = true
		return tea.Quit

	case "up", "k":
		m.moveCursor(-1)
	case "down", "j":
		m.moveCursor(1)
	case "pgup", "ctrl+u":
		m.moveCursor(-m.listHeight())
	case "pgdown", "ctrl+d":
		m.moveCursor(m.listHeight())
	case "home", "g":
		m.cursor = 0
	case "end", "G":
		m.cursor = maxInt(0, len(m.rows)-1)

	case "enter":
		return m.activateRow(m.cursor)

	case "right", "l":
		if m.cursor >= 0 && m.cursor < len(m.rows) {
			row := m.rows[m.cursor]
			if row.Kind == RowEntry && row.IsDir {
				if row.Depth == 0 && strings.TrimSpace(m.filter) == "" && m.expandState[row.Path] == expandCollapsed {
					return m.toggleExpand(row.Path)
				}
				return m.navigateTo(row.Path, true, "")
			}
			if row.Kind == RowEntry && row.ParentDir != "" && row.ParentDir != m.cwd && strings.TrimSpace(m.filter) != "" {
				return m.jumpToSelectedParent()
			}
			return m.activateRow(m.cursor)
		}

	case "left", "h":
		if m.cursor >= 0 && m.cursor < len(m.rows) {
			row := m.rows[m.cursor]
			if (row.Kind == RowEntry && row.Depth == 1 && strings.TrimSpace(m.filter) == "") || row.Kind == RowMore {
				m.restoreCursorByTarget(row.ParentDir, RowEntry)
				return nil
			}
			if row.Kind == RowEntry && row.Depth == 0 && row.IsDir && strings.TrimSpace(m.filter) == "" && m.expandState[row.Path] != expandCollapsed {
				return m.toggleExpand(row.Path)
			}
		}
		if m.cwd != "/" {
			return m.navigateTo(filepath.Dir(m.cwd), true, m.cwd)
		}

	case "backspace", "-":
		if m.cwd != "/" {
			return m.navigateTo(filepath.Dir(m.cwd), true, m.cwd)
		}

	case "[":
		return m.goHistoryBack()
	case "]":
		return m.goHistoryForward()

	case " ", "tab":
		if m.cursor >= 0 && m.cursor < len(m.rows) {
			row := m.rows[m.cursor]
			if row.Kind == RowEntry && row.IsDir && row.Depth == 0 && strings.TrimSpace(m.filter) == "" {
				return m.toggleExpand(row.Path)
			}
			if row.Kind == RowMore {
				m.expandState[row.ParentDir] = expandFull
				m.rebuildRows()
			}
		}

	case "y", "c":
		if m.cursor >= 0 && m.cursor < len(m.rows) {
			row := m.rows[m.cursor]
			if row.Kind != RowEmpty && row.Kind != RowMore {
				return m.copyPath(row.Path)
			}
		}

	case "Y", "C":
		if m.cursor >= 0 && m.cursor < len(m.rows) {
			row := m.rows[m.cursor]
			if row.Kind != RowEmpty && row.Kind != RowMore {
				rel, err := filepath.Rel(m.cwd, row.Path)
				if err != nil {
					rel = row.Path
				}
				return m.copyPath(rel)
			}
		}

	case "o":
		if m.cursor >= 0 && m.cursor < len(m.rows) {
			row := m.rows[m.cursor]
			if row.Kind != RowEmpty && row.Kind != RowMore {
				return m.openPath(row.Path)
			}
		}

	case ".", "a":
		m.opts.Dotfiles = !m.opts.Dotfiles
		m.persistPrefs()
		return m.reloadCwdPreserveSelection()

	case "s":
		return m.activateChromeHit(hitSort, "", false)

	case "r":
		return m.activateChromeHit(hitReverse, "", false)

	case "p":
		return m.toggleDirPreview()

	case ",":
		m.modalScroll = 0
		m.modal = modalSettings

	case "?":
		m.modalScroll = 0
		m.modal = modalHelp

	case "L":
		if len(m.jobs) > 0 {
			m.openLogModal(m.jobs[0])
		}

	case "/":
		m.filterActive = true

	case "t":
		m.openCommandPrompt()
	}

	return nil
}

func (m *Model) handleSearchFirstKey(msg tea.KeyMsg) tea.Cmd {
	switch msg.String() {
	case "esc":
		if m.filter != "" {
			m.filter = ""
			m.rebuildRows()
			m.selectFirstEntry()
			return nil
		}
		m.committed = true
		return tea.Quit
	case "enter":
		return m.activateRow(m.cursor)
	case "up":
		m.moveCursor(-1)
		return nil
	case "down":
		m.moveCursor(1)
		return nil
	case "pgup", "ctrl+u":
		m.moveCursor(-m.listHeight())
		return nil
	case "pgdown", "ctrl+d":
		m.moveCursor(m.listHeight())
		return nil
	case "home", "ctrl+t", "alt+t":
		m.cursor = 0
		return nil
	case "end", "ctrl+b", "alt+b":
		m.cursor = maxInt(0, len(m.rows)-1)
		return nil
	case "tab":
		if m.cursor >= 0 && m.cursor < len(m.rows) {
			row := m.rows[m.cursor]
			if row.Kind == RowEntry && row.IsDir && row.Depth == 0 && strings.TrimSpace(m.filter) == "" {
				return m.toggleExpand(row.Path)
			}
			if row.Kind == RowMore {
				m.expandState[row.ParentDir] = expandFull
				m.rebuildRows()
			}
		}
		return nil
	case "right":
		if m.cursor >= 0 && m.cursor < len(m.rows) {
			row := m.rows[m.cursor]
			if row.Kind == RowEntry && row.IsDir {
				if row.Depth == 0 && strings.TrimSpace(m.filter) == "" && m.expandState[row.Path] == expandCollapsed {
					return m.toggleExpand(row.Path)
				}
				return m.navigateTo(row.Path, true, "")
			}
			if row.Kind == RowEntry && row.ParentDir != "" && row.ParentDir != m.cwd && strings.TrimSpace(m.filter) != "" {
				return m.jumpToSelectedParent()
			}
			return m.activateRow(m.cursor)
		}
		return nil
	case "left":
		if strings.TrimSpace(m.filter) != "" {
			if cmd := m.jumpToSelectedParent(); cmd != nil {
				return cmd
			}
			return nil
		}
		if m.cursor >= 0 && m.cursor < len(m.rows) {
			row := m.rows[m.cursor]
			if (row.Kind == RowEntry && row.Depth == 1) || row.Kind == RowMore {
				m.restoreCursorByTarget(row.ParentDir, RowEntry)
				return nil
			}
			if row.Kind == RowEntry && row.Depth == 0 && row.IsDir && m.expandState[row.Path] != expandCollapsed {
				return m.toggleExpand(row.Path)
			}
		}
		if m.cwd != "/" {
			return m.navigateTo(filepath.Dir(m.cwd), true, m.cwd)
		}
		return nil
	case "ctrl+k":
		if m.filter != "" {
			m.filter = ""
			m.rebuildRows()
			m.selectFirstEntry()
		}
		return nil
	case "ctrl+w":
		if m.filter != "" {
			r := []rune(strings.TrimRight(m.filter, " "))
			for len(r) > 0 && r[len(r)-1] != ' ' {
				r = r[:len(r)-1]
			}
			m.filter = string(r)
			m.rebuildRows()
			m.selectFirstEntry()
			return m.ensureRecursiveSearchCmd()
		}
		return nil
	}

	switch msg.Type {
	case tea.KeyBackspace:
		runes := []rune(m.filter)
		if len(runes) > 0 {
			m.filter = string(runes[:len(runes)-1])
			m.rebuildRows()
			m.selectFirstEntry()
			return m.ensureRecursiveSearchCmd()
		}
		if m.cwd != "/" {
			return m.navigateTo(filepath.Dir(m.cwd), true, m.cwd)
		}
	case tea.KeySpace:
		if m.filter == "" {
			// On empty query, Space toggles inline folder preview (matching pmget/classic ergonomics).
			if m.cursor >= 0 && m.cursor < len(m.rows) {
				row := m.rows[m.cursor]
				if row.Kind == RowEntry && row.IsDir && row.Depth == 0 {
					return m.toggleExpand(row.Path)
				}
				if row.Kind == RowMore {
					m.expandState[row.ParentDir] = expandFull
					m.rebuildRows()
				}
			}
			return nil
		}
		m.filter += " "
		m.rebuildRows()
		m.selectFirstEntry()
		return m.ensureRecursiveSearchCmd()
	case tea.KeyRunes:
		if !msg.Alt {
			s := string(msg.Runes)
			if isTerminalColorReport(s) {
				return nil
			}
			m.filter += s
			m.rebuildRows()
			m.selectFirstEntry()
			return m.ensureRecursiveSearchCmd()
		}
	}
	return nil
}

func (m *Model) moveCursor(delta int) {
	if len(m.rows) == 0 {
		m.cursor = 0
		return
	}
	m.cursor += delta
	if m.cursor < 0 {
		m.cursor = 0
	}
	if m.cursor >= len(m.rows) {
		m.cursor = len(m.rows) - 1
	}
}

func (m *Model) refreshMetaCache() {
	if m.cursor < 0 || m.cursor >= len(m.rows) {
		m.metaCachePath = ""
		m.metaCacheText = ""
		return
	}
	row := m.rows[m.cursor]
	if row.Kind == RowEmpty || row.Kind == RowMore {
		m.metaCachePath = ""
		m.metaCacheText = ""
		return
	}
	if row.Path == m.metaCachePath {
		return
	}

	var meta string
	if row.Kind == RowParent {
		meta = row.Path + "  [parent dir]"
	} else {
		linfo, lerr := os.Lstat(row.Path)
		sinfo, serr := os.Stat(row.Path)
		switch {
		case lerr == nil && linfo.Mode()&os.ModeSymlink != 0:
			target, _ := os.Readlink(row.Path)
			if serr == nil && sinfo.IsDir() {
				meta = fmt.Sprintf("%s  [symlink -> %s · dir]", row.Path, target)
			} else if serr == nil {
				meta = fmt.Sprintf("%s  [symlink -> %s · %s]", row.Path, target, FormatHumanSize(sinfo.Size()))
			} else {
				meta = fmt.Sprintf("%s  [broken symlink -> %s]", row.Path, target)
			}
		case serr == nil && sinfo.IsDir():
			if sub, ok := m.children[row.Path]; ok {
				meta = fmt.Sprintf("%s  [dir · %d items]", row.Path, len(sub))
			} else {
				meta = row.Path + "  [dir]"
			}
		case serr == nil:
			meta = fmt.Sprintf("%s  [%s]", row.Path, FormatHumanSize(sinfo.Size()))
		default:
			meta = row.Path
		}
	}

	m.metaCachePath = row.Path
	m.metaCacheText = meta
}

func (m Model) getSelectedMetadata() string {
	if m.cursor < 0 || m.cursor >= len(m.rows) {
		return ""
	}
	row := m.rows[m.cursor]
	if row.Kind == RowEmpty {
		return ""
	}
	if row.Kind == RowMore {
		return fmt.Sprintf("click to expand %d more items in %s", row.MoreCount, filepath.Base(row.ParentDir))
	}
	if row.Path == m.metaCachePath {
		return m.metaCacheText
	}
	return row.Path
}

// View renders the header, optional filter bar, tree viewport, and footer.
func (m Model) View() string {
	if m.modal != modalNone {
		return m.renderModalOverlay()
	}
	var b strings.Builder

	// 1. Header bar
	b.WriteString(m.renderHeader())
	b.WriteByte('\n')

	// 1b. Compact mobile/narrow touch toolbar
	if m.showToolbar() {
		tb, _ := m.computeToolbar()
		b.WriteString(tb)
		b.WriteByte('\n')
	}

	// 2. Live Search / Filter bar
	if m.showSearchBar() {
		fb, _ := m.computeFilterBar()
		b.WriteString(fb)
		b.WriteByte('\n')
	}

	// 3. Viewport rows
	lh := m.listHeight()
	for i := 0; i < lh; i++ {
		idx := m.offset + i
		if idx < len(m.rows) {
			b.WriteString(m.renderRow(idx))
		} else {
			b.WriteString(strings.Repeat(" ", m.width))
		}
		b.WriteByte('\n')
	}

	// 4. Background jobs panel and command prompt
	for _, line := range m.renderJobPanel() {
		b.WriteString(line)
		b.WriteByte('\n')
	}

	// 5. Footer
	b.WriteString(m.renderFooter())
	return b.String()
}

func (m Model) renderHeader() string {
	var b strings.Builder
	for _, p := range m.headerParts {
		if p.hitIdx < 0 {
			if p.text == " › " || p.text == "›" || p.text == "…" {
				b.WriteString(styleCrumbSep.Render(p.text))
			} else {
				b.WriteString(styleHeaderBar.Render(p.text))
			}
			continue
		}

		isHover := p.hitIdx == m.hoverCrumb
		switch p.kind {
		case hitUp, hitCrumb, hitBack, hitFwd:
			switch {
			case isHover:
				b.WriteString(styleCrumbHover.Render(p.text))
			case p.active:
				b.WriteString(styleCrumbCurrent.Render(p.text))
			default:
				b.WriteString(styleCrumb.Render(p.text))
			}
		case hitQuit:
			if isHover {
				b.WriteString(stylePillHover.Render(p.text))
			} else {
				b.WriteString(stylePillActive.Render(p.text))
			}
		case hitPreview, hitDotfiles, hitSort, hitReverse, hitSettings, hitHelp:
			switch {
			case isHover:
				b.WriteString(stylePillHover.Render(p.text))
			case p.active:
				b.WriteString(stylePillActive.Render(p.text))
			default:
				b.WriteString(stylePill.Render(p.text))
			}
		}
	}
	return renderHighlightedLine(b.String(), m.width, headerBgSeq)
}

func (m Model) renderRow(idx int) string {
	row := m.rows[idx]
	isSelected := idx == m.cursor
	isHover := idx == m.hoverRow && !isSelected

	gutter := "  "
	if isSelected {
		gutter = styleGutterSelected.Render("▎ ")
	}

	prefix := row.Prefix
	if row.Chevron != "" {
		if isSelected || isHover {
			prefix += row.Chevron
		} else {
			prefix += styleChevron.Render(row.Chevron)
		}
	}

	line := TruncateANSI(gutter+prefix, row.Display, m.width)

	switch {
	case isSelected:
		return renderHighlightedLine(line, m.width, selectedBgSeq)
	case isHover:
		return renderHighlightedLine(line, m.width, hoverBgSeq)
	default:
		lw := ansi.StringWidth(line)
		if lw < m.width {
			return line + strings.Repeat(" ", m.width-lw)
		}
		return line
	}
}

type nvFooterAction struct {
	key    string
	label  string
	pill   string
	kind   headerHitKind
	active bool
}

// computeFooterBar builds the single-line clickable bottom action/hint bar.
func (m Model) computeFooterBar() (string, []headerHit) {
	isDir := false
	isDepth0Dir := false
	isFile := false
	isNestedSearchHit := false
	if m.cursor >= 0 && m.cursor < len(m.rows) {
		row := m.rows[m.cursor]
		if row.Kind == RowEntry {
			isDir = row.IsDir
			isDepth0Dir = row.IsDir && row.Depth == 0 && strings.TrimSpace(m.filter) == ""
			isFile = !row.IsDir
			isNestedSearchHit = row.ParentDir != "" && row.ParentDir != m.cwd && strings.TrimSpace(m.filter) != ""
		} else if row.Kind == RowParent {
			isDir = true
		}
	}

	openPill := "[Open]"
	openLabel := "Open"
	if isDir {
		openPill = "[Enter]"
	}

	var items []nvFooterAction
	if m.width < 64 {
		// Mobile/narrow touch pills: every single action 1-tap reachable.
		if isFile || isDir {
			items = append(items, nvFooterAction{pill: openPill, kind: hitFooterOpen, active: true})
		}
		if isNestedSearchHit {
			items = append(items, nvFooterAction{pill: "[Dir]", kind: hitFooterGoDir, active: true})
		} else if isDepth0Dir {
			items = append(items, nvFooterAction{pill: "[Exp]", kind: hitFooterExpand})
		}
		items = append(items,
			nvFooterAction{pill: "[Copy]", kind: hitFooterCopy},
			nvFooterAction{pill: "[$]", kind: hitRun, active: m.cmdActive},
			nvFooterAction{pill: "[Quit]", kind: hitQuit},
			nvFooterAction{pill: "[×]", kind: hitCancel},
		)
	} else if m.searchFirst {
		// Search-First desktop clickable legend (matches pmget's Search-First ergonomics).
		items = []nvFooterAction{
			{key: "Type", label: "Search", kind: hitSearchDepth},
			{key: "⏎", label: openLabel, kind: hitFooterOpen},
		}
		if isNestedSearchHit {
			items = append(items, nvFooterAction{key: "⌥⏎", label: "GoDir", kind: hitFooterGoDir})
		}
		items = append(items,
			nvFooterAction{key: "^Y", label: "Copy", kind: hitFooterCopy},
			nvFooterAction{key: "^G", label: "Run", kind: hitRun},
			nvFooterAction{key: "⌥D", label: fmt.Sprintf("Depth:%d", m.searchDepth), kind: hitSearchDepth},
			nvFooterAction{key: "^,", label: "Settings", kind: hitSettings},
			nvFooterAction{key: "F1", label: "Help", kind: hitHelp},
			nvFooterAction{key: "Esc", label: "Quit", kind: hitQuit},
			nvFooterAction{key: "⌃C", label: "Cancel", kind: hitCancel},
		)
	} else {
		// Classic Shortcut/Nav desktop clickable shortcut legend (fits on 1 crisp row, never wraps).
		items = []nvFooterAction{
			{key: "o", label: openLabel, kind: hitFooterOpen},
			{key: "y", label: "Copy", kind: hitFooterCopy},
			{key: "/", label: "Filter", kind: hitFilter},
			{key: "t", label: "Run", kind: hitRun},
			{key: "p", label: "Preview", kind: hitPreview},
			{key: ",", label: "Settings", kind: hitSettings},
			{key: "?", label: "Help", kind: hitHelp},
			{key: "q", label: "Quit", kind: hitQuit},
			{key: "⌃C", label: "Cancel", kind: hitCancel},
		}
	}

	touchPills := m.width < 64
	sep := "  "
	if touchPills {
		sep = " "
	}

	var b strings.Builder
	var hits []headerHit
	x := 0
	if m.width >= 30 {
		b.WriteByte(' ')
		x = 1
	}

	for _, it := range items {
		var plainW int
		if touchPills {
			plainW = ansi.StringWidth(it.pill)
		} else {
			plainW = ansi.StringWidth(it.key) + 1 + ansi.StringWidth(it.label)
		}
		sepW := 0
		if len(hits) > 0 {
			sepW = len(sep)
		}
		if x+sepW+plainW > m.width {
			break
		}
		if sepW > 0 {
			b.WriteString(sep)
			x += sepW
		}
		idx := len(hits)
		hits = append(hits, headerHit{Kind: it.kind, StartX: x, EndX: x + plainW})
		isHover := idx == m.hoverFooter
		if touchPills {
			switch {
			case isHover:
				b.WriteString(stylePillHover.Render(it.pill))
			case it.active:
				b.WriteString(stylePillActive.Render(it.pill))
			default:
				b.WriteString(stylePill.Render(it.pill))
			}
		} else {
			if isHover {
				b.WriteString(stylePillHover.Render(it.key + " " + it.label))
			} else {
				b.WriteString(hintItem(it.key, it.label))
			}
		}
		x += plainW
	}
	return renderHighlightedLine(b.String(), m.width, headerBgSeq), hits
}

func (m Model) renderFooter() string {
	var line1 string
	if m.toastText != "" {
		if m.toastIsErr {
			line1 = styleToastError.Render("✗ " + ansi.Truncate(m.toastText, maxInt(1, m.width-2), "…"))
		} else {
			line1 = styleToastSuccess.Render("✓ " + ansi.Truncate(m.toastText, maxInt(1, m.width-2), "…"))
		}
	} else {
		meta := m.getSelectedMetadata()
		if meta == "" {
			line1 = styleFooterPath.Render(leftTruncatePath(m.cwd, m.width))
		} else {
			idx := strings.LastIndex(meta, "  [")
			if idx > 0 {
				pathPart := meta[:idx]
				badgePart := meta[idx:]
				if m.width < 52 {
					badgePart = " " + strings.TrimSpace(badgePart)
				}
				bw := ansi.StringWidth(badgePart)
				avail := m.width - bw
				if avail > 6 {
					line1 = styleFooterPath.Render(leftTruncatePath(pathPart, avail)) + styleFooterMeta.Render(badgePart)
				} else {
					line1 = styleFooterPath.Render(leftTruncatePath(meta, m.width))
				}
			} else {
				line1 = styleFooterPath.Render(leftTruncatePath(meta, m.width))
			}
		}
	}

	line1 = padLine(line1, m.width)

	if m.footerLines() == 1 {
		return line1
	}

	line2, _ := m.computeFooterBar()
	return line1 + "\n" + line2
}

// renderHighlightedLine applies bgSeq across the entire row width while
// preserving lsd's inline ANSI foreground color sequences across resets.
func renderHighlightedLine(content string, width int, bgSeq string) string {
	if width <= 0 {
		return content
	}
	w := ansi.StringWidth(content)
	if w > width {
		content = ansi.Truncate(content, width, "...")
		w = ansi.StringWidth(content)
	}

	replaced := strings.ReplaceAll(content, "\x1b[0m", "\x1b[0m"+bgSeq)
	replaced = strings.ReplaceAll(replaced, "\x1b[m", "\x1b[m"+bgSeq)
	replaced = strings.ReplaceAll(replaced, "\x1b[39;49m", "\x1b[39;49m"+bgSeq)

	pad := ""
	if w < width {
		pad = strings.Repeat(" ", width-w)
	}
	return bgSeq + replaced + pad + "\x1b[0m"
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}
