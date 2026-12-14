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
)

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
	hitSettings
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

// Model implements the interactive Bubble Tea file navigator.
type Model struct {
	cwd         string
	startDir    string
	opts        ListOptions
	full        bool
	depth       int
	dirPreview  bool
	printOnExit bool
	authPref    string
	savePrefs   func(Prefs) error

	entries     []Entry
	children    map[string][]Entry
	childErr    map[string]error
	expandState map[string]dirExpandState
	rows        []TreeRow

	cursor     int
	offset     int
	hoverRow   int
	hoverCrumb int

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
	settingsIdx   int
	hoverModalRow int
	hoverModalBtn int
	logJobID      int
	logLines      []string
	logScroll     int

	listDirFn     func(string, ListOptions) ([]Entry, error)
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
		cwd:           absStart,
		startDir:      absStart,
		opts:          opts,
		full:          full,
		depth:         depth,
		dirPreview:    dirPreview,
		printOnExit:   prefs.PrintOnExit,
		authPref:      authPref,
		savePrefs:     saveFn,
		children:      make(map[string][]Entry),
		childErr:      make(map[string]error),
		expandState:   make(map[string]dirExpandState),
		hoverRow:      -1,
		hoverCrumb:    -1,
		hoverJobLine:  -1,
		hoverModalRow: -1,
		hoverModalBtn: -1,
		cmdHistIdx:    -1,
		cmdHistory:    histCopy,
		width:         80,
		height:        24,
		listDirFn:     ListDir,
		openFn:        OpenWithSystem,
		copyFn:        CopyToClipboard,
		nowFn:         time.Now,
		privEnvFn:     detectPrivEnv,
		sudoAskpassFn: runSudoAskpassValidate,
	}

	_ = m.loadInitialDir()
	return m
}

func (m *Model) persistPrefs() {
	if m.savePrefs == nil {
		return
	}
	_ = m.savePrefs(Prefs{
		Dotfiles:    m.opts.Dotfiles,
		SortBy:      m.opts.SortBy,
		Reverse:     m.opts.Reverse,
		DirPreview:  m.dirPreview,
		Full:        m.full,
		Depth:       m.depth,
		PrintOnExit: m.printOnExit,
		Auth:        m.authPref,
		CmdHistory:  m.cmdHistory,
	})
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
		m.width = msg.Width
		m.height = msg.Height
		if m.width < 10 {
			m.width = 10
		}
		if m.height < 4 {
			m.height = 4
		}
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

func (m *Model) headerLines() int {
	if m.filterActive || m.filter != "" {
		return 2
	}
	return 1
}

// footerHints are the shortcut legend; 󰍽 is a mouse click, ⌃ is Ctrl.
// The full list lives in `nv --help`.
var footerHints = [][2]string{
	{"󰍽", "Navigate"},
	{"󰍽²", "Open"},
	{"⌃󰍽", "Copy path"},
	{"/", "Filter"},
	{"t", "Run"},
	{"p", "Preview"},
	{",", "Settings"},
	{"q", "Quit"},
	{"⌃C", "Cancel"},
}

// hintItem renders one legend entry: highlighted key followed by its label.
func hintItem(key, label string) string {
	return styleHintKey.Render(key) + " " + styleHintBar.Render(label)
}

// hintLines word-wraps footerHints to the terminal width, never splitting an item.
func (m *Model) hintLines() []string {
	const sep = "   "
	var lines []string
	cur, curW := "", 0
	for _, h := range footerHints {
		w := ansi.StringWidth(h[0]) + 1 + ansi.StringWidth(h[1])
		if curW > 0 && curW+len(sep)+w > m.width {
			lines = append(lines, padLine(cur, m.width))
			cur, curW = "", 0
		}
		if curW > 0 {
			cur += sep
			curW += len(sep)
		}
		cur += hintItem(h[0], h[1])
		curW += w
	}
	return append(lines, padLine(cur, m.width))
}

func (m *Model) footerLines() int {
	if m.height < 6 {
		return 1
	}
	return 1 + len(m.hintLines())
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
	return m.loadPendingChildrenCmd()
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
	for i, e := range m.entries {
		isLast := i == len(m.entries)-1
		conn := "├── "
		subPrefix := "│   "
		if isLast {
			conn = "└── "
			subPrefix = "    "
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
			ChevronEndX: 2 + ansi.StringWidth(conn) + ansi.StringWidth(chevron),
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
				Prefix:    subPrefix + "└── ",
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
			subConn := "├── "
			if j == dispCnt-1 && moreCount == 0 {
				subConn = "└── "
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
				Prefix:    subPrefix + "└── ",
				Display:   styleMoreRow.Render(fmt.Sprintf("... (%d more)", moreCount)),
				Depth:     1,
				MoreCount: moreCount,
			})
		}
	}

	m.rows = rows
}

