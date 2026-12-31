"""Without any server: files, videos and sounds come to this phone."""
import subprocess
import time

from ui import *

adb("shell", "pm", "grant", APP, "android.permission.POST_NOTIFICATIONS")
adb("shell", "rm -f /sdcard/Download/*")


def pull(name, content=None, seconds=90):
    """The file, once whole: Android hides it under another name until then."""
    until(f"no {name} on the phone", lambda: name in adb("shell", "ls /sdcard/Download").decode().splitlines(), seconds)
    data = adb("exec-out", f"cat '/sdcard/Download/{name}'")
    assert content is None or data == content, f"{name}: wrong content, {len(data)} bytes"
    return data


def link(path):
    """The menu of a link, without opening it: nothing is being received by the browser."""
    view(f"{SITE}/login?to={path}")
    time.sleep(5)
    adb("shell", "input", "swipe", "540", "1300", "540", "1300", "1200")
    tap("Download the link")
    see("Name given by the site")
    time.sleep(0.7)


def about(data):
    Path("/tmp/made").write_bytes(data)
    return subprocess.run(["ffprobe", "-v", "error", "-show_entries", "stream=codec_name,height:format=duration", "-of", "csv=p=0", "/tmp/made"],
                          capture_output=True, text=True).stdout.split()


step("a link, with the session of the browser")
link("/redirect")
assert not find("Download on the server") and not find("This phone is not paired.*")
shot("04-sheet")
tap("Save on this phone")
pull("film.zip", CONTENT)

step("a cut in the middle")
link("/cut.bin")
tap("Save on this phone")
pull("cut.bin", CONTENT)

step("cancelled, nothing is left")
link("/slow.bin")
tap("Save on this phone")
until("no progress", lambda: notified("slow.bin"), 20)
home()
tap("Transfers")
see("To this phone: Downloads.*")
see("slow.bin")
shot("04-list")
x, y = see("slow.bin")
adb("shell", "input", "tap", "985", str(int(y) + 20))
time.sleep(0.7)
tap("Cancel the download")
until("still under way", lambda: not find("slow.bin"), 20)
assert b"slow" not in adb("shell", "ls -a /sdcard/Download"), "a piece stays"

step("a video sent in pieces")
view(f"{SITE}/login?to=/x")
time.sleep(3)
view(f"{SITE}/watch")
time.sleep(3)
adb("shell", "input", "tap", "540", "900")
tap("Download the video")
see("The best .360p.")
tap("Quality")
time.sleep(0.7)
tap("180p")
see("180p")
time.sleep(0.7)
shot("04-video")
tap("Save on this phone")
made = about(pull("Le grand film.mp4"))
assert made[:2] in (["h264,180", "aac"], ["aac", "h264,180"]) and float(made[2]) > 59, made

step("an advert first, then the film in the same player")
view(f"{SITE}/two-parts")
time.sleep(3)
adb("shell", "input", "tap", "540", "900")
tap("Download the video")
see(".*mp4")
see("Save on this phone")
assert not find("Quality"), "the advert is a plain file"
back()
time.sleep(14)
tap("Download the video")
see("The best .360p.")
shot("04-after-advert")
back()
tap("Menu")
see("2 items")
tap("Videos found")
see("0?0:14 · Video file.*")
see("0?1:00 · Streamed video")
shot("04-both")
back()

step("the best of it, then only its sound")
view(f"{SITE}/watch")
time.sleep(3)
adb("shell", "input", "tap", "540", "900")
tap("Download the video")
see("The best .360p.")
tap("Save on this phone")
made = about(pull("Le grand film (1).mp4"))
assert "h264,360" in made and float(made[2]) > 59, made
tap("Download the sound")
see("Sound only.*")
tap("Save on this phone")
made = about(pull("Le grand film.m4a"))
assert made[0] == "aac" and len(made) == 2 and float(made[1]) > 59, made

step("what only a server can do")
view("https://www.youtube.com/watch?v=aqz-KE-bpKQ")
time.sleep(12)
tap("Menu")
tap("Videos found")
see("The videos of this site need a server.*")
assert not find("Save on this phone")
back()

step("the list opens and deletes")
home()
tap("Transfers")
see("Le grand film.m4a")
tap("cut.bin")
see("Share")
time.sleep(0.7)
tap("Delete")
see("Delete for good.")
time.sleep(0.7)
tap("Delete")
until("still there", lambda: b"cut.bin" not in adb("shell", "ls /sdcard/Download"))

adb("shell", "rm -f /sdcard/Download/*")
print("alone: all good")
