#!/bin/bash
set -euo pipefail
cd "$(dirname "$0")"
work=$(mktemp -d "$PWD/.build.XXXXXX")
trap 'rm -rf -- "$work"' EXIT
root="$work/root"
mkdir -p "$root"/{usr/bin,usr/lib,app,tmp,etc/ssl/certs}
chmod 1777 "$root/tmp"
cp /usr/bin/python3.12 "$root/usr/bin/"
cp -a /usr/lib/python3.12 "$root/usr/lib/"
cp -a /opt/agentarts-venv/lib/python3.12/site-packages "$root/app/deps"
cp app.py "$root/app/"
cp /etc/ssl/certs/ca-certificates.crt "$root/etc/ssl/certs/"
{ ldd /usr/bin/python3.12; find "$root" -type f -name '*.so*' -exec ldd {} \; ; } | awk '/=> \// {print $3} /^\s*\/.*ld-linux/ {print $1}' | sort -u > "$work/libs"
echo /lib/ld-linux-aarch64.so.1 >> "$work/libs"
while read -r lib; do install -D -m755 "$lib" "$root$lib"; done < "$work/libs"
tar --owner=0 --group=0 -C "$root" -cf "$work/layer.tar" .
image="$work/image:latest"
umoci init --layout "$work/image"
umoci new --image "$image"
umoci raw add-layer --image "$image" "$work/layer.tar"
umoci config --image "$image" --architecture arm64 --os linux --config.env PYTHONPATH=/app/deps --config.entrypoint /usr/bin/python3.12 --config.cmd /app/app.py --config.exposedports 8080/tcp
skopeo copy "oci:$image" "docker-archive:$work/agent.tar:rk3566-agent:latest"
mv -f "$work/agent.tar" agent.tar
