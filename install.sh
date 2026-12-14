#!/usr/bin/env bash
# nv installer — https://github.com/gabrielmsilva00/nv
# Usage:
#   curl -fsSL https://raw.githubusercontent.com/gabrielmsilva00/nv/main/install.sh | bash
#   curl -fsSL https://raw.githubusercontent.com/gabrielmsilva00/nv/main/install.sh | bash -s -- --usr
set -euo pipefail

REPO="gabrielmsilva00/nv"
INSTALL_DIR="$HOME/.local/bin"
NEED_SUDO=false
MODIFY_PATH=true
INSTALL_SHELL_HOOK=true
VERSION=""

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
${BOLD}nv installer${RESET} (https://github.com/$REPO)

Usage:
  curl -fsSL https://raw.githubusercontent.com/$REPO/main/install.sh | bash
  curl -fsSL https://raw.githubusercontent.com/$REPO/main/install.sh | bash -s -- [OPTIONS]

Options:
  --local            Install to ~/.local/bin (default)
  --usr              Install to /usr/local/bin (uses sudo)
  --root             Install to /root/.local/bin (uses sudo)
  --dir PATH         Install to a custom directory
  --version X.Y.Z    Install a specific release version
  --no-modify-path   Do not add INSTALL_DIR to shell rc files
  --no-shell-hook    Do not install the cd-on-exit nv() shell wrapper function
  -h, --help         Show this help message
EOF
}

while [[ $# -gt 0 ]]; do
    case "$1" in
        --local)          INSTALL_DIR="$HOME/.local/bin"; NEED_SUDO=false ;;
        --usr)            INSTALL_DIR="/usr/local/bin"; NEED_SUDO=true ;;
        --root)           INSTALL_DIR="/root/.local/bin"; NEED_SUDO=true ;;
        --dir)
            [[ -n "${2:-}" ]] || die "--dir requires a directory path"
            INSTALL_DIR="$2"; NEED_SUDO=false; shift ;;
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

OS=$(uname -s | tr '[:upper:]' '[:lower:]')
case "$OS" in
    linux|darwin) ;;
    mingw*|msys*|cygwin*)
        die "Windows detected. Install via PowerShell instead:
  irm https://raw.githubusercontent.com/$REPO/main/install.ps1 | iex" ;;
    *)
        die "Unsupported OS: $OS" ;;
esac

ARCH=$(uname -m)
case "$ARCH" in
    x86_64|amd64)  ARCH="amd64" ;;
    aarch64|arm64) ARCH="arm64" ;;
    *)             die "Unsupported architecture: $ARCH" ;;
esac

download() {
    local url="$1" dest="$2"
    if command -v curl >/dev/null 2>&1; then
        curl -fsSL -H "User-Agent: nv-installer" "$url" -o "$dest"
    elif command -v wget >/dev/null 2>&1; then
        wget -qO "$dest" "$url"
    else
        die "Either curl or wget is required to download nv."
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

if [[ -z "$VERSION" ]]; then
    info "Resolving latest nv release..."
    VERSION=$(resolve_latest_version)
    [[ -n "$VERSION" ]] || die "Could not resolve latest release for $REPO. Pass --version X.Y.Z or check https://github.com/$REPO/releases."
fi
VERSION="${VERSION#v}"

ARCHIVE="nv_${VERSION}_${OS}_${ARCH}.tar.gz"
BASE_URL="https://github.com/$REPO/releases/download/v${VERSION}"
TMP_DIR=$(mktemp -d)
trap 'rm -rf "$TMP_DIR"' EXIT

info "Downloading nv v${VERSION} (${OS}/${ARCH})..."
download "$BASE_URL/$ARCHIVE" "$TMP_DIR/$ARCHIVE" \
    || die "Download failed: $BASE_URL/$ARCHIVE"
download "$BASE_URL/checksums.txt" "$TMP_DIR/checksums.txt" \
    || die "Failed to download checksums.txt"

EXPECTED=$(awk -v f="$ARCHIVE" '$2 == f || $2 == "*"f {print $1; exit}' "$TMP_DIR/checksums.txt")
[[ -n "$EXPECTED" ]] || die "Checksum entry for $ARCHIVE not found in checksums.txt"

if command -v sha256sum >/dev/null 2>&1; then
    ACTUAL=$(sha256sum "$TMP_DIR/$ARCHIVE" | awk '{print $1}')
elif command -v shasum >/dev/null 2>&1; then
    ACTUAL=$(shasum -a 256 "$TMP_DIR/$ARCHIVE" | awk '{print $1}')
else
    warn "sha256sum/shasum not found; skipping checksum verification."
    ACTUAL="$EXPECTED"
fi

[[ "$ACTUAL" == "$EXPECTED" ]] || die "SHA-256 checksum mismatch for $ARCHIVE"
ok "Verified SHA-256 checksum"

tar -xzf "$TMP_DIR/$ARCHIVE" -C "$TMP_DIR"
[[ -f "$TMP_DIR/nv" ]] || die "Archive did not contain expected 'nv' binary"

PREV_VER=""
if [[ -x "$INSTALL_DIR/nv" ]]; then
    PREV_VER=$("$INSTALL_DIR/nv" --version 2>/dev/null | awk '{print $2}' || true)
fi

if [[ "$NEED_SUDO" == true && ${EUID:-$(id -u)} -ne 0 ]]; then
    info "Installing to $INSTALL_DIR/nv (requires sudo)..."
    sudo mkdir -p "$INSTALL_DIR"
    sudo install -m 0755 "$TMP_DIR/nv" "$INSTALL_DIR/nv"
else
    mkdir -p "$INSTALL_DIR"
    install -m 0755 "$TMP_DIR/nv" "$INSTALL_DIR/nv"
fi

if [[ -n "$PREV_VER" && "$PREV_VER" != "v${VERSION}" ]]; then
    ok "Upgraded nv ${PREV_VER} -> v${VERSION} ($INSTALL_DIR/nv)"
else
    ok "Installed nv v${VERSION} to $INSTALL_DIR/nv"
fi

shell_name=$(basename "${SHELL:-sh}")
case "$shell_name" in
    zsh)  shell_rc="$HOME/.zshrc" ;;
    bash) shell_rc="$HOME/.bashrc" ;;
    *)    shell_rc="$HOME/.profile" ;;
esac

RC_MODIFIED=false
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
        RC_MODIFIED=true
    fi
fi

# Install cd-on-exit wrapper function if not already present.
if [[ "$INSTALL_SHELL_HOOK" == true && "$NEED_SUDO" == false && ( "$shell_name" == "bash" || "$shell_name" == "zsh" ) ]]; then
    if [[ ! -f "$shell_rc" ]] || ! grep -q 'NV_DEST_FILE' "$shell_rc" 2>/dev/null; then
        {
            printf '\n# nv (cd-on-exit shell integration)\n'
            "$INSTALL_DIR/nv" --init "$shell_name"
        } >> "$shell_rc"
        ok "Added cd-on-exit nv() wrapper to $shell_rc"
        RC_MODIFIED=true
    fi
fi

if [[ "$RC_MODIFIED" == true ]]; then
    warn "Restart your terminal or run: source $shell_rc"
fi

printf '\n%sDone!%s Run: %snv%s\n' "$GREEN" "$RESET" "$BOLD" "$RESET"
