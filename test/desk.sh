#!/bin/bash
# Puts Baton in the menu bar of this Mac, uses it, and takes pictures. Only for a
# Mac that nobody uses: it signs the person here in to a made-up team.
set -u
[ -n "${CI:-}" ] || { echo "Only on a test computer."; exit 1; }
cd "$(dirname "$0")/.."
out=/tmp/desk; mkdir -p $out
exec > >(tee $out/run.log) 2>&1
app=io.github.reny1cao.baton bad=0
# Nothing here may hang: a Mac has no "timeout".
most() { local s=$1; shift; perl -e 'alarm shift; exec @ARGV or die "$!"' "$s" "$@"; local c=$?; [ $c = 0 ] || echo "   ended with $c: $1 $2"; return $c; }
step() { echo; echo "== $(date +%T) $*"; }
picture() { sleep "${2:-2}"; most 20 screencapture -x "$out/$1.png"; }
hub() { curl -s -m 10 -u lin@t.i:right -H 'Accept: application/json' "localhost:7999$1"; }
ok() { if eval "$2"; then echo "ok  $1"; else echo "NO  $1"; bad=1; fi; }
# banner does something to the newest notification: "press", or one of its buttons.
banner() { most 30 osascript -l JavaScript test/banner.js "$@"; }
# act does the same as soon as the notification is there. A banner stays for only five seconds.
act() { local said; for _ in 1 2 3 4 5 6 7 8; do said=$(banner "$1" 2>&1); case "$said" in did*|pressed|clicked) break;; esac; sleep 0.4; done; echo "$said"; }
type_() { most 20 osascript -e "tell application \"System Events\" to keystroke \"$1\"" -e 'delay 0.3' -e 'tell application "System Events" to key code 36'; }

