#!/bin/bash
set -euo pipefail

case "${1:-}" in
    ''|--install-only) ;;
    *) echo "Usage: install.sh [--install-only]" >&2; exit 2 ;;
esac
if [[ "$(uname -s)" != Darwin ]]; then
    echo "This installer requires macOS." >&2
    exit 1
fi
case "$(uname -m)" in
    arm64) arch=arm64 ;;
    x86_64)
        arch=amd64
        if [[ "$(sysctl -in hw.optional.arm64 || true)" == 1 ]]; then
            arch=arm64
        fi ;;
    *) echo "No published build for this Mac." >&2; exit 1 ;;
esac

base=https://github.com/Zhaoyikaiii/xbox-audio-bridge/releases
bin="$HOME/.local/bin"
exe="$bin/xbox-audio-bridge"
if [[ -x "$exe" && -f "$exe" ]]; then
    "$exe" update
else
    mkdir -p "$bin"
    stage="$(mktemp -d "$bin/.xbox-audio-bridge-install.XXXXXXXX")"
    trap 'rm -rf -- "$stage"' EXIT
    latest="$(curl -fsSL --proto '=https' --proto-redir '=https' --max-time 30 -o /dev/null -w '%{url_effective}' "$base/latest")"
    tag="${latest#"$base/tag/"}"
    if [[ ! "$tag" =~ ^v[0-9]+\.[0-9]+\.[0-9]+$ ]]; then
        echo "Could not resolve the latest release tag." >&2
        exit 1
    fi
    asset="xbox-audio-bridge-macos-$arch.tar.gz"
    curl -fsSL --proto '=https' --proto-redir '=https' --max-time 120 -o "$stage/SHA256SUMS" "$base/download/$tag/SHA256SUMS"
    curl -fsSL --proto '=https' --proto-redir '=https' --max-time 120 -o "$stage/$asset" "$base/download/$tag/$asset"
    (
        cd "$stage"
        awk -v asset="$asset" '$2 == asset {print; count++} END {if (count != 1) exit 1}' SHA256SUMS > checksum
        shasum -a 256 -c checksum
        tar -xzf "$asset" xbox-audio-bridge
        /usr/bin/codesign --verify xbox-audio-bridge
    )
    if ! ln "$stage/xbox-audio-bridge" "$exe"; then
        [[ -x "$exe" && -f "$exe" ]]
    fi
    rm -rf -- "$stage"
    trap - EXIT
    printf 'Installed Xbox Audio Bridge in %s.\n' "$bin"
fi

if [[ "${1:-}" != --install-only ]]; then
    exec "$exe" start
fi
