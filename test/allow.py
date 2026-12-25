"""Allows an app's notifications on a test Mac, as a person would in System Settings, if they are not allowed yet."""
import os, plistlib, subprocess, sys
domain = os.path.expanduser("~/Library/Group Containers/group.com.apple.usernoted/Library/Preferences/group.com.apple.usernoted")
data = plistlib.loads(subprocess.run(["defaults", "export", domain, "-"], capture_output=True, check=True).stdout)
found = [a for a in data.get("apps", []) if a.get("bundle-id") == sys.argv[1]]
for a in found:
    print("it had", a.get("auth"), a.get("flags"))
if not found:
    print("the system has not heard of it")
elif any(a.get("auth") != 7 for a in found):
    for a in found:
        a["flags"] = (a.get("flags", 0) | 1 << 25 | 1 << 23 | 1 << 13 | 1 << 1 | 1 << 2 | 1 << 4) & ~(1 << 3)  # alerts, that stay
        a["auth"] = 7
    subprocess.run(["defaults", "import", domain, "-"], input=plistlib.dumps(data), check=True)
    for p in ("cfprefsd", "usernoted", "NotificationCenter"):
        subprocess.run(["killall", p])
