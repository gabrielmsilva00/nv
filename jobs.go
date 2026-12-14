package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"time"
	"unicode"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
)

const (
	maxVisibleJobs   = 3
	jobRefreshPeriod = 250 * time.Millisecond
	jobTailBytes     = 4096
)

var (
	styleJobRunning = lipgloss.NewStyle().Foreground(lipgloss.Color("#F1FA8C")).Bold(true)
	styleCmdCursor  = lipgloss.NewStyle().Foreground(lipgloss.Color("#282A36")).Background(lipgloss.Color("#F1FA8C")).Bold(true)
	spinnerFrames   = []string{"⠋", "⠙", "⠹", "⠸", "⠼", "⠴", "⠦", "⠧", "⠇", "⠏"}
)

// job is a shell command running (or finished) in the background. Its
// combined stdout/stderr goes to logPath so the full output stays viewable.
// Fields other than proc are only touched from Update, never from goroutines.
type job struct {
	id       int
	command  string
	dir      string
	logPath  string
	proc     *exec.Cmd
	started  time.Time
	ended    time.Time
	done     bool
	exitCode int // -1 when killed by a signal
	last     string
}

type jobDoneMsg struct {
	id       int
	exitCode int
}

type jobTickMsg struct{}

type jobViewedMsg struct{ err error }

type sudoAuthDoneMsg struct {
	err        error
	fromTTY    bool
	displayCmd string
	execCmd    string
	dir        string
}

type elevationMethod int

const (
	elevNone elevationMethod = iota
	elevSudoCached
	elevSudoAskpass
	elevPkexec
	elevSudoTTY
)

type privEnv struct {
	isRoot     bool
	sudoCached bool
	hasSudo    bool
	hasPkexec  bool
	hasGUI     bool
	hasAskpass bool
}

func detectPrivEnv() privEnv {
	if runtime.GOOS == "windows" {
		return privEnv{}
	}
	isRoot := isRootUser()
	_, sudoErr := exec.LookPath("sudo")
	_, pkexecErr := exec.LookPath("pkexec")
	hasGUI := os.Getenv("WAYLAND_DISPLAY") != "" || os.Getenv("DISPLAY") != ""
	hasAskpass := strings.TrimSpace(os.Getenv("SUDO_ASKPASS")) != ""

	cached := isRoot
	if !isRoot && sudoErr == nil {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		cached = exec.CommandContext(ctx, "sudo", "-n", "true").Run() == nil
	}
	return privEnv{
		isRoot:     isRoot,
		sudoCached: cached,
		hasSudo:    sudoErr == nil,
		hasPkexec:  pkexecErr == nil,
		hasGUI:     hasGUI,
		hasAskpass: hasAskpass,
	}
}

func resolveElevation(env privEnv) elevationMethod {
	return resolveElevationWithPref("auto", env)
}

func resolveElevationWithPref(pref string, env privEnv) elevationMethod {
	if env.isRoot {
		return elevNone
	}
	if env.sudoCached && pref != "pkexec" {
		return elevSudoCached
	}
	if (pref == "auto" || pref == "sudo" || pref == "") && env.hasSudo && env.hasAskpass {
		return elevSudoAskpass
	}
	if (pref == "auto" || pref == "pkexec" || pref == "") && env.hasGUI && env.hasPkexec {
		return elevPkexec
	}
	if env.hasSudo {
		return elevSudoTTY
	}
	if env.hasPkexec {
		return elevPkexec
	}
	return elevSudoTTY
}

