**English** · [Português](README.pt-BR.md) · [Español](README.es.md)

# nv v2 — Terminal Directory Tree & Mouse-Navigable Explorer

`nv` is a fast, native Go TUI and directory tree explorer for Linux, macOS, and Windows. Navigate folders with mouse or keyboard, preview nested directory trees inline, run background shell commands in any folder, and `cd` directly into your destination on exit.

Built with Bubble Tea & Lipgloss (Dracula-styled) — uses `lsd` icons/colors automatically when installed, with a clean built-in fallback when `lsd` is absent.

## Quick Install

### Linux / Termux / macOS / BSD
```bash
curl -fsSL https://raw.githubusercontent.com/gabrielmsilva00/nv/main/install.sh | bash
```

Auto-repair mode (**`--fix`** — installs missing deps, removes shadowed binaries, fixes Termux `$PREFIX/bin` & shell wrapper, and falls back to native Go build if needed):
```bash
curl -fsSL https://raw.githubusercontent.com/gabrielmsilva00/nv/main/install.sh | bash -s -- --fix
```

Optional installer flags:
```bash
# Install system-wide to /usr/local/bin (uses sudo)
curl -fsSL https://raw.githubusercontent.com/gabrielmsilva00/nv/main/install.sh | bash -s -- --usr

# Install to a custom directory or build natively from source
curl -fsSL https://raw.githubusercontent.com/gabrielmsilva00/nv/main/install.sh | bash -s -- --dir ~/bin --no-shell-hook --version 2.0.0
curl -fsSL https://raw.githubusercontent.com/gabrielmsilva00/nv/main/install.sh | bash -s -- --from-source
```

> `install.sh` installs the binary (to `$PREFIX/bin` on Termux or `~/.local/bin` elsewhere) and adds the `nv()` shell wrapper (`nv --init bash|zsh`) so exiting `nv` changes your shell's working directory automatically. For Fish or PowerShell, run `nv --init fish` or `nv --init pwsh`.

### Windows (PowerShell)
```powershell
irm https://raw.githubusercontent.com/gabrielmsilva00/nv/main/install.ps1 | iex
# Auto-repair mode:
& ([scriptblock]::Create((irm https://raw.githubusercontent.com/gabrielmsilva00/nv/main/install.ps1))) -Fix
```

### Build from Source (Go 1.24+)
```bash
git clone https://github.com/gabrielmsilva00/nv.git
cd nv
make install   # builds and installs to ~/.local/bin/nv
```

### Self-Upgrade
```bash
nv --self-upgrade
```

## Highlights in v2

- **Native Cross-Platform Go Binary (16 Targets)**: Instant startup with prebuilt static binaries for Linux (`amd64`/`arm64`/`arm`/`386`/`riscv64`), Android/Termux (`android/arm64`, required by Android seccomp, with `termux-open` & `termux-clipboard-set`), macOS (`amd64`/`arm64`), Windows (`amd64`/`arm64`/`386`), FreeBSD, OpenBSD, and NetBSD — plus automatic native source fallback in `install.sh`.
- **Full Mouse & Dracula-Styled TUI**: Click breadcrumbs to jump up, click chevrons (`▾`/`▸`) to expand/collapse inline previews, click `[prev]`, `[.*]`, `[sort]`, and `[⚙]` header pills, double-click to open files, right-click or `Ctrl+Click` to copy paths, wheel scroll, and mouse back/forward history.
- **Directory Preview Toggle (`p` / `[prev]` / `--no-preview`)**: Choose whether nested folder previews stay expanded or collapsed by default — works in both interactive TUI and static tree output.
- **Interactive Settings Modal (`,` / `[⚙]`)**: Full mouse & keyboard configuration menu (directory previews, dotfiles, sort order, reverse sort, full listing, tree depth, print-on-exit, sudo elevation mode, plus one-click Reset Defaults).
- **Persistent User Preferences**: All toggles, sort choices, preview mode, settings, and shell command history are saved automatically to `~/.config/nv/config.json`. Explicit CLI flags override saved defaults for that run.
- **Enhanced Command Prompt (`t`) & Background Jobs Panel**:
  - Full cursor editing (`←`/`→`, `Home`/`End`, `Ctrl+A`/`E`, `Ctrl+←`/`→` word jump, `Backspace`/`Delete`, `Ctrl+W`/`U`/`K`).
  - Persisted command history (`↑`/`↓` preserving your current draft).
  - Smart `Tab` filename/directory completion in the current folder (auto-quoting names with spaces).
  - `Ctrl+F` inserts the selected filename; `Ctrl+P` inserts the selected full path (shell-quoted).
  - Live spinner & output tail in the Jobs Panel; click a job to view full logs (`less` or built-in scrollable log viewer); right-click to stop/dismiss; auto-reloads directory when a job finishes.
