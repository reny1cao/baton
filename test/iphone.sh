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
# A busy test Mac shows the first page and takes the first picture late, and the test does not wait for that
xcrun simctl openurl "$id" http://localhost:7999/
for i in 1 2 3 4 5 6; do xcrun simctl io "$id" screenshot $out/0-warm.png && break; sleep 5; done
sleep 10
# A test Mac that is busy needs minutes until Safari can be used, and Xcode waits for one. Then the person
# has not touched anything yet, and begins again. Once there is anything to see (@@), it counts as it is.
for i in 1 2 3 4; do
  TEST_RUNNER_OUT=$out xcodebuild test -project test/iphone/Phone.xcodeproj -scheme Phone -destination "id=$id" -derivedDataPath /tmp/built >$out/xcode.log 2>&1
  grep -q '^@@' $out/xcode.log || grep -q 'BUILD FAILED' $out/xcode.log || ! grep -q 'has not loaded accessibility\|Failed to get screenshot\|[Tt]imed out' $out/xcode.log && break
  echo "The iPhone was not ready ($i):"; grep 'error:' $out/xcode.log
done
grep -E '^@@|error:|Test Case|\*\* ' $out/xcode.log
! grep -q '^@@ NO\|TEST FAILED\|BUILD FAILED' $out/xcode.log