// splitLeadingSudo detects commands that begin with `sudo ` (unless already `-n`)
// and returns the remainder to execute elevated.
func splitLeadingSudo(command string) (string, bool) {
	trimmed := strings.TrimSpace(command)
	if !strings.HasPrefix(trimmed, "sudo ") && !strings.HasPrefix(trimmed, "sudo\t") {
		return "", false
	}
	rest := strings.TrimSpace(trimmed[len("sudo"):])
	if rest == "" || strings.HasPrefix(rest, "-n ") || strings.HasPrefix(rest, "-n\t") || rest == "-n" {
		return "", false
	}
	if strings.HasPrefix(rest, "-- ") || strings.HasPrefix(rest, "--\t") {
		rest = strings.TrimSpace(rest[2:])
	}
	if rest == "" {
		return "", false
	}
	return rest, true
}

func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

func shellQuoteIfNeeded(s string) string {
	if s == "" {
		return "''"
	}
	if !strings.ContainsAny(s, " \t\n\"'\\$`!*?()[]{}|&;<>~") {
		return s
	}
	return shellQuote(s)
}

// rewriteSudoForPkexec wraps inner in a single pkexec sh -c call that preserves dir,
// opening the native OS Polkit dialog without leaving nv or touching the password.
func rewriteSudoForPkexec(inner, dir string) string {
	script := "cd " + shellQuote(dir) + " && " + inner
	return "pkexec sh -c " + shellQuote(script)
}

func runSudoAskpassValidate(ctx context.Context) error {
	sudoPath, err := exec.LookPath("sudo")
	if err != nil {
		return err
	}
	return exec.CommandContext(ctx, sudoPath, "-A", "-v").Run()
}

// startJob runs command through the user's shell in dir, detached from the
// TUI's stdin and in its own process group so it can be killed as a whole.
func startJob(id int, command, dir string, now time.Time) (*job, error) {
	return startJobExec(id, command, command, dir, now)
}

func createJobLogFile() (*os.File, error) {
	if f, err := os.CreateTemp("", "nv-job-*.log"); err == nil {
		return f, nil
	}
	if prefix := os.Getenv("PREFIX"); prefix != "" {
		tmpDir := filepath.Join(prefix, "tmp")
		_ = os.MkdirAll(tmpDir, 0o755)
		if f, err := os.CreateTemp(tmpDir, "nv-job-*.log"); err == nil {
			return f, nil
		}
	}
	if cacheDir, err := os.UserCacheDir(); err == nil {
		tmpDir := filepath.Join(cacheDir, "nv", "tmp")
		_ = os.MkdirAll(tmpDir, 0o755)
		return os.CreateTemp(tmpDir, "nv-job-*.log")
	}
	return os.CreateTemp(".", ".nv-job-*.log")
}

func startJobExec(id int, displayCmd, execCmd, dir string, now time.Time) (*job, error) {
	log, err := createJobLogFile()
	if err != nil {
		return nil, err
	}
	defer log.Close() // the child keeps its own descriptor

	var cmd *exec.Cmd
	if runtime.GOOS == "windows" {
		cmd = exec.Command("cmd", "/c", execCmd)
	} else {
		shell := os.Getenv("SHELL")
		if shell == "" {
			shell = "sh"
		}
		cmd = exec.Command(shell, "-c", execCmd)
	}
	cmd.Dir = dir
	cmd.Stdout = log
	cmd.Stderr = log
	setDetachedProcessGroup(cmd)
	if err := cmd.Start(); err != nil {
		os.Remove(log.Name())
		return nil, err
	}
	return &job{id: id, command: displayCmd, dir: dir, logPath: log.Name(), proc: cmd, started: now}, nil
}

func (j *job) waitCmd() tea.Cmd {
	return func() tea.Msg {
		code := 0
		if err := j.proc.Wait(); err != nil {
			code = -1
			var exitErr *exec.ExitError
			if errors.As(err, &exitErr) {
				code = exitErr.ExitCode()
			}
		}
		return jobDoneMsg{id: j.id, exitCode: code}
	}
}

func (j *job) kill() {
	if !j.done {
		killProcessGroup(j.proc)
	}
}

