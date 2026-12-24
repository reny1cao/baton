#!/bin/sh
# Makes the program for every system in dist/. Needs Go. VERSION=1.2.3 names it.
# The same code gives the same files, so a server is not updated for a change to a text.
set -eu
cd "$(dirname "$0")"
rm -rf dist && mkdir dist
for p in linux/amd64 linux/arm64 darwin/amd64 darwin/arm64 windows/amd64 windows/arm64; do
  os=${p%/*} arch=${p#*/} ext=
  [ "$os" = windows ] && ext=.exe
  CGO_ENABLED=0 GOOS=$os GOARCH=$arch go build -trimpath -buildvcs=false -ldflags "-s -w ${VERSION:+-X main.version=$VERSION}" -o "dist/baton-$os-$arch$ext" .
done
cd dist
if command -v sha256sum >/dev/null; then sha256sum baton-*; else shasum -a 256 baton-*; fi >SHA256SUMS
