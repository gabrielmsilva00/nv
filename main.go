package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/term"
)

var version = "2.1.2"

type cliConfig struct {
	ShowHelp         bool
	ShowVersion      bool
	SelfUpgrade      bool
	NoMouse          bool
	InitShell        string
	ForceInteractive bool
	ForcePrint       bool
	Full             bool
	FullSet          bool
	Depth            int
	DepthSet         bool
	DirPreview       bool
	PreviewSet       bool
	DotfilesSet      bool
	SortSet          bool
	ReverseSet       bool
	SearchFirst      bool
	SearchFirstSet   bool
	SearchDepth      int
	SearchDepthSet   bool
	TargetDir        string
	Opts             ListOptions
}

func parseArgs(argv []string) (cliConfig, error) {
	cfg := cliConfig{
		Depth:      2,
		DirPreview: true,
	}

	positionalOnly := false
	for i := 0; i < len(argv); i++ {
		arg := argv[i]
		if positionalOnly {
			if cfg.TargetDir != "" {
				return cfg, fmt.Errorf("unexpected extra argument: %s", arg)
			}
			cfg.TargetDir = arg
			continue
		}

		if arg == "--" {
			positionalOnly = true
			continue
		}

		switch arg {
		case "-h", "--help":
			cfg.ShowHelp = true
			return cfg, nil
		case "-v", "--version":
			cfg.ShowVersion = true
			return cfg, nil
		case "--self-upgrade":
			cfg.SelfUpgrade = true
			return cfg, nil
		case "--no-mouse":
			cfg.NoMouse = true
			continue
		case "--self-install", "--self-alias", "--self-unalias", "--self-uninstall":
			return cfg, fmt.Errorf("%s is deprecated: use install.sh or `nv --init <bash|zsh|fish|pwsh>`", arg)
		case "--init":
			if i+1 >= len(argv) {
				return cfg, fmt.Errorf("flag --init requires a shell name (bash, zsh, fish, pwsh)")
			}
			cfg.InitShell = argv[i+1]
			i++
			continue
		case "--preview":
			cfg.DirPreview = true
			cfg.PreviewSet = true
			continue
		case "--no-preview":
			cfg.DirPreview = false
			cfg.PreviewSet = true
			continue
		case "--search-first":
			cfg.SearchFirst = true
			cfg.SearchFirstSet = true
			continue
		case "--nav-mode", "--no-search-first":
			cfg.SearchFirst = false
			cfg.SearchFirstSet = true
			continue
		case "--search-depth":
			if i+1 >= len(argv) {
				return cfg, fmt.Errorf("flag --search-depth requires a non-negative integer (0-%d)", maxSearchDepth)
			}
			n, err := strconv.Atoi(argv[i+1])
			if err != nil || n < 0 || n > maxSearchDepth {
				return cfg, fmt.Errorf("invalid search depth %q: must be between 0 and %d", argv[i+1], maxSearchDepth)
			}
			cfg.SearchDepth = n
			cfg.SearchDepthSet = true
			i++
			continue
		case "-a", "-dt", "--dotfiles":
			cfg.Opts.Dotfiles = true
			cfg.DotfilesSet = true
			continue
		case "-f", "--full":
			cfg.Full = true
			cfg.FullSet = true
			continue
		case "-r", "--reverse":
			cfg.Opts.Reverse = true
			cfg.ReverseSet = true
			continue
		case "-S":
			cfg.Opts.SortBy = "size"
			cfg.SortSet = true
			continue
		case "-X":
			cfg.Opts.SortBy = "extension"
			cfg.SortSet = true
			continue
		case "-i", "--interactive":
			cfg.ForceInteractive = true
			continue
		case "-p", "--print":
			cfg.ForcePrint = true
			continue
		case "-L", "-t", "--depth":
			if i+1 >= len(argv) {
				return cfg, fmt.Errorf("flag %s requires a positive integer", arg)
			}
			n, err := strconv.Atoi(argv[i+1])
			if err != nil || n < 1 {
				return cfg, fmt.Errorf("invalid depth %q: must be a positive integer", argv[i+1])
			}
			cfg.Depth = n
			cfg.DepthSet = true
			i++
			continue
		}

		if strings.HasPrefix(arg, "--init=") {
			cfg.InitShell = strings.TrimPrefix(arg, "--init=")
			continue
		}

		if strings.HasPrefix(arg, "--search-depth=") {
			raw := strings.TrimPrefix(arg, "--search-depth=")
			n, err := strconv.Atoi(raw)
			if err != nil || n < 0 || n > maxSearchDepth {
				return cfg, fmt.Errorf("invalid search depth %q: must be between 0 and %d", raw, maxSearchDepth)
			}
			cfg.SearchDepth = n
			cfg.SearchDepthSet = true
			continue
		}

		if strings.HasPrefix(arg, "--depth=") {
			raw := strings.TrimPrefix(arg, "--depth=")
			n, err := strconv.Atoi(raw)
			if err != nil || n < 1 {
				return cfg, fmt.Errorf("invalid depth %q: must be a positive integer", raw)
			}
			cfg.Depth = n
			cfg.DepthSet = true
			continue
		}

		if strings.HasPrefix(arg, "--") {
			return cfg, fmt.Errorf("unknown flag: %s", arg)
		}

		if strings.HasPrefix(arg, "-") && len(arg) > 1 {
			// Handle combined short flags such as -af, -ia, -pr, -SX.
			chars := arg[1:]
			for idx := 0; idx < len(chars); idx++ {
				ch := chars[idx]
				switch ch {
				case 'h':
					cfg.ShowHelp = true
					return cfg, nil
				case 'v':
					cfg.ShowVersion = true
					return cfg, nil
				case 'a':
					cfg.Opts.Dotfiles = true
					cfg.DotfilesSet = true
				case 'f':
					cfg.Full = true
					cfg.FullSet = true
				case 'r':
					cfg.Opts.Reverse = true
					cfg.ReverseSet = true
				case 'S':
					cfg.Opts.SortBy = "size"
					cfg.SortSet = true
				case 'X':
					cfg.Opts.SortBy = "extension"
					cfg.SortSet = true
				case 'i':
					cfg.ForceInteractive = true
				case 'p':
					cfg.ForcePrint = true
				case 'L', 't':
					rest := chars[idx+1:]
					if rest == "" {
						if i+1 >= len(argv) {
							return cfg, fmt.Errorf("flag -%c requires a positive integer", ch)
						}
						rest = argv[i+1]
						i++
					}
					n, err := strconv.Atoi(rest)
					if err != nil || n < 1 {
						return cfg, fmt.Errorf("invalid depth %q: must be a positive integer", rest)
					}
					cfg.Depth = n
					cfg.DepthSet = true
					idx = len(chars) // consumed remainder of token
				default:
					return cfg, fmt.Errorf("unknown flag: -%c", ch)
				}
			}
			continue
		}

		if cfg.TargetDir != "" {
			return cfg, fmt.Errorf("unexpected extra argument: %s", arg)
		}
		cfg.TargetDir = arg
	}

	if cfg.ForceInteractive && cfg.ForcePrint {
		return cfg, fmt.Errorf("cannot combine --interactive (-i) and --print (-p)")
	}

	return cfg, nil
}

