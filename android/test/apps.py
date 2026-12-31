"""Applications of the server, each on the whole screen of the phone: seen, typed in, touched, turned, and closed."""
import shutil

from ui import *

DOWNLOADS = Path(os.environ["PORTOLAN_ROOTS"], "Downloads")
WORDS, HANDS = Path("test/out/app-words.txt"), Path("test/out/app-hands.txt")
adb("shell", "pm", "grant", APP, "android.permission.POST_NOTIFICATIONS")
adb("shell", "locksettings", "set-pin", "1234")
adb("shell", "settings", "put", "system", "accelerometer_rotation", "0")
pair()


def pressed(button):
    """Where this button went down last, in the application, or None."""
    found = re.findall(r"ButtonPress event.*?\n.*?\((\d+),(\d+)\).*?\n.*?button (\d)", HANDS.read_text(), re.S)
    places = [(int(x), int(y)) for x, y, b in found if int(b) == button]
    return len(places), places[-1] if places else None


def applications():
    """From another task, the home comes back as it was: Android then never says that it has started."""
    adb("shell", "am", "start", "--activity-reorder-to-front", "-n", f"{APP}/.HomeActivity")
    time.sleep(1.5)
    adb("shell", "input", "swipe", "540", "1700", "540", "400", "300")
    time.sleep(1)
    tap("Applications")