// refreshLast reads the log tail and keeps its last non-empty line.
func (j *job) refreshLast() {
	f, err := os.Open(j.logPath)
	if err != nil {
		return
	}
	defer f.Close()
	if info, err := f.Stat(); err == nil && info.Size() > jobTailBytes {
		_, _ = f.Seek(-jobTailBytes, io.SeekEnd)
	}
	buf, _ := io.ReadAll(f)
	lines := strings.Split(strings.ReplaceAll(string(buf), "\r", "\n"), "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		if l := strings.TrimSpace(ansi.Strip(lines[i])); l != "" {
			j.last = l
			return
		}
	}
}

func (j *job) readFullLog() string {
	b, err := os.ReadFile(j.logPath)
	if err != nil {
		return fmt.Sprintf("(unable to read log: %v)", err)
	}
	if len(b) == 0 {
		return "(no output yet)"
	}
	return strings.ReplaceAll(string(b), "\r\n", "\n")
}

func jobTickCmd() tea.Cmd {
	return tea.Tick(jobRefreshPeriod, func(time.Time) tea.Msg { return jobTickMsg{} })
}

// runCommand starts a job in the current directory and shows it on top of the panel.
// Commands starting with `sudo ` use zero-password elevation: cached sudo -> SUDO_ASKPASS
// -> native desktop pkexec dialog -> brief native `sudo -v` on /dev/tty.
func (m *Model) runCommand(command string) tea.Cmd {
	inner, isSudo := splitLeadingSudo(command)
	if !isSudo {
		return m.startJobNow(command, command, m.cwd)
	}

	env := m.privEnvFn()
	switch resolveElevationWithPref(m.authPref, env) {
	case elevNone:
		return m.startJobNow(command, command, m.cwd)
	case elevSudoCached:
		return m.startJobNow(command, "sudo -n "+inner, m.cwd)
	case elevPkexec:
		return m.startJobNow(command, rewriteSudoForPkexec(inner, m.cwd), m.cwd)
	case elevSudoAskpass:
		askFn := m.sudoAskpassFn
		dir := m.cwd
		return tea.Batch(
			m.showToast("Authenticating via SUDO_ASKPASS...", false),
			func() tea.Msg {
				ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
				defer cancel()
				return sudoAuthDoneMsg{
					err:        askFn(ctx),
					fromTTY:    false,
					displayCmd: command,
					execCmd:    "sudo -n " + inner,
					dir:        dir,
				}
			},
		)
	default: // elevSudoTTY
		sudoPath, err := exec.LookPath("sudo")
		if err != nil {
			return m.showToast("sudo not found in PATH", true)
		}
		dir := m.cwd
		execCmd := tea.ExecProcess(exec.Command(sudoPath, "-v"), func(err error) tea.Msg {
			return sudoAuthDoneMsg{
				err:        err,
				fromTTY:    true,
				displayCmd: command,
				execCmd:    "sudo -n " + inner,
				dir:        dir,
			}
		})
		return tea.Sequence(tea.DisableMouse, execCmd)
	}
}

func (m *Model) startJobNow(displayCmd, execCmd, dir string) tea.Cmd {
	m.jobSeq++
	j, err := startJobExec(m.jobSeq, displayCmd, execCmd, dir, m.nowFn())
	if err != nil {
		return m.showToast("Run failed: "+err.Error(), true)
	}
	m.jobs = append([]*job{j}, m.jobs...)
	m.jobOffset = 0
	cmds := []tea.Cmd{j.waitCmd()}
	if !m.jobTicking {
		m.jobTicking = true
		cmds = append(cmds, jobTickCmd())
	}
	return tea.Batch(cmds...)
}

func (m *Model) handleJobTick() tea.Cmd {
	running := false
	for _, j := range m.jobs {
		if !j.done {
			j.refreshLast()
			running = true
		}
	}
	m.spinnerIdx = (m.spinnerIdx + 1) % len(spinnerFrames)
	m.jobTicking = running
	if running {
		return jobTickCmd()
	}
	return nil
}

