#!/bin/sh
# Installs jove: curl -fsSL https://tools.grandimam.net/jove/install.sh | sh
#
# Downloads the release for this OS and CPU from GitHub, checks its SHA-256
# against the release's checksums, and puts `jove` in /usr/local/bin (or
# ~/.local/bin if that isn't writable). Set JOVE_VERSION=v0.1.0 to pin a
# version, or JOVE_INSTALL_DIR to choose where it goes.
set -eu

repo="grandimam/jove"
version="${JOVE_VERSION:-latest}"

fail() { printf 'jove: %s\n' "$1" >&2; exit 1; }

os=$(uname -s | tr '[:upper:]' '[:lower:]')
case "$os" in
	darwin | linux) ;;
	*) fail "there's no build for $os yet (macOS and Linux only)" ;;
esac
case "$(uname -m)" in
	x86_64 | amd64) arch=amd64 ;;
	arm64 | aarch64) arch=arm64 ;;
	*) fail "there's no build for $(uname -m) yet (amd64 and arm64 only)" ;;
esac
command -v curl >/dev/null || fail "curl is needed to download jove"

if [ "$version" = latest ]; then
	base="https://github.com/$repo/releases/latest/download"
else
	base="https://github.com/$repo/releases/download/$version"
fi
asset="jove_${os}_${arch}.tar.gz"
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT

printf 'Downloading jove for %s/%s…\n' "$os" "$arch"
curl -fsSL "$base/$asset" -o "$tmp/$asset" || fail "couldn't download $base/$asset"
curl -fsSL "$base/checksums.txt" -o "$tmp/checksums.txt" || fail "couldn't download the checksums"

grep " $asset\$" "$tmp/checksums.txt" >"$tmp/want.txt" || fail "$asset isn't in the release's checksums"
if command -v sha256sum >/dev/null; then
	(cd "$tmp" && sha256sum -c want.txt >/dev/null) || fail "checksum mismatch; not installing"
else
	(cd "$tmp" && shasum -a 256 -c want.txt >/dev/null) || fail "checksum mismatch; not installing"
fi
tar -xzf "$tmp/$asset" -C "$tmp" jove

dir="${JOVE_INSTALL_DIR:-}"
if [ -z "$dir" ]; then
	if [ -w /usr/local/bin ]; then dir=/usr/local/bin; else dir="$HOME/.local/bin"; fi
fi
mkdir -p "$dir"
mv "$tmp/jove" "$dir/jove"
chmod 755 "$dir/jove"

printf '✓ Installed %s to %s/jove\n' "$("$dir/jove" version)" "$dir"
case ":$PATH:" in
	*":$dir:"*) ;;
	*) printf '  %s is not on your PATH. Add it:  export PATH="%s:$PATH"\n' "$dir" "$dir" ;;
esac
printf '\nNext:\n  jove login\n  jove runner start -p <group>/<project> --agent claude   # or codex, opencode\n\nUpdate later with: jove update\n'
