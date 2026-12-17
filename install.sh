#!/usr/bin/env bash
# nv universal installer & self-healer — https://github.com/gabrielmsilva00/nv
# Supports: Linux (glibc/musl), Android (Termux), WSL, macOS, FreeBSD, OpenBSD, NetBSD
# Usage:
#   curl -fsSL https://raw.githubusercontent.com/gabrielmsilva00/nv/main/install.sh | bash
#   curl -fsSL https://raw.githubusercontent.com/gabrielmsilva00/nv/main/install.sh | bash -s -- --fix
set -euo pipefail

TOOL="nv"
REPO="gabrielmsilva00/nv"
GO_PKG="."

INSTALL_DIR=""
INSTALL_DIR_EXPLICIT=false
NEED_SUDO=false
MODIFY_PATH=true
INSTALL_SHELL_HOOK=true
FIX_MODE=false
FORCE_SOURCE=false
VERSION=""

ENV_TYPE="linux"
OS=""
ARCH=""

BOLD=""; RESET=""; RED=""; GREEN=""; YELLOW=""; CYAN=""
if [[ -t 1 && "${TERM:-}" != "dumb" && -z "${NO_COLOR:-}" ]]; then
    BOLD=$'\033[1m'; RESET=$'\033[0m'; RED=$'\033[31m'
    GREEN=$'\033[32m'; YELLOW=$'\033[33m'; CYAN=$'\033[36m'
fi

info() { printf '%s→%s %s\n' "$CYAN" "$RESET" "$*"; }
ok()   { printf '%s✓%s %s\n' "$GREEN" "$RESET" "$*"; }
warn() { printf '%s!%s %s\n' "$YELLOW" "$RESET" "$*" >&2; }
die()  { printf '%s✗ Error:%s %s\n' "$RED" "$RESET" "$*" >&2; exit 1; }

usage() {
    cat <<EOF
${BOLD}${TOOL} universal installer${RESET} (https://github.com/$REPO)

Usage:
  curl -fsSL https://raw.githubusercontent.com/$REPO/main/install.sh | bash
  curl -fsSL https://raw.githubusercontent.com/$REPO/main/install.sh | bash -s -- [OPTIONS]

Options:
  --fix              Diagnose & auto-repair environment, deps, shadowed binaries, PATH, shell hook, and fallback to native Go build if needed
  --from-source      Build natively from source using Go instead of downloading a prebuilt binary
  --local            Install to ~/.local/bin (or \$PREFIX/bin on Termux)
  --usr              Install to /usr/local/bin (uses sudo)
  --root             Install to /root/.local/bin (uses sudo)
  --dir PATH         Install to a custom directory
  --version X.Y.Z    Install a specific release version
  --no-modify-path   Do not modify shell rc files when PATH is missing INSTALL_DIR
  --no-shell-hook    Do not install the cd-on-exit nv() shell wrapper function
  -h, --help         Show this help message
EOF
}

while [[ $# -gt 0 ]]; do
    case "$1" in
        --fix)            FIX_MODE=true ;;
        --from-source)    FORCE_SOURCE=true ;;
        --local)          INSTALL_DIR="$HOME/.local/bin"; INSTALL_DIR_EXPLICIT=true; NEED_SUDO=false ;;
        --usr)            INSTALL_DIR="/usr/local/bin"; INSTALL_DIR_EXPLICIT=true; NEED_SUDO=true ;;
        --root)           INSTALL_DIR="/root/.local/bin"; INSTALL_DIR_EXPLICIT=true; NEED_SUDO=true ;;
        --dir)
            [[ -n "${2:-}" ]] || die "--dir requires a directory path"
            INSTALL_DIR="$2"; INSTALL_DIR_EXPLICIT=true; NEED_SUDO=false; shift ;;
        --version)
            [[ -n "${2:-}" ]] || die "--version requires a version (e.g. 2.0.0)"
            VERSION="$2"; shift ;;
        --no-modify-path) MODIFY_PATH=false ;;
        --no-shell-hook)  INSTALL_SHELL_HOOK=false ;;
        -h|--help)        usage; exit 0 ;;
        *)                die "Unknown option: $1 (use --help for usage)" ;;
    esac
    shift
done

