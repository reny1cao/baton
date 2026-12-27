#!/bin/bash
set -u
[ -n "${CI:-}" ] || { echo "Only on a test computer."; exit 1; }
cd "$(dirname "$0")/../.."
out=/tmp/iphone; mkdir -p $out
exec > >(tee $out/run.log) 2>&1
python3 test/lab/serve.py & 
xcodebuild -version; xcrun simctl list runtimes; xcrun simctl list devices available
command -v xcodegen >/dev/null || brew install --quiet xcodegen
rm -f test/iphone/Person.swift; cp test/lab/Lab.swift test/iphone/Person.swift
(cd test/iphone && xcodegen generate --quiet)
id=$(xcrun simctl list devices available -j | python3 -c '
import json, sys, re
n = lambda s: [int(x) for x in re.findall(r"\d+", s)]
all = [(n(k.rsplit(".", 1)[1]), n(d["name"]), len(d["name"]), d["name"], d["udid"]) for k, v in json.load(sys.stdin)["devices"].items() if "iOS" in k for d in v if re.fullmatch(r"iPhone \d+( Pro)?", d["name"])]
m = max(all); print(m, file=sys.stderr); print(m[-1])')
defaults write com.apple.iphonesimulator ConnectHardwareKeyboard -bool false
boot() { xcrun simctl boot "$id"; xcrun simctl bootstatus "$id" -b | tail -1; }
boot
xcrun simctl spawn "$id" defaults write -g AppleLanguages -array zh-Hans-CN en-US
xcrun simctl spawn "$id" defaults write -g AppleLocale zh_CN
xcrun simctl shutdown "$id"; boot
xcrun simctl status_bar "$id" override --time 9:41 --batteryState charged --batteryLevel 100 --wifiBars 3 --cellularBars 4
for i in 1 2 3 4 5 6; do xcrun simctl io "$id" screenshot $out/0-warm.png >/dev/null 2>&1 && break; sleep 5; done
(while sleep 0.3; do [ -e $out/open.ask ] && { u=$(cat $out/open.ask); rm $out/open.ask; xcrun simctl openurl "$id" "$u"; }; done) >/dev/null 2>&1 &
for try in 1 2 3; do
  TEST_RUNNER_OUT=$out xcodebuild test -project test/iphone/Phone.xcodeproj -scheme Phone -destination "id=$id" -derivedDataPath /tmp/built >$out/xcode.log 2>&1
  grep -q '^@@' $out/xcode.log && break
  grep 'error:' $out/xcode.log; sleep 20
done
grep -E '^@@|error:|Test Case|\*\* ' $out/xcode.log
