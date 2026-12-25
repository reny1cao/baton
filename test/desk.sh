#!/bin/bash
# Puts Baton in the menu bar of this Mac and looks at it. Only for a Mac that
# nobody uses: it signs the person here in to a made-up team.
set -u
[ -n "${CI:-}" ] || { echo "Only on a test computer."; exit 1; }
cd "$(dirname "$0")/.."
out=/tmp/desk; mkdir -p $out
exec > >(tee $out/run.log) 2>&1
# Nothing here may hang: a Mac has no "timeout".
most() { local s=$1; shift; perl -e 'alarm shift; exec @ARGV or die "$!"' "$s" "$@"; local c=$?; [ $c = 0 ] || echo "   ended with $c: $*"; return $c; }
step() { echo; echo "== $(date +%T) $*"; }
picture() { sleep "${2:-2}"; most 20 screencapture -x "$out/$1.png"; }
sw_vers; system_profiler SPDisplaysDataType 2>/dev/null | grep -i resolution
lang=${1:-zh-Hans}
defaults write -g AppleLanguages -array "$lang" en
step build
CGO_ENABLED=0 go build -trimpath -ldflags '-s -w' -o /tmp/baton . || exit 1
go test -c -o /tmp/demo ./internal/server || exit 1
BATON_DEMO=7999 /tmp/demo -test.timeout 10m -test.run TestDemo >$out/demo.log 2>&1 &
export BATON_PASSWORD_STORE=file
mkdir -p ~/.baton
echo '{"url":"http://localhost:7999","team":"Harbor","user":"renyi","address":"renyi@t.i","device":"test"}' >~/.baton/config.json
printf mac >~/.baton/password; chmod 600 ~/.baton/*
for _ in $(seq 60); do curl -s -m 2 -o /dev/null localhost:7999 && break; sleep 1; done
picture 0-before 0
step setup
most 90 /tmp/baton setup </dev/null
ls -la ~/Applications ~/Library/LaunchAgents
most 10 launchctl print "gui/$(id -u)/io.github.reny1cao.baton" | grep -E 'state|pid|last exit|runs' | head
picture 1-waiting 6
ps ax -o rss,etime,command | grep '[B]aton.app' || {
	# launchd keeps no record of what a program says as it ends, so ask it directly.
	echo "not running"
	launchctl bootout "gui/$(id -u)/io.github.reny1cao.baton"
	most 15 ~/Applications/Baton.app/Contents/MacOS/* 2>&1 | head -80
}
step "what is on the screen"
most 20 osascript -e 'tell application "System Events" to get name of every process whose background only is false' 
most 20 osascript -e 'tell application "System Events" to tell process "Baton" to get {position, size, title} of every menu bar item of menu bar 2'
most 20 osascript -e 'tell application "System Events" to tell process "NotificationCenter" to get entire contents of every window' | tr ',' '\n' | head -40
step open
most 30 /tmp/baton open </dev/null
picture 2-open 4
curl -s -m 5 localhost:7999/demo/one; picture 3-one 3
curl -s -m 5 localhost:7999/demo/clear; picture 4-clear 3
curl -s -m 5 localhost:7999/demo/more; picture 5-more 4
step log
most 60 log show --last 3m --style compact --predicate 'process == "usernoted" OR process == "Baton" OR process == "NotificationCenter"' | grep -i baton | cut -c1-300 | tail -80 >$out/notifications.log
tail -20 $out/notifications.log
pgrep -fl 'Baton.app' || { echo "It is not running any more."; ls -t ~/Library/Logs/DiagnosticReports | head; cp ~/Library/Logs/DiagnosticReports/Baton* $out/ 2>/dev/null; exit 1; }