func (m *Model) handleJobDone(msg jobDoneMsg) tea.Cmd {
	for _, j := range m.jobs {
		if j.id != msg.id {
			continue
		}
		j.done = true
		j.exitCode = msg.exitCode
		j.ended = m.nowFn()
		j.refreshLast()
		if m.modal == modalLog && m.logJobID == j.id {
			m.refreshLogLines(j)
		}
		if j.dir == m.cwd {
			// The command may have created, renamed, or removed entries here.
			return m.reloadCwdPreserveSelection()
		}
	}
	return nil
}

// viewJobOutput pages the job's full log with less when available, or opens
// nv's inline scrollable log modal (cross-platform fallback including Windows).
func (m *Model) viewJobOutput(j *job) tea.Cmd {
	if runtime.GOOS != "windows" {
		if pager, err := exec.LookPath("less"); err == nil {
			// -+F/-+X override a user LESS=-F (quit on short output) and -X (no alt screen).
			view := tea.ExecProcess(exec.Command(pager, "-R", "-+F", "-+X", "+G", j.logPath), func(err error) tea.Msg {
				return jobViewedMsg{err: err}
			})
			return tea.Sequence(tea.DisableMouse, view)
		}
	}
	m.openLogModal(j)
	return nil
}

// killOrDismissJob stops a running job, or removes a finished one from the panel.
func (m *Model) killOrDismissJob(idx int) tea.Cmd {
	j := m.jobs[idx]
	if !j.done {
		j.kill()
		return m.showToast("Stopping: "+j.command, false)
	}
	os.Remove(j.logPath)
	m.jobs = append(m.jobs[:idx], m.jobs[idx+1:]...)
	m.scrollJobs(0)
	return nil
}

// stopJobs kills running jobs and deletes all logs; called once nv exits.
func (m Model) stopJobs() {
	for _, j := range m.jobs {
		j.kill()
		os.Remove(j.logPath)
	}
}

func (m *Model) scrollJobs(delta int) {
	maxOff := maxInt(0, len(m.jobs)-maxVisibleJobs)
	m.jobOffset = min(maxOff, maxInt(0, m.jobOffset+delta))
}

func (m *Model) visibleJobCount() int {
	return min(maxVisibleJobs, len(m.jobs)-m.jobOffset)
}

// jobPanelLines counts job lines, the "more" scroll line, and the command prompt.
func (m *Model) jobPanelLines() int {
	n := m.visibleJobCount()
	if len(m.jobs) > maxVisibleJobs {
		n++
	}
	if m.cmdActive {
		n++
	}
	return n
}

func (m *Model) jobPanelTop() int {
	return m.headerLines() + m.listHeight()
}

// handleJobPanelMouse handles events on panel line `line`: click shows the
// output, right-click kills/dismisses, wheel or clicking "more" scrolls.
func (m *Model) handleJobPanelMouse(msg tea.MouseMsg, line int) tea.Cmd {
	switch msg.Button {
	case tea.MouseButtonWheelUp:
		m.scrollJobs(-1)
		return nil
	case tea.MouseButtonWheelDown:
		m.scrollJobs(1)
		return nil
	}
	if msg.Action != tea.MouseActionPress {
		return nil
	}
	vis := m.visibleJobCount()
	switch {
	case line < vis:
		idx := m.jobOffset + line
		switch msg.Button {
		case tea.MouseButtonLeft:
			return m.viewJobOutput(m.jobs[idx])
		case tea.MouseButtonRight:
			return m.killOrDismissJob(idx)
		}
	case line == vis && len(m.jobs) > maxVisibleJobs && msg.Button == tea.MouseButtonLeft:
		if m.jobOffset+maxVisibleJobs >= len(m.jobs) {
			m.jobOffset = 0
		} else {
			m.scrollJobs(maxVisibleJobs)
		}
	}
	return nil
}

