package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
)

func TestParseArgs(t *testing.T) {
	t.Run("all flags and positional after", func(t *testing.T) {
		cfg, err := parseArgs([]string{"-dt", "-f", "-L", "4", "-r", "-S", "/tmp"})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if !cfg.Opts.Dotfiles || !cfg.Full || cfg.Depth != 4 || !cfg.Opts.Reverse || cfg.Opts.SortBy != "size" || cfg.TargetDir != "/tmp" {
			t.Fatalf("unexpected cfg: %+v", cfg)
		}
	})

	t.Run("combined short flags and depth equals", func(t *testing.T) {
		cfg, err := parseArgs([]string{"-af", "--depth=3", "-X", "-i", "subdir"})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if !cfg.Opts.Dotfiles || !cfg.Full || cfg.Depth != 3 || cfg.Opts.SortBy != "extension" || !cfg.ForceInteractive || cfg.TargetDir != "subdir" {
			t.Fatalf("unexpected cfg: %+v", cfg)
		}
	})

	t.Run("positional before flags and combined print", func(t *testing.T) {
		cfg, err := parseArgs([]string{"/var/log", "-pr", "-L5"})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if cfg.TargetDir != "/var/log" || !cfg.ForcePrint || !cfg.Opts.Reverse || cfg.Depth != 5 {
			t.Fatalf("unexpected cfg: %+v", cfg)
		}
	})

	t.Run("double dash directory starting with dash", func(t *testing.T) {
		cfg, err := parseArgs([]string{"-a", "--", "-weird-dir"})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if !cfg.Opts.Dotfiles || cfg.TargetDir != "-weird-dir" {
			t.Fatalf("unexpected cfg: %+v", cfg)
		}
	})

	t.Run("errors on invalid flags", func(t *testing.T) {
		bad := [][]string{
			{"-i", "-p"},
			{"--unknown"},
			{"-z"},
			{"--depth=0"},
			{"-L"},
			{"one", "two"},
			{"--self-install"},
			{"--init"},
		}
		for _, argv := range bad {
			if _, err := parseArgs(argv); err == nil {
				t.Errorf("expected error for %v, got nil", argv)
			}
		}
	})

	t.Run("new flags preview init and self-upgrade", func(t *testing.T) {
		cfg, err := parseArgs([]string{"--no-preview", "--init", "zsh"})
		if err != nil || cfg.DirPreview || !cfg.PreviewSet || cfg.InitShell != "zsh" {
			t.Fatalf("unexpected parse: %+v, err=%v", cfg, err)
		}
		cfg, err = parseArgs([]string{"--self-upgrade"})
		if err != nil || !cfg.SelfUpgrade {
			t.Fatalf("expected SelfUpgrade=true, got %+v, err=%v", cfg, err)
		}
	})
}

func TestShouldRunInteractive(t *testing.T) {
	cases := []struct {
		name    string
		cfg     cliConfig
		isTTY   bool
		want    bool
		wantErr bool
	}{
		{"bare tty", cliConfig{}, true, true, false},
		{"bare non-tty", cliConfig{}, false, false, false},
		{"dir tty", cliConfig{TargetDir: "."}, true, false, false},
		{"forced interactive with dir", cliConfig{TargetDir: ".", ForceInteractive: true}, true, true, false},
		{"forced interactive non-tty", cliConfig{ForceInteractive: true}, false, false, true},
		{"forced print tty", cliConfig{ForcePrint: true}, true, false, false},
		{"bare flags only tty", cliConfig{Full: true, Opts: ListOptions{Dotfiles: true}}, true, true, false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := shouldRunInteractive(tc.cfg, tc.isTTY)
			if (err != nil) != tc.wantErr {
				t.Fatalf("err=%v, wantErr=%v", err, tc.wantErr)
			}
			if got != tc.want {
				t.Fatalf("got=%v, want=%v", got, tc.want)
			}
		})
	}
}

func TestAdaptiveSubLimitAndTruncate(t *testing.T) {
	if got := AdaptiveSubLimit(0); got != 10 {
		t.Fatalf("AdaptiveSubLimit(0) = %d, want 10", got)
	}
	if got := AdaptiveSubLimit(10); got != 7 {
		t.Fatalf("AdaptiveSubLimit(10) = %d, want 7", got)
	}
	if got := AdaptiveSubLimit(50); got != 2 {
		t.Fatalf("AdaptiveSubLimit(50) = %d, want 2", got)
	}

	out := TruncateANSI("├── ", "\x1b[34mvery_long_directory_name_here\x1b[0m", 15)
	if w := ansi.StringWidth(out); w > 15 {
		t.Fatalf("TruncateANSI width = %d > 15: %q", w, out)
	}
	if !strings.Contains(out, "...") {
		t.Fatalf("expected ellipsis in %q", out)
	}

	if got := FormatHumanSize(512); got != "512 B" {
		t.Fatalf("FormatHumanSize(512) = %q", got)
	}
	if got := FormatHumanSize(2048); got != "2.0 KB" {
		t.Fatalf("FormatHumanSize(2048) = %q", got)
	}
}

