"""The app looks for its own updates: from GitHub without any server, then from the server."""
import hashlib
import json

from ui import *

FOLDER = Path(os.environ["PORTOLAN_APP"])  # what the site shows as a release, and what the server offers
adb("shell", "pm", "grant", APP, "android.permission.POST_NOTIFICATIONS")
adb("shell", "appops", "set", APP, "REQUEST_INSTALL_PACKAGES", "allow")


def look():
    """Opens the settings, down to the search."""
    home()
    tap("Settings")
    time.sleep(1.5)
    for _ in range(4):
        adb("shell", "input", "swipe", "540", "1900", "540", "500", "200")
    time.sleep(1)


def accept():
    before = installed()
    see("The app closes to update.*")
    time.sleep(0.7)
    tap("Install")
    tap("Update")  # Android's own question
    until("not updated", lambda: installed() != before, 90)
    time.sleep(5)  # Android closes the app a little later


step("GitHub, when nothing is published")
look()
see("From GitHub, where the app is published")
shot("12-settings")
tap("Check for updates")
see("No answer from GitHub for now")

step("GitHub, with a new version")
digest = hashlib.sha256((FOLDER / "portolan.apk").read_bytes()).hexdigest()
release = {"tag_name": "v0.0.1", "assets": [{"name": "portolan-9.9.0.apk", "digest": f"sha256:{digest}", "browser_download_url": f"{SITE}/portolan-9.9.0.apk"}]}
(FOLDER / "release.json").write_text(json.dumps(release))
tap("Check for updates")
see("Version .* is the latest")
(FOLDER / "release.json").write_text(json.dumps({**release, "tag_name": "v9.9.0"}))
tap("Check for updates")
see("Version 9.9.0 is available")
time.sleep(0.7)
tap("Install")
see(r"\d+% · .* of .*, .* left")
shot("12-update")
tap("Cancel")
time.sleep(16)  # as long as the rest would have taken
assert not find("Update") and find("Check for updates"), "it went on"
tap("Check for updates")
accept()

home()
see("Version 9.9.0 is available")  # it stays in sight, without asking again

step("a server offers its app only when it is being developed")
adb("shell", "pm", "clear", APP)
adb("shell", "pm", "grant", APP, "android.permission.POST_NOTIFICATIONS")
(FOLDER / "release.json").write_text(json.dumps(release))  # nothing new there
pair()
look()
tap("Check for updates")
see("Version .* is the latest")
offer = json.loads((FOLDER / "update.json").read_text())
(FOLDER / "update.json").write_text(json.dumps({**offer, "dev": True}))
tap("Check for updates")
see("Version 9.9 is available")
accept()
(FOLDER / "update.json").write_text(json.dumps(offer))
(FOLDER / "release.json").unlink()
print("update: all good")
