#!/bin/sh
set -eu

REPO="${AGYHUB_REPO:-billyplus/agyhub}"
INSTALL_DIR="${AGYHUB_INSTALL_DIR:-}"
TARGET_VERSION="${AGYHUB_VERSION:-}"
INCLUDE_PRERELEASE="${AGYHUB_PRERELEASE:-0}"
FORCE_INSTALL=0
NO_RESTART=0
NO_VERIFY=0

# Colors (disabled if stdout is not a tty)
if [ -t 1 ]; then
    RED='\033[0;31m'
    GREEN='\033[0;32m'
    YELLOW='\033[0;33m'
    BLUE='\033[0;34m'
    BOLD='\033[1m'
    NC='\033[0m'
else
    RED=''
    GREEN=''
    YELLOW=''
    BLUE=''
    BOLD=''
    NC=''
fi

info()  { printf "${BLUE}[INFO]${NC} %s\n" "$*"; }
ok()    { printf "${GREEN}[OK]${NC} %s\n" "$*"; }
warn()  { printf "${YELLOW}[WARN]${NC} %s\n" "$*" >&2; }
err()   { printf "${RED}[ERROR]${NC} %s\n" "$*" >&2; }
die()   { err "$*"; exit 1; }

usage() {
    cat <<EOF
AgyHub Installer & Updater

Usage:
  curl -fsSL https://raw.githubusercontent.com/${REPO}/main/scripts/install.sh | sh
  curl -fsSL https://raw.githubusercontent.com/${REPO}/main/scripts/install.sh | sh -s -- [options]

Options:
  -v, --version <ver>   Install a specific version/tag (e.g. v0.1.0 or 0.1.0)
  -d, --install-dir <p> Directory to install agyhub binary (default: auto-detect or /usr/local/bin)
      --nightly         Install the rolling nightly pre-release build
      --prerelease      Include pre-releases when resolving latest version
  -f, --force           Reinstall even if the target version is already installed
      --no-restart      Do not automatically restart systemd service after update
      --no-verify       Skip SHA256 checksum verification
  -h, --help            Show this help message

Environment Variables:
  AGYHUB_REPO           GitHub repository (default: billyplus/agyhub)
  AGYHUB_VERSION        Target version/tag
  AGYHUB_INSTALL_DIR    Target installation directory
  AGYHUB_PRERELEASE     Set to 1 to include pre-releases
EOF
}

parse_args() {
    while [ $# -gt 0 ]; do
        case "$1" in
            -v|--version)
                [ $# -ge 2 ] || die "Missing value for $1"
                TARGET_VERSION="$2"
                shift 2
                ;;
            -d|--install-dir)
                [ $# -ge 2 ] || die "Missing value for $1"
                INSTALL_DIR="$2"
                shift 2
                ;;
            --prerelease)
                INCLUDE_PRERELEASE=1
                shift
                ;;
            --nightly)
                TARGET_VERSION="nightly"
                shift
                ;;
            -f|--force)
                FORCE_INSTALL=1
                shift
                ;;
            --no-restart)
                NO_RESTART=1
                shift
                ;;
            --no-verify)
                NO_VERIFY=1
                shift
                ;;
            -h|--help)
                usage
                exit 0
                ;;
            *)
                die "Unknown option: $1 (use --help for usage)"
                ;;
        esac
    done
}

detect_downloader() {
    if command -v curl >/dev/null 2>&1; then
        DOWNLOADER="curl"
    elif command -v wget >/dev/null 2>&1; then
        DOWNLOADER="wget"
    else
        die "Neither 'curl' nor 'wget' is available. Please install one and retry."
    fi
}

http_get() {
    url="$1"
    if [ "$DOWNLOADER" = "curl" ]; then
        curl -fsSL -H "Accept: application/vnd.github+json" "$url"
    else
        wget -qO- --header="Accept: application/vnd.github+json" "$url"
    fi
}

download_file() {
    url="$1"
    dest="$2"
    if [ "$DOWNLOADER" = "curl" ]; then
        curl -fSL --progress-bar -o "$dest" "$url"
    else
        wget -q --show-progress -O "$dest" "$url" 2>/dev/null || wget -q -O "$dest" "$url"
    fi
}

detect_platform() {
    os_raw="$(uname -s)"
    arch_raw="$(uname -m)"

    case "$os_raw" in
        Linux)  OS="linux" ;;
        Darwin) OS="darwin" ;;
        MINGW*|MSYS*|CYGWIN*)
            die "Windows shell detected. Please download the Windows .zip from https://github.com/${REPO}/releases"
            ;;
        *)
            die "Unsupported operating system: ${os_raw}"
            ;;
    esac

    case "$arch_raw" in
        x86_64|amd64)   ARCH="amd64" ;;
        aarch64|arm64)  ARCH="arm64" ;;
        *)
            die "Unsupported CPU architecture: ${arch_raw}"
            ;;
    esac
}

