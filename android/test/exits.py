"""Which way the browser goes out: no VPN, the home of the server, or a country through its Gluetun."""
import struct
import subprocess

from ui import *

DOWNLOADS = Path("/tmp/harbour/roots/Downloads")
VISITS, GLUETUN = Path("test/out/site.log"), Path("test/out/gluetun.log")
EARLIER = len(VISITS.read_text().splitlines())  # by the other tests
# From where the site sees one come: the emulator by itself, the proxy of gluetun.py, or the tunnel.
DIRECT, PROXY, WIREGUARD = "127.0.0.1", "10.0.2.2", "10.99.0.2"


def visits(path):
    """From where the site was visited, for this page."""
    return [line.split(" ")[0] for line in VISITS.read_text().splitlines()[EARLIER:] if f"GET {path} " in line]


def visited(path, came_from):
    until(f"{path} not visited from {came_from}: {visits(path)}", lambda: came_from in visits(path), 60)


def passed(what):
    until(f"« {what} » did not go through Gluetun", lambda: what in GLUETUN.read_text(), 60)


def questions(capture):
    """The names asked for, with the time and the kind of question."""
    found, at = [], 24
    while at < len(capture):
        seconds, _, size, _ = struct.unpack("<IIII", capture[at:at + 16])
        packet = capture[at + 16:at + 16 + size][20:]  # after what tcpdump writes for "any" network
        at += 16 + size
        name, where = [], 20 + 8 + 12
        if packet[16:20] != bytes([127, 0, 0, 11]):
            continue  # an answer
        while length := packet[where]:
            name.append(packet[where + 1:where + 1 + length].decode())
            where += 1 + length
        found.append(f"{time.strftime('%H:%M:%S', time.localtime(seconds))} {'.'.join(name)} {struct.unpack('>H', packet[where + 1:where + 3])[0]}")
    return found


def leave_home(away):
    """The server does not answer from the network of the phone any more, only from its own WireGuard. The emulator comes in by 127.0.0.1."""
    for port in "8094", "22":
        subprocess.run(["iptables", "-A" if away else "-D", "INPUT", "-d", "127.0.0.1", "-p", "tcp", "--dport", port, "-j", "REJECT", "--reject-with", "tcp-reset"], check=True)


def other_network():
    adb("shell", "svc wifi disable; sleep 2; svc wifi enable")
    until("no network", lambda: subprocess.run(["adb", "shell", "ping -c1 -W1 10.0.2.2"], capture_output=True).returncode == 0, 90)


adb("shell", "pm", "grant", APP, "android.permission.POST_NOTIFICATIONS")
# What the phone looks up goes through here: a name asked for would show.
names = subprocess.Popen(["tcpdump", "-U", "-i", "any", "-w", "/tmp/names.pcap", "udp and host 127.0.0.11"], stderr=subprocess.DEVNULL)
pair(**HARBOUR)

step("asked before anything loads")
view(f"{SITE}/one")
see("VPN for browsing")
see("No VPN, .*")
see("Gluetun, .*")
see("Travels, .*")  # there can be several
time.sleep(4)
shot("20-exits")
assert not visits("/one"), "loaded before the answer"
back()
until("still in the browser", lambda: not find("VPN for browsing") and not find("Menu"))
assert not visits("/one"), "loaded without an answer"

step("no VPN")
view(f"{SITE}/two")
tap("No VPN, .*")
visited("/two", DIRECT)
home()
browser()
time.sleep(3)
assert not find("VPN for browsing"), "asked again a moment later"

step("a country, through Gluetun")
menu("VPN for browsing")
tap("Gluetun, .*")
see("All countries")
see("France")
shot("21-countries")
assert not find("Peru"), "a country that this VPN does not have"
tap("Switzerland")
until("the panel stays", lambda: not find("VPN for browsing|Connecting.*"), 60)
assert "country Switzerland" in GLUETUN.read_text()
began = time.strftime("%H:%M:%S")
bar("http://film.example/three")
passed("CONNECT film.example:80")
visited("/three", PROXY)
assert visits("/three") == [PROXY], "by two ways"
until("the bar does not say so", lambda: find("http://film.example/three, Switzerland"))
shot("22-gluetun")
bar("https://secret.example/")
passed("CONNECT secret.example:443")

