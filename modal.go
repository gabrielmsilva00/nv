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
	modalActScrollUp
	modalActScrollDown
)

type modalButton struct {
	label      string
	shortLabel string
	action     modalAction
	primary    bool
	danger     bool
	row        int
	startX     int
	endX       int
}

type modalSpec struct {
	title           string
	lines           []string
	buttons         []modalButton
	buttonRows      int
	selectableStart int // index into unclipped lines, -1 if none
	selectableCount int
	selectedIdx     int

	totalLines   int
	scrollOffset int

	titleY    int
	titleHits []modalButton

	padH          int
	compactChrome bool
	boxX          int
	boxY          int
	boxW          int
	boxH          int
	innerW        int
	contentY      int
	buttonsY      int
}

const settingsItemCount = 11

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

func wrapModalPlain(prefix, text string, width int) []string {
	if width <= 4 {
		return []string{truncateModalText(prefix+text, maxInt(1, width))}
	}
	pw := ansi.StringWidth(prefix)
	if pw+ansi.StringWidth(text) <= width {
		return []string{prefix + text}
	}
	indent := strings.Repeat(" ", min(pw, maxInt(2, width/3)))
	words := strings.Fields(text)
	if len(words) == 0 {
		return []string{truncateModalText(prefix, width)}
	}
	var out []string
	cur := prefix
	curW := pw
	for i, w := range words {
		ww := ansi.StringWidth(w)
		sep := ""
		if i > 0 && curW > pw {
			sep = " "
		}
		if curW+len(sep)+ww > width && curW > len(indent) {
			out = append(out, cur)
			cur = indent + w
			curW = ansi.StringWidth(cur)
		} else {
			cur += sep + w
			curW += len(sep) + ww
		}
	}
	if cur != "" {
		out = append(out, cur)
	}
	return out
}

func layoutModalButtons(buttons []modalButton, innerW, baseX int) ([]modalButton, int) {
	if len(buttons) == 0 {
		return buttons, 1
	}
	totalW := func(useShort bool, gap int) int {
		w := 0
		for i, b := range buttons {
			if i > 0 {
				w += gap
			}
			lbl := b.label
			if useShort && b.shortLabel != "" {
				lbl = b.shortLabel
			}
			w += ansi.StringWidth(lbl)
		}
		return w
	}

	useShort := totalW(false, 2) > innerW
	gap := 2
	if useShort && totalW(true, 2) > innerW {
		gap = 1
	}

	out := make([]modalButton, len(buttons))
	row := 0
	curX := 0
	for i, b := range buttons {
		if useShort && b.shortLabel != "" {
			b.label = b.shortLabel
		}
		bw := ansi.StringWidth(b.label)
		if curX > 0 && curX+gap+bw > innerW {
			row++
			curX = 0
		}
		if curX > 0 {
			curX += gap
		}
		b.row = row
		b.startX = baseX + curX
		b.endX = baseX + min(innerW, curX+bw)
		curX += bw
		out[i] = b
	}
	return out, row + 1
}

