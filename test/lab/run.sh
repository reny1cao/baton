#!/bin/bash
set -u
[ -n "${CI:-}" ] || { echo "Only on a test computer."; exit 1; }
cd "$(dirname "$0")/../.."
out=/tmp/iphone; mkdir -p $out
exec > >(tee $out/run.log) 2>&1
[ $1 = Lab ] && python3 test/lab/serve.py &
if [ $1 = Show ]; then # the version that is out, and this one, with the same made-up days
  git fetch -q --depth 1 origin main; git worktree add -q /tmp/old FETCH_HEAD; cp internal/server/demo_test.go /tmp/old/internal/server/
  for n in Old:/tmp/old New:.; do sed -i.was "s/\"name\": \"Baton\", \"short_name\": \"Baton\"/\"name\": \"${n%%:*}\", \"short_name\": \"${n%%:*}\"/" ${n#*:}/internal/server/site.go; done # so that one can tell them apart
  (cd /tmp/old && go test -c -o /tmp/demo-old ./internal/server); go test -c -o /tmp/demo ./internal/server
  export BATON_DEMO_MANY=1
  if [ "${3:-}" = Dark ]; then
    strip="matchMedia('(prefers-color-scheme:dark)').addEventListener('change',()=>{const o=document.querySelector('.strip');o.replaceWith(o.cloneNode())});document.getElementById('app').append(Object.assign(document.createElement('div'),{className:'strip'}))"
    css='.whole>.app>.strip{position:fixed;inset:0 0 auto;height:10px;z-index:4;background-color:var(--bg)}'
    for v in "Strip 7996" "Both 7995" "Again 7994"; do
      read -r n port <<<"$v"; git worktree add -q /tmp/$n HEAD; d=/tmp/$n/internal/server/site
      case $n in
        Strip) echo "$css" >>$d/app.css; echo "$strip" >>$d/site.js ;;
        Both) echo "$css.whole>.app[data-os=ios]{position:absolute}" >>$d/app.css; echo "$strip" >>$d/site.js ;;
        Again) echo "matchMedia('(prefers-color-scheme:dark)').addEventListener('change',()=>setTimeout(()=>location.reload(),200))" >>$d/site.js ;;
      esac
      sed -i.was "s/\"name\": \"Baton\", \"short_name\": \"Baton\"/\"name\": \"$n\", \"short_name\": \"$n\"/" /tmp/$n/internal/server/site.go
      (cd /tmp/$n && go test -c -o /tmp/demo-$n ./internal/server); (cd /tmp/$n/internal/server && BATON_DEMO=$port exec /tmp/demo-$n -test.timeout 120m -test.run TestDemo) >$out/$n.log 2>&1 &
    done
  fi
  (cd /tmp/old/internal/server && BATON_DEMO=7998 exec /tmp/demo-old -test.timeout 120m -test.run TestDemo) >$out/old.log 2>&1 &
  (cd internal/server && BATON_DEMO=7999 exec /tmp/demo -test.timeout 120m -test.run TestDemo) >$out/new.log 2>&1 &
fi
xcodebuild -version; xcrun simctl list runtimes; xcrun simctl list devices available
command -v xcodegen >/dev/null || brew install --quiet xcodegen
cp test/lab/$1.swift test/iphone/Person.swift
(cd test/iphone && xcodegen generate --quiet)
id=$(xcrun simctl list devices available -j | python3 -c '
import json, sys, re
n = lambda s: [int(x) for x in re.findall(r"\d+", s)]
all = [(n(k.rsplit(".", 1)[1]), n(d["name"]), len(d["name"]), d["name"], d["udid"]) for k, v in json.load(sys.stdin)["devices"].items() if "iOS" in k for d in v if re.fullmatch(r"iPhone \d+( Pro)?", d["name"])]
m = max(all); print(m, file=sys.stderr); print(m[-1])')
if [ -n "${2:-}" ]; then
  runtime=$(xcrun simctl list runtimes -j | python3 -c 'import json, sys; print(max((r for r in json.load(sys.stdin)["runtimes"] if r["platform"] == "iOS" and r["isAvailable"]), key=lambda r: [int(x) for x in r["version"].split(".")])["identifier"])')
  id=$(xcrun simctl create Trial "com.apple.CoreSimulator.SimDeviceType.$2" "$runtime") || exit 1
fi
defaults write com.apple.iphonesimulator ConnectHardwareKeyboard -bool false
boot() { xcrun simctl boot "$id"; xcrun simctl bootstatus "$id" -b | tail -1; }
boot
xcrun simctl spawn "$id" defaults write -g AppleLanguages -array zh-Hans-CN en-US
xcrun simctl spawn "$id" defaults write -g AppleLocale zh_CN
xcrun simctl shutdown "$id"; boot
xcrun simctl status_bar "$id" override --time 9:41 --batteryState charged --batteryLevel 100 --wifiBars 3 --cellularBars 4
for i in 1 2 3 4 5 6; do xcrun simctl io "$id" screenshot $out/0-warm.png >/dev/null 2>&1 && break; sleep 5; done
touch $out/do.none
(while sleep 0.1; do
  [ -e $out/open.ask ] && { u=$(cat $out/open.ask); rm $out/open.ask; xcrun simctl openurl "$id" "$u"; }
  [ -e $out/do.ask ] || continue
  read -r what more <$out/do.ask
  case $what in
    open) xcrun simctl openurl "$id" "$more" ;;
    light|dark) xcrun simctl ui "$id" appearance $what ;;
    largest) xcrun simctl ui "$id" content_size accessibility-extra-extra-extra-large ;;
    usual) xcrun simctl ui "$id" content_size large ;;
    film) xcrun simctl io "$id" recordVideo --codec h264 --force $out/$more.mp4 & film=$!; sleep 2 ;;
    shot) xcrun simctl io "$id" screenshot $out/$more.png ;;
    cut) kill -INT $film; wait $film ;;
    gone) pkill -f test.run ;;
  esac
  rm -f $out/do.ask
done) >$out/mac.log 2>&1 &
for try in 1 2 3; do
  TEST_RUNNER_OUT=$out xcodebuild test -only-testing:Person/Show/test${3:-$1} -project test/iphone/Phone.xcodeproj -scheme Phone -destination "id=$id" -derivedDataPath /tmp/built >$out/xcode.log 2>&1
  grep -q '^@@ done' $out/xcode.log && break; cp $out/xcode.log $out/xcode-$try.log
  grep 'error:' $out/xcode.log; sleep 20
done
grep -E '^@@|error:|Test Case|\*\* ' $out/xcode.log