detect_env() {
    local uname_s uname_o uname_m
    uname_s=$(uname -s 2>/dev/null | tr '[:upper:]' '[:lower:]')
    uname_o=$(uname -o 2>/dev/null || true)
    uname_m=$(uname -m 2>/dev/null || true)

    case "$uname_s" in
        mingw*|msys*|cygwin*)
            if [[ "$FIX_MODE" == true ]] && command -v powershell.exe >/dev/null 2>&1; then
                info "Windows shell detected — delegating --fix to PowerShell installer..."
                powershell.exe -NoProfile -ExecutionPolicy Bypass -Command \
                    "& ([scriptblock]::Create((irm 'https://raw.githubusercontent.com/$REPO/main/install.ps1'))) -Fix"
                exit $?
            fi
            die "Windows shell detected. Install via PowerShell instead:
  irm https://raw.githubusercontent.com/$REPO/main/install.ps1 | iex
  (or rerun with --fix to launch PowerShell automatically)" ;;
    esac

    # Detect Termux on Android. Must use GOOS=android binaries (NOT GOOS=linux)
    # because Android's app seccomp filter kills Linux faccessat2 (0x1b7) with SIGSYS.
    if [[ -n "${TERMUX_VERSION:-}" || "${PREFIX:-}" == *com.termux* || "$uname_o" == "Android" ]]; then
        ENV_TYPE="termux"
        OS="android"
        NEED_SUDO=false
        if [[ "$INSTALL_DIR_EXPLICIT" == false ]]; then
            INSTALL_DIR="${PREFIX:-/data/data/com.termux/files/usr}/bin"
        fi
        if command -v dpkg >/dev/null 2>&1; then
            local dpkg_arch
            dpkg_arch=$(dpkg --print-architecture 2>/dev/null || true)
            case "$dpkg_arch" in
                aarch64|arm64) ARCH="arm64" ;;
                arm|armhf)     ARCH="arm" ;;
                x86_64|amd64)  ARCH="amd64" ;;
                i686|i386)     ARCH="386" ;;
            esac
        fi
    else
        case "$uname_s" in
            darwin)  ENV_TYPE="macos"; OS="darwin" ;;
            freebsd) ENV_TYPE="bsd";   OS="freebsd" ;;
            openbsd) ENV_TYPE="bsd";   OS="openbsd" ;;
            netbsd)  ENV_TYPE="bsd";   OS="netbsd" ;;
            linux)
                if [[ -n "${WSL_DISTRO_NAME:-}${WSL_INTEROP:-}" ]] || grep -qi microsoft /proc/version 2>/dev/null; then
                    ENV_TYPE="wsl"
                else
                    ENV_TYPE="linux"
                fi
                OS="linux" ;;
            *)
                ENV_TYPE="unknown"
                OS="$uname_s" ;;
        esac
        if [[ "$INSTALL_DIR_EXPLICIT" == false ]]; then
            INSTALL_DIR="$HOME/.local/bin"
        fi
    fi

    if [[ -z "$ARCH" ]]; then
        case "$uname_m" in
            x86_64|amd64)            ARCH="amd64" ;;
            aarch64|arm64)           ARCH="arm64" ;;
            armv8l|armv7*|armv6*|arm) ARCH="arm" ;;
            i386|i486|i586|i686|x86) ARCH="386" ;;
            riscv64)                 ARCH="riscv64" ;;
            *)                       ARCH="$uname_m" ;;
        esac
    fi
}

install_host_pkg() {
    local pkg="$1"
    local sudo_cmd=""
    if [[ "$ENV_TYPE" != "termux" && "$ENV_TYPE" != "macos" && ${EUID:-$(id -u)} -ne 0 ]] && command -v sudo >/dev/null 2>&1; then
        sudo_cmd="sudo"
    fi

    if [[ "$ENV_TYPE" == "termux" ]] && command -v pkg >/dev/null 2>&1; then
        pkg install -y "$pkg"
    elif command -v apt-get >/dev/null 2>&1; then
        $sudo_cmd apt-get update -qq && $sudo_cmd apt-get install -y "$pkg"
    elif command -v dnf >/dev/null 2>&1; then
        $sudo_cmd dnf install -y "$pkg"
    elif command -v pacman >/dev/null 2>&1; then
        $sudo_cmd pacman -Sy --noconfirm "$pkg"
    elif command -v apk >/dev/null 2>&1; then
        $sudo_cmd apk add --no-cache "$pkg"
    elif command -v zypper >/dev/null 2>&1; then
        $sudo_cmd zypper install -y "$pkg"
    elif command -v brew >/dev/null 2>&1; then
        brew install "$pkg"
    elif command -v pkg >/dev/null 2>&1; then
        $sudo_cmd pkg install -y "$pkg"
    else
        return 1
    fi
}

