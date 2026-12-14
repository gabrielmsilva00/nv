package main

import (
	"fmt"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
)

type modalKind int

const (
	modalNone modalKind = iota
	modalSettings
	modalHelp
	modalLog
)

type modalAction int

const (
	modalActNone modalAction = iota
	modalActClose
	modalActResetDefaults
	modalActLogCopy
)

type modalButton struct {
	label   string
	action  modalAction
	primary bool
	danger  bool
	startX  int
	endX    int
}

type modalSpec struct {
	title           string
	lines           []string
	buttons         []modalButton
	selectableStart int // index into lines, -1 if none
	selectableCount int
	selectedIdx     int

	boxX     int
	boxY     int
	boxW     int
	boxH     int
	innerW   int
	contentY int
	buttonsY int
}

const settingsItemCount = 8

var (
	styleModalBorder    = lipgloss.NewStyle().Foreground(lipgloss.Color("#BD93F9"))
	styleModalTitle     = lipgloss.NewStyle().Foreground(lipgloss.Color("#8BE9FD")).Bold(true)
	styleModalKey       = lipgloss.NewStyle().Foreground(lipgloss.Color("#BD93F9")).Bold(true)
	styleModalBtn       = lipgloss.NewStyle().Foreground(lipgloss.Color("#F8F8F2")).Background(lipgloss.Color("#44475A"))
	styleModalBtnHover  = lipgloss.NewStyle().Foreground(lipgloss.Color("#282A36")).Background(lipgloss.Color("#8BE9FD")).Bold(true)
	styleModalBtnPrim   = lipgloss.NewStyle().Foreground(lipgloss.Color("#282A36")).Background(lipgloss.Color("#50FA7B")).Bold(true)
	styleModalBtnDanger = lipgloss.NewStyle().Foreground(lipgloss.Color("#F8F8F2")).Background(lipgloss.Color("#FF5555")).Bold(true)
)

func boolPill(on bool) string {
	if on {
		return styleToastSuccess.Render("● ON ")
	}
	return styleFooterMeta.Render("○ OFF")
}