func (m *Model) buildFilteredRows(q string) []TreeRow {
	type matchedGroup struct {
		entry    Entry
		children []Entry
	}

	var matched []matchedGroup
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
			matched = append(matched, matchedGroup{
				entry:    e,
				children: subMatches,
			})
		}
	}

	if len(matched) == 0 {
		return []TreeRow{{
			Kind:    RowEmpty,
			Display: styleEmptyRow.Render(fmt.Sprintf("(no matches for %q)", m.filter)),
			Chevron: "  ",
		}}
	}

	var rows []TreeRow
	for i, grp := range matched {
		isLast := i == len(matched)-1
		conn := "├── "
		subPrefix := "│   "
		if isLast {
			conn = "└── "
			subPrefix = "    "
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
			ChevronEndX: 2 + ansi.StringWidth(conn) + ansi.StringWidth(chevron),
		})

		for j, sub := range grp.children {
			subConn := "├── "
			if j == len(grp.children)-1 {
				subConn = "└── "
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

	// Build right-side pills first so we know how much space remains for breadcrumbs.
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
	dotLabel := "[.*]"
	prevLabel := "[prev]"
	gearLabel := "[⚙]"

	rightPieces := []struct {
		kind   headerHitKind
		label  string
		active bool
	}{
		{kind: hitPreview, label: prevLabel, active: m.dirPreview},
		{kind: hitDotfiles, label: dotLabel, active: m.opts.Dotfiles},
		{kind: hitSort, label: sortLabel, active: m.opts.SortBy != "" || m.opts.Reverse},
		{kind: hitSettings, label: gearLabel, active: m.modal == modalSettings},
	}

	rightWidth := ansi.StringWidth(prevLabel) + 1 + ansi.StringWidth(dotLabel) + 1 + ansi.StringWidth(sortLabel) + 1 + ansi.StringWidth(gearLabel)
	showRight := width >= rightWidth+14

	availLeft := width
	if showRight {
		availLeft = width - rightWidth - 1
	}

	var leftParts []headerPiece
	leftWidth := 0

	if m.cwd != "/" {
		upLabel := "[↑]"
		if ansi.StringWidth(upLabel)+2 <= availLeft {
			leftParts = append(leftParts,
				headerPiece{text: upLabel, kind: hitUp, active: false, hitIdx: 0},
				headerPiece{text: " ", hitIdx: -1},
			)
			leftWidth += ansi.StringWidth(upLabel) + 1
		}
	}

	segs := buildBreadcrumbSegments(m.cwd)
	sep := " › "
	sepW := ansi.StringWidth(sep)

	// Determine how many trailing segments fit alongside the root segment.
	visible := fitBreadcrumbSegments(segs, availLeft-leftWidth, sepW)
	for i, seg := range visible {
		if i > 0 {
			leftParts = append(leftParts, headerPiece{text: sep, hitIdx: -1})
			leftWidth += sepW
		}
		if seg.path == "" {
			// Collapsed ellipsis segment (non-clickable).
			leftParts = append(leftParts, headerPiece{text: seg.label, hitIdx: -1})
			leftWidth += ansi.StringWidth(seg.label)
			continue
		}
		isCurrent := i == len(visible)-1
		leftParts = append(leftParts, headerPiece{
			text:   seg.label,
			kind:   hitCrumb,
			active: isCurrent,
			hitIdx: 1, // placeholder, resolved below
		})
		// Store path temporarily via hit creation below.
		_ = seg.path
		leftWidth += ansi.StringWidth(seg.label)
	}

	// Build final pieces and compute exact X coordinates.
	x := 0
	var pieces []headerPiece
	var hits []headerHit

	segClickIdx := 0
	var clickablePaths []string
	if m.cwd != "/" {
		clickablePaths = append(clickablePaths, filepath.Dir(m.cwd))
	}
	for _, seg := range visible {
		if seg.path != "" {
			clickablePaths = append(clickablePaths, seg.path)
		}
	}

	for _, p := range leftParts {
		pw := ansi.StringWidth(p.text)
		if p.hitIdx >= 0 {
			hIdx := len(hits)
			path := ""
			if segClickIdx < len(clickablePaths) {
				path = clickablePaths[segClickIdx]
				segClickIdx++
			}
			hits = append(hits, headerHit{
				Kind:   p.kind,
				Path:   path,
				Label:  p.text,
				StartX: x,
				EndX:   x + pw,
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
				EndX:   x + pw,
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

func (m *Model) handleMouse(msg tea.MouseMsg) tea.Cmd {
	if m.modal != modalNone {
		return m.handleModalMouse(msg)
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
		if msg.Y == 0 {
			m.hoverRow = -1
			m.hoverCrumb = m.hitTestHeader(msg.X)
		} else if msg.Y >= m.headerLines() && msg.Y < m.headerLines()+m.listHeight() {
			m.hoverCrumb = -1
			rowIdx := m.offset + (msg.Y - m.headerLines())
			if rowIdx >= 0 && rowIdx < len(m.rows) {
				m.hoverRow = rowIdx
			} else {
				m.hoverRow = -1
			}
		} else {
			m.hoverCrumb = -1
			m.hoverRow = -1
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

	// Header bar clicks (breadcrumbs, up button, dotfiles/sort pills).
	if msg.Y == 0 {
		hIdx := m.hitTestHeader(msg.X)
		if hIdx < 0 {
			return nil
		}
		hit := m.headerHits[hIdx]
		switch hit.Kind {
		case hitUp, hitCrumb:
			if (msg.Button == tea.MouseButtonLeft && msg.Ctrl) || msg.Button == tea.MouseButtonRight {
				return m.copyPath(hit.Path)
			}
			if msg.Button == tea.MouseButtonLeft {
				return m.navigateTo(hit.Path, true, "")
			}
		case hitPreview:
			if msg.Button == tea.MouseButtonLeft {
				return m.toggleDirPreview()
			}
		case hitDotfiles:
			if msg.Button == tea.MouseButtonLeft {
				m.opts.Dotfiles = !m.opts.Dotfiles
				m.persistPrefs()
				return m.reloadCwdPreserveSelection()
			}
		case hitSort:
			if msg.Button == tea.MouseButtonLeft {
				switch m.opts.SortBy {
				case "":
					m.opts.SortBy = "size"
				case "size":
					m.opts.SortBy = "extension"
				default:
					m.opts.SortBy = ""
				}
				m.persistPrefs()
				return m.reloadCwdPreserveSelection()
			}
			if msg.Button == tea.MouseButtonRight {
				m.opts.Reverse = !m.opts.Reverse
				m.persistPrefs()
				return m.reloadCwdPreserveSelection()
			}
		case hitSettings:
			if msg.Button == tea.MouseButtonLeft {
				m.modal = modalSettings
				return nil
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
		if row.Kind == RowMore {
			m.cursor = rowIdx
			m.lastClickPath = ""
			m.expandState[row.ParentDir] = expandFull
			m.rebuildRows()
			return nil
		}

		if row.Kind == RowEntry && row.IsDir && row.Depth == 0 && msg.X < row.ChevronEndX {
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
	}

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

	if m.filterActive {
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
			}
			return nil
		case tea.KeyUp:
			m.moveCursor(-1)
			return nil
		case tea.KeyDown:
			m.moveCursor(1)
			return nil
		case tea.KeyRunes:
			m.filter += string(msg.Runes)
			m.rebuildRows()
			m.selectFirstEntry()
			return nil
		case tea.KeySpace:
			m.filter += " "
			m.rebuildRows()
			m.selectFirstEntry()
			return nil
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
				if row.Depth == 0 && m.expandState[row.Path] == expandCollapsed {
					return m.toggleExpand(row.Path)
				}
				return m.navigateTo(row.Path, true, "")
			}
			return m.activateRow(m.cursor)
		}

	case "left", "h":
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

	case "backspace", "-":
		if m.cwd != "/" {
			return m.navigateTo(filepath.Dir(m.cwd), true, m.cwd)
		}

	case "alt+left", "[":
		return m.goHistoryBack()
	case "alt+right", "]":
		return m.goHistoryForward()

	case " ", "tab":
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
		switch m.opts.SortBy {
		case "":
			m.opts.SortBy = "size"
		case "size":
			m.opts.SortBy = "extension"
		default:
			m.opts.SortBy = ""
		}
		m.persistPrefs()
		return m.reloadCwdPreserveSelection()

	case "r":
		m.opts.Reverse = !m.opts.Reverse
		m.persistPrefs()
		return m.reloadCwdPreserveSelection()

	case "p":
		return m.toggleDirPreview()

	case ",":
		m.modal = modalSettings

	case "?":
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

	// 2. Optional filter bar
	if m.filterActive || m.filter != "" {
		b.WriteString(m.renderFilterBar())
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
			if p.text == " › " || p.text == "…" {
				b.WriteString(styleCrumbSep.Render(p.text))
			} else {
				b.WriteString(styleHeaderBar.Render(p.text))
			}
			continue
		}

		isHover := p.hitIdx == m.hoverCrumb
		switch p.kind {
		case hitUp, hitCrumb:
			switch {
			case isHover:
				b.WriteString(styleCrumbHover.Render(p.text))
			case p.active:
				b.WriteString(styleCrumbCurrent.Render(p.text))
			default:
				b.WriteString(styleCrumb.Render(p.text))
			}
		case hitPreview, hitDotfiles, hitSort, hitSettings:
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

func (m Model) renderFilterBar() string {
	cursorStr := ""
	if m.filterActive {
		cursorStr = "█"
	}
	count := len(m.rows)
	if len(m.rows) > 0 && m.rows[0].Kind == RowParent {
		count--
	}
	if count == 1 && len(m.rows) > 0 && m.rows[len(m.rows)-1].Kind == RowEmpty {
		count = 0
	}
	left := fmt.Sprintf("/ %s%s", m.filter, cursorStr)
	right := fmt.Sprintf("%d matches   Esc Clear", count)
	leftStyled := styleFilterBar.Render(left)
	rightStyled := styleHintBar.Render(fmt.Sprintf("%d matches   ", count)) + hintItem("Esc", "Clear")

	lw := ansi.StringWidth(left)
	rw := ansi.StringWidth(right)
	if lw+rw+2 <= m.width {
		return leftStyled + strings.Repeat(" ", m.width-lw-rw) + rightStyled
	}
	return ansi.Truncate(leftStyled, m.width, "...")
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

func (m Model) renderFooter() string {
	var line1 string
	if m.toastText != "" {
		if m.toastIsErr {
			line1 = styleToastError.Render("✗ " + ansi.Truncate(m.toastText, maxInt(1, m.width-2), "..."))
		} else {
			line1 = styleToastSuccess.Render("✓ " + ansi.Truncate(m.toastText, maxInt(1, m.width-2), "..."))
		}
	} else {
		meta := m.getSelectedMetadata()
		if meta == "" {
			line1 = styleFooterPath.Render(m.cwd)
		} else {
			idx := strings.LastIndex(meta, "  [")
			if idx > 0 {
				pathPart := meta[:idx]
				badgePart := meta[idx:]
				bw := ansi.StringWidth(badgePart)
				avail := m.width - bw
				if avail > 6 {
					line1 = styleFooterPath.Render(ansi.Truncate(pathPart, avail, "...")) + styleFooterMeta.Render(badgePart)
				} else {
					line1 = styleFooterPath.Render(ansi.Truncate(meta, m.width, "..."))
				}
			} else {
				line1 = styleFooterPath.Render(ansi.Truncate(meta, m.width, "..."))
			}
		}
	}

	if lw := ansi.StringWidth(line1); lw < m.width {
		line1 += strings.Repeat(" ", m.width-lw)
	}

	if m.footerLines() == 1 {
		return line1
	}

	return line1 + "\n" + strings.Join(m.hintLines(), "\n")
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
