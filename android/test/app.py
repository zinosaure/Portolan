"""The browser and its downloads."""
import os
import re
import sqlite3
import subprocess
import time
from pathlib import Path

from ui import *


def download(link):
    log = Path("test/out/site.log")
    before = log.read_text().count("GET /page")
    view(f"{SITE}/login?to={link}")
    until("page not loaded", lambda: log.read_text().count("GET /page") > before, 60)
    time.sleep(3)
    adb("shell", "input", "tap", "540", "1300")
    see("Download")


def received(path, content=CONTENT, seconds=40):
    file = ROOTS / path
    until(f"{path} not received", lambda: file.exists(), seconds)
    assert file.read_bytes() == content, f"{path}: wrong content"


def tabs():
    found = re.search(r'content-desc="Tabs".*?text="(\d+)"', adb("exec-out", "uiautomator", "dump", "/dev/tty").decode(errors="replace"), re.S)
    return int(found[1]) if found else None


adb("shell", "pm", "grant", APP, "android.permission.POST_NOTIFICATIONS")

step("the favourites of a version that had no folders for them")
table = "(url TEXT PRIMARY KEY, title TEXT NOT NULL DEFAULT '', at INTEGER NOT NULL, visits INTEGER NOT NULL DEFAULT 1)"
Path("/tmp/library.db").unlink(missing_ok=True)
with sqlite3.connect("/tmp/library.db") as old:
    old.executescript(f"CREATE TABLE history {table}; CREATE TABLE bookmarks {table}; PRAGMA user_version = 1;"
                      f"INSERT INTO bookmarks (url, title, at) VALUES ('{SITE}/old', 'From before', 1);")
old.close()
adb("push", "/tmp/library.db", "/data/local/tmp/library.db")
adb("shell", f"chmod 644 /data/local/tmp/library.db && run-as {APP} sh -c 'mkdir -p databases && cp /data/local/tmp/library.db databases/library.db'")
home()
tap("Menu of this favourite")
see("From before")
tap("Remove from favourites")
until("it stays", lambda: not find("From before"))

step("not paired: only the phone is offered")
download("/file.zip")
assert not find("Download on the server")
tap("Save on this phone")
until("not on the phone", lambda: b"film.zip" in adb("shell", "ls /sdcard/Download"))
assert adb("exec-out", "cat", "/sdcard/Download/film.zip") == CONTENT

step("pairing, once")
link = pair()
assert len(server("list").splitlines()) == 1
view(link)
tap("Pair")
see("This server is not in pairing mode.*")
back()

step("the default folder")
download("/file.zip")
shot("2-sheet")
tap("Download on the server")
received("Downloads/film.zip")

step("another folder, created on the way, after a redirect")
download("/redirect")
tap("Last folder used.*")
see("Downloads")
shot("3-roots")
tap("Films")
tap("New folder")
see("Create")
time.sleep(1)
adb("shell", "input", "text", "serie")
tap("Create")
until("the panel for the name stays", lambda: not find("Create"))
see("serie")
tap("Choose")
see("Films / serie")
tap("Download on the server")
received("Films/serie/film.zip")

step("a download attribute")
download("/plain.txt")
tap("Download on the server")
received("Films/serie/plain.txt")  # where the last one went

step("several files of a page, into one folder")
view(f"{SITE}/login?to=/x")
time.sleep(3)
view(f"{SITE}/list/")
time.sleep(4)
tap("Menu")
see("Links to download")
see("6 items")
tap("Links to download")
see("part 1.bin")
see("2026-12-01 10:00 98K")
see("Download 4 files")  # all that is not made of words
shot("15-page-files")
tap("Search")
time.sleep(1)
adb("shell", "input", "text", "part%s1")
enter()
see("Download 1 file")  # what is searched, not all that was ticked before
back()  # ends the search
see("6 items .*")
back()
tap("Menu")
see("Links to download")
time.sleep(0.7)
tap("Links to download")
see("Download 4 files")
tap(".txt")
see("Download 5 files")
tap(".txt")
see("Download 4 files")
tap("Download 4 files")
time.sleep(0.7)
tap("Films")
time.sleep(0.7)
tap("serie")  # the folder of the steps around: the last one used is offered first
time.sleep(0.7)
tap("Choose")
for i in range(1, 5):
    received(f"Films/serie/part {i}.bin", CONTENT + f"/list/part%20{i}.bin".encode())
