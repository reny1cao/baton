#!/bin/bash
# What runs once the emulator is there, see .github/workflows/phone.yml.
out=/tmp/android; mkdir -p $out
exec > >(tee $out/run.log) 2>&1
cd "$(dirname "$0")/.."
adb root; sleep 3; adb wait-for-device
adb shell 'setprop persist.sys.locale zh-CN; stop; sleep 2; start'
sleep 5; until [ "$(adb shell getprop sys.boot_completed | tr -d '\r')" = 1 ] && adb shell pm path com.android.chrome >/dev/null 2>&1; do sleep 2; done; sleep 15
adb reverse tcp:7999 tcp:7999
adb shell settings put global window_animation_scale 0; adb shell settings put global transition_animation_scale 0
OUT=$out node test/android.js; bad=$?
adb logcat -d | grep -iE 'cr_|push|FirebaseInstance|GCM' | tail -400 | cut -c1-300 >$out/logcat.log
exit $bad
