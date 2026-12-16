#!/bin/sh
# Run in the board's Ubuntu chroot. Input is the official static tarball.
set -eu
umask 077
version=1.104.7
digest=d6bed2720310b328b861f943d7b4016c5358a9bad60575eb51e8143b79068484
test "$(id -u)" = 0
test "$(uname -m)" = aarch64
test -c /dev/net/tun
test "$#" = 1 || { echo 'Usage: install-node.sh /path/to/arm64.tgz' >&2; exit 2; }
base=/opt/field-tailscale
install -d -m 0755 "$base"
install -d -m 0700 /var/lib/field-tailscale
stage=$(mktemp -d "$base/.stage.XXXXXXXX")
trap 'rm -rf -- "$stage"' EXIT
cp -- "$1" "$stage/archive.tgz"
printf '%s  %s\n' "$digest" "$stage/archive.tgz" | sha256sum --check --status || {
    echo 'Release SHA-256 mismatch' >&2; exit 1;
}
prefix=tailscale_${version}_arm64
tar --no-same-owner -xzf "$stage/archive.tgz" -C "$stage" "$prefix/tailscale" "$prefix/tailscaled"
for bin in tailscale tailscaled; do
    test ! -L "$stage/$prefix/$bin"
    test "$(stat -c %u:%g "$stage/$prefix/$bin")" = 0:0
    chmod 0755 "$stage/$prefix/$bin"
    test "$("$stage/$prefix/$bin" --version | head -n1)" = "$version"
done
chmod 0755 "$stage/$prefix"
if test -d "$base/$version"; then
    for bin in tailscale tailscaled; do cmp "$stage/$prefix/$bin" "$base/$version/$bin"; done
else
    mv -T "$stage/$prefix" "$base/$version"
fi
for item in "$base/$version" "$base/$version/tailscale" "$base/$version/tailscaled"; do
    test ! -L "$item"
    test "$(stat -c %u:%g:%a "$item")" = 0:0:755
done
ln -s "$version" "$stage/current"
mv -Tf "$stage/current" "$base/current"