ensure_prereqs_fix() {
    if [[ "$ENV_TYPE" == "termux" ]]; then
        local termux_tmp="${PREFIX:-/data/data/com.termux/files/usr}/tmp"
        if [[ ! -d "$termux_tmp" ]]; then
            mkdir -p "$termux_tmp" 2>/dev/null || true
            ok "Created Termux temp directory: $termux_tmp"
        fi
        export TMPDIR="${TMPDIR:-$termux_tmp}"
        if [[ ! -f "${PREFIX:-/data/data/com.termux/files/usr}/etc/tls/cert.pem" ]]; then
            info "Installing ca-certificates on Termux..."
            install_host_pkg ca-certificates || warn "Could not install ca-certificates automatically."
        fi
    fi

    if ! command -v curl >/dev/null 2>&1 && ! command -v wget >/dev/null 2>&1; then
        info "Installing curl..."
        install_host_pkg curl || die "Failed to install curl automatically."
    fi
    if ! command -v tar >/dev/null 2>&1; then
        info "Installing tar..."
        install_host_pkg tar || die "Failed to install tar automatically."
    fi
}

download() {
    local url="$1" dest="$2"
    if command -v curl >/dev/null 2>&1; then
        curl -fsSL -H "User-Agent: ${TOOL}-installer" "$url" -o "$dest"
    elif command -v wget >/dev/null 2>&1; then
        wget -qO "$dest" "$url"
    else
        die "Either curl or wget is required (rerun with --fix to install automatically)."
    fi
}

resolve_latest_version() {
    local effective="" tag=""
    if command -v curl >/dev/null 2>&1; then
        effective=$(curl -fsSLI -o /dev/null -w '%{url_effective}' \
            "https://github.com/$REPO/releases/latest" 2>/dev/null || true)
        if [[ "$effective" == *"/releases/tag/"* ]]; then
            tag="${effective##*/releases/tag/}"
        fi
    fi
    if [[ -z "$tag" ]]; then
        local api_tmp
        api_tmp=$(mktemp)
        if download "https://api.github.com/repos/$REPO/releases/latest" "$api_tmp" 2>/dev/null; then
            tag=$(sed -n 's/.*"tag_name":[[:space:]]*"\([^"]*\)".*/\1/p' "$api_tmp" | head -n 1)
        fi
        rm -f "$api_tmp"
    fi
    printf '%s' "${tag#v}"
}

install_binary() {
    local src="$1"
    if [[ "$NEED_SUDO" == true && ${EUID:-$(id -u)} -ne 0 ]]; then
        info "Installing to $INSTALL_DIR/$TOOL (requires sudo)..."
        sudo mkdir -p "$INSTALL_DIR"
        if command -v install >/dev/null 2>&1; then
            sudo install -m 0755 "$src" "$INSTALL_DIR/$TOOL"
        else
            sudo cp "$src" "$INSTALL_DIR/$TOOL" && sudo chmod 0755 "$INSTALL_DIR/$TOOL"
        fi
    else
        mkdir -p "$INSTALL_DIR"
        if command -v install >/dev/null 2>&1; then
            install -m 0755 "$src" "$INSTALL_DIR/$TOOL"
        else
            cp "$src" "$INSTALL_DIR/$TOOL" && chmod 0755 "$INSTALL_DIR/$TOOL"
        fi
    fi
}

