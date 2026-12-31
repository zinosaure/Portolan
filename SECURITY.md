# Security

## Report a vulnerability

Please **do not open a public issue**. Use the repository's **Security** tab, then **Report a vulnerability**. Say
which version, what an attacker can do, what they need first, and how to see it happen. This is a personal
project: no bounty and no fixed delay, but security reports come first. Fixes go into the latest release.

## What a paired phone can do

Read, change and delete everything in the folders mounted under `/browsable`, and read those under `/readonly`. It also
receives the VPN profile, if you gave the server one. Pair your own phones, and remove a lost one from the pairing page:
its key stops working at once. The VPN profile does not: disable it in WireGuard too, see [docs/vpn.md](docs/vpn.md#home-wireguard).

## How it is protected

**Exchanges.** The phone and the server share a 256-bit key, unique to that phone. Each request and each answer is
sealed with AES-256-GCM, dated and used once, whatever carries it: plain HTTP at home, or a proxy that sees everything
pass. Nothing is read from someone who has not shown the key first.

**Pairing.** The six digits work once, for five minutes, and never travel: they serve to agree on a long key, with a method made
for short codes ([CPace](https://datatracker.ietf.org/doc/draft-irtf-cfrg-cpace/), X25519), so that someone who records the
exchange learns nothing about them. Each guess takes an exchange with the server, and five wrong ones turn the pairing mode off.
The digits are shown on the pairing page only.

**The pairing page** has its own port (8097), a password, ten tries a minute, and no script. The password is yours
(`PORTOLAN_PASSWORD`), or one of 120 random bits if you do not choose any. It is plain HTTP: keep
it on your local network or reach it through SSH or a VPN. **Never forward it, never put it behind a public proxy.**
If that happens all the same, it answers 404: to addresses from outside, to requests that a proxy or a tunnel says it passed
on, and to any name that is not one of a local network. A proxy set up to say nothing cannot be recognised: this is a safety net, and
the port must still stay closed.

**No way in through a download.** A page could offer an address like `http://192.168.0.1/` to have the server call your
router. Private, local and reserved addresses are refused at the moment of connecting, after the name is resolved and
after each redirect. The cookies that go with a download only go to the site they are for, on the phone as on the server.

**Folders.** What is hidden is never listed, served, written to or put in a zip, unless the owner allows it (`PORTOLAN_HIDDEN`, off at first). Even then, what only holds keys and
passwords (`.ssh`, `.gnupg`, `.env`: the list is in [docs/folders.md](docs/folders.md)) stays closed, and so does the folder where Portolan keeps the keys of the phones, wherever it is.
A folder or a file is opened first, then
its real place is checked: a link cannot lead out of what you share, nor into what is hidden or behind a code. Nothing
is overwritten. What is deleted waits 30 days in a trash, hidden from the explorer. `.data/journal.log` tells who changed what, for the
last few megabytes.

**Files from the internet** are opened by other programs: 7-Zip, FFmpeg, yt-dlp. The kernel locks each of them in
(Landlock and seccomp). They read the file they are given, write in the one folder they fill, and have no network.
yt-dlp alone has some: a proxy of ours, which refuses the internal network as above. FFmpeg also gets the graphics card,
when there is one.

**The container** runs as your user, not as root, with a read-only system, no capability and no new privileges.

**Friends** (other Portolan) have keys of their own, one for each direction, agreed on with six digits like the phones: five wrong ones end the invitation. They come in
by another door, where only looking, reading, and what you allowed can be asked, in the folders you gave and nothing above them. Links that lead out, hidden files and
protected folders do not exist for them. What a friend's server says is checked like anything from the internet: names become file names here only if they are plain
ones, and the address it announces is never tried on your own network. A friend can keep what you let them read: share accordingly.

**A cloud** is opened by a token that the owner makes there. The server keeps it in its state folder, in a file that only its account can read, and no answer to a phone
holds it. It is only sent to the company of that cloud, over HTTPS: an address for the uploads that is not one of theirs is refused, and so is a redirection to plain HTTP. The
names of the files there are checked like those of a friend. For WebDAV, where the owner types the address, it can be one of the local network, but never this computer itself, and plain HTTP
leads nowhere else than to the local network.

**A television** (Chromecast) fetches the film by itself, and cannot open the envelopes. A phone that casts asks the server for a ticket: an
address of 128 random bits, over plain HTTP, for that film and its subtitles only. It works inside the local network, never through a
proxy, ends with the film, and after twelve hours at most. Someone listening on your own network could see that film meanwhile. What is behind a
one-time code is never cast.

**The terminal** is plain SSH between the phone and the computer. The server only tells the phone, in its envelopes, which keys that computer
has: the phone refuses another one, and nobody has to compare fingerprints. The password is sealed for a key of the phone's secure chip,
which only opens it after the fingerprint or the code of the phone, at each session. With a key instead, that key is made in the chip and
never leaves it. An open session asks for the lock again after five minutes away.

**Gluetun, for browsing.** Port 8096 is then an HTTP proxy too, for the browser of the paired phones: on the local network and the VPN only, with
a pass of one day signed with the key of the phone, which it receives in an envelope. It leads to the internet through Gluetun, never to the
internal network. That hop is not sealed: someone listening on your own network would see the names of the sites, as on any network, and could
use the pass. Gluetun is alone with Portolan on its Docker network, and opens no port. What goes out through it, page or download, never falls
back to the ordinary way, and the phone does not look names up by itself meanwhile.

**An application** runs in a container of its own, as your account, without any capability, on the folders you gave it. It is alone with Portolan on its Docker network, opens no
port, and its agent obeys nobody without the key that launch.sh made. The phone proves who it is before anything opens, with an order sealed like the others. Then each picture,
each sound and each key that is typed is sealed with keys of that session, one for each direction, and numbered: nothing can be read, changed, repeated or left out on the way. What the program
itself can do, whoever holds an unlocked phone can do too: VS Code has a terminal, in its container.

**The WireGuard of Portolan** keeps its keys in a volume that Portolan can read, not write, to hand each phone its profile.

**On the phone**, the files of the server open behind the phone's own lock, asked again after five minutes away.

**One-time codes** (TOTP) guard the folders you choose. The server checks them: five failures close the door for five
minutes, and a code works once.

**Failed sign-ins** on the pairing page are written in `.data/logs/sign-ins.log`, one line each, for a tool that bans addresses.
[docs/remote-access.md](docs/remote-access.md#banning-with-fail2ban) shows how with fail2ban.

## What it needs from the kernel

Linux 5.13 or later. Before that, archives, videos and conversions are refused rather than done without protection.
Before Linux 6.7, yt-dlp could reach other addresses than our proxy: keep `PORTOLAN_SITES=off`.

## What remains yours to do

- Give Portolan the folders you need, not your whole disk. If you share your home folder, mask what opens other
  doors, and the folder where Portolan itself is: see [docs/folders.md](docs/folders.md).
- Forward or proxy port 8096 only. Docker opens the ports it publishes even when a firewall such as ufw says no.
- Keep `.data/` to yourself: it holds the keys of the phones.
- Install the app from the [releases](https://github.com/zinosaure/Portolan/releases) if you do not trust the network your phone
  is on: the pairing page offers it over plain HTTP. Later updates are checked by the app and by Android.
- Update. The server and the app are released together.

## What leaves your home

Portolan has no telemetry and no server of its own. These calls exist:

| Who | Calls | When |
| --- | --- | --- |
| the browser of the app | DuckDuckGo | for its first page, and when you search |
| the browser of the app | Mozilla | what Firefox's engine asks for by itself, and uBlock Origin with its updates |
| uBlock Origin | the sites of its filter lists | to keep them up to date |
| the app | GitHub | to look for an update: once a day at most when it is opened, and when you ask |
| your server | the servers of your friends | when you look at their folders, and to know whether they are there |
| your server | the clouds you add: Infomaniak for a kDrive, or the address you typed | when you look at Files or copy, and to know how full it is |
| Gluetun, if you add it | your VPN provider, and what [its own documents](https://github.com/passteque/gluetun) say | to connect, and to know its public address |
| the server | PyPI | to fetch and update yt-dlp, only with `PORTOLAN_SITES=on` |

And, of course, the sites you visit and download from.
