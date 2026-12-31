# Journal

What was done, in order, newest at the bottom. Decisions and their reasons, what was checked, what was not.

## 2026-12-28 to 2026-12-30: before Portolan

The app was born inside its owner's home server, under the name "remote-app": first a browser whose downloads happen at
home, then a file explorer, a player, archives, videos of a page, a storage screen. Five versions in three days, used on a
real phone. Its history stays there, since it is full of that home's addresses.

What was learnt on the way and still holds:

- Streaming a browser from the server was given up: 296 ms on average between the phone and the server, measured, at each
  scroll.
- Downloads are written in Go rather than given to aria2: the address must be checked at each connection, redirects
  included, or a page could reach the home network.
- The encryption is the app's own because a proxy such as Cloudflare reads what it relays, and orders carry the cookies of
  the owner's sessions.
- Android's menus are never used: Samsung drew the icons over the texts.
- YouTube was first said to be impossible, wrongly: yt-dlp does it, confined.

## 2026-12-30: Portolan 0.1

The project leaves home, to be published. Decided by the owner: the name, MIT for everything, private until the first release
is tested, and the order of the [roadmap](docs/roadmap.md).

Done:

- **A new repository**, without the old history. The app is `io.github.zinosaure.portolan`: a new app for Android, to pair once
  more.
- **English by default, French beside it.** Messages of the server are translated when the answer leaves, in the language of the
  phone that asks: what is stored does not depend on it.
- **The pairing page**, on its own port. It was going to be on the port of the phones: refused, since that one is made to be
  published. Its password is generated and has 120 bits, so that tries need not be counted: a counter would let anyone lock
  the owner out. It is not written in the log: a command gives it.
- **The app reads the code itself**, with ZXing and the plain camera of Android, not Google's scanner, which needs Google's
  services. A link can still be pasted.
- **One-time codes in the server.** They used to be checked by a separate service. Checked against the examples of RFC 6238.
- **Video platforms are off by default**, for the reasons in the [disclaimer](DISCLAIMER.md).
- **Nobody is asked for the public address any more** unless there is a VPN to offer.
- **The code put to the owner's conventions** (braces, blank lines) in one go, before the first commit rather than after.

**The security review** found what the author had not seen, with a proof for most of it. The walls towards the internet held;
inside, a paired phone could get around the codes and reach hidden files, and a web page could stop the server. All of it is
closed, and each has its test (`server/breaches_test.go`). What was learnt:

- **Checking a path, then using it, is checking nothing**: a link can change in between, and a job starts minutes later. Folders
  and files are now opened first and looked at afterwards, through one entry point instead of a check in each operation.
- **An archive is not only an archive**: a small `.vmdk` names any file nearby as a part of itself. 7-Zip now gets its files one
  by one, not their folder.
- **Copying a link wrote through it**, and could replace files at the destination: a loss of data without any attacker.
- **The list of a video can name any site**, and got the cookies of the visitor.
- **A limit checked at the end is not a limit**: a list of eight million pieces filled the memory first.
- FFmpeg was only confined when joining pieces. It now is when converting too, graphics card included.
- The request is announced before its body, and the server's time comes sealed. Nothing being published yet, the exchanges
  could still change.

A second pass, by the same reviewer on the corrections, could not be done: its tools stopped it. So the corrections are covered
by tests, not by another pair of eyes. That remains on the [roadmap](docs/roadmap.md), and should come before Portolan is
recommended to anyone who does not know what they are doing.

Checked: the server's tests with `-race`; the page in Chromium, both languages, light and dark; in the emulator, the scan of a
real code by the camera, then the whole app; a 10-bit film converted on a real graphics card, and videos of two platforms
downloaded, all of it confined. Installed from nothing with `launch.sh`.

Not checked: a real phone, a server on ARM, a network without IPv4.

### The same day: a code instead of an invitation, and several servers

The owner tried to install it and changed two things, before anyone else had it.

- **Pairing by six digits**, as GameFlex does between two servers, instead of a link to scan. A code of six digits is short, and at
  home nothing is encrypted before pairing: hence CPace, rather than a key made from the code, which anyone listening could have
  found in a second. X25519 comes with Go, and with the WireGuard library in the app; the rest is a hundred lines on each side,
  both tested with the values of the specification, which they gave at the first try. The invitations are gone altogether.