- **Zero-Password Sudo Elevation**: Commands starting with `sudo ...` never read or store passwords inside `nv` — automatically resolves cached `sudo` ticket → `SUDO_ASKPASS` → native desktop Polkit dialog (`pkexec` preserving `cwd`, without leaving `nv`) → native `sudo -v` on `/dev/tty`.

## Usage

```bash
nv                       # Open interactive explorer in current directory
nv ~/projects            # Print tree and cd into ~/projects (instant mode)
nv -i ~/projects         # Force interactive mode in ~/projects
nv -p -a -S              # Static tree output with dotfiles sorted by size
nv --no-preview          # Start with directory previews collapsed
nv --init zsh            # Print shell integration function (bash, zsh, fish, pwsh)
nv --self-upgrade        # Upgrade binary from GitHub Releases
```

### Interactive Controls
| Input | Action |
| --- | --- |
| `↑`/`↓`, `j`/`k`, Wheel | Move selection / scroll (`g`/`G`, `PgUp`/`PgDn`) |
| `Enter` / Click / Double-Click | Enter folder or open file with system default handler |
| `Space` / `Tab` / Click `▾`/`▸` | Expand or collapse selected folder preview inline |
| `←`/`→`, `h`/`l`, `Backspace` | Collapse/parent or expand/enter |
| `[` / `]` / `Alt+←`/`→` / Side mouse | Directory history back / forward |
| `p` / Click `[prev]` | Toggle default directory previews ON/OFF (persisted) |
| `,` / Click `[⚙]` | Open interactive Settings modal |
| `.` / `a` / Click `[.*]` | Toggle hidden files (persisted) |
| `s` / `r` / Click `[sort]` | Cycle sort mode / reverse sort (right-click `[sort]` reverses) |
| `/` | Live filter (`Enter` locks, `Esc` clears) |
| `t` | Open command prompt in current directory (`↑↓` hist, `Tab` complete, `^F`/`^P` insert file/path) |
| `y` / `Y` / Right-Click / `Alt+Click` | Copy absolute path / relative path |
| `o` / Middle-Click | Open selected item via system default handler |
| Click Job / `L` | View full job output (`less` or inline scrollable log modal) |
| Right-Click Job | Stop running job / dismiss finished job |
| `?` | Open Help overlay |
| `q` / `Esc` | Quit, `cd` to current directory, and print tree (if enabled) |
| `Ctrl+C` | Cancel without changing directory |

## Preferences

Saved automatically to `${NV_CONFIG_DIR:-${XDG_CONFIG_HOME:-~/.config}/nv}/config.json`. Explicit CLI flags (`-a`, `-S`, `-X`, `-r`, `-f`, `-L`, `--preview`, `--no-preview`) override saved preferences for that run.

## Development

```bash
go vet ./...
go test -race ./...
make cross    # Cross-compile Linux, macOS, and Windows (amd64 + arm64)
make install  # Build and install to ~/.local/bin/nv
```

## License

Apache-2.0
