#!/bin/sh
# Everything that can be checked here. With Docker running it also tests a real Baton server.
set -eu
cd "$(dirname "$0")"
# The gofmt of the Go version in go.mod. Another one may put spaces elsewhere.
test -z "$("$(go env GOROOT)/bin/gofmt" -l .)"
go vet ./... && go vet -tags docker ./test
go test ./internal/... &
unit=$!
go test ./test &
join=$!
if docker info >/dev/null 2>&1; then
  [ -f dist/SHA256SUMS ] || ./build.sh
  go test -tags docker -run TestTeam ./test
fi
wait $unit && wait $join