func TestListDirAndRenderStaticTree(t *testing.T) {
	root := t.TempDir()
	realDir := filepath.Join(root, "real folder")
	if err := os.MkdirAll(realDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(realDir, filepath.Join(root, "link dir")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "hello world.txt"), []byte("hi"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, ".hidden"), []byte("secret"), 0o644); err != nil {
		t.Fatal(err)
	}
	// Create 12 files in realDir to exercise AdaptiveSubLimit cap ("└── ...").
	for i := 0; i < 12; i++ {
		name := filepath.Join(realDir, "file_"+string(rune('a'+i))+".txt")
		if err := os.WriteFile(name, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	entries, err := ListDir(root, ListOptions{})
	if err != nil {
		t.Fatalf("ListDir failed: %v", err)
	}
	byName := make(map[string]Entry)
	for _, e := range entries {
		byName[e.Name] = e
	}
	if _, ok := byName[".hidden"]; ok {
		t.Fatalf("did not expect .hidden when Dotfiles=false")
	}
	if e, ok := byName["hello world.txt"]; !ok || e.IsDir || e.Path != filepath.Join(root, "hello world.txt") {
		t.Fatalf("unexpected space-filename entry: %+v", e)
	}
	if e, ok := byName["link dir"]; !ok || !e.IsDir || !e.IsSymlink {
		t.Fatalf("expected symlink-to-dir to have IsDir=true and IsSymlink=true: %+v", e)
	}

	dotEntries, err := ListDir(root, ListOptions{Dotfiles: true})
	if err != nil {
		t.Fatalf("ListDir(Dotfiles) failed: %v", err)
	}
	foundHidden := false
	for _, e := range dotEntries {
		if e.Name == ".hidden" {
			foundHidden = true
		}
	}
	if !foundHidden {
		t.Fatalf("expected .hidden when Dotfiles=true")
	}

	var buf bytes.Buffer
	if err := RenderStaticTree(root, ListOptions{}, 80, false, 2, &buf); err != nil {
		t.Fatalf("RenderStaticTree failed: %v", err)
	}
	plainOut := ansi.Strip(buf.String())
	if !strings.Contains(plainOut, "real folder") || !strings.Contains(plainOut, "hello world.txt") || !strings.Contains(plainOut, "└── ...") {
		t.Fatalf("unexpected static tree output:\n%s", plainOut)
	}

	destFile := filepath.Join(t.TempDir(), "dest")
	t.Setenv("NV_DEST_FILE", destFile)
	if err := WriteDestFile(root); err != nil {
		t.Fatalf("WriteDestFile failed: %v", err)
	}
	data, err := os.ReadFile(destFile)
	if err != nil {
		t.Fatal(err)
	}
	if strings.TrimSpace(string(data)) != root {
		t.Fatalf("NV_DEST_FILE got %q, want %q", strings.TrimSpace(string(data)), root)
	}
}

func setupTestTree(t *testing.T) (string, string, string, string) {
	t.Helper()
	root := t.TempDir()
	subDir := filepath.Join(root, "alpha")
	nestedDir := filepath.Join(subDir, "nested")
	if err := os.MkdirAll(nestedDir, 0o755); err != nil {
		t.Fatal(err)
	}
	fileA := filepath.Join(root, "notes.md")
	fileB := filepath.Join(subDir, "inside.txt")
	if err := os.WriteFile(fileA, []byte("hello"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(fileB, []byte("inside"), 0o644); err != nil {
		t.Fatal(err)
	}
	// Extra items inside subDir so RowMore appears when AdaptiveSubLimit < count.
	for i := 0; i < 12; i++ {
		if err := os.WriteFile(filepath.Join(subDir, "z_"+string(rune('a'+i))+".log"), []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return root, subDir, nestedDir, fileA
}

func newTestModel(t *testing.T, root string) (*Model, *[]string, *[]string, *time.Time) {
	t.Helper()
	var opened []string
	var copied []string
	now := time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC)

	m := NewModel(root, ListOptions{}, false, 2)
	m.openFn = func(p string) error {
		opened = append(opened, p)
		return nil
	}
	m.copyFn = func(s string) error {
		copied = append(copied, s)
		return nil
	}
	m.nowFn = func() time.Time {
		return now
	}
	// Resize to standard viewport and synchronously execute initial child batch load.
	updated, _ := m.Update(tea.WindowSizeMsg{Width: 100, Height: 30})
	m = updated.(Model)
	if cmd := m.Init(); cmd != nil {
		msg := cmd()
		updated, _ = m.Update(msg)
		m = updated.(Model)
	}
	return &m, &opened, &copied, &now
}

func findRowIndex(m Model, kind RowKind, path string) int {
	for i, r := range m.rows {
		if r.Kind == kind && r.Path == path {
			return i
		}
	}
	return -1
}

func rowScreenY(m Model, rowIdx int) int {
	return m.headerLines() + (rowIdx - m.offset)
}

func TestTUIMouseNavigationAndActions(t *testing.T) {
	root, subDir, nestedDir, fileA := setupTestTree(t)
	m, opened, copied, now := newTestModel(t, root)

	// 1. Single click selects notes.md, double-click opens via xdg-open without exiting.
	fileIdx := findRowIndex(*m, RowEntry, fileA)
	if fileIdx < 0 {
		t.Fatalf("fileA row not found in %+v", m.rows)
	}
	yFile := rowScreenY(*m, fileIdx)

	res, _ := m.Update(tea.MouseMsg{X: 10, Y: yFile, Action: tea.MouseActionPress, Button: tea.MouseButtonLeft})
	*m = res.(Model)
	if m.cursor != fileIdx || len(*opened) != 0 {
		t.Fatalf("single click failed: cursor=%d want=%d opened=%v", m.cursor, fileIdx, *opened)
	}

	// Second click within 400ms -> opens file!
	*now = now.Add(150 * time.Millisecond)
	res, _ = m.Update(tea.MouseMsg{X: 10, Y: yFile, Action: tea.MouseActionPress, Button: tea.MouseButtonLeft})
	*m = res.(Model)
	if len(*opened) != 1 || (*opened)[0] != fileA {
		t.Fatalf("double-click open failed: opened=%v, want=[%s]", *opened, fileA)
	}

	// Third click immediately -> must NOT trigger another open (triple-click debounce).
	*now = now.Add(100 * time.Millisecond)
	res, _ = m.Update(tea.MouseMsg{X: 10, Y: yFile, Action: tea.MouseActionPress, Button: tea.MouseButtonLeft})
	*m = res.(Model)
	if len(*opened) != 1 {
		t.Fatalf("triple-click should not open again, opened=%v", *opened)
	}

	// Click >400ms later -> single-click only, does NOT open.
	*now = now.Add(500 * time.Millisecond)
	res, _ = m.Update(tea.MouseMsg{X: 10, Y: yFile, Action: tea.MouseActionPress, Button: tea.MouseButtonLeft})
	*m = res.(Model)
	if len(*opened) != 1 {
		t.Fatalf("slow second click should not open, opened=%v", *opened)
	}

	// 2. Ctrl + Left-Click copies absolute path.
	res, _ = m.Update(tea.MouseMsg{X: 10, Y: yFile, Action: tea.MouseActionPress, Button: tea.MouseButtonLeft, Ctrl: true})
	*m = res.(Model)
	if len(*copied) != 1 || (*copied)[0] != fileA {
		t.Fatalf("ctrl+click copy failed: copied=%v", *copied)
	}

	// 3. Alt + Left-Click copies relative path.
	res, _ = m.Update(tea.MouseMsg{X: 10, Y: yFile, Action: tea.MouseActionPress, Button: tea.MouseButtonLeft, Alt: true})
	*m = res.(Model)
	if len(*copied) != 2 || (*copied)[1] != "notes.md" {
		t.Fatalf("alt+click rel copy failed: copied=%v", *copied)
	}

	// 4. Right-Click copies absolute path.
	res, _ = m.Update(tea.MouseMsg{X: 10, Y: yFile, Action: tea.MouseActionPress, Button: tea.MouseButtonRight})
	*m = res.(Model)
	if len(*copied) != 3 || (*copied)[2] != fileA {
		t.Fatalf("right-click copy failed: copied=%v", *copied)
	}

	// 5. Middle-Click opens item externally.
	res, _ = m.Update(tea.MouseMsg{X: 10, Y: yFile, Action: tea.MouseActionPress, Button: tea.MouseButtonMiddle})
	*m = res.(Model)
	if len(*opened) != 2 || (*opened)[1] != fileA {
		t.Fatalf("middle-click open failed: opened=%v", *opened)
	}

	// 6. Click RowMore ("... (N more)") expands subDir inline.
	moreIdx := findRowIndex(*m, RowMore, subDir+"#more")
	if moreIdx < 0 {
		t.Fatalf("expected RowMore under %s", subDir)
	}
	res, _ = m.Update(tea.MouseMsg{X: 10, Y: rowScreenY(*m, moreIdx), Action: tea.MouseActionPress, Button: tea.MouseButtonLeft})
	*m = res.(Model)
	if m.expandState[subDir] != expandFull {
		t.Fatalf("expected RowMore click to expandFull")
	}
	if findRowIndex(*m, RowMore, subDir+"#more") != -1 {
		t.Fatalf("expected RowMore to disappear after full expansion")
	}

	// 7. Click chevron collapses subDir, then click chevron again re-expands it.
	dirIdx := findRowIndex(*m, RowEntry, subDir)
	chevronX := m.rows[dirIdx].ChevronEndX - 1
	res, _ = m.Update(tea.MouseMsg{X: chevronX, Y: rowScreenY(*m, dirIdx), Action: tea.MouseActionPress, Button: tea.MouseButtonLeft})
	*m = res.(Model)
	if m.expandState[subDir] != expandCollapsed {
		t.Fatalf("expected chevron click to collapse dir, state=%v", m.expandState[subDir])
	}
	res, _ = m.Update(tea.MouseMsg{X: chevronX, Y: rowScreenY(*m, dirIdx), Action: tea.MouseActionPress, Button: tea.MouseButtonLeft})
	*m = res.(Model)
	if m.expandState[subDir] == expandCollapsed {
		t.Fatalf("expected second chevron click to expand dir")
	}

	// 8. Single click on a depth-1 nested dir enters it directly.
	nestedIdx := findRowIndex(*m, RowEntry, nestedDir)
	if nestedIdx < 0 {
		t.Fatalf("expected depth-1 nestedDir row to be visible")
	}
	res, _ = m.Update(tea.MouseMsg{X: 16, Y: rowScreenY(*m, nestedIdx), Action: tea.MouseActionPress, Button: tea.MouseButtonLeft})
	*m = res.(Model)
	if m.cwd != nestedDir {
		t.Fatalf("single click depth-1 dir failed: cwd=%s want=%s", m.cwd, nestedDir)
	}

	// 9. Mouse Backward / Forward buttons navigate history.
	res, _ = m.Update(tea.MouseMsg{Action: tea.MouseActionPress, Button: tea.MouseButtonBackward})
	*m = res.(Model)
	if m.cwd != root {
		t.Fatalf("mouse backward failed: cwd=%s want=%s", m.cwd, root)
	}
	res, _ = m.Update(tea.MouseMsg{Action: tea.MouseActionPress, Button: tea.MouseButtonForward})
	*m = res.(Model)
	if m.cwd != nestedDir {
		t.Fatalf("mouse forward failed: cwd=%s want=%s", m.cwd, nestedDir)
	}

	// 10. Breadcrumb click jumps back to root, and Ctrl+Click on breadcrumb copies path.
	var rootHit headerHit
	foundHit := false
	for _, h := range m.headerHits {
		if h.Kind == hitCrumb && h.Path == root {
			rootHit = h
			foundHit = true
			break
		}
	}
	if !foundHit {
		t.Fatalf("expected breadcrumb hit for %s in %+v", root, m.headerHits)
	}
	res, _ = m.Update(tea.MouseMsg{X: rootHit.StartX, Y: 0, Action: tea.MouseActionPress, Button: tea.MouseButtonLeft, Ctrl: true})
	*m = res.(Model)
	if (*copied)[len(*copied)-1] != root {
		t.Fatalf("ctrl+click breadcrumb copy failed: copied=%v", *copied)
	}
	res, _ = m.Update(tea.MouseMsg{X: rootHit.StartX, Y: 0, Action: tea.MouseActionPress, Button: tea.MouseButtonLeft})
	*m = res.(Model)
	if m.cwd != root {
		t.Fatalf("click breadcrumb navigation failed: cwd=%s want=%s", m.cwd, root)
	}
}

func TestTUIKeyboardFilterWheelAndExit(t *testing.T) {
	root, subDir, _, fileA := setupTestTree(t)
	m, _, _, _ := newTestModel(t, root)

	// Filter with '/' + "notes"
	res, _ := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'/'}})
	*m = res.(Model)
	for _, r := range "notes" {
		res, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}})
		*m = res.(Model)
	}
	if findRowIndex(*m, RowEntry, fileA) < 0 || findRowIndex(*m, RowEntry, subDir) != -1 {
		t.Fatalf("filter 'notes' produced unexpected rows: %+v", m.rows)
	}

	// Esc during filter clears filter without quitting.
	res, cmd := m.Update(tea.KeyMsg{Type: tea.KeyEsc})
	*m = res.(Model)
	if m.committed || m.filter != "" || m.filterActive || cmd != nil {
		t.Fatalf("Esc should clear filter without quitting: committed=%v filter=%q active=%v", m.committed, m.filter, m.filterActive)
	}
	if findRowIndex(*m, RowEntry, subDir) < 0 {
		t.Fatalf("expected subDir restored after clearing filter")
	}

	// Test wheel scroll inside small viewport height.
	res, _ = m.Update(tea.WindowSizeMsg{Width: 80, Height: 6})
	*m = res.(Model)
	res, _ = m.Update(tea.MouseMsg{Button: tea.MouseButtonWheelDown})
	*m = res.(Model)
	if m.offset == 0 {
		t.Fatalf("expected wheel down to scroll offset > 0")
	}
	if m.cursor < m.offset || m.cursor >= m.offset+m.listHeight() {
		t.Fatalf("cursor %d escaped viewport [%d, %d)", m.cursor, m.offset, m.offset+m.listHeight())
	}

	// Highlight helper preserves ANSI resets.
	hl := renderHighlightedLine("▎ \x1b[34mfoo\x1b[0m", 20, selectedBgSeq)
	if !strings.Contains(hl, "\x1b[0m"+selectedBgSeq) || ansi.StringWidth(hl) != 20 {
		t.Fatalf("highlight helper failed: %q (width %d)", hl, ansi.StringWidth(hl))
	}

	// 'q' commits and quits.
	res, cmd = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'q'}})
	*m = res.(Model)
	if !m.committed || m.cancelled || cmd == nil {
		t.Fatalf("expected 'q' to commit and quit")
	}

	// 'ctrl+c' cancels without committing.
	m2, _, _, _ := newTestModel(t, root)
	res, cmd = m2.Update(tea.KeyMsg{Type: tea.KeyCtrlC})
	*m2 = res.(Model)
	if !m2.cancelled || m2.committed || cmd == nil {
		t.Fatalf("expected ctrl+c to cancel without committing")
	}
}