func (m *Model) openCommandPrompt() {
	m.cmdActive = true
	m.cmdInput = ""
	m.cmdCursor = 0
	m.cmdHistIdx = -1
	m.cmdDraft = ""
}

func (m *Model) cmdInsertAtCursor(text string) {
	runes := []rune(m.cmdInput)
	ins := []rune(text)
	if m.cmdCursor < 0 {
		m.cmdCursor = 0
	}
	if m.cmdCursor > len(runes) {
		m.cmdCursor = len(runes)
	}
	out := make([]rune, 0, len(runes)+len(ins))
	out = append(out, runes[:m.cmdCursor]...)
	out = append(out, ins...)
	out = append(out, runes[m.cmdCursor:]...)
	m.cmdInput = string(out)
	m.cmdCursor += len(ins)
}

func (m *Model) cmdCompleteEntry() tea.Cmd {
	runes := []rune(m.cmdInput)
	if m.cmdCursor > len(runes) {
		m.cmdCursor = len(runes)
	}
	// Find start of current whitespace-delimited token before cursor.
	tokStart := m.cmdCursor
	for tokStart > 0 && !unicode.IsSpace(runes[tokStart-1]) {
		tokStart--
	}
	prefix := string(runes[tokStart:m.cmdCursor])
	cleanPrefix := strings.TrimPrefix(strings.TrimPrefix(prefix, "'"), `"`)

	var matches []Entry
	for _, e := range m.entries {
		if strings.HasPrefix(e.Name, cleanPrefix) {
			matches = append(matches, e)
		}
	}
	if len(matches) == 0 {
		return nil
	}
	sort.Slice(matches, func(i, j int) bool { return matches[i].Name < matches[j].Name })

	var replacement string
	if len(matches) == 1 {
		name := matches[0].Name
		if matches[0].IsDir {
			name += "/"
		}
		replacement = shellQuoteIfNeeded(name)
		if !matches[0].IsDir {
			replacement += " "
		}
	} else {
		common := matches[0].Name
		for _, mEntry := range matches[1:] {
			common = longestCommonPrefix(common, mEntry.Name)
		}
		if len(common) <= len(cleanPrefix) {
			names := make([]string, 0, min(5, len(matches)))
			for i := 0; i < len(matches) && i < 5; i++ {
				names = append(names, matches[i].Name)
			}
			more := ""
			if len(matches) > 5 {
				more = fmt.Sprintf(" (+%d)", len(matches)-5)
			}
			return m.showToast("Matches: "+strings.Join(names, ", ")+more, false)
		}
		replacement = shellQuoteIfNeeded(common)
	}

	repRunes := []rune(replacement)
	out := make([]rune, 0, len(runes)-(m.cmdCursor-tokStart)+len(repRunes))
	out = append(out, runes[:tokStart]...)
	out = append(out, repRunes...)
	out = append(out, runes[m.cmdCursor:]...)
	m.cmdInput = string(out)
	m.cmdCursor = tokStart + len(repRunes)
	return nil
}

func longestCommonPrefix(a, b string) string {
	ra, rb := []rune(a), []rune(b)
	n := min(len(ra), len(rb))
	i := 0
	for i < n && ra[i] == rb[i] {
		i++
	}
	return string(ra[:i])
}

