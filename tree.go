package main

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"

	"github.com/charmbracelet/x/ansi"
	"github.com/charmbracelet/x/term"
)

// ListOptions controls how directory entries are listed and sorted.
type ListOptions struct {
	Dotfiles bool
	Reverse  bool
	SortBy   string // "", "size", "extension"
}

// Entry represents a single file or directory item inside a directory.
type Entry struct {
	Name      string
	Path      string
	Display   string
	IsDir     bool
	IsSymlink bool
}

// AdaptiveSubLimit preserves nv v1.0.0's adaptive preview line count per
// directory: 12 - (topCount / 2), clamped to [2, 10].
func AdaptiveSubLimit(topCount int) int {
	sLim := 12 - (topCount / 2)
	if sLim < 2 {
		return 2
	}
	if sLim > 10 {
		return 10
	}
	return sLim
}

func buildLSDCommonArgs(opts ListOptions) []string {
	args := []string{"--group-directories-first"}
	if opts.Dotfiles {
		args = append(args, "-A")
	}
	if opts.Reverse {
		args = append(args, "--reverse")
	}
	if opts.SortBy != "" {
		args = append(args, "--sort", opts.SortBy)
	}
	return args
}

// ListDir lists entries of dir using lsd (with icons, colors, and exact literal
// names) when available, falling back cleanly to os.ReadDir if lsd is absent or
// returns mismatched line counts.
func ListDir(dir string, opts ListOptions) ([]Entry, error) {
	lsdPath, err := exec.LookPath("lsd")
	if err == nil {
		entries, lsdErr := listDirLSD(lsdPath, dir, opts)
		if lsdErr == nil {
			return entries, nil
		}
		// If the directory itself cannot be read, propagate the real error instead
		// of masking it, unless fallback succeeds.
		if fallback, fbErr := listDirFallback(dir, opts); fbErr == nil {
			return fallback, nil
		}
		return nil, lsdErr
	}
	return listDirFallback(dir, opts)
}

func listDirLSD(lsdPath, dir string, opts ListOptions) ([]Entry, error) {
	common := buildLSDCommonArgs(opts)

	plainArgs := append([]string{"--literal", "--no-symlink", "--color=never", "--icon=never", "-1"}, common...)
	plainArgs = append(plainArgs, "--", dir)

	fmtArgs := append([]string{"--literal", "--color=always", "--icon=always", "-1"}, common...)
	fmtArgs = append(fmtArgs, "--", dir)

	var plainOut, plainErrBuf, fmtOut, fmtErrBuf bytes.Buffer
	var plainErr, fmtErr error

	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		cmd := exec.Command(lsdPath, plainArgs...)
		cmd.Stdout = &plainOut
		cmd.Stderr = &plainErrBuf
		plainErr = cmd.Run()
	}()
	go func() {
		defer wg.Done()
		cmd := exec.Command(lsdPath, fmtArgs...)
		cmd.Stdout = &fmtOut
		cmd.Stderr = &fmtErrBuf
		fmtErr = cmd.Run()
	}()
	wg.Wait()

	plainRaw := strings.TrimSuffix(plainOut.String(), "\n")
	fmtRaw := strings.TrimSuffix(fmtOut.String(), "\n")

	if plainRaw == "" && fmtRaw == "" {
		if plainErr != nil {
			msg := strings.TrimSpace(plainErrBuf.String())
			if msg != "" {
				return nil, errors.New(msg)
			}
			return nil, plainErr
		}
		if fmtErr != nil {
			msg := strings.TrimSpace(fmtErrBuf.String())
			if msg != "" {
				return nil, errors.New(msg)
			}
			return nil, fmtErr
		}
		return []Entry{}, nil
	}

	if plainErr != nil || fmtErr != nil {
		return nil, fmt.Errorf("lsd execution error")
	}

	plainLines := strings.Split(plainRaw, "\n")
	fmtLines := strings.Split(fmtRaw, "\n")
	if len(plainLines) != len(fmtLines) {
		return nil, fmt.Errorf("lsd line count mismatch (%d vs %d)", len(plainLines), len(fmtLines))
	}

	entries := make([]Entry, 0, len(plainLines))
	for i, name := range plainLines {
		if name == "" {
			continue
		}
		fullPath := filepath.Join(dir, name)
		linfo, lerr := os.Lstat(fullPath)
		isSymlink := lerr == nil && (linfo.Mode()&os.ModeSymlink != 0)

		sinfo, serr := os.Stat(fullPath)
		isDir := serr == nil && sinfo.IsDir()

		entries = append(entries, Entry{
			Name:      name,
			Path:      fullPath,
			Display:   fmtLines[i],
			IsDir:     isDir,
			IsSymlink: isSymlink,
		})
	}
	return entries, nil
}