try_prebuilt_install() {
    local tmp_dir="$1"
    local archive="${TOOL}_${VERSION}_${OS}_${ARCH}.tar.gz"
    local base_url="https://github.com/$REPO/releases/download/v${VERSION}"
    download "$base_url/checksums.txt" "$tmp_dir/checksums.txt" 2>/dev/null || return 1

    local expected actual
    expected=$(awk -v f="$archive" '$2 == f || $2 == "*"f {print $1; exit}' "$tmp_dir/checksums.txt")
    [[ -n "$expected" ]] || return 1

    info "Downloading $archive..."
    download "$base_url/$archive" "$tmp_dir/$archive" 2>/dev/null || return 1

    if command -v sha256sum >/dev/null 2>&1; then
        actual=$(sha256sum "$tmp_dir/$archive" | awk '{print $1}')
    elif command -v shasum >/dev/null 2>&1; then
        actual=$(shasum -a 256 "$tmp_dir/$archive" | awk '{print $1}')
    else
        warn "sha256sum/shasum not found; skipping checksum check."
        actual="$expected"
    fi
    [[ "$actual" == "$expected" ]] || die "SHA-256 checksum mismatch for $archive"
    ok "Verified SHA-256 checksum ($archive)"

    rm -rf "$tmp_dir/unpack" && mkdir -p "$tmp_dir/unpack"
    tar -xzf "$tmp_dir/$archive" -C "$tmp_dir/unpack"
    [[ -f "$tmp_dir/unpack/$TOOL" ]] || return 1
    install_binary "$tmp_dir/unpack/$TOOL"

    if "$INSTALL_DIR/$TOOL" --version >/dev/null 2>&1 && "$INSTALL_DIR/$TOOL" -p --no-preview "$tmp_dir" >/dev/null 2>&1; then
        return 0
    fi
    warn "Prebuilt binary ($archive) failed smoke test on this host; trying native Go build..."
    return 1
}

build_from_source() {
    local tmp_dir="$1"
    if ! command -v go >/dev/null 2>&1; then
        if [[ "$FIX_MODE" == true ]]; then
            info "Go not found — installing Go via host package manager for native build..."
            local go_pkg="golang"
            [[ "$ENV_TYPE" == "macos" || "$ENV_TYPE" == "bsd" ]] && go_pkg="go"
            if command -v pacman >/dev/null 2>&1 || command -v apk >/dev/null 2>&1; then
                go_pkg="go"
            fi
            install_host_pkg "$go_pkg" || die "Failed to install Go automatically. Install Go 1.24+ and rerun."
        else
            die "No compatible prebuilt binary for ${OS}/${ARCH} and Go is not installed. Rerun with --fix to auto-install Go and build natively."
        fi
    fi

    local src_dir="$tmp_dir/src"
    mkdir -p "$src_dir"
    if command -v git >/dev/null 2>&1; then
        info "Cloning $REPO (v${VERSION:-main}) for native build..."
        if [[ -n "$VERSION" ]] && git clone --depth 1 --branch "v${VERSION}" "https://github.com/$REPO.git" "$src_dir" 2>/dev/null; then
            :
        else
            git clone --depth 1 "https://github.com/$REPO.git" "$src_dir"
        fi
    else
        info "Downloading source tarball for native build..."
        local tar_url="https://github.com/$REPO/archive/refs/heads/main.tar.gz"
        [[ -n "$VERSION" ]] && tar_url="https://github.com/$REPO/archive/refs/tags/v${VERSION}.tar.gz"
        download "$tar_url" "$tmp_dir/src.tar.gz"
        tar -xzf "$tmp_dir/src.tar.gz" -C "$src_dir" --strip-components=1
    fi

    info "Compiling native $TOOL binary for ${OS}/${ARCH}..."
    local ver_flag="${VERSION:-2.0.0}"
    (cd "$src_dir" && go build -trimpath -ldflags "-s -w -X main.version=${ver_flag}" -o "$tmp_dir/$TOOL-native" "$GO_PKG")
    install_binary "$tmp_dir/$TOOL-native"
    "$INSTALL_DIR/$TOOL" --version >/dev/null 2>&1 || die "Native build succeeded but $INSTALL_DIR/$TOOL failed to execute."
    ok "Built and verified native $TOOL binary"
}

