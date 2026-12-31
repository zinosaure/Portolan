"""The first minutes with the app: having the camera read the code of the server, or typing it."""
from ui import *


def digits():
    """The code of now: asking again does not change it."""
    return "".join(filter(str.isdigit, next(line for line in server("pair").splitlines() if line.startswith("Code:"))))


adb("shell", "pm", "grant", APP, "android.permission.POST_NOTIFICATIONS")  # asked for once paired
step("the language of the phone")
adb("shell", "cmd", "locale", "set-app-locales", APP, "--locales", "fr-FR")
home()
see("Appairer ce téléphone")
shot("00-french")
adb("shell", "cmd", "locale", "set-app-locales", APP, "--locales", "en-US")
home()
see("This phone is not paired with a server")
shot("00-first")

step("what is missing, or wrong, is said")
code = digits()  # the one in the picture that the camera sees, see run.sh
tap("Pair this phone")
see("Local address")
shot("01-form")
tap("Pair")
see("Type at least one address.")
type_in("Local address", "10.0.2.2:8000")  # something else answers there
tap("Pair")
see("The code has six digits.")
type_in("Code", ("0" if code[0] == "9" else "9") + code[1:])
tap("Pair")
see("Something answers at this address, but it is not Portolan.")
type_in("Public address", "http://10.0.2.2:8096")  # then this one is tried
tap("Pair")
see("Code refused.*")
shot("01-refused")

step("without the camera, the form is still there")
tap("Scan the code instead")
until("no question about the camera", lambda: "GrantPermissions" in focus())
tap("Don.t allow")
see("Local address")

step("the code is read by the camera")
adb("shell", "pm", "grant", APP, "android.permission.CAMERA")
tap("Scan the code instead")
see("http://10.0.2.2:8000", seconds=60)  # in the form, which it filled in
time.sleep(1)
shot("01-scanned")
tap("Pair")
see(".*Server online, on the home network")
shot("02-paired")
assert len(server("list").splitlines()) == 1

step("a code typed by hand, once the server has forgotten this phone")
revoke()
see(".*The server cannot be reached")
tap("My servers, .*")
tap("Pair another server")
type_in("Local address", "10.0.2.2")  # the port is known
fresh = digits()
assert fresh != code, "the same code twice"
type_in("Code", fresh[:3] + " " + fresh[3:])
shot("01-typed")
tap("Pair")
see(".*Server online, on the home network")
assert len(server("list").splitlines()) == 1

revoke()
print("scan: all good")