until("not told once for all", lambda: notified("4 items"), 40)
browser()
menu("Links to download")
tap(".bin")
see("Tick the files to download")
tap("sub")
see("Download what is ticked")
shot("15-page-folders")
tap("Download what is ticked")
see("2 items found, not all of them")  # one of its folders answers nothing
time.sleep(0.7)
tap("Go on with these")
time.sleep(0.7)
tap("Films")
time.sleep(0.7)
tap("serie")
time.sleep(0.7)
tap("Choose")
received("Films/serie/sub/inner.bin", CONTENT + b"/list/sub/inner.bin")
received("Films/serie/sub/deep/last one.bin", CONTENT + b"/list/sub/deep/last%20one.bin")
browser()
for _ in range(2):  # the list of tabs is looked at further on, and only shows eight
    menu("Close the tab")
    time.sleep(1)

step("links that do not say what they are, and a sound")
view(f"{SITE}/links")
time.sleep(4)
tap("Menu")
see("None at first sight")
tap("Links to download")
tap("Ask about the other links")
see("seven.zip")
see("Listen.mp3")
see(".zip")
see(".mp3")
see("Download 2 files")
shot("15-asked")
assert "/logout" not in Path("test/out/site.log").read_text(), "the visitor was nearly logged out"
back()
view(f"{SITE}/music")
time.sleep(3)
adb("shell", "input", "tap", "540", "900")
time.sleep(3)
menu("Sounds found")
see("Download the sound")
tap("Download on the server")
until("the song was not received", lambda: (ROOTS / "Films/serie/A song.mp3").stat().st_size > 600_000 if (ROOTS / "Films/serie/A song.mp3").exists() else False)
for _ in range(2):
    menu("Close the tab")
    time.sleep(1)

step("from any part to another")
SWITCH = "Go to another part"
assert int(see(SWITCH)[0]) < 150, "not on its edge"
tap(SWITCH)
see("Terminal")
time.sleep(0.5)
shot("16-switcher")
back()
until("the list stays", lambda: not find("Terminal"))


def move(height):
    """Along the other edge, as high as this."""
    adb("shell", "input", "swipe", *see(SWITCH), "850", str(height), "600")
    time.sleep(1)
    x, y = map(int, see(SWITCH))
    assert x > 900 and abs(y - height) < 100, (x, y)
    return x, y


place = move(1100)
switch("Transfers")
see("Done.*")
assert tuple(map(int, see(SWITCH))) == place, "it has moved"
time.sleep(3.5)
shot("16-faint")
place = move(700)  # out of the way of what comes next
switch("Internet")
see("Tabs")
assert tuple(map(int, see(SWITCH))) == place, "a screen that was open already keeps it at its old place"

assert not notified("part 2.bin"), "told one by one"
assert not (ROOTS / "Films/serie/note.txt").exists()

step("pause and resume")
download("/slow.bin")
tap("Download on the server")
told = until("no progress among the notifications", lambda: notified("slow.bin"), 15)
assert re.search(r"android.progressMax=Integer \(1000\)", told) and "importance=3" in told, told[:1500]
menu("Transfers")
see(".* of .*/s.*")
shot("4-progress")
tap("slow.bin")
time.sleep(1)
shot("4-job")
tap("Pause")
see("Paused.*")
tap("slow.bin")
tap("Resume")
see(".* of .*/s.*")

step("a link downloaded without opening it")
view(f"{SITE}/login?to=/file.zip")
time.sleep(4)
adb("shell", "input", "swipe", "540", "1300", "540", "1300", "1200")
see("Download the link")
time.sleep(1)
shot("3-link")
tap("Download the link")
see("Name given by the site")
tap("Download on the server")
received("Films/serie/film (2).zip")
menu("Transfers")

