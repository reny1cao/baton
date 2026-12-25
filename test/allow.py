"""Allows an app's notifications on a test Mac, as a person would in System Settings."""
import os, plistlib, subprocess, sys
home = os.path.expanduser("~")
places = [home + "/Library/Preferences/com.apple.ncprefs", home + "/Library/Group Containers/group.com.apple.usernoted/Library/Preferences/group.com.apple.usernoted"]
for domain in places:
    got = subprocess.run(["defaults", "export", domain, "-"], capture_output=True)
    data = plistlib.loads(got.stdout) if got.stdout else {}
    print(domain, sorted(data), len(data.get("apps", [])), got.stderr.decode()[:200])
    found = [a for a in data.get("apps", []) if a.get("bundle-id") == sys.argv[1]]
    for a in found:
        print("  before:", {k: v for k, v in a.items() if k != "req"})
        a["flags"] = (a.get("flags", 0) | 1 << 25 | 1 << 23 | 1 << 13 | 1 << 1 | 1 << 2 | 1 << 4) & ~(1 << 3)  # alerts, that stay
        a["auth"] = 7
    if found:
        subprocess.run(["defaults", "import", domain, "-"], input=plistlib.dumps(data), check=True)
for p in ("cfprefsd", "usernoted", "NotificationCenter"):
    subprocess.run(["killall", p])