func (m Model) computeModalSpec() modalSpec {
	s := modalSpec{selectableStart: -1}

	boxW := min(maxInt(44, m.width-4), 84)
	if m.modal == modalLog {
		boxW = maxInt(44, m.width-4)
	}
	innerW := maxInt(30, boxW-6)
	s.boxW = boxW
	s.innerW = innerW

	switch m.modal {
	case modalSettings:
		s.title = "nv v" + version + " — Settings (saved automatically)"
		s.selectableStart = 0
		s.selectableCount = settingsItemCount
		s.selectedIdx = m.settingsIdx

		sortName := "name"
		if m.opts.SortBy != "" {
			sortName = m.opts.SortBy
		}
		authName := m.authPref
		if authName == "" {
			authName = "auto"
		}

		items := [settingsItemCount][3]string{
			{"Directory Previews", boolPill(m.dirPreview), "Auto-expand folder previews on navigation"},
			{"Show Hidden Files", boolPill(m.opts.Dotfiles), "Include dotfiles (.*)"},
			{"Sort By", styleCrumb.Render(fmt.Sprintf("%-9s", sortName)), "name / size / extension"},
			{"Reverse Sort", boolPill(m.opts.Reverse), "Invert sort direction"},
			{"Full Listing", boolPill(m.full), "Disable per-folder item capping"},
			{"Tree Depth (-f)", styleCrumb.Render(fmt.Sprintf("%-9d", m.depth)), "Recursion depth for full tree (1–6)"},
			{"Print Tree on Exit", boolPill(m.printOnExit), "Print static tree after quitting"},
			{"Sudo Elevation", styleCrumb.Render(fmt.Sprintf("%-9s", authName)), "auto / pkexec / sudo (zero-password)"},
		}

		for i, it := range items {
			marker := "  "
			if i == m.settingsIdx {
				marker = styleGutterSelected.Render("▸ ")
			}
			line := fmt.Sprintf("%s%-20s %s  %s", marker, styleFooterPath.Render(it[0]), it[1], styleFooterMeta.Render(it[2]))
			s.lines = append(s.lines, line)
		}

		s.buttons = []modalButton{
			{label: " ↺ Reset Defaults ", action: modalActResetDefaults, danger: true},
			{label: " Esc Close ", action: modalActClose, primary: true},
		}

	case modalHelp:
		s.title = "nv v" + version + " — Controls"
		s.lines = []string{
			styleModalKey.Render("Navigation & Mouse:"),
			"  ↑/↓, j/k, Wheel  Move selection · PgUp/PgDn · g/G top/bottom",
			"  Enter / Click    Enter folder or open file · Double-click opens file",
			"  Space / Tab      Expand or collapse selected folder preview",
			"  ←/→, h/l         Collapse/parent or expand/enter · Backspace parent",
			"  [ / ] / Alt+←/→  Directory history back / forward (or mouse side buttons)",
			"  Click ▾ / ▸      Toggle inline folder preview · Click breadcrumb to jump",
			"",
			styleModalKey.Render("View & Settings (Persisted):"),
			"  p / Click [prev] Toggle default directory previews ON/OFF",
			"  . / a / [.*]     Toggle hidden files (dotfiles)",
			"  s / r / [sort]   Cycle sort mode / reverse sort (right-click [sort])",
			"  , / Click [⚙]    Open Settings modal (all preferences saved to config.json)",
			"  /                Live filter (Enter locks, Esc clears)",
			"  y / Y / RightClk Copy absolute path / relative path · o / MidClk open",
			"",
			styleModalKey.Render("Command Prompt (t) & Background Jobs:"),
			"  t                Run shell command in current directory",
			"  ←/→, ^A/^E       Move cursor · ^W/^U/^K delete word/start/end",
			"  ↑/↓ · Tab        Persisted command history · Filename autocomplete",
			"  ^F / ^P          Insert selected filename / full path (shell-quoted)",
			"  Click job / L    View full output (less or inline log) · RightClk kill/dismiss",
		}
		s.buttons = []modalButton{
			{label: " Esc Close ", action: modalActClose, primary: true},
		}

	case modalLog:
		s.title = "Job Output Log"
		for _, j := range m.jobs {
			if j.id == m.logJobID {
				s.title = fmt.Sprintf("Job Log: %s", j.command)
				break
			}
		}
		vh := m.logViewportHeight()
		end := min(len(m.logLines), m.logScroll+vh)
		for i := m.logScroll; i < end; i++ {
			s.lines = append(s.lines, truncateModalText(ansi.Strip(m.logLines[i]), innerW))
		}
		if len(s.lines) == 0 {
			s.lines = append(s.lines, styleEmptyRow.Render("(no output)"))
		}
		s.buttons = []modalButton{
			{label: " y Copy Log ", action: modalActLogCopy},
			{label: " Esc Close ", action: modalActClose, primary: true},
		}
	}

	s.boxH = 8 + len(s.lines)
	s.boxX = maxInt(0, (m.width-s.boxW)/2)
	s.boxY = maxInt(0, (m.height-s.boxH)/2)
	s.contentY = s.boxY + 4
	s.buttonsY = s.boxY + 5 + len(s.lines)

	curX := s.boxX + 3
	for i := range s.buttons {
		w := ansi.StringWidth(s.buttons[i].label)
		s.buttons[i].startX = curX
		s.buttons[i].endX = curX + w
		curX += w + 2
	}
	return s
}

func truncateModalText(s string, maxCols int) string {
	if maxCols <= 0 || ansi.StringWidth(s) <= maxCols {
		return s
	}
	if maxCols == 1 {
		return "…"
	}
	return ansi.Truncate(s, maxCols, "…")
}