func (m *Model) handleCommandKey(msg tea.KeyMsg) tea.Cmd {
	runes := []rune(m.cmdInput)
	if m.cmdCursor > len(runes) {
		m.cmdCursor = len(runes)
	}

	// Check named modifier combos first.
	switch msg.String() {
	case "ctrl+left", "alt+b":
		pos := m.cmdCursor
		for pos > 0 && unicode.IsSpace(runes[pos-1]) {
			pos--
		}
		for pos > 0 && !unicode.IsSpace(runes[pos-1]) {
			pos--
		}
		m.cmdCursor = pos
		return nil
	case "ctrl+right", "alt+f":
		pos := m.cmdCursor
		for pos < len(runes) && !unicode.IsSpace(runes[pos]) {
			pos++
		}
		for pos < len(runes) && unicode.IsSpace(runes[pos]) {
			pos++
		}
		m.cmdCursor = pos
		return nil
	case "ctrl+f":
		if m.cursor >= 0 && m.cursor < len(m.rows) {
			row := m.rows[m.cursor]
			if row.Kind != RowEmpty && row.Kind != RowMore && row.Name != "" {
				m.cmdInsertAtCursor(shellQuoteIfNeeded(row.Name) + " ")
			}
		}
		return nil
	case "ctrl+p":
		if m.cursor >= 0 && m.cursor < len(m.rows) {
			row := m.rows[m.cursor]
			if row.Kind != RowEmpty && row.Kind != RowMore && row.Path != "" {
				m.cmdInsertAtCursor(shellQuoteIfNeeded(row.Path) + " ")
			}
		}
		return nil
	}

	switch msg.Type {
	case tea.KeyEsc:
		m.cmdActive = false
		m.cmdInput = ""
		m.cmdCursor = 0
		m.cmdHistIdx = -1
		m.cmdDraft = ""
	case tea.KeyEnter:
		command := strings.TrimSpace(m.cmdInput)
		m.cmdActive = false
		m.cmdInput = ""
		m.cmdCursor = 0
		m.cmdHistIdx = -1
		m.cmdDraft = ""
		if command != "" {
			m.cmdHistory = appendCmdHistory(m.cmdHistory, command)
			m.persistPrefs()
			return m.runCommand(command)
		}
	case tea.KeyLeft:
		if m.cmdCursor > 0 {
			m.cmdCursor--
		}
	case tea.KeyRight:
		if m.cmdCursor < len(runes) {
			m.cmdCursor++
		}
	case tea.KeyHome, tea.KeyCtrlA:
		m.cmdCursor = 0
	case tea.KeyEnd, tea.KeyCtrlE:
		m.cmdCursor = len(runes)
	case tea.KeyUp:
		if len(m.cmdHistory) == 0 {
			return nil
		}
		if m.cmdHistIdx == -1 {
			m.cmdDraft = m.cmdInput
			m.cmdHistIdx = len(m.cmdHistory) - 1
		} else if m.cmdHistIdx > 0 {
			m.cmdHistIdx--
		}
		m.cmdInput = m.cmdHistory[m.cmdHistIdx]
		m.cmdCursor = len([]rune(m.cmdInput))
	case tea.KeyDown:
		if m.cmdHistIdx == -1 {
			return nil
		}
		if m.cmdHistIdx < len(m.cmdHistory)-1 {
			m.cmdHistIdx++
			m.cmdInput = m.cmdHistory[m.cmdHistIdx]
		} else {
			m.cmdHistIdx = -1
			m.cmdInput = m.cmdDraft
		}
		m.cmdCursor = len([]rune(m.cmdInput))
	case tea.KeyTab:
		return m.cmdCompleteEntry()
	case tea.KeyBackspace:
		if m.cmdCursor > 0 {
			out := append(runes[:m.cmdCursor-1], runes[m.cmdCursor:]...)
			m.cmdInput = string(out)
			m.cmdCursor--
		}
	case tea.KeyDelete, tea.KeyCtrlD:
		if m.cmdCursor < len(runes) {
			out := append(runes[:m.cmdCursor], runes[m.cmdCursor+1:]...)
			m.cmdInput = string(out)
		}
	case tea.KeyCtrlW:
		pos := m.cmdCursor
		for pos > 0 && unicode.IsSpace(runes[pos-1]) {
			pos--
		}
		for pos > 0 && !unicode.IsSpace(runes[pos-1]) {
			pos--
		}
		if pos < m.cmdCursor {
			out := append(runes[:pos], runes[m.cmdCursor:]...)
			m.cmdInput = string(out)
			m.cmdCursor = pos
		}
	case tea.KeyCtrlU:
		m.cmdInput = string(runes[m.cmdCursor:])
		m.cmdCursor = 0
	case tea.KeyCtrlK:
		m.cmdInput = string(runes[:m.cmdCursor])
	case tea.KeySpace:
		m.cmdInsertAtCursor(" ")
	case tea.KeyRunes:
		m.cmdInsertAtCursor(string(msg.Runes))
	}
	return nil
}

