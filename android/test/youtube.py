"""YouTube for real: not among the usual tests, since it depends on a site that changes.
   docker compose run --rm test bash test/run.sh youtube.py"""
import time

from ui import *

FILM = "aqz-KE-bpKQ"  # Big Buck Bunny, under a free licence

adb("shell", "pm", "grant", APP, "android.permission.POST_NOTIFICATIONS")
pair()
until("the blocker is not installed", lambda: b"ready, version" in adb("logcat", "-d", "-s", "PortolanAdBlocker"), 90)
step("the page of a film")
view(f"https://www.youtube.com/watch?v={FILM}")
time.sleep(12)
shot("40-youtube")
for i in range(3):  # what it wants to know first, out of uiautomator's sight
    adb("shell", "input", "tap", "540", "1684")
    time.sleep(2)
    shot(f"40-youtube-{i}")
adb("shell", "input", "tap", "540", "1497")  # refuse them all
time.sleep(12)
shot("41-youtube")
if not find("Download the video"):
    adb("shell", "input", "tap", "540", "500")
    time.sleep(6)
shot("42-youtube")
tap("Download the video")
see("The best.*", seconds=40)
time.sleep(1)
shot("43-youtube")
tap("Download on the server")
until("no film", lambda: any(not one.name.endswith(".part") for one in ROOTS.rglob("*Big Buck*")), 400)
time.sleep(3)
print(*ROOTS.rglob("*Big Buck*"))
print("youtube: all good")