- **Several servers on one phone.** Two ways were possible: everything of all servers mixed, or one at a time. One at a time, with its
  name at the top of the home screen; favourites and films to resume show for all. Every file now says which server it is from,
  rather than each screen: a film that plays, or a transfer, does not care which server is being looked at.
- **It left the owner's stack**, where its service and a command had stayed. It runs from its own folder, with `launch.sh`.

Checked: pairing typed and scanned, wrong codes, a wrong address before the right one; two servers in the emulator, a favourite
that leads from one to the other, a download sent to the one that is not shown.

**Without a server**, asked for the same day: downloads are saved on the phone. Files are simple. Videos in pieces were not, since the
server joins them with FFmpeg; Media3, which already plays them, can also write them without converting. YouTube stays out of reach
without a server: the ports of yt-dlp to Android are under the GPL. Checked in the emulator: a file with the session of the browser, a
cut in the middle, a cancelled one, a video in two qualities, its sound alone.

**The password of the page** now comes from the settings, for an owner who has one for all that is local. The one made here had so many
random bits that tries were not counted; one that a person chose can be guessed, so ten a minute are allowed, right ones included,
or the answer would tell. It only slows down: a door that closes could be used to keep the owner out. Refused sign-ins are also written in a log
of their own, for fail2ban.

### The same day: which way the browser goes out

The app had a banner that compared two public addresses, and offered a VPN when they differed. The owner wanted to choose instead, each time the
browser opens: no VPN, WireGuard, or Gluetun and a country, with the downloads always going the same way.

- **The engine speaks to a proxy, not to an envelope.** The server became one on the port of the phones, in front of Gluetun, for the local
  network only, with a pass signed by the key of the phone. A proxy inside the app would have kept that hop sealed, but any other app of the phone
  could have used it.
- **Closed rather than open.** No tab loads before a way is chosen, and a way that breaks points the engine to an address where nothing
  answers. It never goes back to the ordinary way by itself.
- **The emulator test caught a leak that reading the code had not**: with an HTTP proxy, Gecko still asks the DNS of the phone whether a site has
  HTTPS (a question of type 65), and so tells the name of the site. The test records every name the phone asks for: there are none any more.
- Android looks up the name of a proxy given by its number, and then asks for the password of that name. The address stays unresolved.
- **Gluetun moved its lists between two versions.** Both places are read; without them it names the countries itself, when asked for one that does
  not exist.
- **One WireGuard profile for each phone** when it comes from a container beside Portolan: two phones with the same one cut each other off.

Checked in the emulator, with a real WireGuard in the kernel and a stand-in for Gluetun (`test/gluetun.py`): the three ways, at home and away, the
downloads of the server and of the phone, the terminal through the VPN. The three real containers together, with a made-up key: a profile for each phone, the
countries, a change of country, a page through the proxy. Not checked: a real account with a provider, over days.

### The same day: friends, and the first large files

**Friends.** Two servers meet with six digits, by the same code as the phones. Three choices are worth remembering:

- **A share is a place**, not a filter on paths: the functions that keep a phone inside its folders keep a friend inside theirs.
- **Two keys, one for each direction.** With a single one, a request to delete, recorded on its way and sent back to the one who made it, would have opened.
- **The address a friend announces is only tried on the internet**: otherwise it could have this server knock at the doors of its own network.

**Then the owner moved a game of 28 GB**, and three things came out that no test had shown:

- The app stood still at "28 GB of 28 GB": the server was reading everything again, twice, before deleting the original. A copy made in one go, from an original that did
  not change meanwhile, is now trusted once the disk has it. Only what an interruption left is compared, and the app says so.
- **The kernel killed the server three times.** What is written waits in memory until the disk takes it, and that counts as the memory of the container: from a fast disk to
  a slow one, 1 GB filled up within a second. Large files now go to the disk as they are written, and 7-Zip is stopped while the disk catches up. Reproduced with 512 MB and a disk
  held at 120 MB/s: killed before, fine after.
- Deleting 54 GB copied them to the disk of the trash. See MEMORY.md.

Checked: the tests of both sides, two servers in the emulator with one phone for both owners, a film played from a friend and one that the friend converts. Real Docker mounts for the
renames. Not checked: two servers far apart, behind real proxies.

### The same day: a cloud, and pasting in the terminal