func listDirFallback(dir string, opts ListOptions) ([]Entry, error) {
	dirEntries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}

	type sortItem struct {
		entry Entry
		size  int64
	}

	items := make([]sortItem, 0, len(dirEntries))
	for _, de := range dirEntries {
		name := de.Name()
		if !opts.Dotfiles && strings.HasPrefix(name, ".") {
			continue
		}
		fullPath := filepath.Join(dir, name)
		linfo, lerr := os.Lstat(fullPath)
		isSymlink := lerr == nil && (linfo.Mode()&os.ModeSymlink != 0)

		sinfo, serr := os.Stat(fullPath)
		isDir := serr == nil && sinfo.IsDir()
		var size int64
		if serr == nil {
			size = sinfo.Size()
		} else if lerr == nil {
			size = linfo.Size()
		}

		var display string
		switch {
		case isSymlink:
			display = "\x1b[36m " + name + "\x1b[0m"
		case isDir:
			display = "\x1b[1;34m " + name + "\x1b[0m"
		default:
			display = "\x1b[37m " + name + "\x1b[0m"
		}

		items = append(items, sortItem{
			entry: Entry{
				Name:      name,
				Path:      fullPath,
				Display:   display,
				IsDir:     isDir,
				IsSymlink: isSymlink,
			},
			size: size,
		})
	}

	sort.SliceStable(items, func(i, j int) bool {
		a, b := items[i], items[j]
		if a.entry.IsDir != b.entry.IsDir {
			return a.entry.IsDir
		}
		var cmp int
		switch opts.SortBy {
		case "size":
			if a.size < b.size {
				cmp = -1
			} else if a.size > b.size {
				cmp = 1
			}
		case "extension":
			extA := strings.ToLower(strings.TrimPrefix(filepath.Ext(a.entry.Name), "."))
			extB := strings.ToLower(strings.TrimPrefix(filepath.Ext(b.entry.Name), "."))
			cmp = strings.Compare(extA, extB)
		}
		if cmp == 0 {
			cmp = strings.Compare(strings.ToLower(a.entry.Name), strings.ToLower(b.entry.Name))
			if cmp == 0 {
				cmp = strings.Compare(a.entry.Name, b.entry.Name)
			}
		}
		if opts.Reverse {
			return cmp > 0
		}
		return cmp < 0
	})

	entries := make([]Entry, len(items))
	for i, it := range items {
		entries[i] = it.entry
	}
	return entries, nil
}

// FormatDirHeader formats the root header line matching nv v1.0.0 (`../<base>`).
func FormatDirHeader(dir string) string {
	arg := "/"
	if dir != "/" {
		arg = "../" + filepath.Base(dir)
	}

	if lsdPath, err := exec.LookPath("lsd"); err == nil {
		cmd := exec.Command(lsdPath, "--literal", "--group-directories-first", "--color=always", "--icon=always", "-d", "--", arg)
		cmd.Dir = dir
		var out bytes.Buffer
		cmd.Stdout = &out
		if err := cmd.Run(); err == nil {
			line := strings.TrimSuffix(out.String(), "\n")
			if line != "" {
				return line
			}
		}
	}

	return "\x1b[1;34m " + arg + "\x1b[0m"
}

// TruncateANSI appends prefix + content and truncates cleanly to cols display
// cells using ansi-aware width calculations, preserving colors and resetting SGR.
func TruncateANSI(prefix, content string, cols int) string {
	if cols <= 0 {
		return prefix + content
	}
	pw := ansi.StringWidth(prefix)
	cw := ansi.StringWidth(content)
	if pw+cw <= cols {
		return prefix + content
	}

	avail := cols - pw
	if avail <= 0 {
		res := ansi.Truncate(prefix, cols, "")
		if strings.Contains(res, "\x1b[") && !strings.HasSuffix(res, "\x1b[0m") {
			res += "\x1b[0m"
		}
		return res
	}

	tail := "..."
	if avail <= 3 {
		tail = ""
	}
	truncated := ansi.Truncate(content, avail, tail)
	if strings.Contains(truncated, "\x1b[") && !strings.HasSuffix(truncated, "\x1b[0m") {
		truncated += "\x1b[0m"
	}
	return prefix + truncated
}

// DetectTerminalCols returns terminal width minus 2 (matching v1.0.0) or 80.
func DetectTerminalCols() int {
	cols := 80
	if w, _, err := term.GetSize(os.Stdout.Fd()); err == nil && w > 0 {
		cols = w
	} else if w, _, err := term.GetSize(os.Stderr.Fd()); err == nil && w > 0 {
		cols = w
	}
	if cols > 2 {
		cols -= 2
	}
	return cols
}

