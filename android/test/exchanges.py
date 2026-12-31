"""What goes between the phone and the server: where to, how far, stopped, and done again. Then the trash."""
import random

from ui import *

FILMS = ROOTS / "Films"
FILMS.mkdir(exist_ok=True)
adb("shell", "pm", "grant", APP, "android.permission.POST_NOTIFICATIONS")
adb("shell", "locksettings", "set-pin", "1234")
adb("shell", "rm -rf /sdcard/Download/* /sdcard/Movies/*; mkdir -p /sdcard/Movies/Soir")
with open(FILMS / "grand.bin", "wb") as file:
    file.truncate(1_500_000_000)
(FILMS / "petit.bin").write_bytes(random.Random(2).randbytes(3_000_000))


def get(name):
    dots(name)
    tap("Save on this phone")
    see("Last folder used.*")
    time.sleep(0.7)


pair()
home()
tap("Files")
unlock()
tap("Films")

step("a folder of the phone, chosen on Android's own screen")
get("grand.bin")
shot("40-where")
tap("Downloads")
tap("Movies")
tap("Soir")
tap("Use this folder")
tap("Allow")
see("Movies/Soir")
tap("Download")

step("how far it is, and what waits behind it")
get("petit.bin")
see("Movies/Soir")
tap("Download")
home()
tap("Transfers")
see("To this phone: Movies/Soir\n.* of 1.5 GB, .*")
see("To this phone: Movies/Soir\nWaiting")
shot("40-transfers")

step("the first is given up, the second then comes")
x, y = see("grand.bin")
adb("shell", "input", "tap", "985", str(int(y) + 20))
tap("Cancel the download")
until("not on the phone", lambda: b"petit.bin" in adb("shell", "ls /sdcard/Movies/Soir"), 60)
time.sleep(1)
assert adb("exec-out", "cat", "/sdcard/Movies/Soir/petit.bin") == (FILMS / "petit.bin").read_bytes(), "not the same file"
assert adb("shell", "ls -A /sdcard/Movies/Soir").split() == [b"petit.bin"], "something is left of the other"
see("To this phone: Movies/Soir\nDone, 3.0 MB")
assert not find("grand.bin")

step("a folder that went away, then the downloads again")
adb("shell", "rm -rf /sdcard/Movies/Soir")
home()
tap("Files")
get("petit.bin")
tap("Download")
until("no news of it", lambda: notified("This folder can no longer be written to"), 40)
home()
tap("Transfers")
tap("petit.bin")  # the last one is above
see("This folder can no longer be written to.*")
time.sleep(0.7)
tap("Try again")
until("not on the phone", lambda: b"petit.bin" in adb("shell", "ls /sdcard/Download"), 60)

step("deleted from the phone, for good")
see("To this phone: Downloads\nDone, 3.0 MB")
tap("petit.bin")
see("Share")
time.sleep(0.7)
shot("40-actions")
tap("Delete")
see("Delete for good.")
time.sleep(0.7)
tap("Delete")
until("still there", lambda: b"petit.bin" not in adb("shell", "ls /sdcard/Download"))

step("one trash for all the places")
home()
tap("Files")
dots("petit.bin")
adb("shell", "input", "swipe", "540", "1900", "540", "900", "200")
tap("Delete")
until("still in its folder", lambda: not (FILMS / "petit.bin").exists(), 40)
back()
tap("Trash")
see("petit.bin")
see(".* used. Emptied after 60 days.")
see("Films · 3.0 MB, deleted on .*")
shot("40-trash")
tap("petit.bin")
see("Was in Films")
time.sleep(0.7)
tap("Restore")
until("not back", lambda: (FILMS / "petit.bin").exists(), 40)
see("The trash is empty.")

adb("shell", "locksettings", "clear", "--old", "1234")
(FILMS / "petit.bin").unlink()
(FILMS / "grand.bin").unlink()
revoke()
print("exchanges: all good")