func (m Model) renderModalOverlay() string {
	s := m.computeModalSpec()
	innerBoxW := s.boxW - 2

	borderL := styleModalBorder.Render("│")
	borderR := styleModalBorder.Render("│")
	padLR := headerBgSeq + "  \x1b[0m"

	wrapBoxRow := func(innerContent, bgSeq string) string {
		if bgSeq == headerBgSeq {
			return borderL + renderHighlightedLine("  "+innerContent, innerBoxW, headerBgSeq) + borderR
		}
		return borderL + padLR + renderHighlightedLine(innerContent, s.innerW, bgSeq) + padLR + borderR
	}

	var boxRows []string
	boxRows = append(boxRows, styleModalBorder.Render("╭"+strings.Repeat("─", innerBoxW)+"╮"))
	boxRows = append(boxRows, wrapBoxRow("", headerBgSeq))
	boxRows = append(boxRows, wrapBoxRow(styleModalTitle.Render(s.title), headerBgSeq))
	boxRows = append(boxRows, wrapBoxRow("", headerBgSeq))

	for i, line := range s.lines {
		bg := headerBgSeq
		if s.selectableStart >= 0 && i >= s.selectableStart && i < s.selectableStart+s.selectableCount {
			itemIdx := i - s.selectableStart
			if itemIdx == s.selectedIdx {
				bg = selectedBgSeq
			} else if itemIdx == m.hoverModalRow {
				bg = hoverBgSeq
			}
		}
		boxRows = append(boxRows, wrapBoxRow(line, bg))
	}

	boxRows = append(boxRows, wrapBoxRow("", headerBgSeq))

	var btnBuf strings.Builder
	for i, btn := range s.buttons {
		if i > 0 {
			btnBuf.WriteString("  ")
		}
		var st lipgloss.Style
		switch {
		case i == m.hoverModalBtn:
			st = styleModalBtnHover
		case btn.danger:
			st = styleModalBtnDanger
		case btn.primary:
			st = styleModalBtnPrim
		default:
			st = styleModalBtn
		}
		btnBuf.WriteString(st.Render(btn.label))
	}
	if m.modal == modalLog && len(m.logLines) > 0 {
		vh := m.logViewportHeight()
		end := min(len(m.logLines), m.logScroll+vh)
		btnBuf.WriteString(styleFooterMeta.Render(fmt.Sprintf("  L%d-%d/%d", m.logScroll+1, end, len(m.logLines))))
	}
	boxRows = append(boxRows, wrapBoxRow(btnBuf.String(), headerBgSeq))
	boxRows = append(boxRows, wrapBoxRow("", headerBgSeq))
	boxRows = append(boxRows, styleModalBorder.Render("╰"+strings.Repeat("─", innerBoxW)+"╯"))

	leftMargin := strings.Repeat(" ", s.boxX)
	rightMargin := strings.Repeat(" ", maxInt(0, m.width-s.boxX-s.boxW))
	blankLine := strings.Repeat(" ", m.width)

	var out []string
	for y := 0; y < m.height; y++ {
		if y >= s.boxY && y < s.boxY+len(boxRows) {
			out = append(out, leftMargin+boxRows[y-s.boxY]+rightMargin)
		} else {
			out = append(out, blankLine)
		}
	}
	return strings.Join(out, "\n")
}

func (m *Model) closeModal() {
	m.hoverModalRow = -1
	m.hoverModalBtn = -1
	m.modal = modalNone
}

func (m *Model) handleModalKey(msg tea.KeyMsg) tea.Cmd {
	switch m.modal {
	case modalSettings:
		switch msg.String() {
		case "esc", "q", ",":
			m.closeModal()
		case "up", "k":
			if m.settingsIdx > 0 {
				m.settingsIdx--
			}
		case "down", "j":
			if m.settingsIdx < settingsItemCount-1 {
				m.settingsIdx++
			}
		case "enter", " ", "right", "l":
			return m.toggleSetting(m.settingsIdx, 1)
		case "left", "h":
			return m.toggleSetting(m.settingsIdx, -1)
		}
	case modalHelp:
		switch msg.String() {
		case "esc", "q", "?", "enter", " ":
			m.closeModal()
		}
	case modalLog:
		switch msg.String() {
		case "esc", "q":
			m.closeModal()
		case "up", "k":
			m.scrollLog(-1)
		case "down", "j":
			m.scrollLog(1)
		case "pgup":
			m.scrollLog(-12)
		case "pgdown":
			m.scrollLog(12)
		case "g", "home":
			m.logScroll = 0
		case "G", "end":
			m.logScroll = maxInt(0, len(m.logLines)-1)
		case "y", "c":
			if err := m.copyFn(strings.Join(m.logLines, "\n")); err != nil {
				return m.showToast("Copy failed: "+err.Error(), true)
			}
			return m.showToast("Copied full job log", false)
		}
	}
	return nil
}

