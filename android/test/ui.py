"""What the tests need to use the app the way a person does: find texts on the screen and tap them."""
import base64
import hmac
import os
import re
import struct
import subprocess
import time
import xml.etree.ElementTree as ET
from pathlib import Path
from urllib.parse import parse_qs, urlparse

SITE = "http://10.0.2.2:8000"
APP = "io.github.zinosaure.portolan"
ROOTS = Path(os.environ["PORTOLAN_ROOTS"])
ADDRESS = r"https?://.*|Search or address"  # in the bar of the browser
CONTENT = b"reserved to members\n" * 5000


def adb(*command):
    return subprocess.run(["adb", *command], capture_output=True, check=True).stdout


CELLAR = {"PORTOLAN_STATE": "/tmp/cellar/state", "PORTOLAN_NAME": "cellar", "PORTOLAN_LOCAL": "http://10.0.2.2:8098", "PORTOLAN_PUBLIC": ""}
# With all the ways out that the browser can take, see exits.py.
HARBOUR = {"PORTOLAN_STATE": "/tmp/harbour/state", "PORTOLAN_NAME": "harbour", "PORTOLAN_LOCAL": "http://10.0.2.2:8094", "PORTOLAN_PUBLIC": ""}


def server(*command, **other):
    """The first server, or CELLAR with **CELLAR."""
    return subprocess.run(["test/out/portolan", *command], capture_output=True, text=True, check=True, env={**os.environ, **other}).stdout


def until(what, ready, seconds=30):
    deadline = time.time() + seconds
    while time.time() < deadline:
        if result := ready():
            return result
        time.sleep(0.3)
    shot("failure")
    print(adb("shell", "dumpsys window | grep mCurrentFocus").decode().strip())
    raise SystemExit(f"FAILED: {what}")


def shot(name):
    Path(f"test/out/{name}.png").write_bytes(adb("exec-out", "screencap", "-p"))


def screen():
    """All that is shown, or None while it moves."""
    xml = adb("exec-out", "uiautomator", "dump", "/dev/tty").decode(errors="replace")
    if "<hierarchy" not in xml:
        return None
    return ET.fromstring(xml[xml.index("<?xml"):xml.rindex(">", 0, xml.rindex("</hierarchy>") + 12) + 1])


def installed():
    return re.search(rb"lastUpdateTime=(.*)", adb("shell", "dumpsys", "package", APP)).group(1)