func (m Model) renderCmdInput() string {
	runes := []rune(m.cmdInput)
	pos := m.cmdCursor
	if pos < 0 {
		pos = 0
	}
	if pos > len(runes) {
		pos = len(runes)
	}
	before := string(runes[:pos])
	if pos == len(runes) {
		return styleFilterBar.Render("$ " + before + "█")
	}
	under := string(runes[pos : pos+1])
	after := string(runes[pos+1:])
	return styleFilterBar.Render("$ "+before) + styleCmdCursor.Render(under) + styleFilterBar.Render(after)
}

func (m Model) renderJobPanel() []string {
	var lines []string
	vis := m.visibleJobCount()
	for i := 0; i < vis; i++ {
		line := m.renderJobLine(m.jobs[m.jobOffset+i])
		if m.hoverJobLine == i {
			lines = append(lines, renderHighlightedLine(line, m.width, hoverBgSeq))
		} else {
			lines = append(lines, padLine(line, m.width))
		}
	}
	if len(m.jobs) > maxVisibleJobs {
		more := fmt.Sprintf("··· Jobs %d–%d of %d · Scroll for more", m.jobOffset+1, m.jobOffset+vis, len(m.jobs))
		lines = append(lines, padLine(styleMoreRow.Render(more), m.width))
	}
	if m.cmdActive {
		left := m.renderCmdInput()
		right := hintItem("↑↓", "Hist") + "  " + hintItem("Tab", "Comp") + "  " + hintItem("^F", "File") + "  " + hintItem("⏎", "Run") + "  " + hintItem("Esc", "Cancel")
		if ansi.StringWidth(left)+ansi.StringWidth(right)+2 > m.width {
			right = hintItem("⏎", "Run in "+filepath.Base(m.cwd)) + "  " + hintItem("Esc", "Cancel")
		}
		gap := m.width - ansi.StringWidth(left) - ansi.StringWidth(right)
		if gap >= 2 {
			left += strings.Repeat(" ", gap) + right
		}
		lines = append(lines, padLine(left, m.width))
	}
	return lines
}

func (m Model) renderJobLine(j *job) string {
	var status, meta string
	switch {
	case !j.done:
		status = styleJobRunning.Render(spinnerFrames[m.spinnerIdx])
		meta = m.nowFn().Sub(j.started).Round(time.Second).String()
	case j.exitCode == 0:
		status = styleToastSuccess.Render("✓")
		meta = j.ended.Sub(j.started).Round(time.Second).String()
	case j.exitCode < 0:
		status = styleToastError.Render("✗")
		meta = "killed"
	default:
		status = styleToastError.Render("✗")
		meta = fmt.Sprintf("exit %d", j.exitCode)
	}
	if j.dir != m.cwd {
		meta = filepath.Base(j.dir) + " · " + meta
	}
	line := status + " " + styleFooterPath.Render(j.command) + styleFooterMeta.Render("  "+meta)
	if j.last != "" {
		line += styleFooterMeta.Render("  │ ") + j.last
	}
	return line
}

// padLine truncates s to width cells and pads it with spaces to fill the row.
func padLine(s string, width int) string {
	s = TruncateANSI("", s, width)
	if w := ansi.StringWidth(s); w < width {
		s += strings.Repeat(" ", width-w)
	}
	return s
}