def shown():
    """Whether there is something else than black in the middle of the screen."""
    raw = adb("exec-out", "screencap")
    width, height = struct.unpack("<II", raw[:8])
    middle = raw[16 + width * 4 * (height // 4):16 + width * 4 * (height // 2)]
    return any(any(middle[i:i + 3]) for i in range(0, len(middle), 404))


def hands_open(seconds=30):
    """The application of the fingers is in front, and can be seen."""
    until("not in front", lambda: "RemoteActivity" in focus())
    until("nothing is shown", lambda: find("Menu") and not find("Hands is opening.*"), seconds)


step("the applications of the server, and one of them")
home()
adb("shell", "input", "swipe", "540", "1700", "540", "400", "300")
time.sleep(1)
tap("Applications")
unlock()
see("Words")
see("Hands")
shot("60-apps")
tap("Words")
until("nothing is shown", lambda: find("Words") and not find("Words is opening.*"), 40)
time.sleep(2)
shot("60-words")
assert shown(), "a black screen"

step("words, with letters that no keyboard has")
tap("Keyboard")
time.sleep(1.5)
types("bonjour depuis le telephone")
enter()
until("not written", lambda: "bonjour depuis le telephone\n" in WORDS.read_text())
bar = see("Esc")[1]
adb("shell", "input", "swipe", "1000", bar, "100", bar, "900")
time.sleep(1.5)
tap("[|]")
time.sleep(0.5)
tap("~")
time.sleep(0.5)
enter()
until("the keys of the bar", lambda: "|~\n" in WORDS.read_text())
types("effacex")
adb("shell", "input", "keyevent", "KEYCODE_DEL")
enter()
until("not taken back", lambda: "efface\n" in WORDS.read_text())
shot("61-typed")
hide_keyboard()
bar = see("~")[1]
adb("shell", "input", "swipe", "100", bar, "1000", bar, "900")
time.sleep(1.5)
tap("Ctrl")
time.sleep(0.7)
types("d")  # the end of the text: this program then ends, and its screen closes
until("still open", lambda: "RemoteActivity" not in focus())

step("fingers")
see("Hands")
tap("Hands")
until("nothing is shown", lambda: find("Menu") and not find("Hands is opening.*"), 40)
time.sleep(2)
adb("shell", "input", "tap", "300", "900")
until("no click", lambda: pressed(1)[0] == 1)
_, (x, y) = pressed(1)
top = 900 - y  # what is above the application
assert abs(x - 300) < 6 and 0 <= top < 200, (x, y)
adb("shell", "input", "swipe", "500", "1200", "500", "700", "400")
until("the wheel does not turn", lambda: pressed(5)[0] >= 5)
assert pressed(4)[0] == 0 and abs(pressed(5)[1][1] - (1200 - top)) < 6, pressed(5)
adb("shell", "input", "swipe", "400", "1000", "400", "1000", "900")
until("no other button", lambda: pressed(3)[0] == 1)
adb("shell", "input", "draganddrop", "200", "600", "700", "1100", "1500")
until("nothing is dragged", lambda: pressed(1)[0] == 2)
assert abs(pressed(1)[1][0] - 200) < 6

step("turned, it takes the shape of the screen")
adb("shell", "settings put system user_rotation 1")
until("the application has not turned", lambda: re.search(r"ConfigureNotify event.*?width (\d+), height (\d+)", HANDS.read_text(), re.S)
      and int(re.findall(r"width (\d+), height", HANDS.read_text())[-1]) > 1500, 30)
time.sleep(1)
shot("62-lying")
adb("shell", "settings put system user_rotation 0")
time.sleep(3)

step("left and found again, then closed for good")
applications()
see("Open on the server")
tap("Hands")
until("not found again", lambda: find("Menu") and not find("Hands is opening.*"), 30)
clicks = pressed(1)[0]
adb("shell", "input", "tap", "300", "900")
until("it began again", lambda: pressed(1)[0] == clicks + 1)

step("from an application to the others, and back by the list of those that are open")
switch("Applications")
see("Open on the server")
tap("Go to another part")
see("Open now")
time.sleep(0.5)
shot("65-open-now")
back()
switch("Hands")
hands_open()

step("the way back on the home leaves the app, even when one came there from an application")
switch("Home")
until("not at home", lambda: "HomeActivity" in focus())  # it is as it was left, scrolled down to the applications
time.sleep(1)
back()
until("still in the app", lambda: "launcher" in focus())
applications()
see("Open on the server")
tap("Hands")
hands_open()

step("a terminal goes on when an application is quit")
switch("Terminal")
fill("Username", "me")
fill("Password", "sesame")
hide_keyboard()
tap("Connect")
see(r".*\$")
types("echo premier")
enter()
see(r".*\npremier.*")
hide_keyboard()
switch("Hands")
hands_open()
tap("Menu")
see("Quit the application")
time.sleep(0.7)
shot("63-menu")
tap("Quit the application")
see("Hands closes on the server.*")
time.sleep(0.7)
tap("Quit")
until("still open", lambda: "RemoteActivity" not in focus())
until("the terminal is not below", lambda: "TerminalActivity" in focus())
time.sleep(1)
types("echo deuxieme")
enter()
see(r".*\ndeuxieme.*")
assert notified("me@attic"), "no longer kept"

step("quit from the list of them all, it is no longer among those that are open")
switch("Applications")
tap("Hands")
hands_open(40)
switch("Applications")
see("Open on the server")
dots("Hands")
tap("Quit the application")
see("Hands closes on the server.*")
time.sleep(0.7)
tap("Quit")
until("still open on the server", lambda: find("Hands") and not find("Open on the server"))
tap("Go to another part")
until("a touch there would begin it anew", lambda: find("Terminal") and not find("Open now"))
back()

step("one that the phone adds")
PROGRAM = DOWNLOADS / "Clock/great_clock-2.1-x86_64.AppImage"
PROGRAM.parent.mkdir(exist_ok=True)
PROGRAM.write_text("""#!/bin/sh
[ "$1" = --appimage-extract ] || exit 1
mkdir squashfs-root
printf '#!/bin/sh\\nexec xterm -e cat' >squashfs-root/AppRun
chmod +x squashfs-root/AppRun
""")
PROGRAM.chmod(0o755)
until("not back among them", lambda: find("Add an application"))
tap("Add an application")
see("In your files, touch.*")
time.sleep(0.7)
tap("Open the files")
tap("Downloads")
tap("Clock")
dots(PROGRAM.name)
tap("Add to the applications")
until("not added", lambda: Path("test/out/shelf/program", PROGRAM.name).exists())
applications()
see("Great clock")
shot("64-added")
tap("Great clock")
until("nothing is shown", lambda: find("Menu") and not find("Great clock is opening.*"), 40)
time.sleep(2)
assert shown(), "a black screen"
tap("Menu")
tap("The other applications")
see("Hands")
dots("Great clock")
tap("Take away")
see("Great clock leaves the applications.*")
time.sleep(0.7)
tap("Remove")
until("still there", lambda: not find("Great clock") and not [*Path("test/out/shelf/program").iterdir(), *Path("test/out/shelf/unpacked").iterdir()])
assert PROGRAM.exists()
shutil.rmtree(PROGRAM.parent)

step("a program of Windows: the question names the folder that goes with it, above those that only hold programs")
GAME = DOWNLOADS / "Castle/Binaries/Win64/castle.exe"
GAME.parent.mkdir(parents=True)
GAME.write_bytes(b"MZ")
tap("Add an application")
see("In your files, touch.*")
time.sleep(0.7)
tap("Open the files")

for folder in "Downloads", "Castle", "Binaries", "Win64":  # the first is in the path of the folder seen last
    tap(folder)
dots(GAME.name)
tap("Add to the applications")
see("“Castle”: for a program that needs the files around it")
time.sleep(0.7)
shot("66-whole")
back()
shutil.rmtree(DOWNLOADS / "Castle")

adb("shell", "locksettings", "clear", "--old", "1234")
revoke()
print("apps: all good")