func TestStaleAsyncLoadIgnored(t *testing.T) {
	root, subDir, _, _ := setupTestTree(t)
	m, _, _, _ := newTestModel(t, root)

	// Simulate navigating away (loadGen increments) before an old generation completes.
	prevGen := m.loadGen
	res, _ := m.Update(tea.MouseMsg{X: 10, Y: rowScreenY(*m, 0), Action: tea.MouseActionPress, Button: tea.MouseButtonLeft})
	*m = res.(Model)
	m.navigateTo(subDir, true, "")
	if m.loadGen == prevGen {
		t.Fatalf("expected loadGen to increment on navigateTo")
	}

	stale := childrenLoadedMsg{
		gen:     prevGen,
		results: map[string][]Entry{"/stale/path": {{Name: "ghost"}}},
	}
	res, _ = m.Update(stale)
	*m = res.(Model)
	if _, exists := m.children["/stale/path"]; exists {
		t.Fatalf("stale childrenLoadedMsg should have been ignored")
	}
}

// Regression: View once truncated the whole multi-line frame to one row width,
// leaving only the header visible.
func TestViewRendersFullFrame(t *testing.T) {
	root, _, _, _ := setupTestTree(t)
	m, _, _, _ := newTestModel(t, root)

	lines := strings.Split(ansi.Strip(m.View()), "\n")
	if len(lines) != m.height {
		t.Fatalf("View rendered %d lines, want %d", len(lines), m.height)
	}
	for i, l := range lines {
		if w := ansi.StringWidth(l); w != m.width {
			t.Fatalf("line %d width %d, want %d: %q", i, w, m.width, l)
		}
	}
	frame := strings.Join(lines, "\n")
	for _, want := range []string{"alpha", "notes.md", "inside.txt", "[sort:name]", "⌃C Cancel"} {
		if !strings.Contains(frame, want) {
			t.Fatalf("View missing %q:\n%s", want, frame)
		}
	}

	// Narrow terminal: hints wrap onto more lines instead of being truncated.
	res, _ := m.Update(tea.WindowSizeMsg{Width: 24, Height: 20})
	*m = res.(Model)
	lines = strings.Split(ansi.Strip(m.View()), "\n")
	frame = strings.Join(lines, "\n")
	if len(lines) != 20 || m.footerLines() < 3 {
		t.Fatalf("expected wrapped hints in a 20-line frame, got %d lines, footer=%d", len(lines), m.footerLines())
	}
	for _, h := range footerHints {
		if !strings.Contains(frame, h[0]+" "+h[1]) {
			t.Fatalf("wrapped hints missing %q:\n%s", h[0]+" "+h[1], frame)
		}
	}
}