// mergePrefs overlays persisted defaults underneath any explicitly passed CLI flags.
func mergePrefs(cfg cliConfig, prefs Prefs) (ListOptions, bool, int, bool) {
	opts := ListOptions{
		Dotfiles: prefs.Dotfiles,
		Reverse:  prefs.Reverse,
		SortBy:   prefs.SortBy,
	}
	if cfg.DotfilesSet {
		opts.Dotfiles = cfg.Opts.Dotfiles
	}
	if cfg.ReverseSet {
		opts.Reverse = cfg.Opts.Reverse
	}
	if cfg.SortSet {
		opts.SortBy = cfg.Opts.SortBy
	}
	full := prefs.Full
	if cfg.FullSet {
		full = cfg.Full
	}
	depth := prefs.Depth
	if cfg.DepthSet {
		depth = cfg.Depth
	}
	dirPreview := prefs.DirPreview
	if cfg.PreviewSet {
		dirPreview = cfg.DirPreview
	}
	return opts, full, depth, dirPreview
}

func initShellSnippet(shell string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(shell)) {
	case "bash", "zsh":
		return `unalias nv 2>/dev/null || true
nv() {
  local tmp dir ret tmpbase
  tmpbase="${TMPDIR:-${PREFIX:+$PREFIX/tmp}}"
  if [ -n "$tmpbase" ]; then
    tmp=$(mktemp "$tmpbase/nv-dest.XXXXXX") || return 1
  else
    tmp=$(mktemp) || return 1
  fi

  NV_DEST_FILE="$tmp" command nv "$@"
  ret=$?

  if [ -s "$tmp" ]; then
    dir=$(cat "$tmp")
    if [ -d "$dir" ] && [ "$dir" != "$PWD" ]; then
      builtin cd -- "$dir"
    fi
  fi

  command rm -f -- "$tmp"
  return "$ret"
}
`, nil
	case "fish":
		return `function nv --wraps nv --description 'Navigate directories with nv'
  set -l tmp (mktemp)
  or return 1
  NV_DEST_FILE="$tmp" command nv $argv
  set -l ret $status
  if test -s "$tmp"
    set -l dir (cat "$tmp")
    if test -d "$dir" -a "$dir" != "$PWD"
      cd -- "$dir"
    end
  end
  command rm -f -- "$tmp"
  return $ret
end
`, nil
	case "pwsh", "powershell":
		return `function nv {
  $tmp = [System.IO.Path]::GetTempFileName()
  try {
    $env:NV_DEST_FILE = $tmp
    & (Get-Command nv -CommandType Application | Select-Object -First 1).Source @args
    if (Test-Path $tmp) {
      $dir = (Get-Content $tmp -Raw).Trim()
      if ($dir -and (Test-Path $dir -PathType Container)) {
        Set-Location -LiteralPath $dir
      }
    }
  } finally {
    Remove-Item Env:NV_DEST_FILE -ErrorAction SilentlyContinue
    Remove-Item $tmp -Force -ErrorAction SilentlyContinue
  }
}
`, nil
	default:
		return "", fmt.Errorf("unsupported shell %q (supported: bash, zsh, fish, pwsh)", shell)
	}
}

