#!/bin/sh
# curl -fsSL https://raw.githubusercontent.com/Aero123421/dcl/main/install.sh | sh
# To remove only this installation, use the same URL with "sh -s -- uninstall".
# Keep the entry point last so an interrupted download cannot start installation.

dcl_die() {
    printf 'dcl: %s\n' "$*" >&2
    exit 1
}

dcl_hash() {
    if command -v sha256sum >/dev/null 2>&1; then
        result=$(sha256sum < "$1") || return 1
    elif command -v shasum >/dev/null 2>&1; then
        result=$(shasum -a 256 < "$1") || return 1
    else
        dcl_die 'sha256sum or shasum is required'
    fi
    printf '%s\n' "${result%% *}"
}

dcl_fetch() {
    curl -q -fsSL --proto '=https' --proto-redir '=https' --retry 2 --connect-timeout 15 --max-time 300 "$@"
}

dcl_check_owner() {
    if [ -L "$bin" ] || [ -L "$receipt" ]; then
        dcl_die "refusing to modify symlink in $dir"
    fi
    if [ -e "$bin" ]; then
        [ -f "$bin" ] && [ -f "$receipt" ] || dcl_die "$bin is not managed by this installer"
        actual=$(dcl_hash "$bin") || dcl_die "cannot checksum $bin"
        [ "$(cat "$receipt")" = "dcl $actual" ] || dcl_die "$bin has changed; leaving it untouched"
    elif [ -e "$receipt" ]; then
        dcl_die "missing executable; inspect $receipt before proceeding"
    fi
}

dcl_setup() (
    set -eu
    action=install
    version=
    dir=
    case ${1:-} in
        install|update) shift ;;
        uninstall|--uninstall) action=uninstall; shift ;;
    esac
    while [ "$#" -gt 0 ]; do
        case $1 in
            --dir) [ "$#" -ge 2 ] && [ -n "$2" ] || dcl_die 'missing --dir value'
                dir=$2; shift 2 ;;
            --version) [ "$#" -ge 2 ] && [ -n "$2" ] || dcl_die 'missing --version value'
                version=${2#v}; shift 2 ;;
            -h|--help) echo 'Usage: sh install.sh [install|update|uninstall] [--dir /absolute/bin] [--version 1.3.1]'; exit 0 ;;
            *) dcl_die "unknown argument: $1" ;;
        esac
    done
    dir=${dir:-"${HOME:?HOME is required}/.local/bin"}
    case $dir in /*) ;; *) dcl_die '--dir must be an absolute path' ;; esac
    bin=$dir/dcl
    receipt=$dir/.dcl-install.sha256
    dcl_check_owner
    if [ "$action" = uninstall ]; then
        [ -z "$version" ] || dcl_die '--version is only for installation'
        if [ ! -e "$bin" ]; then
            echo "dcl is not installed in $dir"
            exit 0
        fi
        rm -f "$bin" "$receipt"
        echo "Removed $bin. Settings and models were kept."
        exit 0
    fi

    case $(uname -s) in
        Darwin) os=darwin ;;
        Linux) os=linux ;;
        *) dcl_die 'use install.ps1 on Windows; this script supports macOS and Linux' ;;
    esac
    case $(uname -m) in
        arm64|aarch64) arch=arm64 ;;
        x86_64|amd64) arch=amd64 ;;
        *) dcl_die 'expected an x64 or ARM64 CPU' ;;
    esac
    for tool in curl unzip; do
        command -v "$tool" >/dev/null 2>&1 || dcl_die "install $tool first"
    done
    releases=https://github.com/Aero123421/dcl/releases
    if [ -z "$version" ]; then
        latest=$(dcl_fetch -o /dev/null -w '%{url_effective}' "$releases/latest") || dcl_die 'cannot find latest release'
        version=${latest#"$releases/tag/v"}
    fi
    case $version in ''|*[!0-9.]*) dcl_die 'invalid release version' ;; esac
    printf '%s\n' "$version" | grep -Eq '^[0-9]+\.[0-9]+\.[0-9]+$' || dcl_die 'expected version X.Y.Z'
    root=dcl-$version
    url=$releases/download/v$version/$root.zip
    mkdir -p "$dir"
    tmp=$(mktemp -d "$dir/.dcl.XXXXXXXX") || dcl_die 'cannot create staging directory'
    trap 'rm -f "$tmp/archive.zip" "$tmp/checksum" "$tmp/bin" "$tmp/receipt"; rmdir "$tmp"' EXIT
    trap 'exit 1' HUP INT TERM
    echo "Downloading dcl $version ($os-$arch)..."
    dcl_fetch -o "$tmp/checksum" "$url.sha256"
    read -r expected name < "$tmp/checksum" || dcl_die 'invalid checksum file'
    [ "$name" = "$root.zip" ] || dcl_die 'unexpected archive name'
    dcl_fetch -o "$tmp/archive.zip" "$url"
    actual=$(dcl_hash "$tmp/archive.zip") || dcl_die 'cannot checksum archive'
    [ "$expected" = "$actual" ] || dcl_die 'archive SHA-256 mismatch'
    unzip -p "$tmp/archive.zip" "$root/bin/$os-$arch/dcl" > "$tmp/bin"
    [ -s "$tmp/bin" ] || dcl_die 'empty executable'
    chmod 755 "$tmp/bin"
    digest=$(dcl_hash "$tmp/bin") || dcl_die 'cannot checksum executable'
    printf 'dcl %s\n' "$digest" > "$tmp/receipt"
    dcl_check_owner
    mv -f "$tmp/bin" "$bin"
    mv -f "$tmp/receipt" "$receipt"
    echo "Installed dcl $version at $bin"
    case ":${PATH:-}:" in
        *:"$dir":*) echo 'Run: dcl version' ;;
        *) echo 'Add this directory to PATH, or run the executable directly:'
           printf "export PATH='%s':\$PATH\n" "$(printf '%s' "$dir" | sed "s/'/'\\\\''/g")" ;;
    esac
)

dcl_setup "$@"
