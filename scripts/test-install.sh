#!/usr/bin/env bash
# Runs the launcher and installer in a copy of the plugin, with a fake curl.
set -euo pipefail
root="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.." && pwd)"
fixture="$(mktemp -d)"
trap 'rm -rf "$fixture"' EXIT
fail() { echo "INSTALL TEST FAILED: $*" >&2; exit 1; }
# Everything in the plugin folder, with the times of the last changes.
listing() { find "$FIXTURE/plugin" -printf '%P %T@ %C@\n' | sort; }
export -f listing
launch() { "$fixture/plugin/dyson-backend" "$@" 2>/dev/null; }

mkdir "$fixture/plugin" "$fixture/path"
cp "$root/dyson-backend" "$root/install-backend" "$root/manifest.json" "$fixture/plugin/"
version="$(jq -r .version "$root/manifest.json")"
[[ $(launch --plugin-version) == "$version" ]] || fail 'the launcher misreads the version'

backend() { printf '#!/bin/sh\n[ "$1" = version ] && echo %s || echo "ran $*"\n' "$1"; }
backend "$version" > "$fixture/good"
echo 'something else' > "$fixture/bad"
cat > "$fixture/path/curl" <<'CURL'
#!/usr/bin/env bash
printf '%s\n' "$@" > "$FIXTURE/arguments"
while [[ $1 != -o ]]; do shift; done
cp "$FIXTURE/response" "$2"
listing > "$FIXTURE/during"
CURL
chmod +x "$fixture/path/curl"
export FIXTURE="$fixture" PATH="$fixture/path:$PATH"
sum="$(sha256sum "$fixture/good" | cut -d' ' -f1)"
for arch in amd64 arm64; do echo "$sum  omarchy-dyson_${version}_linux_$arch"; done > "$fixture/plugin/backend.sha256"

code=0; launch status || code=$?
[[ $code == 3 ]] || fail "missing backend: exit $code"

cp "$fixture/bad" "$fixture/response"
"$fixture/plugin/install-backend" > /dev/null 2>&1 && fail 'a wrong download was accepted'
[[ ! -e "$fixture/plugin/bin" ]] || fail 'a wrong download was put in the plugin'

mkdir -p "$fixture/plugin/bin"
backend 0.0.1 > "$fixture/plugin/bin/omarchy-dyson"
chmod +x "$fixture/plugin/bin/omarchy-dyson"
code=0; launch status || code=$?
[[ $code == 3 ]] || fail "outdated backend: exit $code"

cp "$fixture/good" "$fixture/response"
before="$(listing)"
"$fixture/plugin/install-backend" > /dev/null || fail 'a correct download was refused'
# Omarchy reloads a changed plugin, which stops the installer.
[[ $(<"$fixture/during") == "$before" ]] || fail 'the plugin folder changed during the download'
[[ -z $(find "$fixture" -name '.*install*') ]] || fail 'the download was left behind'
[[ $(launch status) == 'ran status' ]] || fail 'the installed backend does not run'
grep -qx "https://github.com/sgruendel/omarchy-dyson/releases/download/v$version/omarchy-dyson_${version}_linux_[a-z0-9]*" \
  "$fixture/arguments" || fail 'unexpected download address'

: > "$fixture/plugin/backend.sha256"
"$fixture/plugin/install-backend" > /dev/null 2>&1 && fail 'installed without a checksum'
echo 'Install checks passed.'