// feedJobDone executes a command returned by runCommand and feeds its
// jobDoneMsg back into the model (tick messages are irrelevant here).
func feedJobDone(t *testing.T, m *Model, cmd tea.Cmd) {
	t.Helper()
	msgs := []tea.Msg{cmd()}
	if b, ok := msgs[0].(tea.BatchMsg); ok {
		msgs = nil
		for _, c := range b {
			if c != nil {
				msgs = append(msgs, c())
			}
		}
	}
	for _, msg := range msgs {
		if done, ok := msg.(jobDoneMsg); ok {
			res, _ := m.Update(done)
			*m = res.(Model)
		}
	}
}

func typeCommand(m *Model, command string) tea.Cmd {
	res, _ := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'t'}})
	*m = res.(Model)
	res, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(command)})
	*m = res.(Model)
	res, cmd := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	*m = res.(Model)
	return cmd
}

func TestJobsPanel(t *testing.T) {
	t.Setenv("SHELL", "sh")
	root, _, _, _ := setupTestTree(t)
	m, _, _, _ := newTestModel(t, root)
	defer func() { m.stopJobs() }() // read jobs at exit, not at defer time

	// Runs in cwd, captures output, reports exit code, and refreshes the tree.
	feedJobDone(t, m, typeCommand(m, "touch made.txt; echo hi; exit 3"))
	if len(m.jobs) != 1 || !m.jobs[0].done || m.jobs[0].exitCode != 3 || m.jobs[0].last != "hi" {
		t.Fatalf("unexpected job state: %+v", *m.jobs[0])
	}
	if findRowIndex(*m, RowEntry, filepath.Join(root, "made.txt")) < 0 {
		t.Fatalf("tree not reloaded after job finished in cwd")
	}
	frame := ansi.Strip(m.View())
	if !strings.Contains(frame, "✗ touch made.txt; echo hi; exit 3  exit 3  │ hi") {
		t.Fatalf("job line missing from view:\n%s", frame)
	}

	// At most 3 job lines plus a "more" line; wheel over the panel scrolls jobs.
	for i := 0; i < 4; i++ {
		feedJobDone(t, m, typeCommand(m, "true"))
	}
	frame = ansi.Strip(m.View())
	if strings.Count(frame, "✓ true") != 3 || !strings.Contains(frame, "Jobs 1–3 of 5") {
		t.Fatalf("expected 3 visible jobs and a more line:\n%s", frame)
	}
	if lines := strings.Split(frame, "\n"); len(lines) != m.height {
		t.Fatalf("frame has %d lines, want %d", len(lines), m.height)
	}
	res, _ := m.Update(tea.MouseMsg{Y: m.jobPanelTop(), Action: tea.MouseActionPress, Button: tea.MouseButtonWheelDown})
	*m = res.(Model)
	if m.jobOffset != 1 {
		t.Fatalf("wheel over panel should scroll jobs, offset=%d", m.jobOffset)
	}

	// Right-click dismisses a finished job.
	res, _ = m.Update(tea.MouseMsg{Y: m.jobPanelTop(), Action: tea.MouseActionPress, Button: tea.MouseButtonRight})
	*m = res.(Model)
	if len(m.jobs) != 4 {
		t.Fatalf("right-click should dismiss finished job, jobs=%d", len(m.jobs))
	}

	// Right-click on a running job kills its process group.
	wait := typeCommand(m, "sleep 30")
	res, _ = m.Update(tea.MouseMsg{Y: m.jobPanelTop(), Action: tea.MouseActionPress, Button: tea.MouseButtonRight})
	*m = res.(Model)
	start := time.Now()
	feedJobDone(t, m, wait)
	if time.Since(start) > 5*time.Second || m.jobs[0].exitCode != -1 {
		t.Fatalf("running job not killed: %+v", *m.jobs[0])
	}
	if !strings.Contains(ansi.Strip(m.View()), "✗ sleep 30  killed") {
		t.Fatalf("killed job not shown:\n%s", ansi.Strip(m.View()))
	}
}