**kDrive.** The owner had it in GameFlex, to read only. Its public code gave what had been learnt on a real drive: WebDAV is refused on ordinary offers, the API knows numbers and no
paths, a folder read once must be remembered, and only what may pass is asked again. Writing was added from the documentation of Infomaniak.

- **The friends had already asked all the questions.** A cloud became another one who answers them, so that no screen and no job had to be written twice.
- **A film is asked for in pieces of 4 MB.** One request to the cloud for each would have lost a moment every time: the answer stays open between two pieces, and the next one takes what follows.
- **Pieces of a large file go four at a time**, and what was counted is taken back when a piece is sent again. Without that, the progress went past the end.
- The tests caught one race and one herd: twenty deletions at once each read the folder that the others were changing.
- **Where the token may go is checked**: the address for the pieces of an upload comes from the cloud, and it is only followed when it is one of theirs.

**The terminal.** The owner asked whether long commands and several lines could be pasted. They could, with nothing shown before: several lines are now seen first, and wait on the prompt
or run in their order. What is chosen has two handles.
Then came a list of one's own commands, scripts and texts, in its menu. Each runs at once or only waits on the prompt, as its owner chose.

Removing a server from the phone left the sealed password of its terminal behind: it goes too now.

Checked: a stand-in for kDrive in the tests of the server, and another one in the emulator (`test/kdrive.py`): added, looked at, a film played, copies both ways compared, a token revoked. Cuts,
pauses, too many questions. Not checked: a real kDrive, for want of a token.

## 2026-12-31

**Downloads straight to a cloud.** The file comes here first, whole, then goes up. Sending it on as it arrives was tempting, but a cloud wants its size beforehand, and a site that is cut is asked
again from the middle: neither fits. The folder it waits in begins with a dot, so nothing new was needed to hide it.

**The folders of an "Index of" page.** The page reads them itself, with its own session and by the way out that was chosen: the server then only had to learn where each file goes. Links that lead
back to where they are stop at twelve folders deep.

**What the owner saw on the first evening.** The icons of the terminal's menu were not in line, since two kinds of rows met there: entries outside a card now line up with the titles, everywhere. And "--volumes" was
shown as one long dash: the fonts join two hyphens. They are drawn apart now, for commands as for the names of files.

**A cover that fell off.** `/dev/null` was mounted over a private file of a shared home. A program of the computer replaces that file each time it saves, and the kernel then takes the cover away without a word.
Folders keep theirs. Hidden files are refused anyway; docs/folders.md says so.

Checked, at last, on a real kDrive, by its owner: folders made, 4 GB sent in pieces in 37 seconds (107 MB/s), a file brought back, another deleted.

**Where the updates come from.** Until now the server offered its own app to the phones. That suits a house where Portolan is made, not those who only use it: the owner wants the published app to look at
the releases on GitHub. The server of someone who develops still offers its own, and says that it is one of those (`./release.sh dev`).

**The pictures of the README** are staged by a script (`android/test/shots.py`, then `tools/pictures.sh`): the ones before were two days old and already wrong.

### The same day: the applications of the computer

The oldest wish of the owner: one program of the computer on the phone, without the desktop around it. Written from the open standards (X11, H.264, WebSocket), and from what the programs do that
already show a screen elsewhere, not from their sources.

- **An agent beside the program**, in its container, which speaks X11 by itself: it waits for the screen to say that something changed, copies it from memory that both share, and hands it to FFmpeg.
  A program that waits costs nothing.
- **The phone says when a picture has arrived**, and no more than four are on their way. A slow connection then has fewer pictures, and never old ones.
- **The server only passes things on**, sealed for the phone. No port of the containers is open, and each has a network of its own.
- **One container was first planned for each program.** The owner asked how one adds a program, and the answer was a file and three settings on the computer: that was the wrong design. A container now
  holds all the programs of a kind, and a phone adds them from its files.
- **Proton was asked for by the owner.** Any Wine built from it is taken from a folder. Checked with Direct3D 11, Direct3D 12 and Vulkan on a real AMD card, with Godot, and with Audacity for the sound.
- A window larger than the phone makes the screen of the program grow for as long as it is there. Dialogs of programs made for a large screen could not be closed otherwise.

Checked: the whole path in the emulator (`test/apps.py`): typing, clicking, turning the phone, leaving and coming back, adding and removing. VS Code, Krita, LibreOffice, Audacity and Godot opened one by
one, without the phone. Not checked: a graphics card other than an AMD one, and a connection from outside the house.

