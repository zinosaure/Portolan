"""A terminal on the machine of the server, from a first password to a key."""
import subprocess

from ui import *

FILMS = ROOTS / "Films"
FILMS.mkdir(exist_ok=True)


def shown():
    """What the terminal shows, as a screen reader is told."""
    tree = screen()
    for node in [] if tree is None else tree.iter("node"):
        if node.get("class") == "android.view.View" and "$" in (node.get("text") or ""):
            return node.get("text")
    return ""


def says(pattern, seconds=30):
    until(f"no « {pattern} » in the terminal", lambda: re.search(pattern, shown(), re.S), seconds)


def picture():
    """The middle of what is drawn: a screen reader is told what the terminal holds, drawn or not."""
    raw = adb("exec-out", "screencap")
    width, height = struct.unpack("<II", raw[:8])
    return raw[16 + width * 4 * (height // 4):16 + width * 4 * (height // 2)]


def tile():
    """The way in, at the bottom of the home, once all that comes above it is there."""
    home()
    see(".*% used")
    see("Add a cloud")
    adb("shell", "input", "swipe", "540", "1700", "540", "500", "300")
    time.sleep(1)
    tap("Terminal")


def press(key):
    """A key of the bar. A tap counts when the finger leaves, and a letter sent at once would come first in the slow emulator."""
    tap(key)
    time.sleep(1)


def cell(row, column):
    """The middle of a letter, counted from the top left."""
    node = next(n for n in screen().iter("node") if n.get("class") == "android.view.View" and "$" in (n.get("text") or ""))
    left, top, right, bottom = map(int, re.findall(r"\d+", node.get("bounds")))
    return left + (right - left) * (column + 0.5) / columns, top + (bottom - top) * (row + 0.5) / rows


def floating(entry):
    """Where an entry of the menu over what is chosen is. It is in a window of its own, without the focus."""
    dump = adb("exec-out", "uiautomator", "dump", "--windows", "/dev/tty").decode(errors="replace")
    found = re.search(rf'text="{entry}"[^>]*?bounds="\[(\d+),(\d+)\]\[(\d+),(\d+)\]"', dump[dump.find("floating_toolbar"):] if "floating_toolbar" in dump else "")
    if found:
        left, top, right, bottom = map(int, found.groups())
        return str((left + right) // 2), str((top + bottom) // 2)


def choose(entry):
    place = until(f"no « {entry} » over what is chosen", lambda: floating(entry))
    adb("shell", "input", "tap", *place)


def drag(*places):
    adb("shell", "input", "draganddrop", *(str(round(n)) for place in places for n in place), "1500")


adb("shell", "pm", "grant", APP, "android.permission.POST_NOTIFICATIONS")
adb("shell", "locksettings", "set-pin", "1234")
pair()

step("a wrong password, then the right one")
tile()
fill("Username", "me")
fill("Password", "wrong")
hide_keyboard()
shot("50-form")
tap("Connect")
see("Refused: check .*")
fill("Password", "sesame")
hide_keyboard()
tap("Connect")
says(r"\$")
types("echo sum-$((40+2))")
enter()
says("sum-42")
time.sleep(1)
shot("50-terminal")
log = Path("test/out/sshd.log").read_text()
assert log.count("Failed password") == 1, "each mistake must only count once: " + log
button, key = (int(see(one)[1]) for one in ("Go to another part", "Esc"))
assert key < 1800, "without the keyboard this proves nothing"
assert key - button > 120, f"the button to the other parts is over the first key: {button}, {key}"

step("its size is that of the screen, even held sideways")
types("stty size")
enter()
says(r"\n(\d+) (\d+)")
upright = re.findall(r"\n(\d+) (\d+)", shown())[-1]
adb("shell", "settings put system accelerometer_rotation 0; settings put system user_rotation 1")
time.sleep(3)
types("clear; stty size")
enter()
until("the size did not change", lambda: (found := re.findall(r"(?:^|\n)(\d+) (\d+)", shown())) and int(found[-1][1]) > int(upright[1]) + 20)
adb("shell", "settings put system user_rotation 0")
time.sleep(3)

step("colours, lines, and a program that takes the whole screen")
types("clear; printf '\\033[1;32mvert\\033[0m \\033[7minverse\\033[0m \\033[38;5;208morange\\033[0m\\n\\u250c\\u2500\\u2500\\u2510\\n\\u2502\\u6f22\\u2502\\n\\u2514\\u2500\\u2500\\u2518\\n'")
enter()
says("┌──┐.*漢")
hide_keyboard()
time.sleep(1)
shot("51-colours")
types("vi /etc/services")
enter()
until("no vi", lambda: "tcpmux" in shown() or "services" in "".join(n.get("text") or "" for n in screen().iter("node")))
time.sleep(1)
shot("51-vi")
press("Esc")
types(":q")
enter()
says(r"\$")

step("the keys a phone lacks")
types("sleep 100")
enter()
time.sleep(1)
press("Ctrl")
types("c")
says(r"\^C")
types("echo premier")
enter()
press("Up")
enter()
until("the history does not come back", lambda: shown().count("\npremier") == 2)

step("commands copied with the finger, pasted together, run one after the other")
hide_keyboard()
types("clear; stty size")
enter()
says(r"(^|\n)\d+ \d+")
rows, columns = map(int, re.search(r"(?:^|\n)(\d+) (\d+)", shown()).groups())
types("clear; echo 'sleep 2; echo un-$((1+1))'; echo 'echo deux-$((2+2))'; echo 'echo trois-$((3+3))'")
enter()
says(r"echo trois-\$")
drag(cell(0, 1), cell(2, columns - 1))
until("no menu", lambda: floating("Copy"))
shot("52-chosen")
choose("Copy")
until("the menu stays", lambda: not floating("Copy"))
tap("Paste")
see("3 lines to paste")
shot("52-lines")
tap("Paste and run")
says(r"un-2\n.*deux-4\n.*trois-6\n")

step("or left on the prompt")
types("clear")
enter()
until("not cleared", lambda: "trois-6" not in shown())
tap("Paste")
tap("Only paste")
says(r"echo trois-\$")
time.sleep(3)
assert "un-2" not in shown(), "run without a word"
shot("52-waiting")
enter()
says(r"un-2\n.*deux-4\n.*trois-6\n")

step("what is chosen is changed by its handles")
types("clear; echo 'echo quatre-$((4+4))'")
enter()
says(r"quatre-\$")
drag(cell(0, 1), cell(0, 2))
until("no menu", lambda: floating("Copy"))
x, y = cell(0, 3.5)
density = int(re.search(rb"\d+", adb("shell", "wm", "density")).group()) / 160
handle = x, cell(1, 0)[1] - (cell(1, 0)[1] - y) / 2 + 9 * density
x, y = cell(0, columns - 2)
adb("shell", "input", "swipe", *(str(round(n)) for n in (*handle, x, handle[1])), "800")
until("no menu", lambda: floating("Copy"))
shot("52-handles")
choose("Copy")
until("the menu stays", lambda: not floating("Copy"))
types("clear")
enter()
until("not cleared", lambda: "quatre" not in shown())
tap("Paste")
says(r"echo quatre-\$")
enter()
says("quatre-8")

step("a command of six thousand letters")
types("clear; echo \"echo $(head -c 6000 /dev/zero | tr '\\0' a) | wc -c\"")
enter()
says(r"wc -c")
drag(cell(3, 1), cell(3, 2))
choose("Select all")
choose("Copy")
until("the menu stays", lambda: not floating("Copy"))
types("clear")
enter()
until("not cleared", lambda: "aaa" not in shown())
tap("Paste")
tap("Paste and run")  # the prompt came with it, on a line of its own
says(r"(^|\n)6001\n")
types("clear")
enter()

step("commands that are kept, and used from the menu")
hide_keyboard()
tap("Menu")
tap("New command")
fill("Name", "count --all")
fill("Command, script or text", "echo garde-$((5+5))")
hide_keyboard()
shot("52-command")
tap("Save")
see("Paste")
tap("Menu")
see("count --all")
see(r"echo garde-\$.*")
time.sleep(0.7)
shot("52-menu")
tap("count --all")
says("garde-10")
tap("Menu")
tap("Clear the screen")
until("not cleared", lambda: "garde-10" not in shown())
tap("Menu")
tap("Change the command")
tap("Only write it")
back()
see("Leave without saving.*")
time.sleep(0.7)
tap("Cancel")
time.sleep(0.7)
tap("Save")
see("Paste")
tap("Menu")
tap("count --all")
says(r"echo garde-\$")
time.sleep(1)
assert "garde-10" not in shown(), "run without a word"
enter()
says("garde-10")
hide_keyboard()
drag(cell(1, 1), cell(1, 12))
choose("Keep")
see("New command")
see("garde-10")
back()
see("Paste")
tap("Menu")
tap("Change the command")
tap("Delete")
see("Paste")
tap("Menu")
see("New command")
assert not find("count --all")
back()
types("clear")
enter()

step("it stays open behind, and asks for nothing just after")
types("echo premier")
enter()
says("\npremier")
home()
until("no notification", lambda: notified("me@attic"))
tile()
says("premier")

step("two screens on one session: the one below goes on when the other closes")
second = f"su 0 am start -n {APP}/.TerminalActivity"  # as a touch on the notification does
adb("shell", second)
time.sleep(2)
back()
types("sleep 3; seq 100")
enter()
time.sleep(1)
before = picture()
says(r"\n100\n")
until("what comes is not drawn", lambda: picture() != before)
adb("shell", second)
time.sleep(2)
types("exit")
enter()
see("New session")
back()
see("New session")  # though it was not there to see it end

step("a new session opens with the lock of the phone, without the password")
tap("New session")
unlock()
says(r"\$")
assert not find("Password")
types("exit")
enter()
see("New session")

step("several tabs for one account")
tap("New session")
unlock()
says(r"\$")
types("echo premier")
enter()
says("premier")
assert not find("Terminal 1"), "a tab alone needs no name"
tap("New tab")
unlock()
see("Terminal 2")
says(r"\$")
assert "premier" not in shown(), "the same session twice"
types("echo deuxieme")
enter()
says("deuxieme")
types("printf '\\033]0;me@attic: ~/Films\\007'")
enter()
see("2 · ~/Films")
hide_keyboard()
shot("52-tabs")
until("the notification does not count them", lambda: notified("me@attic (2)"))
tap("Terminal 1")
says("premier")
assert "deuxieme" not in shown()
tap("2 · ~/Films")
says("deuxieme")
tap("Menu")
tap("Close the session")
says("premier")
until("the other tab stays", lambda: not find("2 · ~/Films"))
types("exit")
enter()
see("New session")

step("straight to a folder")
home()
tap("Files")
unlock()
tap("Films")
tap("Folder options")
adb("shell", "input", "swipe", "540", "1900", "540", "900", "200")
tap("Open in the terminal")
unlock()
says(r"\$")
types("pwd")
enter()
says("/home/me/Films")

step("a key of the phone, put there with the password")
tap("Menu")
tap("Another account")
see("The password and the key .*")
time.sleep(0.7)
tap("Forget")
see("Username")
tap("Use a key instead")
fill("Username", "me")
fill("Password, this time only", "sesame")
hide_keyboard()
shot("52-key")
tap("Install the key")
unlock()
says(r"\$")
assert "Accepted publickey for me" in Path("test/out/sshd.log").read_text()

step("another machine in its place")
types("exit")
enter()
see("New session")
# The server still sees the right one, and the phone, which comes in by 127.0.0.1, reaches this one.
subprocess.run("mkdir -p /tmp/other && ssh-keygen -q -t ecdsa -N '' -f /tmp/other/key && /usr/sbin/sshd -p 2222 -h /tmp/other/key -E $PWD/test/out/sshd2.log", shell=True, check=True)
between = "-d 127.0.0.1 -p tcp --dport 22 -j REDIRECT --to-ports 2222"
subprocess.run(f"iptables -t nat -A OUTPUT {between}", shell=True, check=True)
try:
    tap("New session")
    unlock()
    see("This is not the machine your server knows.*")
    shot("53-other")
finally:
    subprocess.run(f"iptables -t nat -D OUTPUT {between}", shell=True, check=True)
assert "Accepted" not in Path("test/out/sshd2.log").read_text()

adb("shell", "locksettings", "clear", "--old", "1234")
revoke()
print("terminal: all good")