def find(pattern):
    """The centre of the element whose text or description matches, or None."""
    shown = screen()
    for node in [] if shown is None else shown.iter("node"):
        if any(re.fullmatch(pattern, node.get(a) or "", re.S | re.I) for a in ("text", "content-desc")):
            left, top, right, bottom = map(int, re.findall(r"\d+", node.get("bounds")))
            return str((left + right) // 2), str((top + bottom) // 2)


def see(pattern, **k):
    return until(f"no « {pattern} » on screen", lambda: find(pattern), **k)


def tap(pattern):
    adb("shell", "input", "tap", *see(pattern))


def view(url):
    # Quoted for the shell of the phone, where & would end the command.
    adb("shell", f"am start -W -n {APP}/.MainActivity -a android.intent.action.VIEW -d '{url}'")


def bar(url):
    """Types an address in the bar."""
    tap(ADDRESS)
    time.sleep(1)
    adb("shell", "input", "text", url)
    adb("shell", "input", "keyevent", "KEYCODE_ENTER")


def back():
    time.sleep(0.7)  # a closing menu would take it
    adb("shell", "input", "keyevent", "KEYCODE_BACK")
    time.sleep(1.5)  # a tap during the transition goes nowhere


def enter():
    adb("shell", "input", "keyevent", "KEYCODE_ENTER")


def menu(entry):
    tap("Menu")
    see("Go to")
    time.sleep(0.7)

    for _ in range(3):  # it is longer than the screen
        if find(entry) or find(entry):  # nothing is found while something moves
            break
        adb("shell", "input", "swipe", "540", "1500", "540", "700", "300")
        time.sleep(0.7)
    tap(entry)


def browser():
    adb("shell", "am", "start", "-W", "-n", f"{APP}/.MainActivity")
    see("Menu")


def home():
    adb("shell", "am", "start", "-W", "--activity-reorder-to-front", "-n", f"{APP}/.HomeActivity")
    time.sleep(1)


def switch(part):
    """To another part of the app, by the button that is over all of them. The screen below can have the same names: the list comes last."""
    tap("Go to another part")

    def entry():
        tree = screen()
        found = [node for node in ([] if tree is None else tree.iter("node")) if node.get("text") == part]
        if found:
            left, top, right, bottom = map(int, re.findall(r"\d+", found[-1].get("bounds")))
            return str((left + right) // 2), str((top + bottom) // 2)
    time.sleep(0.4)
    adb("shell", "input", "tap", *until(f"no « {part} » in the list", entry))


def dots(name):
    """The three dots at the end of a file's row."""
    adb("shell", "input", "tap", "1015", see(name)[1])


def notified(text):
    """The notification about this, as Android describes it, or nothing."""
    for one in adb("shell", "dumpsys", "notification", "--noredact").decode(errors="replace").split("NotificationRecord(")[1:]:
        if f"pkg={APP}" in one and text in one:
            return one


def pinned():
    """Whether the app is a small window in a corner."""
    return "mode=pinned" in adb("shell", "dumpsys activity activities | grep -E 'mode=pinned|WindowingMode' || true").decode().replace("windowingMode", "mode").replace("WindowingMode", "mode")


def step(name):
    print("-", name, flush=True)


def type_in(label, text):
    """In a field of the pairing form."""
    fields = [node for node in screen().iter("node") if node.get("class") == "android.widget.EditText"]
    left, top, right, bottom = map(int, re.findall(r"\d+", fields[("Local address", "Public address", "Code").index(label)].get("bounds")))
    adb("shell", "input", "tap", str((left + right) // 2), str((top + bottom) // 2))
    time.sleep(1)
    adb("shell", "input", "keyevent", "KEYCODE_MOVE_END", *["KEYCODE_DEL"] * 45)
    adb("shell", "input", "text", text.replace(" ", "%s"))
    time.sleep(0.5)

    if b"mInputShown=true" in adb("shell", "dumpsys", "input_method"):  # it hides what is below
        adb("shell", "input", "keyevent", "KEYCODE_BACK")
        time.sleep(0.7)


def pair(**other):
    """With the link behind the code to scan, which fills in the form."""
    link = next(line for line in server("pair", **other).splitlines() if line.startswith("portolan"))
    view(link)
    see("Pair a server")
    shot("1-pairing")
    tap("Pair")
    see(".*Server online.*")
    return link


def revoke(**other):
    """All of them: a test that failed may have left one behind."""
    for line in server("list", **other).splitlines():
        server("revoke", line.split()[0], **other)


def code():
    """What an authenticator app shows for the key the server just gave."""
    if not hasattr(code, "key"):
        link = next(line for line in server("code").splitlines() if line.startswith("otpauth"))
        code.key = base64.b32decode(parse_qs(urlparse(link).query)["secret"][0])
    mac = hmac.new(code.key, struct.pack(">Q", int(time.time()) // 30), "sha1").digest()
    return f"{(struct.unpack('>I', mac[mac[19] & 15:][:4])[0] & 0x7fffffff) % 1000000:06}"


def focus():
    return adb("shell", "dumpsys window | grep mCurrentFocus").decode()


def unlock():
    """Android hides its own prompt from screenshots and from uiautomator."""
    until("no lock", lambda: "BiometricPrompt" in focus() or "ConfirmDeviceCredential" in focus() or "ConfirmLock" in focus())
    time.sleep(1.5)
    adb("shell", "input", "text", "1234")
    adb("shell", "input", "keyevent", "KEYCODE_ENTER")


def types(text):
    """Any character, in the field or the terminal that has the keyboard."""
    for letter in "\\\"'`$()[]{}<>|;&*?~#!":
        text = text.replace(letter, "\\" + letter)
    adb("shell", "input", "text", text.replace(" ", "%s"))


def fill(label, text):
    """In a field, known by its name."""
    def field():
        tree = screen()
        for node in [] if tree is None else tree.iter("node"):
            if node.get("class") == "android.widget.EditText" and node.get("content-desc") == label:
                left, top, right, bottom = map(int, re.findall(r"\d+", node.get("bounds")))
                return str((left + right) // 2), str((top + bottom) // 2)
    x, y = until(f"no field « {label} »", field)
    adb("shell", "input", "tap", x, y)
    time.sleep(0.8)
    adb("shell", "input", "keyevent", "KEYCODE_MOVE_END", *["KEYCODE_DEL"] * 30)
    types(text)
    time.sleep(0.4)


def hide_keyboard():
    if b"mInputShown=true" in adb("shell", "dumpsys", "input_method"):
        adb("shell", "input", "keyevent", "KEYCODE_BACK")
        time.sleep(0.8)