step("the downloads go the same way")
adb("shell", "rm -f /sdcard/Download/film.zip")  # of a suite that failed before this one
view("http://film.example/login?to=/file.zip")
time.sleep(6)
before = GLUETUN.read_text().count("CONNECT film.example:80")
adb("shell", "input", "tap", "540", "1300")
tap("Download on the server")
until("not received", lambda: (DOWNLOADS / "film.zip").exists(), 60)
assert (DOWNLOADS / "film.zip").read_bytes() == CONTENT
until("the server went another way", lambda: GLUETUN.read_text().count("CONNECT film.example:80") > before)
before = GLUETUN.read_text().count("CONNECT film.example:80")
adb("shell", "input", "swipe", "540", "1300", "540", "1300", "1500")  # a link that is not opened: the phone fetches it without the engine
tap("Download the link")
tap("Save on this phone")
time.sleep(1)
tap("Download")
until("not on the phone", lambda: b"film.zip" in adb("shell", "ls /sdcard/Download"), 60)
assert adb("exec-out", "cat", "/sdcard/Download/film.zip") == CONTENT
adb("shell", "rm /sdcard/Download/film.zip")  # the next tests look at what the phone kept
assert GLUETUN.read_text().count("CONNECT film.example:80") > before, "the phone went another way"
assert set(visits("/file.zip")) == {PROXY}, visits("/file.zip")
names.terminate()
names.wait()
asked = questions(Path("/tmp/names.pcap").read_bytes())
Path("test/out/names.txt").write_text("\n".join(asked))
assert any("duckduckgo.com" in one for one in asked), "nothing was watched"
# From then on the phone looks nothing up: neither the sites, nor what the engine asks for by itself. Android has its own questions.
leaked = [one for one in asked if one > began and not re.search(r"(gstatic|google|googleapis|android)\.com ", one) or ".example" in one]
assert not leaked, f"looked up by the phone after {began}: " + ", ".join(leaked)

step("changed from the menu, and from the tabs")
browser()
see(".*, Gluetun.*|.*, Switzerland")  # the name of the site says it
menu("VPN for browsing")
see("Gluetun, .*")
back()
until("the panel stays", lambda: not find("Gluetun, .*"))
tap("Tabs")
see("VPN for browsing")
see("Switzerland")
shot("22-tabs")
tap("VPN for browsing")
time.sleep(0.7)
tap("No VPN, .*")
see("No VPN")
back()
view(f"{SITE}/plain-again")
visited("/plain-again", DIRECT)
menu("VPN for browsing")
tap("Gluetun, .*")
see("Lately")
tap("Switzerland")
until("the panel stays", lambda: not find("Lately|Connecting.*"), 60)

if not Path("/tmp/harbour/state/vpn.conf").exists():
    print("no WireGuard in this kernel: the rest was not tested")
    print("exits: all good")
    raise SystemExit

step("away from home: closed, then by WireGuard")
leave_home(True)
try:
    other_network()
    see("The VPN stopped.*", seconds=90)
    tap("Home, .*")
    tap("OK")  # Android's own question
    until("the panel stays", lambda: not find("VPN for browsing|Connecting.*"), 60)
    view(f"{SITE}/four")
    visited("/four", WIREGUARD)
    shot("23-home")

    step("Gluetun from there, inside WireGuard")
    menu("VPN for browsing")
    tap("Gluetun, .*")
    see("Lately")
    tap("Japan")
    until("the panel stays", lambda: not find("VPN for browsing|Connecting.*"), 60)
    bar("http://train.example/five")
    passed("CONNECT train.example:80")
    visited("/five", PROXY)

    step("no VPN again")
    menu("VPN for browsing")
    tap("No VPN, .*")
    until("the panel stays", lambda: not find("VPN for browsing|Connecting.*|Loading.*"), 60)
    view(f"{SITE}/six")
    visited("/six", DIRECT)
    assert b"tun0" not in adb("shell", "ls /sys/class/net"), "the tunnel is still there"

    step("the terminal offers it too")
    home()
    tap("Terminal")
    fill("Username", "me")
    fill("Password", "sesame")
    hide_keyboard()
    tap("Connect")
    see("Go through the VPN.*", seconds=60)
    shot("24-terminal")
    tap("Turn on")
    see("Ctrl", seconds=60)
finally:
    leave_home(False)
revoke(**HARBOUR)
print("exits: all good")
