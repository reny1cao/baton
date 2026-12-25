#!/bin/bash
# Starts an iPhone on this test Mac and lets test/iphone/Person.swift use Baton on it.
set -u
[ -n "${CI:-}" ] || { echo "Only on a test computer."; exit 1; }
cd "$(dirname "$0")/.."
out=/tmp/iphone; mkdir -p $out
exec > >(tee $out/run.log) 2>&1
go test -c -o /tmp/demo ./internal/server || exit 1
(cd internal/server && BATON_DEMO=7999 exec /tmp/demo -test.timeout 25m -test.run TestDemo) >$out/demo.log 2>&1 &
xcodebuild -version
command -v xcodegen >/dev/null || brew install --quiet xcodegen
(cd test/iphone && xcodegen generate --quiet)
# The newest iPhone with the newest iOS that is here
id=$(xcrun simctl list devices available -j | python3 -c '
import json, sys, re
all = json.load(sys.stdin)["devices"]
number = lambda s: [int(x) for x in re.findall(r"\d+", s)]
where = max((k for k, v in all.items() if "iOS" in k and any(d["name"].startswith("iPhone") for d in v)), key=lambda k: number(k.rsplit(".", 1)[1]))
phone = max((d for d in all[where] if re.fullmatch(r"iPhone \d+( Pro)?", d["name"])), key=lambda d: (number(d["name"]), len(d["name"])))
print(where, phone["name"], file=sys.stderr); print(phone["udid"])')
defaults write com.apple.iphonesimulator ConnectHardwareKeyboard -bool false
xcrun simctl boot "$id"; xcrun simctl bootstatus "$id" -b | tail -1
xcrun simctl spawn "$id" defaults write -g AppleLanguages -array zh-Hans-CN en-US
xcrun simctl spawn "$id" defaults write -g AppleLocale zh_CN
xcrun simctl shutdown "$id"; xcrun simctl boot "$id"; xcrun simctl bootstatus "$id" -b | tail -1
open -a Simulator --args -CurrentDeviceUDID "$id"
xcrun simctl status_bar "$id" override --time 9:41 --batteryState charged --batteryLevel 100 --wifiBars 3 --cellularBars 4
until curl -s -m 2 -o /dev/null localhost:7999; do sleep 1; done
# The first picture of a phone that was just made takes long, and the test does not wait for that.
ready() { for i in 1 2 3 4 5 6; do xcrun simctl io "$id" screenshot $out/0-warm.png >/dev/null 2>&1 && break; sleep 5; done; }
ready
# What Person.swift asks for, because a test inside the iPhone cannot do it
(while sleep 0.3; do
  [ -e $out/night.ask ] && { rm $out/night.ask; xcrun simctl ui "$id" appearance dark; }
  [ -e $out/look.ask ] && { rm $out/look.ask; for i in $(seq 100 130); do
    date +%T; ps -axo pid,pcpu,etime,comm | grep 'WebKit\|webpushd' | grep -v grep | awk '$2 > 1'
    for p in $(pgrep -f 'com.apple.WebKit.WebContent'); do sample $p 1 10 -mayDie -file $out/look-$i-$p.txt >/dev/null 2>&1 & done; sleep 2.5
  done; } &
done) >$out/look.log 2>&1 &
# Safari is left alone before the test. When it was opened to warm up, Xcode did not get to see what is in it, five times of five.
# When the phone was not ready, nothing of Baton was tried yet (there is no @@), and it begins again after a restart.
for try in 1 2 3; do
  TEST_RUNNER_OUT=$out xcodebuild test -project test/iphone/Phone.xcodeproj -scheme Phone -destination "id=$id" -derivedDataPath /tmp/built >$out/xcode.log 2>&1
  grep -q '^@@' $out/xcode.log || grep -q 'BUILD FAILED' $out/xcode.log || ! grep -q 'has not loaded accessibility\|Failed to get screenshot\|[Tt]imed out' $out/xcode.log && break
  echo "The iPhone was not ready ($try):"; grep 'error:' $out/xcode.log
  [ $try = 3 ] || { xcrun simctl shutdown "$id"; xcrun simctl boot "$id"; xcrun simctl bootstatus "$id" -b | tail -1; ready; sleep 20; }
done
grep -E '^@@|error:|Test Case|\*\* ' $out/xcode.log
xcrun simctl spawn "$id" log show --last 6m --style compact --predicate 'process CONTAINS "WebKit" OR process == "webpushd" OR process == "Web"' 2>/dev/null | gzip >$out/web.log.gz
! grep -q '^@@ NO\|TEST FAILED\|BUILD FAILED' $out/xcode.log
