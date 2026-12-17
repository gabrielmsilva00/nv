package main

import (
	"context"
	"io/fs"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

const (
	defaultSearchDepth    = 4
	maxSearchDepth        = 10
	maxRecursiveWalkItems = 20000
	maxSearchResultRows   = 300
	recursiveWalkTimeout  = 2 * time.Second
)

// heavySkipDirs are skipped during recursive search when SearchSkipHeavy is enabled.
var heavySkipDirs = map[string]struct{}{
	".git":         {},
	".hg":          {},
	".svn":         {},
	"node_modules": {},
	"vendor":       {},
	"target":       {},
	"__pycache__":  {},
	".venv":        {},
	"venv":         {},
	".next":        {},
	".nuxt":        {},
	".cache":       {},
	"dist":         {},
	"build":        {},
}

// SearchEntry is a cached filesystem item discovered by recursive directory walk.
type SearchEntry struct {
	Path      string
	ParentDir string
	RelPath   string
	RelLower  string
	Name      string
	NameLower string
	IsDir     bool
	Depth     int
}

// SearchMatch pairs a matched SearchEntry with its relevance rank score.
type SearchMatch struct {
	Entry SearchEntry
	Score int
}

// WalkSearchIndex walks root up to maxDepth directory levels (1 = direct children,
// 2 = children + grandchildren, etc.) and returns a flat slice of SearchEntry values.
// It stops early on context cancellation, timeout, or entry cap so huge trees stay snappy.
func WalkSearchIndex(ctx context.Context, root string, maxDepth int, dotfiles, skipHeavy bool) ([]SearchEntry, bool) {
	if maxDepth <= 0 {
		return nil, false
	}
	cleanRoot := filepath.Clean(root)
	if ctx == nil {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(context.Background(), recursiveWalkTimeout)
		defer cancel()
	}

	var entries []SearchEntry
	truncated := false

	_ = filepath.WalkDir(cleanRoot, func(path string, d fs.DirEntry, err error) error {
		if ctx.Err() != nil {
			truncated = true
			return fs.SkipAll
		}
		if err != nil {
			if d != nil && d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		if path == cleanRoot {
			return nil
		}

		rel, relErr := filepath.Rel(cleanRoot, path)
		if relErr != nil || rel == "." {
			return nil
		}
		relSlash := filepath.ToSlash(rel)
		depth := strings.Count(relSlash, "/") + 1
		name := d.Name()
		isDir := d.IsDir()

		if !dotfiles && strings.HasPrefix(name, ".") {
			if isDir {
				return fs.SkipDir
			}
			return nil
		}

		if isDir && skipHeavy {
			if _, skip := heavySkipDirs[name]; skip {
				return fs.SkipDir
			}
		}

		if depth > maxDepth {
			if isDir {
				return fs.SkipDir
			}
			return nil
		}

		entries = append(entries, SearchEntry{
			Path:      path,
			ParentDir: filepath.Dir(path),
			RelPath:   relSlash,
			RelLower:  strings.ToLower(relSlash),
			Name:      name,
			NameLower: strings.ToLower(name),
			IsDir:     isDir,
			Depth:     depth,
		})

		if len(entries) >= maxRecursiveWalkItems {
			truncated = true
			return fs.SkipAll
		}

		if isDir && depth >= maxDepth {
			return fs.SkipDir
		}
		return nil
	})

	return entries, truncated
}

// RankSearchEntries filters and ranks cached recursive entries against a space-tokenized query.
func RankSearchEntries(entries []SearchEntry, query string, limit int) ([]SearchMatch, int) {
	tokens := strings.Fields(strings.ToLower(strings.TrimSpace(query)))
	if len(tokens) == 0 {
		return nil, 0
	}

	var matches []SearchMatch
	for _, e := range entries {
		score, ok := scoreSearchEntry(e, tokens)
		if !ok {
			continue
		}
		matches = append(matches, SearchMatch{Entry: e, Score: score})
	}

	total := len(matches)
	sort.SliceStable(matches, func(i, j int) bool {
		if matches[i].Score != matches[j].Score {
			return matches[i].Score > matches[j].Score
		}
		if matches[i].Entry.Depth != matches[j].Entry.Depth {
			return matches[i].Entry.Depth < matches[j].Entry.Depth
		}
		if len(matches[i].Entry.RelPath) != len(matches[j].Entry.RelPath) {
			return len(matches[i].Entry.RelPath) < len(matches[j].Entry.RelPath)
		}
		return matches[i].Entry.RelLower < matches[j].Entry.RelLower
	})

	if limit > 0 && len(matches) > limit {
		matches = matches[:limit]
	}
	return matches, total
}

func scoreSearchEntry(e SearchEntry, tokens []string) (int, bool) {
	total := 0
	for _, tok := range tokens {
		s := scoreSearchToken(e.NameLower, e.RelLower, tok)
		if s == 0 {
			return 0, false
		}
		total += s
	}
	// Prefer shallower matches slightly on close ties.
	total -= e.Depth * 8
	if e.IsDir {
		total += 4
	}
	return total, true
}

func scoreSearchToken(nameLower, relLower, tok string) int {
	if nameLower == tok {
		return 1000
	}
	if strings.HasPrefix(nameLower, tok) {
		return 820
	}
	if idx := strings.Index(nameLower, tok); idx >= 0 {
		return 640 - min(idx, 100)
	}
	if idx := strings.Index(relLower, tok); idx >= 0 {
		return 420 - min(idx, 120)
	}
	if fuzzyMatchPath(nameLower, tok) {
		return 240
	}
	if fuzzyMatchPath(relLower, tok) {
		return 140
	}
	return 0
}

func fuzzyMatchPath(haystack, needle string) bool {
	if len(needle) > len(haystack) {
		return false
	}
	j := 0
	for i := 0; i < len(haystack) && j < len(needle); i++ {
		if haystack[i] == needle[j] {
			j++
		}
	}
	return j == len(needle)
}