func shouldRunInteractive(cfg cliConfig, isTTY bool) (bool, error) {
	if cfg.ForcePrint {
		return false, nil
	}
	if cfg.ForceInteractive {
		if !isTTY {
			return false, fmt.Errorf("--interactive requires an interactive terminal (TTY)")
		}
		return true, nil
	}
	if cfg.TargetDir == "" && isTTY {
		return true, nil
	}
	return false, nil
}

func resolveTargetDir(raw string) (string, error) {
	if raw == "" {
		cwd, err := os.Getwd()
		if err != nil {
			return "", fmt.Errorf("failed to get working directory: %w", err)
		}
		return filepath.Clean(cwd), nil
	}

	expanded := raw
	if expanded == "~" || strings.HasPrefix(expanded, "~/") {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", fmt.Errorf("failed to resolve home directory: %w", err)
		}
		if expanded == "~" {
			expanded = home
		} else {
			expanded = filepath.Join(home, expanded[2:])
		}
	}

	abs, err := filepath.Abs(expanded)
	if err != nil {
		return "", fmt.Errorf("invalid path %q: %w", raw, err)
	}

	info, err := os.Stat(abs)
	if err != nil {
		return "", fmt.Errorf("cannot access %q: %w", raw, err)
	}
	if !info.IsDir() {
		return "", fmt.Errorf("%q is not a directory", raw)
	}

	return filepath.Clean(abs), nil
}

