#!/usr/bin/env bash
# Builds the release's backends in dist/ and writes their checksums to
# backend.sha256. Everything that affects the result is fixed here, so anyone
# can rebuild the same files.
set -euo pipefail
cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.."
version="$(./dyson-backend --plugin-version)"
export CGO_ENABLED=0 GOOS=linux GOFLAGS='' GOEXPERIMENT='' GOAMD64=v1 GOARM64=v8.0 GOTOOLCHAIN=go1.27.5
mkdir -p dist
names=()
for arch in amd64 arm64; do
  name="omarchy-dyson_${version}_linux_$arch"
  GOARCH=$arch go build -buildvcs=false -trimpath -ldflags='-s -w' -o "dist/$name" .
  names+=("$name")
done
(cd dist && sha256sum "${names[@]}") > backend.sha256
cat backend.sha256