step("the app killed halfway")
adb("shell", "am", "force-stop", APP)
assert not (ROOTS / "Films/serie/slow.bin").exists(), "too late to prove anything"
received("Films/serie/slow.bin", CONTENT * 10, 120)

step("told once back that it is finished")
browser()
until("no notification", lambda: b"slow.bin" in adb("shell", "dumpsys notification --noredact | grep android.text"))

step("a link opening a tab, and back to the first")
before = until("no tab count", tabs)
view(f"{SITE}/new-tab")
time.sleep(4)
adb("shell", "input", "tap", "540", "1300")
until("no new tab", lambda: tabs() == before + 2)
see(".*/whoami")
back()
see(".*/new-tab")
assert tabs() == before + 1

step("a drop-down list")
view(f"{SITE}/form")
time.sleep(4)
adb("shell", "input", "tap", "540", "1000")
tap("banana")
tap("Tabs")
see(".*chose banana")
back()

step("bookmark")
view(f"{SITE}/login?to=/x")  # the cookie went with the killed app
time.sleep(3)
view(f"{SITE}/whoami")
time.sleep(3)
menu("Add to favourites")
menu("Favourites")
see("member")
see(".*/whoami")
tap("Menu of this favourite")
tap("Rename")
time.sleep(1)
adb("shell", "input", "text", "Myself")
enter()
see("Myself")
tap("Menu of this favourite")
tap("Put in a folder")
time.sleep(1)
adb("shell", "input", "text", "People")
tap("Create")
see("People")
shot("5-bookmarks")
back()

step("a private tab: another visitor, and no trace")
menu("New private tab")
time.sleep(3)
bar("10.0.2.2:8000/whoami?secret")
time.sleep(4)
shot("6-private")
assert Path("test/out/6-private.png").stat().st_size > 20_000, "Android makes a black picture of what may not be photographed"
tap("Tabs")
see("stranger")
assert not find("member"), "the usual tabs among the private ones"
tap("Tabs")
see("opener")
assert not find("stranger"), "a private tab among the usual ones"
shot("6-tabs-usual")
back()
menu("History")
see(".*/form")
assert not find(".*secret.*"), "private page in the history"
back()

step("tabs after a restart, without the private one")
adb("shell", "input", "keyevent", "KEYCODE_HOME")
time.sleep(2)
adb("shell", "am", "force-stop", APP)
browser()
tap("Tabs")
see(".*chose banana|form")
shot("6-tabs")
tap("Private tabs")
see("Nothing here.*")
tap("Tabs")
tap("Search")
time.sleep(1)
adb("shell", "input", "text", "banana")
time.sleep(1)
see(".*chose banana")
assert not find("opener"), "the search leaves the others"
back()
back()

step("find in the page")
view(f"{SITE}/fruits")
time.sleep(3)
menu("Find in page")
time.sleep(1)
adb("shell", "input", "text", "apple")
adb("shell", "input", "keyevent", "KEYCODE_ENTER")
see("1 of 2")
tap("Next")
see("2 of 2")
tap("Close")

step("full screen")
view(f"{SITE}/full")
time.sleep(4)
adb("shell", "input", "tap", "540", "1300")
until("the bar stays", lambda: not find("Menu"))
back()
see("Menu")

step("sending a file")
view(f"{SITE}/upload")
time.sleep(4)
adb("shell", "input", "tap", "540", "1000")
tap("film.zip")
time.sleep(3)
tap("Tabs")
see("film.zip 100000")
back()

step("suggestions")
tap(ADDRESS)
time.sleep(1)
adb("shell", "input", "text", "whoa")
time.sleep(2)
shot("12-suggestions")
adb("shell", "input", "keyevent", "KEYCODE_DPAD_DOWN")  # uiautomator does not see this list
enter()
see("http://10.0.2.2:8000/whoami")

step("a tap on the address selects it all")
bar("10.0.2.2:8000/fruits")
time.sleep(3)
see("http://10.0.2.2:8000/fruits")

step("sliding the address changes tab")
def slide(way):
    """A short way: the whole bar can be slid."""
    x, y = map(int, see(ADDRESS))
    x -= 100 * way
    adb("shell", "input", "swipe", str(x), str(y), str(x + 105 * way), str(y), "150")
    time.sleep(1.5)