### The same day: WebDAV, and a lesson about kDrive

**WebDAV** became a second kind of cloud, as the first one had become another friend: the code that asks was cut from the code that knows what was asked, and nothing above had to change. A file goes up under
a hidden name, and takes its own once it is whole, since nothing in WebDAV says that an upload was cut.

**Copies to the kDrive failed with "Validation failed"**, on the owner's own files. The first explanation was too many uploads at once: it fitted what was seen, was told as likely, and was wrong. The
answer of the cloud had been thrown away, but for its title. Once all of it was written down, it said that the identifier of an upload has at least 16 characters. Ours had 12. The kDrive of the tests now
follows the documented rules. What was learnt: keep the whole of a refusal that nobody has seen yet, and look at it before explaining it.

### The same day: from one part to another

The owner wanted to go from any part of the app to any other, and three ways were drawn on a page that could be touched: a handle on the edge, a floating button, a fixed icon. They chose the list of the
third with the freedom of the second: a button that is put where one likes, along an edge, and that is hardly seen at rest. It begins on the left, because the right has the dots of the files.
The bar of the browser keeps the address, the tabs and the menu.

The files of a page have a box for each kind. What a page is made of (text, HTML, styles, scripts) is not ticked at first, as the owner asked. Links that do not say what they lead to are only asked about when one
wants it, and never those that could do something, such as signing out.

### The same day: hidden files, and what they were protecting

The owner asked to see the hidden files. Until now a dot at the beginning of a name was the whole protection of several things: the keys of someone's home, but also the folder where Portolan keeps those of
the phones (`.data`), its trash, and what waits to be sent. Showing the hidden files as a switch of the app would have opened all of these at once. So:

- **the owner of the server allows it** (`PORTOLAN_HIDDEN`), and each phone then chooses to see them. By default, nothing changes;
- **what is ours is recognised by what it is, not by its name** (`Folders.own`): the same folder seen through another mount has the same number on the disk. It is left out of copies
  too, or a copy would have been read in its place;
- **a short list of names stays closed**, those whose only use is to hold keys. A phone cannot create them either: a folder `.ssh` made in a home would be a way in;
- friends and clouds see nothing hidden, as before.

**The list of the places.** The owner found their downloads twice in it, once alone and once in their home. What is inside another place, as open as there, is no longer listed beside it, but
still answers: the favourites and the downloads that point at it go on. What kind of disk it is comes from `/sys`, which a container sees without any right.

**Several VPNs.** The owner foresees more than one. The panel that asks which way to go out had two large tiles, three at most: it is a list now, and a server can name as many Gluetun as it
has. A download keeps the name of the one its page was seen through. A WireGuard of one's own, on the phone, would be another matter: the downloads are done by the server, which would not
go out that way, and the rule is that they do.

**Favourites** were buttons in a line, which went beyond the screen. They are a list now, with names and folders, the same on the home and in the files. The folders open where they are: another
screen would have been one more way to come back from.

### The same day: a queue that began too early

A review found that the server died at each start while a copy with a cloud or a friend waited, since 0.1.12 at least: the queue began before the clouds were there, and a panic in one
job took the whole server. No test had ever started it with something to do. One now goes through `serve()`.

- **The queue begins last** (`Manager.Begin`), and what begins is written down first: a job that kills the server is then counted at the next start.
- **A panic stays in its job**, which fails. The journal of the container says where it was.
- **Which program of a folder opens is not guessed any more** when a phone adds it: the server writes it in the folder, for the agent. The name of the folder, or the largest file, was often
  another one. And a program in `bin` or `Win64` brings the folder above, without which it could not begin.

### The same day: published

**0.1.14 is the first version that others can install.** The owner asked for the files and the documents, this journal included, without the history of the commits that led there: this repository
begins with it, and what came before stays with them.

Checked: all the suites of the emulator, the tests of the server, applications opened through the public address behind a proxy, and the version before this one on the phone of the owner.
Not checked: a real Nextcloud or Synology, a graphics card other than an AMD one, and a second look at the security by a person.

The image went to Docker Hub as well, the same one to the byte, and that is where `docker-compose.yaml` takes it from: a new package is private on GitHub until someone changes that by hand on its page.
