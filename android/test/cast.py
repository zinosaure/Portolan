"""A film sent to a television, from the player."""
from ui import *

FILMS = ROOTS / "Films"
FILMS.mkdir(exist_ok=True)
LOG = Path("test/out/television.log")


def ffmpeg(*arguments):
    subprocess.run(["ffmpeg", "-loglevel", "error", "-y", *arguments], check=True)


def told(text):
    return any(re.search(text, line) for line in LOG.read_text().splitlines())


def touch(x, y):
    adb("shell", "input", "tap", str(x), str(y))


def cast_from_player():
    """Its buttons are only there for a few seconds, and uiautomator waits for a still screen: by position."""
    time.sleep(8)
    touch(540, 480)
    time.sleep(0.6)
    touch(780, 170)
    see("Cast to a TV")


picture = ["-f", "lavfi", "-i", "testsrc2=s=640x360:r=10:d=700", "-f", "lavfi", "-i", "sine=440:d=700"]
ffmpeg(*picture, "-c:v", "libx264", "-preset", "ultrafast", "-pix_fmt", "yuv420p", "-c:a", "aac", str(FILMS / "Le soir.mp4"))
ffmpeg(*picture, "-c:v", "mpeg4", "-c:a", "ac3", str(FILMS / "Ancien.mkv"))
(FILMS / "Le soir.fr.srt").write_text("1\n00:00:01,000 --> 00:06:00,000\nBonsoir\n")
adb("shell", "pm", "grant", APP, "android.permission.POST_NOTIFICATIONS")
adb("shell", "locksettings", "set-pin", "1234")
pair()
home()
tap("Files")
unlock()
tap("Films")

step("a television that is not found by itself")
tap("Le soir.mp4")
cast_from_player()
shot("42-search")
see("No TV found", seconds=30)
tap("Type an address")
time.sleep(1)
adb("shell", "input", "text", "10.0.2.2:8009")
tap("OK")
until("it does not play", lambda: told(r"fetched 206 100 video/mp4"), 40)
until("no subtitles", lambda: told("WEBVTT.*01.000"), 10)
time.sleep(1)
shot("42-remote")

step("the remote control")
adb("shell", "input", "tap", "540", "1420")  # a time that runs is a screen that moves
until("not paused", lambda: told("web-1 PAUSE"))
see("On 10.0.2.2")
see("Resume")
tap(r"Forward 30 seconds")
until("no jump", lambda: told(r"web-1 SEEK \d\d"))
tap("Resume")
until("not playing again", lambda: told("web-1 PLAY "))
until("no notification", lambda: notified("On 10.0.2.2"))

step("from the lock screen, or a headset")
adb("shell", "input", "keyevent", "KEYCODE_HOME")
adb("shell", "input", "keyevent", "KEYCODE_VOLUME_DOWN")
until("not lower", lambda: told(r"receiver-0 SET_VOLUME  0\.4"))
adb("shell", "cmd media_session dispatch pause")
until("not paused", lambda: LOG.read_text().count("web-1 PAUSE") == 2)

step("stopped, and remembered")
adb("shell", "am", "start", "-W", "-n", f"{APP}/.HomeActivity")
adb("shell", "cmd statusbar expand-notifications")
time.sleep(2)
shot("42-notification")
adb("shell", "cmd statusbar collapse")
adb("shell", "cmd media_session dispatch stop")
until("still casting", lambda: told("receiver-0 STOP"))
until("the notification stays", lambda: not notified("On 10.0.2.2"))
tap("Files")
tap("Le soir.mp4")
until("it starts over on the phone", lambda: re.search(r"state=PlaybackState \{state=\w*\(?3\)?, position=(\d{5,})", adb("shell", "dumpsys media_session").decode(errors="replace")))
back()

step("one that it cannot read: converted by the server")
tap("Ancien.mkv")
cast_from_player()
tap("Type an address")
time.sleep(1)
tap("OK")
until("not converted", lambda: told("fetched 200 .* application/x-mpegURL") and told("piece True"), 60)
adb("shell", "cmd media_session dispatch pause")
see("On 10.0.2.2")
tap("Stop casting")
see("Ancien.mkv")

adb("shell", "locksettings", "clear", "--old", "1234")
for name in ("Le soir.mp4", "Le soir.fr.srt", "Ancien.mkv"):
    (FILMS / name).unlink()
revoke()
print("cast: all good")