menu("New tab")
bar("10.0.2.2:8000/whoami?slide")
see(".*whoami.slide")
slide(-1)
see(".*/fruits")
slide(1)
see(".*whoami.slide")
menu("Close the tab")
see(".*/fruits")

step("the size of the text")
menu("Text size")
see("100%")
tap("Larger")
see("110%")
tap("Normal size")
see("100%")
tap("OK")

step("a video watched in pieces, kept for later")
view(f"{SITE}/login?to=/x")
time.sleep(3)
view(f"{SITE}/watch")
time.sleep(3)
assert not find("Download the video"), "nothing is playing yet"
adb("shell", "input", "tap", "540", "900")
see("Download the video")
shot("13-buttons")
tap("Download the video")
see("The best .360p.")
time.sleep(1)
shot("13-video")
tap("Download on the server")
video = ROOTS / "Films/serie/Le grand film.mp4"
until("no video", video.exists, 60)


def about(file):
    return subprocess.run(["ffprobe", "-v", "error", "-show_entries", "stream=codec_type,height:format=duration", "-of", "csv=p=0", str(file)],
                          capture_output=True, text=True).stdout.split()


assert about(video)[:2] == ["video,360", "audio"] and float(about(video)[2]) > 59, about(video)

step("only its sound")
tap("Download the sound")
see("Sound only.*")
time.sleep(0.7)
tap("Download on the server")
sound = ROOTS / "Films/serie/Le grand film.m4a"
until("no sound", sound.exists, 60)
assert about(sound)[0] == "audio" and float(about(sound)[1]) > 59, about(sound)

step("full screen, and the small window")
tap("Full screen")
until("the bar stays", lambda: not find("Menu"))
shot("13-full")
back()
see("Menu")
tap("Small window")
until("no small window", pinned)
time.sleep(1)
shot("13-small")
adb("shell", "am", "start", "-n", f"{APP}/.MainActivity")
until("still small", lambda: not pinned())
see("Menu")
tap("Hide these buttons")
until("the buttons stay", lambda: not find("Download the video"))
tap("Menu")
see("Videos found")
see("1 item")
time.sleep(1)
shot("8-menu-page")
back()
adb("shell", "locksettings", "set-pin", "1234")
menu("Media")
unlock()
see("To watch")
see("Le grand film.mp4")
shot("14-media")
back()
adb("shell", "locksettings", "clear", "--old", "1234")

step("back to the home of the app, from the browser and from its tabs")
menu("Home")
see(".*Server online.*")
browser()
tap("Tabs")
tap("Menu")
tap("Portolan home")
see(".*Server online.*")
browser()

step("an address that does not exist")
view("http://nothing.invalid/")
time.sleep(5)
shot("7-error")

step("ads")
until("the blocker is not installed", lambda: b"ready, version" in adb("logcat", "-d", "-s", "PortolanAdBlocker"), 90)
time.sleep(10)  # its filters load
view(f"{SITE}/ads")
time.sleep(6)
tap("Menu")
see("Go to")
shot("8-menu")
adb("shell", "input", "swipe", "540", "1500", "540", "500", "300")
time.sleep(0.7)
see(r"Ad blocker \([1-9]\d*\)")
tap(r"Ad blocker \(.*")
time.sleep(5)
shot("9-blocker")
back()

offer = Path(os.environ["PORTOLAN_APP"], "update.json")
offer.write_text(offer.read_text().replace("{", '{"dev":true,', 1))  # the browser learns of it when it opens, as long as it is paired
home()
browser()
time.sleep(3)

step("revoked")
menu("Transfers")
see("Done.*")
shot("5-done")
revoke()
see("The server does not know this phone.*")

assert adb("shell", "ls /sdcard/Download").split() == [b"film.zip"], "the phone kept more than it should"

step("an update")
adb("shell", "appops", "set", APP, "REQUEST_INSTALL_PACKAGES", "allow")
back()
before = installed()
menu("Install version 9.9")
tap("Update")
until("not updated", lambda: installed() != before, 90)

print("app: all good")