func TestJobsZeroPasswordSudoElevation(t *testing.T) {
	if inner, ok := splitLeadingSudo("sudo apt update"); !ok || inner != "apt update" {
		t.Fatalf("splitLeadingSudo failed: (%q, %v)", inner, ok)
	}
	if _, ok := splitLeadingSudo("sudo -n apt update"); ok {
		t.Fatal("already non-interactive sudo should not be re-wrapped")
	}
	if _, ok := splitLeadingSudo("echo sudo hi"); ok {
		t.Fatal("non-leading sudo should not trigger elevation")
	}

	if got := resolveElevation(privEnv{hasSudo: true, hasPkexec: true, hasGUI: true}); got != elevPkexec {
		t.Fatalf("desktop without cached sudo should use pkexec, got %v", got)
	}
	if got := resolveElevation(privEnv{hasSudo: true, hasPkexec: true, hasGUI: true, sudoCached: true}); got != elevSudoCached {
		t.Fatalf("cached sudo should be reused, got %v", got)
	}
	if got := resolveElevation(privEnv{hasSudo: true, hasAskpass: true, hasGUI: true}); got != elevSudoAskpass {
		t.Fatalf("SUDO_ASKPASS should be used when set, got %v", got)
	}
	if got := resolveElevation(privEnv{hasSudo: true, hasPkexec: true, hasGUI: false}); got != elevSudoTTY {
		t.Fatalf("headless SSH should fall back to sudo TTY, got %v", got)
	}

	pk := rewriteSudoForPkexec("apt update", "/tmp/my dir")
	if pk != "pkexec sh -c 'cd '\\''/tmp/my dir'\\'' && apt update'" {
		t.Fatalf("unexpected pkexec rewrite: %q", pk)
	}

	// SUDO_ASKPASS path validates without leaving TUI and starts job on success.
	t.Setenv("SHELL", "sh")
	root, _, _, _ := setupTestTree(t)
	m, _, _, _ := newTestModel(t, root)
	defer func() { m.stopJobs() }()

	askCalled := false
	m.privEnvFn = func() privEnv { return privEnv{hasSudo: true, hasAskpass: true, hasGUI: true} }
	m.sudoAskpassFn = func(context.Context) error {
		askCalled = true
		return nil
	}
	cmd := m.runCommand("sudo echo ok")
	if cmd == nil {
		t.Fatal("expected askpass cmd")
	}
	if b, ok := cmd().(tea.BatchMsg); ok {
		for _, c := range b {
			if c != nil {
				if done, ok := c().(sudoAuthDoneMsg); ok {
					if done.fromTTY || done.err != nil || done.execCmd != "sudo -n echo ok" {
						t.Fatalf("unexpected sudoAuthDoneMsg: %+v", done)
					}
				}
			}
		}
	}
	if !askCalled {
		t.Fatal("expected sudoAskpassFn to be invoked")
	}
}