func (m Model) computeModalSpec() modalSpec {
	s := modalSpec{selectableStart: -1}

	compactW := m.width <= 48
	s.padH = 2
	if compactW {
		s.padH = 1
	}
	s.compactChrome = m.height < 16

	boxW := min(maxInt(18, m.width-2), 84)
	if compactW {
		boxW = maxInt(18, m.width)
	}
	if m.modal == modalLog {
		boxW = maxInt(18, m.width-2)
		if compactW {
			boxW = maxInt(18, m.width)
		}
	}
	if boxW > m.width {
		boxW = m.width
	}
	innerW := maxInt(12, boxW-2-2*s.padH)
	s.boxW = boxW
	s.innerW = innerW

	var allLines []string
	switch m.modal {
	case modalSettings:
		s.title = "nv v" + version + " — Settings"
		if m.width >= 60 {
			s.title = "nv v" + version + " — Settings (saved automatically)"
		}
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

		searchDepthLbl := "local"
		if m.searchDepth > 0 {
			searchDepthLbl = fmt.Sprintf("%d levels", m.searchDepth)
		}

		items := [settingsItemCount][4]string{
			{"Search-First Mode", "Search-First", boolPill(m.searchFirst), "Type anywhere to search live (Alt+/)"},
			{"Search Depth", "Search Depth", styleCrumb.Render(fmt.Sprintf("%-9s", searchDepthLbl)), "Recursive file search depth (0–10)"},
			{"Skip Heavy Dirs", "Skip Heavy", boolPill(m.searchSkipHeavy), "Skip .git, node_modules, target…"},
			{"Directory Previews", "Dir Previews", boolPill(m.dirPreview), "Auto-expand folder previews"},
			{"Show Hidden Files", "Hidden Files", boolPill(m.opts.Dotfiles), "Include dotfiles (.*)"},
			{"Sort By", "Sort By", styleCrumb.Render(fmt.Sprintf("%-9s", sortName)), "name / size / extension"},
			{"Reverse Sort", "Reverse Sort", boolPill(m.opts.Reverse), "Invert sort direction"},
			{"Full Listing", "Full Listing", boolPill(m.full), "Disable per-folder capping"},
			{"Tree Depth (-f)", "Tree Depth", styleCrumb.Render(fmt.Sprintf("%-9d", m.depth)), "Full tree depth (1–6)"},
			{"Print Tree on Exit", "Print on Exit", boolPill(m.printOnExit), "Print static tree on quit"},
			{"Sudo Elevation", "Sudo Mode", styleCrumb.Render(fmt.Sprintf("%-9s", authName)), "auto / pkexec / sudo"},
		}

		for i, it := range items {
			marker := "  "
			if i == m.settingsIdx {
				marker = styleGutterSelected.Render("▸ ")
			}
			var line string
			switch {
			case innerW >= 58:
				line = fmt.Sprintf("%s%-20s %s  %s", marker, styleFooterPath.Render(it[0]), it[2], styleFooterMeta.Render(it[3]))
			case innerW >= 36:
				nameW := maxInt(14, innerW-14)
				name := truncateModalText(it[0], nameW)
				pad := strings.Repeat(" ", maxInt(1, nameW-ansi.StringWidth(name)))
				line = marker + styleFooterPath.Render(name) + pad + it[2]
			default:
				nameW := maxInt(8, innerW-10)
				name := truncateModalText(it[1], nameW)
				pad := strings.Repeat(" ", maxInt(1, nameW-ansi.StringWidth(name)))
				line = marker + styleFooterPath.Render(name) + pad + strings.TrimSpace(it[2])
			}
			allLines = append(allLines, line)
		}

		s.buttons = []modalButton{
			{label: " ↺ Reset Defaults ", shortLabel: " ↺ Reset ", action: modalActResetDefaults, danger: true},
			{label: " Esc Close ", shortLabel: " Close ", action: modalActClose, primary: true},
		}

	case modalHelp:
		s.title = "nv v" + version + " — Controls"
		if m.width >= 56 && m.searchFirst {
			s.title = "nv v" + version + " — Controls (Search-First)"
		}
		entries := [][2]string{
			{"SECTION", "Search-First & Recursive Search:"},
			{"Type", "Live recursive fuzzy search · Backspace/^W/^K edit"},
			{"Alt+D / [d]", "Cycle recursive depth (0 local, 2–10 levels)"},
			{"Alt+/", "Switch Search-First ↔ Shortcut/Nav mode"},
			{"Alt+⏎ / [Dir]", "Jump into matched file's parent directory"},
			{"Esc / [×]", "Clear search (press Esc again on empty to quit)"},
			{"BLANK", ""},
			{"SECTION", "Navigation, Touch & Drag:"},
			{"↑/↓, Drag", "Scroll list by drag/wheel · PgUp/Dn · Home/End"},
			{"Swipe → / ←", "History back (or parent dir) / history forward"},
			{"Enter / Tap", "Enter folder or open file · Footer [Open] opens"},
			{"Tab / ▸", "Expand/collapse folder preview (Space when empty)"},
			{"←/→, Alt+←/→", "Collapse/parent or enter · History back/forward"},
			{"Breadcrumb", "Tap any segment to jump · RightClk copies path"},
			{"BLANK", ""},
			{"SECTION", "Tools & Settings (Persisted):"},
			{"^G / Alt+T/$", "Shell command prompt in cwd · [Tab] [⏎] [×]"},
			{"^, / [⚙]", "Open Settings (Search-First, Depth, Sort, etc.)"},
			{"^P / [prev]", "Toggle directory previews · Alt+. dotfiles"},
			{"Alt+S / Alt+R", "Cycle sort mode / reverse sort ([⇅] on mobile)"},
			{"^Y / [Copy]", "Copy path · Alt+Y relative · [✓]/^Q commit & cd"},
			{"Tap job / ^L", "Scrollable job log · [■]/[×] stop/dismiss job"},
		}
		for _, e := range entries {
			switch e[0] {
			case "BLANK":
				allLines = append(allLines, "")
			case "SECTION":
				allLines = append(allLines, styleModalKey.Render(truncateModalText(e[1], innerW)))
			default:
				if innerW >= 58 {
					allLines = append(allLines, fmt.Sprintf("  %-13s %s", e[0], e[1]))
				} else {
					allLines = append(allLines, wrapModalPlain(" "+styleHintKey.Render(e[0])+" ", e[1], innerW)...)
				}
			}
		}
		s.buttons = []modalButton{
			{label: " Esc Close ", shortLabel: " Close ", action: modalActClose, primary: true},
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
			allLines = append(allLines, truncateModalText(ansi.Strip(m.logLines[i]), innerW))
		}
		if len(allLines) == 0 {
			allLines = append(allLines, styleEmptyRow.Render("(no output)"))
		}
		s.buttons = []modalButton{
			{label: " y Copy Log ", shortLabel: " Copy ", action: modalActLogCopy},
			{label: " Esc Close ", shortLabel: " Close ", action: modalActClose, primary: true},
		}
	}

	s.boxX = maxInt(0, (m.width-s.boxW)/2)
	s.buttons, s.buttonRows = layoutModalButtons(s.buttons, innerW, s.boxX+1+s.padH)

	baseChrome := 7
	if s.compactChrome {
		baseChrome = 5
	}
	chromeH := baseChrome + s.buttonRows
	maxBodyH := maxInt(1, m.height-chromeH)

	s.totalLines = len(allLines)
	if m.modal == modalLog {
		s.lines = allLines
		if len(s.lines) > maxBodyH {
			s.lines = s.lines[:maxBodyH]
		}
		s.scrollOffset = 0
	} else {
		maxOff := maxInt(0, len(allLines)-maxBodyH)
		off := min(maxOff, maxInt(0, m.modalScroll))
		if s.selectableStart >= 0 && s.selectableCount > 0 {
			selLine := s.selectableStart + s.selectedIdx
			if selLine < off {
				off = selLine
			}
			if selLine >= off+maxBodyH {
				off = selLine - maxBodyH + 1
			}
			off = min(maxOff, maxInt(0, off))
		}
		s.scrollOffset = off
		end := min(len(allLines), off+maxBodyH)
		s.lines = allLines[off:end]
	}

	s.boxH = chromeH + len(s.lines)
	s.boxY = maxInt(0, (m.height-s.boxH)/2)
	if s.compactChrome {
		s.titleY = s.boxY + 1
		s.contentY = s.boxY + 3
		s.buttonsY = s.boxY + 4 + len(s.lines)
	} else {
		s.titleY = s.boxY + 2
		s.contentY = s.boxY + 4
		s.buttonsY = s.boxY + 5 + len(s.lines)
	}

	scrollable := (m.modal != modalLog && s.totalLines > len(s.lines)) ||
		(m.modal == modalLog && len(m.logLines) > m.logViewportHeight())
	var tBtns []modalButton
	if scrollable {
		tBtns = append(tBtns,
			modalButton{label: "[▲]", action: modalActScrollUp},
			modalButton{label: "[▼]", action: modalActScrollDown},
		)
	}
	tBtns = append(tBtns, modalButton{label: "[×]", action: modalActClose})
	ctrlW := 0
	for i, b := range tBtns {
		if i > 0 {
			ctrlW++
		}
		ctrlW += ansi.StringWidth(b.label)
	}
	startCtrlX := s.boxX + 1 + s.padH + maxInt(0, innerW-ctrlW)
	cx := startCtrlX
	for i := range tBtns {
		bw := ansi.StringWidth(tBtns[i].label)
		tBtns[i].startX = cx
		tBtns[i].endX = cx + bw
		cx += bw + 1
	}
	s.titleHits = tBtns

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
	padStr := strings.Repeat(" ", s.padH)
	padLR := headerBgSeq + padStr + "\x1b[0m"

	wrapBoxRow := func(innerContent, bgSeq string) string {
		if bgSeq == headerBgSeq {
			return borderL + renderHighlightedLine(padStr+innerContent, innerBoxW, headerBgSeq) + borderR
		}
		return borderL + padLR + renderHighlightedLine(innerContent, s.innerW, bgSeq) + padLR + borderR
	}

	ctrlW := 0
	var ctrlBuf strings.Builder
	for i, tb := range s.titleHits {
		if i > 0 {
			ctrlBuf.WriteByte(' ')
			ctrlW++
		}
		ctrlW += ansi.StringWidth(tb.label)
		if tb.action == modalActClose {
			ctrlBuf.WriteString(stylePill.Render(tb.label))
		} else {
			ctrlBuf.WriteString(stylePillActive.Render(tb.label))
		}
	}
	titleAvail := maxInt(4, s.innerW-ctrlW-1)
	titlePlain := truncateModalText(s.title, titleAvail)
	titleGap := maxInt(1, s.innerW-ansi.StringWidth(titlePlain)-ctrlW)
	titleRow := styleModalTitle.Render(titlePlain) + strings.Repeat(" ", titleGap) + ctrlBuf.String()

	var boxRows []string
	boxRows = append(boxRows, styleModalBorder.Render("╭"+strings.Repeat("─", innerBoxW)+"╮"))
	if !s.compactChrome {
		boxRows = append(boxRows, wrapBoxRow("", headerBgSeq))
	}
	boxRows = append(boxRows, wrapBoxRow(titleRow, headerBgSeq))
	boxRows = append(boxRows, wrapBoxRow("", headerBgSeq))

	for i, line := range s.lines {
		origIdx := s.scrollOffset + i
		bg := headerBgSeq
		if s.selectableStart >= 0 && origIdx >= s.selectableStart && origIdx < s.selectableStart+s.selectableCount {
			itemIdx := origIdx - s.selectableStart
			if itemIdx == s.selectedIdx {
				bg = selectedBgSeq
			} else if itemIdx == m.hoverModalRow {
				bg = hoverBgSeq
			}
		}
		boxRows = append(boxRows, wrapBoxRow(line, bg))
	}

	boxRows = append(boxRows, wrapBoxRow("", headerBgSeq))

	for r := 0; r < s.buttonRows; r++ {
		var btnBuf strings.Builder
		curX := s.boxX + 1 + s.padH
		for i, btn := range s.buttons {
			if btn.row != r {
				continue
			}
			if btn.startX > curX {
				btnBuf.WriteString(strings.Repeat(" ", btn.startX-curX))
				curX = btn.startX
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
			curX += ansi.StringWidth(btn.label)
		}
		if r == s.buttonRows-1 {
			var pos string
			if m.modal == modalLog && len(m.logLines) > 0 {
				vh := m.logViewportHeight()
				end := min(len(m.logLines), m.logScroll+vh)
				pos = fmt.Sprintf("  L%d-%d/%d", m.logScroll+1, end, len(m.logLines))
			} else if m.modal != modalLog && s.totalLines > len(s.lines) {
				end := min(s.totalLines, s.scrollOffset+len(s.lines))
				pos = fmt.Sprintf("  %d-%d/%d", s.scrollOffset+1, end, s.totalLines)
			}
			if pos != "" && (curX-(s.boxX+1+s.padH))+ansi.StringWidth(pos) <= s.innerW {
				btnBuf.WriteString(styleFooterMeta.Render(pos))
			}
		}
		boxRows = append(boxRows, wrapBoxRow(btnBuf.String(), headerBgSeq))
	}

	if !s.compactChrome {
		boxRows = append(boxRows, wrapBoxRow("", headerBgSeq))
	}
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

func (m *Model) scrollModal(delta int) {
	s := m.computeModalSpec()
	maxOff := maxInt(0, s.totalLines-len(s.lines))
	m.modalScroll = min(maxOff, maxInt(0, m.modalScroll+delta))
}

func (m *Model) ensureModalSelectionVisible(selIdx int) {
	s := m.computeModalSpec()
	if len(s.lines) == 0 {
		return
	}
	if selIdx < m.modalScroll {
		m.modalScroll = selIdx
	}
	if selIdx >= m.modalScroll+len(s.lines) {
		m.modalScroll = selIdx - len(s.lines) + 1
	}
}

func (m *Model) closeModal() {
	m.hoverModalRow = -1
	m.hoverModalBtn = -1
	m.modalScroll = 0
	m.dragKind = dragNone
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
				m.ensureModalSelectionVisible(m.settingsIdx)
			}
		case "down", "j":
			if m.settingsIdx < settingsItemCount-1 {
				m.settingsIdx++
				m.ensureModalSelectionVisible(m.settingsIdx)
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
		case "up", "k":
			m.scrollModal(-1)
		case "down", "j":
			m.scrollModal(1)
		case "pgup":
			m.scrollModal(-6)
		case "pgdown":
			m.scrollModal(6)
		case "g", "home":
			m.modalScroll = 0
		case "G", "end":
			m.scrollModal(1000)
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
			m.scrollLog(-maxInt(3, m.logViewportHeight()-1))
		case "pgdown":
			m.scrollLog(maxInt(3, m.logViewportHeight()-1))
		case "g", "home":
			m.logScroll = 0
		case "G", "end":
			m.logScroll = maxInt(0, len(m.logLines)-m.logViewportHeight())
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

	if msg.Action == tea.MouseActionMotion && msg.Button == tea.MouseButtonLeft && m.dragKind == dragModal {
		dy := m.dragLastY - msg.Y
		if dy != 0 {
			m.dragLastY = msg.Y
			if m.modal == modalLog {
				m.scrollLog(dy)
			} else {
				m.scrollModal(dy)
			}
		}
		return nil
	}

	if msg.Button == tea.MouseButtonWheelUp {
		switch m.modal {
		case modalLog:
			m.scrollLog(-3)
		case modalSettings:
			if m.settingsIdx > 0 {
				m.settingsIdx--
				m.ensureModalSelectionVisible(m.settingsIdx)
			}
		default:
			m.scrollModal(-3)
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
				m.ensureModalSelectionVisible(m.settingsIdx)
			}
		default:
			m.scrollModal(3)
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

	// Hit-test title-bar touch controls ([▲] [▼] [×]).
	if msg.Y == s.titleY && msg.Action == tea.MouseActionPress && msg.Button == tea.MouseButtonLeft {
		for _, tb := range s.titleHits {
			if msg.X >= tb.startX && msg.X < tb.endX {
				return m.executeModalAction(tb.action)
			}
		}
	}

	if s.selectableStart >= 0 && msg.X >= s.boxX+1+s.padH && msg.X < s.boxX+s.boxW-1-s.padH {
		relY := msg.Y - s.contentY
		if relY >= 0 && relY < len(s.lines) {
			origIdx := s.scrollOffset + relY
			if origIdx >= s.selectableStart && origIdx < s.selectableStart+s.selectableCount {
				itemIdx := origIdx - s.selectableStart
				m.hoverModalRow = itemIdx
				if msg.Action == tea.MouseActionPress && msg.Button == tea.MouseButtonLeft {
					m.settingsIdx = itemIdx
					return m.toggleSetting(itemIdx, 1)
				}
				return nil
			}
		}
	}

	if msg.Action == tea.MouseActionPress && msg.Button == tea.MouseButtonLeft &&
		msg.Y >= s.contentY && msg.Y < s.contentY+len(s.lines) {
		m.dragKind = dragModal
		m.dragLastY = msg.Y
		return nil
	}

	if msg.Y >= s.buttonsY && msg.Y < s.buttonsY+s.buttonRows {
		btnRow := msg.Y - s.buttonsY
		for i, btn := range s.buttons {
			if btn.row == btnRow && msg.X >= btn.startX && msg.X < btn.endX {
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
		m.searchFirst = def.SearchFirst
		m.searchDepth = def.SearchDepth
		m.searchSkipHeavy = def.SearchSkipHeavy
		m.dirPreview = def.DirPreview
		m.opts.Dotfiles = def.Dotfiles
		m.opts.SortBy = def.SortBy
		m.opts.Reverse = def.Reverse
		m.full = def.Full
		m.depth = def.Depth
		m.printOnExit = def.PrintOnExit
		m.authPref = def.Auth
		m.invalidateSearchIndex()
		m.persistPrefs()
		return tea.Batch(m.reloadCwdPreserveSelection(), m.showToast("Settings reset to defaults", false))
	case modalActScrollUp:
		if m.modal == modalLog {
			m.scrollLog(-maxInt(1, m.logViewportHeight()-1))
		} else {
			m.scrollModal(-3)
		}
	case modalActScrollDown:
		if m.modal == modalLog {
			m.scrollLog(maxInt(1, m.logViewportHeight()-1))
		} else {
			m.scrollModal(3)
		}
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
	case 0: // Search-First Mode
		return m.toggleSearchFirst()
	case 1: // Search Depth
		m.searchDepth += dir
		if m.searchDepth < 0 {
			m.searchDepth = maxSearchDepth
		} else if m.searchDepth > maxSearchDepth {
			m.searchDepth = 0
		}
		m.persistPrefs()
		m.invalidateSearchIndex()
		m.rebuildRows()
		return m.ensureRecursiveSearchCmd()
	case 2: // Skip Heavy Dirs
		m.searchSkipHeavy = !m.searchSkipHeavy
		m.persistPrefs()
		m.invalidateSearchIndex()
		m.rebuildRows()
		return m.ensureRecursiveSearchCmd()
	case 3: // Directory Previews
		return m.toggleDirPreview()
	case 4: // Dotfiles
		m.opts.Dotfiles = !m.opts.Dotfiles
		m.persistPrefs()
		return m.reloadCwdPreserveSelection()
	case 5: // Sort By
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
	case 6: // Reverse Sort
		m.opts.Reverse = !m.opts.Reverse
		m.persistPrefs()
		return m.reloadCwdPreserveSelection()
	case 7: // Full Listing
		m.full = !m.full
		m.persistPrefs()
		m.initExpandStates()
		m.rebuildRows()
		return m.loadPendingChildrenCmd()
	case 8: // Tree Depth
		m.depth += dir
		if m.depth < 1 {
			m.depth = 6
		} else if m.depth > 6 {
			m.depth = 1
		}
		m.persistPrefs()
	case 9: // Print Tree on Exit
		m.printOnExit = !m.printOnExit
		m.persistPrefs()
	case 10: // Sudo Elevation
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
	chrome := 8
	if m.height < 16 {
		chrome = 6
	}
	return maxInt(1, m.height-chrome)
}

func (m *Model) scrollLog(delta int) {
	maxOff := maxInt(0, len(m.logLines)-m.logViewportHeight())
	m.logScroll = min(maxOff, maxInt(0, m.logScroll+delta))
}