func printHelp() {
	fmt.Printf(`nv v%s - Terminal directory tree & mouse-navigable explorer
https://github.com/%s
License: Apache-2.0

Install / Upgrade:
  curl -fsSL https://raw.githubusercontent.com/%s/main/install.sh | bash
  nv --self-upgrade

Usage:
  nv                       Open interactive mouse explorer in current directory
  nv [options] <directory> Print tree for directory and cd into it (instant mode)
  nv -i [directory]        Force interactive mouse explorer
  nv -p [options]          Force static tree output (no TUI)
  nv --init <shell>        Print cd-on-exit shell wrapper (bash, zsh, fish, pwsh)

Options:
  -a, -dt, --dotfiles      Include hidden files
  -f, --full               Disable per-folder item capping
  -L, -t, --depth N        Set recursion depth for -f (default: 2)
  -r, --reverse            Reverse sort order
  -S                       Sort by size
  -X                       Sort by extension
      --preview            Auto-expand directory previews (default)
      --no-preview         Keep directory previews collapsed by default
      --search-first       Default to Search-First typing mode (default)
      --nav-mode           Start in Shortcut/Nav mode (press / to search)
      --search-depth N     Recursive file search depth 0-10 (default: 4; 0=local)
  -i, --interactive        Force interactive mode
  -p, --print              Force static print mode
      --no-mouse           Disable terminal mouse reporting (mobile/SSH fallback)
      --init SHELL         Output shell integration function (bash, zsh, fish, pwsh)
      --self-upgrade       Download and install latest GitHub Release binary
  -v, --version            Show version
  -h, --help               Show this help

Mouse Controls (Interactive Mode):
  Click                    Enter directory or ".." / jump breadcrumb / expand "... (N more)" / select file
  Double-Click             Open file via system default handler
  Click ▾ / ▸ chevron      Collapse or expand folder preview inline
  Click [prev]/[.*]/[sort] Toggle directory previews, dotfiles, or sort mode (right-click sort reverses)
  Click [⚙]                Open interactive Settings modal
  Ctrl+Click / Right-Click Copy absolute path to clipboard
  Alt+Click                Copy path relative to current directory
  Middle-Click             Open file or directory via system default handler
  Scroll Wheel             Scroll viewport, jobs panel, or modals
  Mouse Back / Forward     Navigate directory history

Command Prompt & Background Jobs:
  t                        Open shell prompt in current directory
    ←/→, Home/End, Ctrl+A/E Cursor editing · Ctrl+W/U/K delete word/start/end
    ↑/↓                    Persisted command history (preserves draft)
    Tab                    Autocomplete filenames/dirs in current directory
    Ctrl+F / Ctrl+P        Insert selected filename / full path (shell-quoted)
    sudo <cmd>             Zero-password elevation (sudo ticket -> SUDO_ASKPASS -> pkexec -> TTY)
  Click job / L            View job output (less or inline scrollable log modal)
  Right-Click job          Stop a running job / dismiss a finished one

Keyboard Controls (Interactive Mode):
  ↑/↓, j/k                 Move selection
  Enter                    Enter directory or open file
  Space / Tab              Expand / collapse selected directory
  ←/→, h/l                 Collapse/up or expand/enter
  Backspace / -            Go to parent directory
  [ / ] or Alt+←/→         Directory history back / forward
  p                        Toggle directory previews on/off (persisted)
  ,                        Open interactive Settings modal (all choices persisted)
  ?                        Open Help overlay
  y / c                    Copy absolute path (Y / C for relative path)
  o                        Open selected item via system default handler
  . / a                    Toggle hidden files (persisted)
  s / r                    Cycle sort mode / toggle reverse order (persisted)
  /                        Live filter (Esc clears filter)
  q / Esc                  Quit, cd to current directory, and optionally print tree
  Ctrl+C                   Cancel without changing directory

Preferences:
  Saved automatically to ~/.config/nv/config.json (override dir via NV_CONFIG_DIR).
`, version, repoSlug, repoSlug)
}

