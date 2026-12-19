#!/usr/bin/env bash
set -euo pipefail

cd "$(dirname "$0")/.."
tag=${1:?usage: build-linux.sh v1.6.0 [output-directory]}
[[ $tag =~ ^v[0-9]+\.[0-9]+\.[0-9]+([-+][a-zA-Z0-9.-]+)?$ ]] || exit 2
mkdir -p "${2:-dist}"
out=$(realpath "${2:-dist}")
export CGO_ENABLED=0 GOOS=linux

for arch in amd64 arm64; do
  export GOARCH=$arch
  suffix="${tag}_linux_${arch}"
  go build -mod=readonly -trimpath -ldflags="-s -w" -o "$out/wdtt-server_$suffix" ./server
  (cd go_client && go build -mod=readonly -trimpath -ldflags="-s -w" -o "$out/wdtt-client_$suffix" .)
done

cp packaging/wdtt-client.service "$out/"
cd "$out"
for file in wdtt-{client,server}_"$tag"_linux_{amd64,arm64} wdtt-client.service; do
  sha256sum "$file" > "$file.sha256"
done
