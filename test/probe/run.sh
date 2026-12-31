#!/bin/bash
# Only on a test computer.
set -u
[ -n "${CI:-}" ] || exit 1
cd "$(dirname "$0")/../.."
out=/tmp/probe; mkdir -p $out; exec > >(tee $out/run.log) 2>&1
sw_vers
cp assets/baton.png /tmp/a.png
defaults write -g AppleLanguages -array zh-Hans en
swiftc -O -o /tmp/look test/probe/main.swift || exit 1
CGO_ENABLED=0 go build -trimpath -ldflags '-s -w' -o /tmp/baton . && go test -c -o /tmp/demo ./internal/server || exit 1
(cd internal/server && BATON_DEMO=7999 exec /tmp/demo -test.timeout 12m -test.run TestDemo) >$out/demo.log 2>&1 &
export BATON_PASSWORD_STORE=file; mkdir -p ~/.baton
echo '{"url":"http://localhost:7999","team":"海港","user":"lin","address":"lin@t.i","device":"test"}' >~/.baton/config.json
printf right >~/.baton/password; chmod 600 ~/.baton/*
for _ in $(seq 60); do curl -s -m 2 -o /dev/null localhost:7999 && break; sleep 1; done
/tmp/baton setup </dev/null; sleep 8
perl -e 'alarm 240; exec @ARGV' /tmp/look "$1"
