#!/bin/bash
# Puts Baton in the menu bar of this Mac and looks at it. Only for a Mac that
# nobody uses: it signs the person here in to a made-up team.
set -eu
[ -n "${CI:-}" ] || { echo "Only on a test computer."; exit 1; }
cd "$(dirname "$0")/.."
out=/tmp/desk; mkdir -p $out
sw_vers
lang=${1:-zh-Hans}
defaults write -g AppleLanguages -array "$lang" en
BATON_DEMO=7999 go test -timeout 10m -run TestDemo ./internal/server >$out/demo.log 2>&1 &
export BATON_PASSWORD_STORE=file
mkdir -p ~/.baton
echo '{"url":"http://localhost:7999","team":"Harbor","user":"renyi","address":"renyi@t.i","device":"test"}' >~/.baton/config.json
printf mac >~/.baton/password; chmod 600 ~/.baton/*
CGO_ENABLED=0 go build -trimpath -ldflags '-s -w' -o /tmp/baton .
for _ in $(seq 60); do curl -s -o /dev/null localhost:7999 && break; sleep 1; done
picture() { sleep "${2:-2}"; screencapture -x "$out/$1.png"; }
/tmp/baton setup
picture 1-waiting 6
ps ax -o rss,command | grep '[B]aton.app' || true
/tmp/baton open
picture 2-open 3
curl -s localhost:7999/demo/one; picture 3-one 3
curl -s localhost:7999/demo/clear; picture 4-clear 3
curl -s localhost:7999/demo/more; picture 5-more 4
log show --last 2m --style compact --predicate 'process == "usernoted" OR process == "Baton"' | grep -i baton | cut -c1-260 | tail -30 >$out/notifications.log || true
pgrep -fl 'Baton.app' || { echo "It is not running any more."; ls -t ~/Library/Logs/DiagnosticReports | head; cp ~/Library/Logs/DiagnosticReports/Baton* $out/ || true; exit 1; }
