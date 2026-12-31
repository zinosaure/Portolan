"""What a page plays, among the media of Android."""
from ui import *

adb("shell", "pm", "grant", APP, "android.permission.POST_NOTIFICATIONS")


def session():
    """What Android knows of it: its state, 3 when it plays, and what it is called."""
    dump = adb("shell", "dumpsys", "media_session").decode(errors="replace")
    ours = dump[dump.find("PortolanWebPlayback"):] if "PortolanWebPlayback" in dump else ""
    state = re.search(r"state=PlaybackState \{state=\w*\(?(\d+)\)?, position=(\d+)", ours)
    name = re.search(r"description=([^\n]*)", ours)
    return (int(state[1]), name[1] if name else "") if state else (0, "")


step("in the notifications, with its name")
view(f"{SITE}/login?to=/x")
time.sleep(3)
view(f"{SITE}/watch")
time.sleep(3)
adb("shell", "input", "tap", "540", "900")
until("Android does not know", lambda: session()[0] == 3)
assert "Le grand film" in session()[1], session()
until("no notification", lambda: notified("Le grand film"))
adb("shell", "cmd statusbar expand-notifications")
time.sleep(2)
shot("41-media")
adb("shell", "cmd statusbar collapse")

step("it goes on behind the other apps")
adb("shell", "input", "keyevent", "KEYCODE_HOME")
time.sleep(8)
assert session()[0] == 3, "stopped once out of sight"

step("the buttons of a headset")
adb("shell", "cmd media_session dispatch pause")
until("still playing", lambda: session()[0] == 2)
adb("shell", "cmd media_session dispatch play")
until("not playing again", lambda: session()[0] == 3)

step("gone with its tab")
adb("shell", "am", "start", "-W", "-n", f"{APP}/.MainActivity")
tap("Menu")
tap("Close the tab")
until("still there", lambda: session() == (0, "") and not notified("Le grand film"))

step("nothing of a private tab")
tap("Menu")
tap("New private tab")
time.sleep(2)
bar(f"{SITE}/login?to=/x")
time.sleep(3)
bar(f"{SITE}/watch")
time.sleep(4)
adb("shell", "input", "tap", "540", "900")
until("Android does not know", lambda: session()[0] == 3)
assert "Private tab" in session()[1] and "film" not in session()[1], session()
print("media: all good")
