#!/usr/bin/env bash
# Offline installation and real node registration on a clean Linux host.
set -euo pipefail
root=$(pwd)
tmp=$(mktemp -d)
trap 'if [[ -n ${pid:-} ]]; then kill "$pid" 2>/dev/null || true; wait "$pid" || true; fi; rm -rf "$tmp"' EXIT
export DIST_INFER_HOME="$tmp/data"
npm install --offline --ignore-scripts --no-audit --no-fund -g --prefix "$tmp/npm" "$root/dist/dist-infer.tgz"
cli=$tmp/npm/bin/dist-infer
"$cli" version
"$cli" manager init -offline -dir "$tmp/offline"
"$cli" up &
pid=$!
for i in {1..80}; do
  kill -0 "$pid"
  if [[ -s $DIST_INFER_HOME/admin.token ]] && curl -fsS -H "Authorization: Bearer $(cat "$DIST_INFER_HOME/admin.token")" http://127.0.0.1:8080/api/v1/nodes > "$tmp/list" && grep -q '"id"' "$tmp/list"; then break; fi
  sleep .25
done
grep -q '"id"' "$tmp/list"
for name in manager cluster; do
  curl -fsS "http://127.0.0.1:8080/docs/$name.openapi.yaml" | cmp - "docs/api/$name.openapi.yaml"
done
curl -fsS http://127.0.0.1:8080/docs/ | grep -q SwaggerUIBundle
kill "$pid"
wait "$pid"
unset pid
# Substitute only the network fetch; exercise checksum, extraction and symlink.
mkdir "$tmp/mock"
cat > "$tmp/mock/curl" <<'EOF'
#!/bin/sh
while [ "$1" != "-o" ]; do shift; done
cp "$RELEASE/$2" "$2"
EOF
chmod +x "$tmp/mock/curl"
PATH="$tmp/mock:$PATH" RELEASE="$root/dist" PREFIX="$tmp/local" sh scripts/release/install.sh
"$tmp/local/bin/dist-infer" manager status -dir "$tmp/offline"
