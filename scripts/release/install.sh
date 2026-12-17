#!/bin/sh
set -eu
[ "$(uname -s)" = Linux ] || { echo 'Linux required' >&2; exit 1; }
case $(uname -m) in
  x86_64) arch=amd64 ;;
  aarch64|arm64) arch=arm64 ;;
  *) echo 'Unsupported architecture' >&2; exit 1 ;;
esac
repo=https://github.com/Cosine16/Dist-Infer/releases
url=$repo/latest/download
if [ -n "${VERSION:-}" ]; then url=$repo/download/$VERSION; fi
prefix=${PREFIX:-$HOME/.local}
mkdir -p "$prefix/lib" "$prefix/bin"
prefix=$(cd "$prefix" && pwd)
tmp=$(mktemp -d "$prefix/lib/dist-infer.XXXXXXXX")
trap 'rm -rf "$tmp"' EXIT
cd "$tmp"
file=dist-infer-linux-$arch.tar.gz
for item in SHA256SUMS "$file"; do
  curl -fsSL --proto '=https' --retry 3 "$url/$item" -o "$item"
done
awk -v file="$file" '$2 == file { print $1 "  " file }' SHA256SUMS | sha256sum -c -
tar -xzf "$file"
id=$(sha256sum "$file" | cut -d ' ' -f1)
target=$prefix/lib/dist-infer-$id
if [ ! -d "$target" ]; then mv -T package "$target"; fi
ln -s "$target/dist-infer" link
mv -Tf link "$prefix/bin/dist-infer"
echo "Installed: $prefix/bin/dist-infer up"
