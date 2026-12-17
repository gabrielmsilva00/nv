package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

const maxCmdHistory = 50

// Prefs stores persistent user preferences for nv across sessions.
// Explicit CLI flags override saved preferences for the current run.
type Prefs struct {
	Dotfiles        bool     `json:"dotfiles"`
	SortBy          string   `json:"sort_by"` // "", "size", "extension"
	Reverse         bool     `json:"reverse"`
	DirPreview      bool     `json:"dir_preview"`       // auto-expand folder previews on navigation
	Full            bool     `json:"full"`              // disable per-folder item capping
	Depth           int      `json:"depth"`             // recursion depth for -f
	PrintOnExit     bool     `json:"print_on_exit"`     // print static tree on commit exit
	Auth            string   `json:"auth"`              // "auto", "pkexec", "sudo"
	SearchFirst     bool     `json:"search_first"`      // default true: type anywhere to filter live
	SearchDepth     int      `json:"search_depth"`      // recursive search depth (0 = local only, 1..10 = recursive)
	SearchSkipHeavy bool     `json:"search_skip_heavy"` // default true: skip .git, node_modules, vendor, etc.
	CmdHistory      []string `json:"cmd_history,omitempty"`
}

// DefaultPrefs returns nv's out-of-the-box preferences.
func DefaultPrefs() Prefs {
	return Prefs{
		DirPreview:      true,
		Depth:           2,
		PrintOnExit:     true,
		Auth:            "auto",
		SearchFirst:     true,
		SearchDepth:     defaultSearchDepth,
		SearchSkipHeavy: true,
	}
}

// ConfigPath returns the preferences file location ($NV_CONFIG_DIR or OS config dir).
func ConfigPath() (string, error) {
	dir := os.Getenv("NV_CONFIG_DIR")
	if dir == "" {
		base, err := os.UserConfigDir()
		if err != nil {
			return "", err
		}
		dir = filepath.Join(base, "nv")
	}
	return filepath.Join(dir, "config.json"), nil
}

// LoadPrefs reads preferences from path. Missing files return DefaultPrefs;
// corrupt JSON returns DefaultPrefs along with an error.
func LoadPrefs(path string) (Prefs, error) {
	p := DefaultPrefs()
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return p, nil
	}
	if err != nil {
		return p, err
	}
	if err := json.Unmarshal(data, &p); err != nil {
		return DefaultPrefs(), fmt.Errorf("invalid %s: %w", path, err)
	}
	p.sanitize()
	return p, nil
}

func (p *Prefs) sanitize() {
	switch p.SortBy {
	case "", "size", "extension":
	default:
		p.SortBy = ""
	}
	if p.Depth < 1 {
		p.Depth = 2
	}
	if p.Depth > 10 {
		p.Depth = 10
	}
	switch strings.ToLower(p.Auth) {
	case "auto", "pkexec", "sudo":
		p.Auth = strings.ToLower(p.Auth)
	default:
		p.Auth = "auto"
	}
	if p.SearchDepth < 0 {
		p.SearchDepth = 0
	}
	if p.SearchDepth > maxSearchDepth {
		p.SearchDepth = maxSearchDepth
	}
	if len(p.CmdHistory) > maxCmdHistory {
		p.CmdHistory = p.CmdHistory[len(p.CmdHistory)-maxCmdHistory:]
	}
}

// SavePrefs writes preferences atomically via temp file + rename.
func SavePrefs(path string, p Prefs) error {
	p.sanitize()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	data, err := json.MarshalIndent(p, "", "  ")
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), "config.*.tmp")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	if _, err := tmp.Write(append(data, '\n')); err != nil {
		tmp.Close()
		os.Remove(tmpName)
		return err
	}
	if err := tmp.Close(); err != nil {
		os.Remove(tmpName)
		return err
	}
	if err := os.Rename(tmpName, path); err != nil {
		os.Remove(tmpName)
		return err
	}
	return nil
}

// appendCmdHistory deduplicates adjacent/previous occurrences and caps length.
func appendCmdHistory(hist []string, cmd string) []string {
	cmd = strings.TrimSpace(cmd)
	if cmd == "" {
		return hist
	}
	out := make([]string, 0, len(hist)+1)
	for _, h := range hist {
		if h != cmd {
			out = append(out, h)
		}
	}
	out = append(out, cmd)
	if len(out) > maxCmdHistory {
		out = out[len(out)-maxCmdHistory:]
	}
	return out
}
