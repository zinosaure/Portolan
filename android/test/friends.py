"""Two servers that show each other folders: the attic and the cellar, with one phone to speak for both owners."""
import subprocess

from ui import *

WINE, FILMS = Path("/tmp/cellar/roots/Wine"), ROOTS / "Films"
(WINE / "Reds").mkdir(exist_ok=True)
(WINE / "Reds" / "bottles.txt").write_text("ninety-eight left")
(WINE / "note.txt").write_text("not to be shared")
(FILMS / "poster.txt").write_text("from the attic")
picture = ("-f", "lavfi", "-i", "testsrc2=s=640x360:r=25:d=40", "-f", "lavfi", "-i", "sine=440:d=40", "-c:v", "libx264", "-preset", "ultrafast", "-pix_fmt", "yuv420p")
subprocess.run(["ffmpeg", "-loglevel", "error", "-y", *picture, "-c:a", "aac", str(WINE / "Reds" / "harvest.mp4")], check=True)
subprocess.run(["ffmpeg", "-loglevel", "error", "-y", *picture, "-c:a", "ac3", str(WINE / "Reds" / "old.mkv")], check=True)
adb("shell", "pm", "grant", APP, "android.permission.POST_NOTIFICATIONS")
adb("shell", "locksettings", "set-pin", "1234")


def switch(name):
    home()
    tap("My servers, .*")
    see("Pair another server")
    time.sleep(0.7)
    tap(name)
    see(f"My servers, {name}, Server online.*")


def friends():
    home()
    tap("Settings")
    see("My servers")
    adb("shell", "input", "swipe", "540", "1700", "540", "700", "300")
    time.sleep(1)
    tap("Share folders with another Portolan")
    see("Invite a friend")


def share(folder, *below, right="Read only"):
    tap("Add a folder")
    time.sleep(1)
    for name in (folder, *below):
        tap(name)
        time.sleep(1)
    tap("Choose")
    see("What may your friend do in it.*")
    time.sleep(0.7)
    tap(right)
    time.sleep(0.7)


pair()
pair(**CELLAR)

step("the cellar invites, and says what it gives")
friends()
see("No friend yet.*")
tap("Invite a friend")
share("Wine", "Reds")
see("Wine / Reds")
shot("30-invite")
tap("Make the invitation")
see("Your invitation")
shot("31-invitation")
code = until("no code", lambda: next((node.get("text") for node in screen().iter("node") if re.fullmatch(r"\d{3} \d{3}", node.get("text") or "")), None))

step("the attic joins with the link of the friend, and gives something back")
switch("attic")
adb("shell", f"am start -W -a android.intent.action.VIEW -d 'portolan://friend?address=http%3A%2F%2F10.0.2.2%3A8098&code={code.replace(' ', '')}' {APP}")
see("I was invited")
see("http://10.0.2.2:8098")
share("Films", right="Add files")
shot("32-join")
tap("Join")
see("cellar")
see("Online")
shot("33-friends")

step("its folder is among mine, and nothing else of it")
home()
tap("Files")
unlock()
see("cellar · Read only")
shot("34-places")
tap("Reds")
see("bottles.txt")
assert not find("note.txt")
dots("bottles.txt")
see("Properties")
shot("35-menu")
assert not find("Delete") and not find("Rename") and not find("Cut"), "more than reading is offered"
tap("Copy")
back()
tap("Downloads")
tap("Paste here")
until("not copied", lambda: (ROOTS / "Downloads" / "bottles.txt").exists(), 40)
assert (ROOTS / "Downloads" / "bottles.txt").read_text() == "ninety-eight left"
back()
tap("Reds")
tap("bottles.txt")
see("ninety-eight left")
back()

step("its films play from there, converted by the friend if need be")


def plays(name):
    adb("logcat", "-c")
    tap(name)
    until(f"{name} does not play", lambda: b"state=PLAYING" in adb("shell", "dumpsys media_session") or b"state=3" in adb("shell", "dumpsys media_session"), 60)
    time.sleep(3)
    shot("36-" + name)


plays("harvest.mp4")
back()
time.sleep(1)
plays("old.mkv")
until("not converted", lambda: b"converting" in adb("logcat", "-d", "-s", "PortolanPlayer"))
back()

step("and the other way, where files may be added")
switch("cellar")
friends()
see("the server of this friend does not answer", seconds=60)  # what the attic calls its public address is another site here
tap("attic")
tap("What I share")
fill("Address of the friend", "http://10.0.2.2:8096")
hide_keyboard()
tap("OK")
see("Online")
tap("attic")
time.sleep(0.7)
tap("Films")
see("poster.txt")
tap("Folder options")
see("New folder")
time.sleep(0.7)
tap("New folder")
see("Create")
time.sleep(1)
adb("shell", "input", "text", "gifts")
tap("Create")
until("no new folder", lambda: (FILMS / "gifts").is_dir())

step("less than before, then no friend at all")
switch("attic")
friends()
tap("cellar")
tap("What I share")
tap("Films")
see("What may your friend do in it.*")
time.sleep(0.7)
tap("Do not share it any more")
see("Nothing for now.*")
tap("OK")
see("Online")
tap("cellar")
tap("Remove this friend")
see("cellar will not see.*")
time.sleep(0.7)
tap("Remove")
see("No friend yet.*")
switch("cellar")
friends()
see("No friend yet.*")

for made in (FILMS / "poster.txt", ROOTS / "Downloads" / "bottles.txt"):
    made.unlink()
(FILMS / "gifts").rmdir()
subprocess.run(["rm", "-r", str(WINE / "Reds"), str(WINE / "note.txt")], check=True)
revoke()
revoke(**CELLAR)
adb("shell", "locksettings", "clear", "--old", "1234")
print("friends: all good")