func TestPrefsPersistenceAndMerge(t *testing.T) {
	path := filepath.Join(t.TempDir(), "nv", "config.json")
	got, err := LoadPrefs(path)
	if err != nil || got.DirPreview != true || got.Depth != 2 || !got.PrintOnExit || got.Auth != "auto" {
		t.Fatalf("unexpected defaults: %+v, %v", got, err)
	}

	want := Prefs{
		Dotfiles:    true,
		SortBy:      "size",
		Reverse:     true,
		DirPreview:  false,
		Full:        true,
		Depth:       4,
		PrintOnExit: false,
		Auth:        "pkexec",
		CmdHistory:  []string{"git status", "ls -la"},
	}
	if err := SavePrefs(path, want); err != nil {
		t.Fatal(err)
	}
	loaded, err := LoadPrefs(path)
	if err != nil || loaded.Dotfiles != want.Dotfiles || loaded.SortBy != want.SortBy ||
		loaded.DirPreview != want.DirPreview || loaded.Depth != want.Depth ||
		loaded.PrintOnExit != want.PrintOnExit || loaded.Auth != want.Auth || len(loaded.CmdHistory) != 2 {
		t.Fatalf("round-trip mismatch: got %+v, err=%v", loaded, err)
	}

	// Explicit CLI flags override saved preferences while unset flags inherit them.
	cfg, err := parseArgs([]string{"--preview", "-X"})
	if err != nil {
		t.Fatal(err)
	}
	opts, full, depth, dirPreview := mergePrefs(cfg, loaded)
	if !dirPreview || opts.SortBy != "extension" || !opts.Dotfiles || !full || depth != 4 {
		t.Fatalf("mergePrefs mismatch: opts=%+v full=%v depth=%d preview=%v", opts, full, depth, dirPreview)
	}
}