sw_vers
defaults write -g AppleLanguages -array zh-Hans en
step build
CGO_ENABLED=0 go build -trimpath -ldflags '-s -w' -o /tmp/baton . || exit 1
go test -c -o /tmp/demo ./internal/server || exit 1
(cd internal/server && BATON_DEMO=7999 exec /tmp/demo -test.timeout 12m -test.run TestDemo) >$out/demo.log 2>&1 &
export BATON_PASSWORD_STORE=file
mkdir -p ~/.baton
echo '{"url":"http://localhost:7999","team":"海港","user":"lin","address":"lin@t.i","device":"test"}' >~/.baton/config.json
printf right >~/.baton/password; chmod 600 ~/.baton/*
for _ in $(seq 60); do curl -s -m 2 -o /dev/null localhost:7999 && break; sleep 1; done

step setup
most 90 /tmp/baton setup </dev/null
picture 1-first 7
pgrep -f Baton.app >/dev/null || {
	# launchd keeps no record of what a program says as it ends, so ask it directly.
	echo "not running"; launchctl bootout "gui/$(id -u)/$app"
	most 15 ~/Applications/Baton.app/Contents/MacOS/* 2>&1 | head -80
}
step "notifications"
# The test computers have no notification center running. usernoted takes them, and nothing shows them.
center=com.apple.notificationcenterui; plist=/System/Library/LaunchAgents/$center.plist
ls -l $plist /System/Library/CoreServices/NotificationCenter.app/Contents/MacOS/
launchctl print-disabled "gui/$(id -u)" | grep -i notif; launchctl print-disabled "user/$(id -u)" | grep -i notif
launchctl enable "gui/$(id -u)/$center"; launchctl enable "user/$(id -u)/$center"
launchctl bootstrap "gui/$(id -u)" $plist || sudo launchctl bootstrap "gui/$(id -u)" $plist || launchctl load -w $plist
sleep 2; pgrep -fl NotificationCenter || { open /System/Library/CoreServices/NotificationCenter.app; sleep 3; }
pgrep -fl NotificationCenter || { /System/Library/CoreServices/NotificationCenter.app/Contents/MacOS/NotificationCenter >$out/center.log 2>&1 & sleep 4; }
pgrep -fl NotificationCenter || { cat $out/center.log; ls -t ~/Library/Logs/DiagnosticReports | head -5; }
picture 1b-allow 1; banner
# macOS asks whether Baton may, as it asks a person, and shows on top what else is new on this Mac.
banner 允许; sleep 2
for word in 全部清除 清除全部 关闭; do banner $word; done
most 20 python3 test/allow.py $app
launchctl kickstart -k "gui/$(id -u)/$app"; sleep 6
curl -s -m 5 localhost:7999/demo/more; picture 2-rings 1
act press; picture 3-pressed 2
# Also without a notification center, macOS writes down what it did with it.
ok "macOS takes a notification from Baton" "most 60 log show --last 1m --style compact --predicate 'process == \"usernoted\"' | grep -q 'Delivering.*app:\"$app\"'"
ok "a click on a notification opens its conversation, and it is seen" "hub '/api/now?lang=zh' | grep -vq '下午能上线'"
type_ "At five."; picture 4-said 2
ok "what is written there arrives" "hub '/api/chat?id=alex' | grep -q 'At five.'"
most 10 osascript -e 'tell application "System Events" to key code 53' -e 'delay 0.5' -e 'tell application "System Events" to key code 53'
picture 5-closed 1
curl -s -m 5 localhost:7999/demo/ask; picture 6-asks 1
act 分成几个文件; picture 7-picked 3
ok "an option is picked in the notification" "hub '/api/chat?id=@ai' | grep -q '\"x\":\"分成几个文件\"'"
curl -s -m 5 localhost:7999/demo/more; sleep 1
act 回复; sleep 1; type_ "Not today."; picture 8-replied 3
ok "an answer is written in the notification" "hub '/api/chat?id=alex' | grep -q 'Not today.'"
step "an AI starts"
mkdir -p ~/.local/bin /tmp/work
printf '#!/bin/sh\n[ "$1" = agents ] && exit\npwd >/tmp/claude.log; printf "%%s\\n" "$@" >>/tmp/claude.log; echo "backgrounded · 7c5dcf5d · work"\n' >~/.local/bin/claude; chmod +x ~/.local/bin/claude
echo '[{"ref":"x","agent":"claude","client":"claude-code","session":"11111111-2222","cwd":"/tmp/work","at":"2026-01-01T00:00:00Z"}]' >~/.baton/sessions.json
hand=$(hub '/api/chat?id=alex' | grep -o '"id":"h-[^"]*"' | head -1 | cut -d'"' -f4)
curl -s -m 10 -u lin@t.i:right -H 'Content-Type: application/json' -d "{\"id\":\"n-pressed234\",\"c\":\"alex\",\"x\":\"OK\",\"takes\":\"$hand\"}" localhost:7999/api/send | head -c 300; echo
for _ in $(seq 15); do [ -s /tmp/claude.log ] && break; sleep 1; done; cat /tmp/claude.log
ok "a press starts Claude Code in its folder" "grep -q 'tmp/work' /tmp/claude.log && grep -q 'handoff $hand from alex' /tmp/claude.log && grep -q -- '^--bg' /tmp/claude.log"
step night
most 20 osascript -e 'tell application "System Events" to tell appearance preferences to set dark mode to true'
most 30 /tmp/baton open </dev/null; picture 9-night 3
step log
most 60 log show --last 4m --style compact --predicate 'process == "usernoted" OR process == "Baton" OR process == "NotificationCenter"' | grep -i baton | grep -v WebKit | cut -c1-300 | tail -80 >$out/notifications.log
pgrep -fl 'Baton.app' || { echo "It is not running any more."; ls -t ~/Library/Logs/DiagnosticReports | head; cp ~/Library/Logs/DiagnosticReports/Baton* $out/ 2>/dev/null; exit 1; }
step leave
most 60 /tmp/baton leave --yes </dev/null
ok "nothing of it is left" "[ ! -e ~/.baton ] && [ ! -e ~/Applications/Baton.app ] && ! pgrep -f Baton.app && ! ls -d ~/Library/*/$app* ~/Library/LaunchAgents/$app.plist"
exit $bad