fix_shadowed_binaries() {
    local dir candidate target="$INSTALL_DIR/$TOOL"
    local seen=":"
    local before_install=true
    local IFS=':'
    for dir in $PATH; do
        [[ -z "$dir" ]] && continue
        dir="${dir%/}"
        [[ "$dir" == "${INSTALL_DIR%/}" ]] && { before_install=false; continue; }
        [[ "$seen" == *":$dir:"* ]] && continue
        seen="${seen}${dir}:"
        candidate="$dir/$TOOL"
        if [[ -e "$candidate" || -L "$candidate" ]]; then
            # Auto-remove user-owned stale binaries under $HOME (e.g. ~/.local/bin/nv
            # shadowing Termux's $PREFIX/bin/nv), or any shadowed binary under --fix.
            if [[ "$FIX_MODE" == true || ( "$before_install" == true && "$dir" == "$HOME"/* && -w "$dir" ) ]]; then
                if [[ -w "$dir" ]]; then
                    rm -f "$candidate" && ok "Removed stale shadowed binary: $candidate"
                elif command -v sudo >/dev/null 2>&1 && [[ "$ENV_TYPE" != "termux" ]]; then
                    sudo rm -f "$candidate" && ok "Removed stale shadowed binary: $candidate"
                else
                    warn "Shadowed binary at $candidate could not be removed automatically (check permissions)."
                fi
            else
                warn "Another $TOOL exists at $candidate (may shadow $target). Run with --fix to clean it up."
            fi
        fi
    done
}

configure_shell() {
    local shell_name shell_rc rc_modified=false
    shell_name=$(basename "${SHELL:-sh}")
    case "$shell_name" in
        zsh)  shell_rc="$HOME/.zshrc" ;;
        bash) shell_rc="$HOME/.bashrc" ;;
        *)    shell_rc="$HOME/.profile" ;;
    esac

    if [[ "$MODIFY_PATH" == true && "$NEED_SUDO" == false && ":$PATH:" != *":$INSTALL_DIR:"* ]]; then
        if [[ ! -f "$shell_rc" ]] || ! grep -qF "$INSTALL_DIR" "$shell_rc" 2>/dev/null; then
            {
                printf '\n# nv PATH\n'
                printf 'case ":$PATH:" in\n'
                printf '    *"%s"*) ;;\n' "$INSTALL_DIR"
                printf '    *) export PATH="%s:$PATH" ;;\n' "$INSTALL_DIR"
                printf 'esac\n'
            } >> "$shell_rc"
            ok "Added $INSTALL_DIR to PATH in $shell_rc"
            rc_modified=true
        fi
    fi

    if [[ "$INSTALL_SHELL_HOOK" == true && "$NEED_SUDO" == false && ( "$shell_name" == "bash" || "$shell_name" == "zsh" ) ]]; then
        if [[ ! -f "$shell_rc" ]] || ! grep -q 'NV_DEST_FILE' "$shell_rc" 2>/dev/null; then
            {
                printf '\n# nv (cd-on-exit shell integration)\n'
                "$INSTALL_DIR/$TOOL" --init "$shell_name"
            } >> "$shell_rc"
            ok "Added cd-on-exit nv() wrapper to $shell_rc"
            rc_modified=true
        fi
    fi

    if [[ "$rc_modified" == true ]]; then
        warn "Restart your terminal or run: source $shell_rc"
    fi
}

detect_env
info "Detected environment: ${ENV_TYPE} (${OS}/${ARCH}) -> ${INSTALL_DIR}"

if [[ "$FIX_MODE" == true ]]; then
    ensure_prereqs_fix
fi

if [[ -z "$VERSION" ]]; then
    info "Resolving latest $TOOL release..."
    VERSION=$(resolve_latest_version)
    if [[ -z "$VERSION" && "$FIX_MODE" == false && "$FORCE_SOURCE" == false ]]; then
        die "Could not resolve latest release for $REPO. Pass --version X.Y.Z or --fix."
    fi
fi
VERSION="${VERSION#v}"

TMP_BASE="${TMPDIR:-}"
if [[ -z "$TMP_BASE" && "$ENV_TYPE" == "termux" ]]; then
    TMP_BASE="${PREFIX:-/data/data/com.termux/files/usr}/tmp"
    mkdir -p "$TMP_BASE"
fi
TMP_DIR=$(TMPDIR="${TMP_BASE:-/tmp}" mktemp -d)
trap 'rm -rf "$TMP_DIR"' EXIT

if [[ "$FORCE_SOURCE" == true ]]; then
    build_from_source "$TMP_DIR"
elif [[ -n "$VERSION" ]] && try_prebuilt_install "$TMP_DIR"; then
    ok "Installed $TOOL v${VERSION} to $INSTALL_DIR/$TOOL"
else
    warn "Prebuilt binary unavailable or incompatible on ${ENV_TYPE} (${OS}/${ARCH}); falling back to native Go build..."
    build_from_source "$TMP_DIR"
fi

fix_shadowed_binaries
configure_shell

FINAL_VER=$("$INSTALL_DIR/$TOOL" --version 2>/dev/null || echo "$TOOL")
ok "Verified: $FINAL_VER ($INSTALL_DIR/$TOOL)"
printf '\n%sDone!%s Run: %s%s%s\n' "$GREEN" "$RESET" "$BOLD" "$TOOL" "$RESET"
