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

base=https://github.com/Zhaoyikaiii/xboxpipe/releases
bin="$HOME/.local/bin"
exe="$bin/xboxpipe"
apps="$HOME/Applications"
app="$apps/xboxpipe.app"
mkdir -p "$bin" "$apps"
stage="$(mktemp -d "$bin/.xboxpipe-install.XXXXXXXX")"
trap 'rm -rf -- "$stage"' EXIT
latest="$(curl -fsSL --proto '=https' --proto-redir '=https' --max-time 30 -o /dev/null -w '%{url_effective}' "$base/latest")"
tag="${latest#"$base/tag/"}"
if [[ ! "$tag" =~ ^v[0-9]+\.[0-9]+\.[0-9]+$ ]]; then
    echo "Could not resolve the latest release tag." >&2
    exit 1
fi
asset="xboxpipe-macos-$arch.tar.gz"
curl -fsSL --proto '=https' --proto-redir '=https' --max-time 120 -o "$stage/SHA256SUMS" "$base/download/$tag/SHA256SUMS"
curl -fsSL --proto '=https' --proto-redir '=https' --max-time 120 -o "$stage/$asset" "$base/download/$tag/$asset"
(
    cd "$stage"
    awk -v asset="$asset" '$2 == asset {print; count++} END {if (count != 1) exit 1}' SHA256SUMS > checksum
    shasum -a 256 -c checksum
    tar -xzf "$asset" xboxpipe xboxpipe.app
    /usr/bin/codesign --verify xboxpipe
    /usr/bin/codesign --verify --strict xboxpipe.app
    test "$(./xboxpipe --version)" = "$tag"
    test "$(plutil -extract CFBundleShortVersionString raw xboxpipe.app/Contents/Info.plist)" = "${tag#v}"
)
if [[ -L "$app" || ( -e "$app" && "$(plutil -extract CFBundleIdentifier raw "$app/Contents/Info.plist" 2>/dev/null || true)" != io.github.zhaoyikaiii.xboxpipe.tray ) ]]; then
    echo "An unrelated app already exists at $app." >&2
    exit 1
fi
if [[ -e "$exe" && ( ! -f "$exe" || -L "$exe" ) ]]; then
    echo "Expected a regular file at $exe." >&2
    exit 1
fi
if [[ -d "$app" ]]; then
    mv "$app" "$stage/previous.app"
fi
if ! mv "$stage/xboxpipe.app" "$app"; then
    if [[ -d "$stage/previous.app" ]]; then
        trap - EXIT
        mv "$stage/previous.app" "$app"
    fi
    exit 1
fi
mv -f "$stage/xboxpipe" "$exe"
rm -rf -- "$stage"
trap - EXIT
printf 'Installed %s and %s.\n' "$exe" "$app"

if [[ "${1:-}" != --install-only ]]; then
    exec "$exe" start
fi