detect_install_dir() {
    if [ -n "$INSTALL_DIR" ]; then
        return
    fi

    if existing_bin="$(command -v agyhub 2>/dev/null)"; then
        INSTALL_DIR="$(dirname "$existing_bin")"
        return
    fi

    if [ -w "/usr/local/bin" ] || [ "$(id -u)" -eq 0 ] || command -v sudo >/dev/null 2>&1; then
        INSTALL_DIR="/usr/local/bin"
    else
        INSTALL_DIR="${HOME}/.local/bin"
    fi
}

get_installed_version() {
    bin_path="$1"
    if [ ! -x "$bin_path" ]; then
        printf ""
        return
    fi
    # `agyhub version` outputs: `agyhub <version>`
    ver_out="$("$bin_path" version 2>/dev/null || true)"
    ver_out="$(printf "%s" "$ver_out" | awk '{print $NF}')"
    ver_out="${ver_out#v}"
    printf "%s" "$ver_out"
}

format_ver() {
    case "$1" in
        ""|nightly*|v*) printf "%s" "$1" ;;
        *)              printf "v%s" "$1" ;;
    esac
}

resolve_latest_tag() {
    if [ "$INCLUDE_PRERELEASE" = "1" ]; then
        api_url="https://api.github.com/repos/${REPO}/releases?per_page=10"
        json="$(http_get "$api_url")" || die "Failed to query GitHub releases API: ${api_url}"
        tag="$(printf "%s" "$json" | tr ',' '\n' | grep '"tag_name"' | head -n 1 | sed -E 's/.*"tag_name"[[:space:]]*:[[:space:]]*"([^"]+)".*/\1/')"
    else
        api_url="https://api.github.com/repos/${REPO}/releases/latest"
        if json="$(http_get "$api_url" 2>/dev/null)"; then
            tag="$(printf "%s" "$json" | tr ',' '\n' | grep '"tag_name"' | head -n 1 | sed -E 's/.*"tag_name"[[:space:]]*:[[:space:]]*"([^"]+)".*/\1/')"
        else
            # Fallback: try releases list in case only pre-releases exist
            api_url="https://api.github.com/repos/${REPO}/releases?per_page=1"
            json="$(http_get "$api_url")" || die "Failed to query GitHub releases API."
            tag="$(printf "%s" "$json" | tr ',' '\n' | grep '"tag_name"' | head -n 1 | sed -E 's/.*"tag_name"[[:space:]]*:[[:space:]]*"([^"]+)".*/\1/')"
        fi
    fi

    [ -n "$tag" ] || die "Could not determine latest release tag from GitHub."
    printf "%s" "$tag"
}

verify_checksum() {
    archive_file="$1"
    archive_name="$2"
    sums_file="$3"

    expected="$(awk -v f="$archive_name" '$2 == f || $2 == ("*" f) { print $1; exit }' "$sums_file")"
    if [ -z "$expected" ]; then
        warn "Checksum entry for ${archive_name} not found in SHA256SUMS.txt; skipping verification."
        return 0
    fi

    if command -v sha256sum >/dev/null 2>&1; then
        actual="$(sha256sum "$archive_file" | awk '{print $1}')"
    elif command -v shasum >/dev/null 2>&1; then
        actual="$(shasum -a 256 "$archive_file" | awk '{print $1}')"
    else
        warn "Neither sha256sum nor shasum found; skipping checksum verification."
        return 0
    fi

    if [ "$actual" != "$expected" ]; then
        die "SHA256 checksum mismatch for ${archive_name}! expected=${expected}, actual=${actual}"
    fi
    ok "SHA256 checksum verified."
}

run_priv() {
    if [ -w "$INSTALL_DIR" ] || [ "$(id -u)" -eq 0 ]; then
        "$@"
    elif command -v sudo >/dev/null 2>&1; then
        sudo "$@"
    else
        die "No write permission to ${INSTALL_DIR} and 'sudo' is not available."
    fi
}

handle_post_update_restart() {
    restarted=0

    # Check systemd system service
    if command -v systemctl >/dev/null 2>&1; then
        if systemctl is-active --quiet agyhub 2>/dev/null; then
            if [ "$NO_RESTART" = "1" ]; then
                warn "systemd service 'agyhub' is active. Restart it manually: sudo systemctl restart agyhub"
            else
                info "Restarting systemd service 'agyhub' (managed agy --hub will also restart)..."
                if [ "$(id -u)" -eq 0 ]; then
                    systemctl restart agyhub
                elif command -v sudo >/dev/null 2>&1; then
                    sudo systemctl restart agyhub
                else
                    warn "Cannot restart 'agyhub' service without sudo. Run: sudo systemctl restart agyhub"
                    return
                fi
                ok "systemd service 'agyhub' restarted."
            fi
            restarted=1
        fi

        # Check systemd user service
        if systemctl --user is-active --quiet agyhub 2>/dev/null; then
            if [ "$NO_RESTART" = "1" ]; then
                warn "systemd user service 'agyhub' is active. Restart it manually: systemctl --user restart agyhub"
            else
                info "Restarting systemd user service 'agyhub' (managed agy --hub will also restart)..."
                systemctl --user restart agyhub
                ok "systemd user service 'agyhub' restarted."
            fi
            restarted=1
        fi
    fi

    if [ "$restarted" -eq 0 ]; then
        if command -v pgrep >/dev/null 2>&1; then
            pids="$(pgrep -x agyhub 2>/dev/null || true)"
            if [ -n "$pids" ]; then
                pids_one_line="$(printf "%s" "$pids" | tr '\n' ' ')"
                warn "Detected running agyhub process(es) (PID: ${pids_one_line})."
                warn "The binary on disk has been updated, please restart agyhub when convenient to apply the new version."
            fi
        fi
    fi
}

main() {
    parse_args "$@"
    detect_downloader
    detect_platform
    detect_install_dir

    TARGET_BIN="${INSTALL_DIR}/agyhub"
    CURRENT_VERSION="$(get_installed_version "$TARGET_BIN")"

    if [ -n "$TARGET_VERSION" ]; then
        case "$TARGET_VERSION" in
            nightly|v*) TAG="$TARGET_VERSION" ;;
            *)          TAG="v${TARGET_VERSION}" ;;
        esac
    else
        info "Checking latest release for ${REPO}..."
        TAG="$(resolve_latest_tag)"
    fi
    VERSION="${TAG#v}"

    if [ -n "$CURRENT_VERSION" ]; then
        info "Installed version: $(format_ver "$CURRENT_VERSION") (${TARGET_BIN})"
        if [ "$CURRENT_VERSION" = "$VERSION" ] && [ "$FORCE_INSTALL" -eq 0 ]; then
            ok "agyhub is already up to date ($(format_ver "$VERSION"))."
            exit 0
        fi
        info "Updating agyhub: $(format_ver "$CURRENT_VERSION") -> $(format_ver "$VERSION") (${OS}/${ARCH})..."
    else
        info "Installing agyhub $(format_ver "$VERSION") (${OS}/${ARCH}) to ${TARGET_BIN}..."
    fi

    ARCHIVE="agyhub-${VERSION}-${OS}-${ARCH}.tar.gz"
    BASE_URL="https://github.com/${REPO}/releases/download/${TAG}"
    ARCHIVE_URL="${BASE_URL}/${ARCHIVE}"
    SUMS_URL="${BASE_URL}/SHA256SUMS.txt"

    TMP_DIR="$(mktemp -d 2>/dev/null || mktemp -d -t agyhub-install)"
    trap 'rm -rf "$TMP_DIR"' EXIT INT TERM

    info "Downloading ${ARCHIVE_URL}..."
    download_file "$ARCHIVE_URL" "${TMP_DIR}/${ARCHIVE}" || die "Failed to download ${ARCHIVE_URL}"

    if [ "$NO_VERIFY" -eq 0 ]; then
        if download_file "$SUMS_URL" "${TMP_DIR}/SHA256SUMS.txt" 2>/dev/null; then
            verify_checksum "${TMP_DIR}/${ARCHIVE}" "$ARCHIVE" "${TMP_DIR}/SHA256SUMS.txt"
        else
            warn "SHA256SUMS.txt not found for ${TAG}; skipping checksum verification."
        fi
    fi

    tar -C "$TMP_DIR" -xzf "${TMP_DIR}/${ARCHIVE}" agyhub || die "Failed to extract agyhub from ${ARCHIVE}"
    chmod 0755 "${TMP_DIR}/agyhub"

    if [ ! -d "$INSTALL_DIR" ]; then
        run_priv mkdir -p "$INSTALL_DIR"
    fi

    # Atomic replace via temporary file in target directory when possible
    STAGE_BIN="${INSTALL_DIR}/.agyhub.tmp.$$"
    run_priv cp "${TMP_DIR}/agyhub" "$STAGE_BIN"
    run_priv chmod 0755 "$STAGE_BIN"
    run_priv mv -f "$STAGE_BIN" "$TARGET_BIN"

    NEW_VER="$(get_installed_version "$TARGET_BIN")"
    ok "Installed agyhub $(format_ver "${NEW_VER:-$VERSION}") at ${TARGET_BIN}"

    if [ -n "$CURRENT_VERSION" ]; then
        handle_post_update_restart
    fi

    case ":${PATH}:" in
        *":${INSTALL_DIR}:"*) ;;
        *)
            warn "${INSTALL_DIR} is not in your PATH. Add it with:"
            printf "  export PATH=\"%s:\$PATH\"\n" "$INSTALL_DIR"
            ;;
    esac
}

main "$@"