func TestDirPreviewToggleAndSettingsModal(t *testing.T) {
	root, _, _, _ := setupTestTree(t)
	var saved []Prefs
	m := NewModelWithPrefs(root, ListOptions{}, false, 2, true, DefaultPrefs(), func(p Prefs) error {
		saved = append(saved, p)
		return nil
	})
	m.listDirFn = listDirFallback
	_ = m.loadInitialDir()
	res, cmd := m.Update(tea.WindowSizeMsg{Width: 100, Height: 24})
	m = res.(Model)
	if cmd != nil {
		res, _ = m.Update(cmd())
		m = res.(Model)
	}
	// Load initial children so inside.txt is visible.
	if initCmd := m.Init(); initCmd != nil {
		res, _ = m.Update(initCmd())
		m = res.(Model)
	}
	if !strings.Contains(ansi.Strip(m.View()), "inside.txt") {
		t.Fatal("expected inside.txt preview initially when DirPreview is ON")
	}

	// Press 'p' to toggle DirPreview OFF -> collapses folder preview and persists.
	res, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("p")})
	m = res.(Model)
	if m.dirPreview || strings.Contains(ansi.Strip(m.View()), "inside.txt") {
		t.Fatalf("expected folder previews collapsed after 'p', dirPreview=%v", m.dirPreview)
	}
	if len(saved) == 0 || saved[len(saved)-1].DirPreview {
		t.Fatalf("expected DirPreview=false persisted, got %+v", saved)
	}

	// Static tree with dirPreview=false hides nested children.
	var staticBuf bytes.Buffer
	if err := RenderStaticTreeWithPreview(root, ListOptions{}, 80, false, 2, false, &staticBuf); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(ansi.Strip(staticBuf.String()), "inside.txt") {
		t.Fatalf("static tree with dirPreview=false should not include nested files:\n%s", staticBuf.String())
	}

	// Open Settings modal with ',' and click row 0 (Directory Previews) to turn it back ON.
	res, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(",")})
	m = res.(Model)
	if m.modal != modalSettings {
		t.Fatalf("expected modalSettings, got %v", m.modal)
	}
	spec := m.computeModalSpec()
	res, _ = m.Update(tea.MouseMsg{X: spec.boxX + 6, Y: spec.contentY, Button: tea.MouseButtonLeft, Action: tea.MouseActionPress})
	m = res.(Model)
	if !m.dirPreview {
		t.Fatal("clicking Directory Previews row should toggle it back ON")
	}
	// Click outside modal closes it cleanly.
	res, _ = m.Update(tea.MouseMsg{X: 0, Y: 0, Button: tea.MouseButtonLeft, Action: tea.MouseActionPress})
	m = res.(Model)
	if m.modal != modalNone {
		t.Fatalf("clicking outside Settings modal should close it, got %v", m.modal)
	}
}

