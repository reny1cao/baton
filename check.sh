#!/bin/sh
# Everything that can be checked here. With Docker running it also tests a real team server.
set -eu
cd "$(dirname "$0")"
test -z "$(gofmt -l .)"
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