func main() {
	cfg, err := parseArgs(os.Args[1:])
	if err != nil {
		fmt.Fprintf(os.Stderr, "nv: %v\n", err)
		os.Exit(1)
	}

	if cfg.ShowHelp {
		printHelp()
		return
	}
	if cfg.ShowVersion {
		fmt.Printf("nv v%s\n", version)
		return
	}
	if cfg.InitShell != "" {
		snippet, err := initShellSnippet(cfg.InitShell)
		if err != nil {
			fmt.Fprintf(os.Stderr, "nv: %v\n", err)
			os.Exit(1)
		}
		fmt.Print(snippet)
		return
	}
	if cfg.SelfUpgrade {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		if err := selfUpgrade(ctx, version, os.Stdout); err != nil {
			fmt.Fprintf(os.Stderr, "nv: %v\n", err)
			os.Exit(1)
		}
		return
	}

	targetDir, err := resolveTargetDir(cfg.TargetDir)
	if err != nil {
		fmt.Fprintf(os.Stderr, "nv: %v\n", err)
		os.Exit(1)
	}

	prefs := DefaultPrefs()
	cfgPath, cfgPathErr := ConfigPath()
	if cfgPathErr == nil && cfgPath != "" {
		loaded, loadErr := LoadPrefs(cfgPath)
		if loadErr != nil {
			fmt.Fprintf(os.Stderr, "nv: warning: %v (using defaults)\n", loadErr)
		} else {
			prefs = loaded
		}
	}

	opts, full, depth, dirPreview := mergePrefs(cfg, prefs)

	isTTY := term.IsTerminal(os.Stdin.Fd()) && term.IsTerminal(os.Stdout.Fd())
	interactive, err := shouldRunInteractive(cfg, isTTY)
	if err != nil {
		fmt.Fprintf(os.Stderr, "nv: %v\n", err)
		os.Exit(1)
	}

	if !interactive {
		if err := RenderStaticTreeWithPreview(targetDir, opts, 0, full, depth, dirPreview, os.Stdout); err != nil {
			fmt.Fprintf(os.Stderr, "nv: %v\n", err)
			os.Exit(1)
		}
		if err := WriteDestFile(targetDir); err != nil {
			fmt.Fprintf(os.Stderr, "nv: %v\n", err)
			os.Exit(1)
		}
		return
	}

	var saveFn func(Prefs) error
	if cfgPath != "" {
		saveFn = func(p Prefs) error { return SavePrefs(cfgPath, p) }
	}

	if cfg.SearchFirstSet {
		prefs.SearchFirst = cfg.SearchFirst
	}
	if cfg.SearchDepthSet {
		prefs.SearchDepth = cfg.SearchDepth
	}
	model := NewModelWithPrefs(targetDir, opts, full, depth, dirPreview, prefs, saveFn)
	progOpts := []tea.ProgramOption{tea.WithAltScreen()}
	if !cfg.NoMouse {
		progOpts = append(progOpts, tea.WithMouseAllMotion())
	}
	prog := tea.NewProgram(model, progOpts...)
	finalAny, err := prog.Run()
	finalModel, ok := finalAny.(Model)
	if ok {
		finalModel.stopJobs()
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "nv: %v\n", err)
		os.Exit(1)
	}
	if !ok {
		return
	}

	if finalModel.committed && !finalModel.cancelled {
		if err := WriteDestFile(finalModel.cwd); err != nil {
			fmt.Fprintf(os.Stderr, "nv: %v\n", err)
			os.Exit(1)
		}
		if finalModel.printOnExit {
			if err := RenderStaticTreeWithPreview(finalModel.cwd, finalModel.opts, 0, finalModel.full, finalModel.depth, finalModel.dirPreview, os.Stdout); err != nil {
				fmt.Fprintf(os.Stderr, "nv: %v\n", err)
				os.Exit(1)
			}
		}
	}
}