// RenderStaticTree writes the classic nv directory tree (with previews) to w.
func RenderStaticTree(dir string, opts ListOptions, cols int, full bool, depth int, w io.Writer) error {
	return RenderStaticTreeWithPreview(dir, opts, cols, full, depth, true, w)
}

// RenderStaticTreeWithPreview writes the directory tree to w, optionally skipping
// nested directory previews when dirPreview is false (and full is false).
func RenderStaticTreeWithPreview(dir string, opts ListOptions, cols int, full bool, depth int, dirPreview bool, w io.Writer) error {
	if cols <= 0 {
		cols = DetectTerminalCols()
	}
	if depth <= 0 {
		depth = 2
	}

	if _, err := fmt.Fprintln(w, TruncateANSI("", FormatDirHeader(dir), cols)); err != nil {
		return err
	}

	if full {
		if lsdPath, err := exec.LookPath("lsd"); err == nil {
			args := append([]string{"--color=always", "--icon=always"}, buildLSDCommonArgs(opts)...)
			args = append(args, "--tree", "--depth", strconv.Itoa(depth), "--", dir)
			cmd := exec.Command(lsdPath, args...)
			var out bytes.Buffer
			cmd.Stdout = &out
			if err := cmd.Run(); err == nil || out.Len() > 0 {
				raw := strings.TrimSuffix(out.String(), "\n")
				if raw != "" {
					lines := strings.Split(raw, "\n")
					if len(lines) > 1 {
						for _, line := range lines[1:] {
							if _, werr := fmt.Fprintln(w, line); werr != nil {
								return werr
							}
						}
					}
				}
				return nil
			}
		}
		return renderFallbackFullTree(dir, opts, depth, 1, "", w)
	}

	entries, err := ListDir(dir, opts)
	if err != nil {
		return err
	}

	sLim := AdaptiveSubLimit(len(entries))

	// Preload children for top-level directories concurrently when previews are enabled.
	childMap := make(map[string][]Entry)
	if dirPreview {
		var mu sync.Mutex
		var wg sync.WaitGroup
		sem := make(chan struct{}, 8)

		for _, e := range entries {
			if !e.IsDir {
				continue
			}
			wg.Add(1)
			go func(entry Entry) {
				defer wg.Done()
				sem <- struct{}{}
				sub, subErr := ListDir(entry.Path, opts)
				<-sem
				if subErr == nil {
					mu.Lock()
					childMap[entry.Path] = sub
					mu.Unlock()
				}
			}(e)
		}
		wg.Wait()
	}

	for i, e := range entries {
		isLast := i == len(entries)-1
		connector := "├── "
		subPrefix := "│   "
		if isLast {
			connector = "└── "
			subPrefix = "    "
		}

		if _, err := fmt.Fprintln(w, TruncateANSI(connector, e.Display, cols)); err != nil {
			return err
		}

		if !e.IsDir || !dirPreview {
			continue
		}

		sub := childMap[e.Path]
		if len(sub) == 0 {
			continue
		}

		dispCnt := len(sub)
		hasMore := false
		if dispCnt > sLim {
			dispCnt = sLim
			hasMore = true
		}

		for j := 0; j < dispCnt; j++ {
			subConn := "├── "
			if j == dispCnt-1 && !hasMore {
				subConn = "└── "
			}
			if _, err := fmt.Fprintln(w, TruncateANSI(subPrefix+subConn, sub[j].Display, cols)); err != nil {
				return err
			}
		}
		if hasMore {
			if _, err := fmt.Fprintf(w, "%s└── ...\n", subPrefix); err != nil {
				return err
			}
		}
	}

	return nil
}

func renderFallbackFullTree(dir string, opts ListOptions, maxDepth, curDepth int, prefix string, w io.Writer) error {
	entries, err := ListDir(dir, opts)
	if err != nil {
		return nil
	}
	for i, e := range entries {
		isLast := i == len(entries)-1
		conn := "├── "
		nextPrefix := prefix + "│   "
		if isLast {
			conn = "└── "
			nextPrefix = prefix + "    "
		}
		if _, err := fmt.Fprintln(w, prefix+conn+e.Display); err != nil {
			return err
		}
		if e.IsDir && curDepth < maxDepth {
			if err := renderFallbackFullTree(e.Path, opts, maxDepth, curDepth+1, nextPrefix, w); err != nil {
				return err
			}
		}
	}
	return nil
}
