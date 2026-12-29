#!/usr/bin/env bash
set -euo pipefail
root="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.." && pwd)"
target="${1:?Usage: stage-plugin.sh <target-directory>}"
mkdir -p "$target/bin"
# Every root-level QML file is a plugin component; tests live under tests/.
cp "$root"/*.qml "$root/Model.js" "$target/"
cp -R "$root/i18n" "$target/"
for file in manifest.json dyson-backend install-backend backend.sha256 README.md LICENSE; do
  cp "$root/$file" "$target/$file"
done
cp "$root/bin/omarchy-dyson" "$target/bin/omarchy-dyson"
chmod +x "$target/dyson-backend" "$target/bin/omarchy-dyson"
