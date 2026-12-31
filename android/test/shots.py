"""The pictures of the README: run.sh shots.py, by itself, then tools/pictures.sh. Everything in them is made up here."""
import subprocess

from ui import *

FILMS, DRIVE = ROOTS / "Films", Path("/tmp/kdrive/Private")
subprocess.run(f"rm -rf {FILMS}/* {DRIVE}/*; mkdir -p {ROOTS}/Music {ROOTS}/Photos {FILMS}/Concerts {FILMS}/Series {DRIVE}/Holidays", shell=True, check=True)

for name, size in {"Big Buck Bunny.mkv": 1900, "Cosmos Laundromat.mkv": 980, "Elephants Dream.mkv": 850, "Spring.mkv": 1100, "Tears of Steel.mkv": 1700}.items():
    with (FILMS / name).open("wb") as file:
        file.truncate(size * 1_000_000)
subprocess.run(["ffmpeg", "-loglevel", "error", "-y", "-f", "lavfi", "-i", "testsrc2=s=1280x720:r=25:d=888", "-f", "lavfi", "-i", "sine=440:d=888", "-c:v", "libx264",
                "-preset", "ultrafast", "-pix_fmt", "yuv420p", "-g", "50", "-c:a", "aac", str(FILMS / "Sintel.mkv")], check=True)
(FILMS / "Sintel.en.srt").write_text("1\n00:00:01,000 --> 00:00:02,000\nHello\n")
adb("shell", "pm", "grant", APP, "android.permission.POST_NOTIFICATIONS")
adb("shell", "locksettings", "set-pin", "1234")
adb("shell", "cmd", "uimode", "night", "yes")
# A quiet bar at the top.
adb("shell", "settings", "put", "global", "sysui_demo_allowed", "1")


def quiet():
    for what in ("enter", "clock -e hhmm 0930", "battery -e level 100 -e plugged false", "network -e wifi show -e level 4", "notifications -e visible false"):
        adb("shell", f"am broadcast -a com.android.systemui.demo -e command {what}")


def picture(name):
    quiet()
    time.sleep(1)
    shot("readme-" + name)


pair()

step("a cloud")
home()
tap("Files")
unlock()
see("Storage")
adb("shell", "input", "swipe", "540", "1700", "540", "900", "300")
tap("kDrive, Nextcloud and others, beside your folders")
tap("Add a cloud")
tap("kDrive")
fill("Token", "letmein")
hide_keyboard()
tap("Continue")
see("Which one.*")
time.sleep(0.7)
tap("Family")
see("33% used")

step("a film that was begun")
home()
tap("Files")
time.sleep(1)
tap("Films")
see("Tears of Steel.mkv")
time.sleep(1)
picture("files")
tap("Sintel.mkv")
until("the film does not play", lambda: b"state=PLAYING" in adb("shell", "dumpsys media_session") or b"state=3" in adb("shell", "dumpsys media_session"), 60)
time.sleep(3)
for _ in range(11):
    adb("shell", "input", "keyevent", "KEYCODE_MEDIA_FAST_FORWARD")
    time.sleep(0.4)
time.sleep(8)
back()

step("a download, then several")
view(f"{SITE}/login?to=/films")  # this site only serves its members
time.sleep(4)
view(f"{SITE}/films")
time.sleep(5)
for film in ("Sintel", "Tears of Steel", "Big Buck Bunny"):
    tap(film + ".*")
    see("Download on the server")
    if film == "Big Buck Bunny":
        time.sleep(1)
        picture("download")
    tap("Download on the server")
    time.sleep(2)
time.sleep(12)
home()
tap("Transfers")
time.sleep(4)
picture("transfers")
home()
time.sleep(3)
picture("home")

step("the terminal and its commands")
adb("shell", "input", "swipe", "540", "1700", "540", "400", "300")
time.sleep(1)
tap("Terminal")
fill("Username", "me")
fill("Password", "sesame")
hide_keyboard()
tap("Connect")
see("Paste")
time.sleep(3)
for name, text in (("Update the system", "sudo apt update && sudo apt upgrade -y"), ("Restart the media server", "docker restart jellyfin"), ("Room left on the disks", "df -h")):
    tap("Menu")
    tap("New command")
    fill("Name", name)
    fill("Command, script or text", text)
    hide_keyboard()
    tap("Save")
    see("Paste")
types("export PS1='\\[\\e[32m\\]me@attic\\[\\e[0m\\]:\\[\\e[34m\\]~\\[\\e[0m\\]$ '; clear; ls -1 Films")
enter()
hide_keyboard()
time.sleep(1)
tap("Menu")
see("Room left on the disks")
time.sleep(1)
picture("terminal")

adb("shell", "cmd", "uimode", "night", "no")
adb("shell", "locksettings", "clear", "--old", "1234")
revoke()
print("shots: all good")