func (m *Model) handleModalMouse(msg tea.MouseMsg) tea.Cmd {
	s := m.computeModalSpec()
	m.hoverModalRow = -1
	m.hoverModalBtn = -1

	if msg.Button == tea.MouseButtonWheelUp {
		switch m.modal {
		case modalLog:
			m.scrollLog(-3)
		case modalSettings:
			if m.settingsIdx > 0 {
				m.settingsIdx--
			}
		}
		return nil
	}
	if msg.Button == tea.MouseButtonWheelDown {
		switch m.modal {
		case modalLog:
			m.scrollLog(3)
		case modalSettings:
			if m.settingsIdx < settingsItemCount-1 {
				m.settingsIdx++
			}
		}
		return nil
	}

	insideBox := msg.X >= s.boxX && msg.X < s.boxX+s.boxW && msg.Y >= s.boxY && msg.Y < s.boxY+s.boxH
	if msg.Action == tea.MouseActionPress && (msg.Button == tea.MouseButtonRight || (msg.Button == tea.MouseButtonLeft && !insideBox)) {
		m.closeModal()
		return nil
	}
	if !insideBox {
		return nil
	}

	if s.selectableStart >= 0 && msg.X >= s.boxX+2 && msg.X < s.boxX+s.boxW-2 {
		relY := msg.Y - s.contentY
		if relY >= s.selectableStart && relY < s.selectableStart+s.selectableCount {
			itemIdx := relY - s.selectableStart
			m.hoverModalRow = itemIdx
			if msg.Action == tea.MouseActionPress && msg.Button == tea.MouseButtonLeft {
				m.settingsIdx = itemIdx
				return m.toggleSetting(itemIdx, 1)
			}
			return nil
		}
	}

	if msg.Y == s.buttonsY {
		for i, btn := range s.buttons {
			if msg.X >= btn.startX && msg.X < btn.endX {
				m.hoverModalBtn = i
				if msg.Action == tea.MouseActionPress && msg.Button == tea.MouseButtonLeft {
					return m.executeModalAction(btn.action)
				}
				break
			}
		}
	}
	return nil
}

func (m *Model) executeModalAction(act modalAction) tea.Cmd {
	switch act {
	case modalActClose:
		m.closeModal()
	case modalActResetDefaults:
		def := DefaultPrefs()
		m.dirPreview = def.DirPreview
		m.opts.Dotfiles = def.Dotfiles
		m.opts.SortBy = def.SortBy
		m.opts.Reverse = def.Reverse
		m.full = def.Full
		m.depth = def.Depth
		m.printOnExit = def.PrintOnExit
		m.authPref = def.Auth
		m.persistPrefs()
		return tea.Batch(m.reloadCwdPreserveSelection(), m.showToast("Settings reset to defaults", false))
	case modalActLogCopy:
		if err := m.copyFn(strings.Join(m.logLines, "\n")); err != nil {
			return m.showToast("Copy failed: "+err.Error(), true)
		}
		return m.showToast("Copied full job log", false)
	}
	return nil
}

func (m *Model) toggleSetting(idx, dir int) tea.Cmd {
	switch idx {
	case 0: // Directory Previews
		return m.toggleDirPreview()
	case 1: // Dotfiles
		m.opts.Dotfiles = !m.opts.Dotfiles
		m.persistPrefs()
		return m.reloadCwdPreserveSelection()
	case 2: // Sort By
		order := []string{"", "size", "extension"}
		cur := 0
		for i, v := range order {
			if v == m.opts.SortBy {
				cur = i
				break
			}
		}
		next := (cur + dir + len(order)) % len(order)
		m.opts.SortBy = order[next]
		m.persistPrefs()
		return m.reloadCwdPreserveSelection()
	case 3: // Reverse Sort
		m.opts.Reverse = !m.opts.Reverse
		m.persistPrefs()
		return m.reloadCwdPreserveSelection()
	case 4: // Full Listing
		m.full = !m.full
		m.persistPrefs()
		m.initExpandStates()
		m.rebuildRows()
		return m.loadPendingChildrenCmd()
	case 5: // Tree Depth
		m.depth += dir
		if m.depth < 1 {
			m.depth = 6
		} else if m.depth > 6 {
			m.depth = 1
		}
		m.persistPrefs()
	case 6: // Print Tree on Exit
		m.printOnExit = !m.printOnExit
		m.persistPrefs()
	case 7: // Sudo Elevation
		modes := []string{"auto", "pkexec", "sudo"}
		cur := 0
		for i, v := range modes {
			if v == m.authPref {
				cur = i
				break
			}
		}
		next := (cur + dir + len(modes)) % len(modes)
		m.authPref = modes[next]
		m.persistPrefs()
	}
	return nil
}

func (m *Model) openLogModal(j *job) {
	m.logJobID = j.id
	m.refreshLogLines(j)
	m.logScroll = maxInt(0, len(m.logLines)-m.logViewportHeight())
	m.modal = modalLog
}

func (m *Model) refreshLogLines(j *job) {
	m.logLines = strings.Split(j.readFullLog(), "\n")
}

func (m Model) logViewportHeight() int {
	return maxInt(6, m.height-10)
}

func (m *Model) scrollLog(delta int) {
	maxOff := maxInt(0, len(m.logLines)-m.logViewportHeight())
	m.logScroll = min(maxOff, maxInt(0, m.logScroll+delta))
}