func TestEnhancedCommandPromptEditingHistoryAndCompletion(t *testing.T) {
	root, _, _, _ := setupTestTree(t)
	m, _, _, _ := newTestModel(t, root)
	m.cmdHistory = []string{"echo first", "echo second"}

	// Open prompt via 't', type "echo world", move left 5, insert "hello ".
	res, _ := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("t")})
	*m = res.(Model)
	res, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("echo world")})
	*m = res.(Model)
	for i := 0; i < 5; i++ {
		res, _ = m.Update(tea.KeyMsg{Type: tea.KeyLeft})
		*m = res.(Model)
	}
	res, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("hello ")})
	*m = res.(Model)
	if m.cmdInput != "echo hello world" {
		t.Fatalf("mid-line insert failed: %q", m.cmdInput)
	}

	// Ctrl+W deletes previous word ("hello ").
	res, _ = m.Update(tea.KeyMsg{Type: tea.KeyCtrlW})
	*m = res.(Model)
	if m.cmdInput != "echo world" {
		t.Fatalf("Ctrl+W failed: %q", m.cmdInput)
	}

	// Up arrow navigates history while preserving draft; Down arrow restores draft.
	res, _ = m.Update(tea.KeyMsg{Type: tea.KeyUp})
	*m = res.(Model)
	if m.cmdInput != "echo second" {
		t.Fatalf("history up expected 'echo second', got %q", m.cmdInput)
	}
	res, _ = m.Update(tea.KeyMsg{Type: tea.KeyUp})
	*m = res.(Model)
	if m.cmdInput != "echo first" {
		t.Fatalf("history up 2 expected 'echo first', got %q", m.cmdInput)
	}
	res, _ = m.Update(tea.KeyMsg{Type: tea.KeyDown})
	*m = res.(Model)
	res, _ = m.Update(tea.KeyMsg{Type: tea.KeyDown})
	*m = res.(Model)
	if m.cmdInput != "echo world" {
		t.Fatalf("history down should restore draft 'echo world', got %q", m.cmdInput)
	}

	// Ctrl+U clears line; Tab completes "not" -> "notes.md ".
	res, _ = m.Update(tea.KeyMsg{Type: tea.KeyEnd})
	*m = res.(Model)
	res, _ = m.Update(tea.KeyMsg{Type: tea.KeyCtrlU})
	*m = res.(Model)
	res, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("cat not")})
	*m = res.(Model)
	res, _ = m.Update(tea.KeyMsg{Type: tea.KeyTab})
	*m = res.(Model)
	if m.cmdInput != "cat notes.md " {
		t.Fatalf("Tab completion expected 'cat notes.md ', got %q", m.cmdInput)
	}
}

func TestInitSnippetsAndUpgradeChecksum(t *testing.T) {
	for _, sh := range []string{"bash", "zsh", "fish", "pwsh"} {
		out, err := initShellSnippet(sh)
		if err != nil || !strings.Contains(out, "NV_DEST_FILE") {
			t.Fatalf("initShellSnippet(%q) failed: %v", sh, err)
		}
	}
	if _, err := initShellSnippet("unknown"); err == nil {
		t.Fatal("expected error for unknown shell")
	}

	payload := []byte("nv-binary")
	sum := sha256.Sum256(payload)
	txt := hex.EncodeToString(sum[:]) + "  nv_2.0.0_linux_amd64.tar.gz\n"
	if err := verifyChecksum(payload, "nv_2.0.0_linux_amd64.tar.gz", txt); err != nil {
		t.Fatalf("verifyChecksum failed: %v", err)
	}
	if err := verifyChecksum([]byte("bad"), "nv_2.0.0_linux_amd64.tar.gz", txt); err == nil {
		t.Fatal("expected checksum mismatch error")
	}
}
