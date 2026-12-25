"""Allows an app's notifications on a test Mac, as a person would in System Settings."""
import os, plistlib, subprocess, sys
path = os.path.expanduser("~/Library/Preferences/com.apple.ncprefs.plist")
domain = path[:-6]
data = plistlib.loads(subprocess.run(["defaults", "export", domain, "-"], capture_output=True).stdout)
found = [a for a in data.get("apps", []) if a.get("bundle-id") == sys.argv[1]]
print("before:", [(a.get("flags"), a.get("auth"), a.get("path")) for a in found])
if not found:
    found = [{"bundle-id": sys.argv[1], "path": os.path.expanduser("~/Applications/Baton.app")}]
    data.setdefault("apps", []).extend(found)
for a in found:
    a["flags"] = (a.get("flags", 0) | 1 << 25 | 1 << 23 | 1 << 13 | 1 << 1 | 1 << 2 | 1 << 4) & ~(1 << 3)  # alerts, that stay
    a["auth"] = 7
subprocess.run(["defaults", "import", domain, "-"], input=plistlib.dumps(data), check=True)
for p in ("cfprefsd", "usernoted", "NotificationCenter"):
    subprocess.run(["killall", p])
