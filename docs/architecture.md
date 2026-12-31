# How Portolan works

```
phone                                       server
┌──────────────────────┐   sealed orders   ┌───────────────────┐
│ app (GeckoView)      │ ────────────────▶ │ portolan (Go)     │ ──▶ the internet
│ pages: directly      │ ◀──────────────── │ queue, files      │ ──▶ your folders
└──────────────────────┘  progress, files  └───────────────────┘
                                             :8096 phones
                                             :8097 pairing page
```

The browser runs on the phone, not on the server: with 300 ms between them, a remote browser would lag at each scroll.
Only the downloads go to the server, as orders. The file never passes through the phone.

## The server (`server/`)

One Go program, standard library only.

| File | What it does |
| --- | --- |
| `main.go` | the commands, the two ports |
| `api.go` | the one address of the phones, `POST /api`: opening the envelope, running the operation, sealing the answer |
| `devices.go` | the paired phones |
| `pairing.go`, `cpace.go` | pairing mode: from six digits to a key |
| `page.go`, `page.html` | the pairing page |
| `codes.go`, `guard.go` | one-time codes, and the folders they protect |
| `folders.go`, `browse.go`, `change.go` | the folders: finding, reading, changing |
| `jobs.go` | the queue: downloads, copies, archives, videos. It survives a restart |
| `fetch.go`, `transfer.go`, `archive.go`, `video.go`, `site.go` | one kind of job each |
| `convert.go` | films converted as they are watched |
| `trash.go` | what was deleted: a trash in each place, one list for all |
| `mounts.go` | a rename between two places of one disk, which Docker mounts apart |
| `drives.go` | what kind of disk each place is on, and the order of the places |
| `steady.go` | large files: read while writing, and never much more in memory than the disk has taken |
| `friends.go`, `shares.go`, `copies.go` | the servers of friends: meeting and asking, what they may do here, files that go from one to the other |
| `clouds.go`, `drive.go`, `kdrive.go`, `dav.go` | the clouds: which ones there are, what is known of one in use (numbers of the folders, files on their way), the API of kDrive, and WebDAV |
| `stage.go` | a download for a cloud: whole and hidden here first, then sent on |
| `apps.go`, `socket.go` | the applications of the computer: between their agents and the phone, over a WebSocket |
| `cast.go` | tickets for a television, which fetches a film by itself |
| `ssh.go` | asks the computer for its SSH keys, for the phone to recognise it |
| `gluetun.go` | the country of Gluetun, the proxy that leads the phones to it, and the downloads that go through it |
| `vpn.go` | the WireGuard profile of each phone |
| `nearby.go` | answers 404 to what comes from outside the local network |
| `confine.go` | runs another program locked in by the kernel: files with Landlock, network with seccomp |
| `tools.go` | keeps yt-dlp up to date, when it is on |
| `storage.go` | large files and duplicates |
| `messages.go` | the French of every message |

State is in `/state`: `server.json`, `devices.json`, `pairing.json`, `codes.json`, `password.json`, `jobs.json`, `journal.log`, `peers.json`, `friends.json`, `clouds.json`, `webdav.json`,
`invitation.json`, and
`vpn.conf` if you put one. No database.

### The envelope

An envelope is 12 random bytes, then a text sealed with AES-256-GCM under the key of the phone, and bound to what it is for.
`POST /api` carries two, and gets one back:

- the header `X-Order` announces the request: its number, its time, the size of its body. It is checked first, so that the
  server reads nothing, and waits for nothing, on behalf of someone without the key;
- the body holds the operation, bound to that number;
- the answer is bound to it too, so it only fits its own request.

A number already seen is refused. A request more than five minutes off, or older than the server's start, is not carried out:
the answer gives the time, and the phone asks again. That time comes sealed, or anyone on the way could set the phone's clock
and keep an order for later. Pieces of files travel inside the same envelopes, 4 MiB at most, so that proxies that limit
uploads let them pass.

### Pairing

Six digits, shown by the server and typed on the phone. They cannot encrypt anything by themselves: someone listening would try the
million of them. Both sides run CPace, which makes a long key out of a short code:

1. `POST /pair`: the phone sends its share, a point of the curve that depends on the code. The server answers with its own, and a
   number for this exchange. Without pairing mode: 409.
2. `POST /pair/<number>`: the phone sends its name in an envelope sealed with the key it has worked out. If the code was wrong, the
   key is too, and the server answers 401. Otherwise it answers, sealed the same way, with the phone's own key, its number, and who
   it is: a number that never changes, a name, two addresses.

An exchange is good for one try. Five failures, or thirty exchanges begun, turn the mode off.

### Friends

A friend is another server. They meet as a phone does, by `POST /join`, with a code of their own that lasts one hour. Two keys come out of it, one for
each direction, or what one side asks could be sent back to it. The envelopes are the same, on another door, `POST /friends`, where only a dozen
operations exist (`shares.go`). What is shared becomes the places of a `Folders` of its own, so that the same checks as for the phones hold it in.

A phone never speaks to a friend. It names the place "@name/folder", and its server passes the question on.

### Clouds

A cloud is asked the same questions as a friend (`keeper`, in `copies.go`), and its place is named "@/name". So the screens, the copies and the queue are
the same for both. What differs is behind that: a cloud knows numbers, not paths, and each question to it takes a moment. The numbers are remembered for a minute,
the pieces of a film come out of one answer, and small files go four at a time.

### Applications

They are in containers with an agent (`apps/base/agent`), which speaks X11 by itself. One container is made for a program, another holds all the AppImages, or all the programs of Windows, that a
phone puts in its folder: the server copies them there (`addapp`), and the agent finds them. A folder copied with its program gets a note, `.portolan-program`, that says which of its `.exe` to open:
without one, the agent guesses. A screen in memory (Xvfb) has the size of that of the phone, and one window fills
it. The agent waits for X11 to say that something changed, copies the picture from the memory that the two share, and gives it to FFmpeg: H.264, by the graphics card if there is
one, without any picture that waits for the next. The phone says when each has arrived, and no more than four are on their way: a slow connection has fewer
pictures, not older ones. The sound is that of a PulseAudio with no speaker, in AAC.

`GET /stream` opens a WebSocket, with an order in an envelope as `POST /api`. From then on each message is sealed with AES-256-GCM, under two keys that
HMAC-SHA-256 makes from the key of the phone and the number of the order, one for each direction. The nonce is the number of the message, which does not travel: one that is missing, repeated or
out of place opens nothing. The server passes on what the agent and the phone say, without looking at it.

A letter that the keyboard of X11 does not have is lent a key. The phone sends the names of the keys, the places of the fingers as parts of the screen, and the size it wants when it is turned.

## The app (`android/`)

Java, screens built in code. GeckoView for the pages, Media3 for the player, WireGuard's library for the built-in VPN.

A phone can have several servers (`Server.java`). The screens show one of them, the current one. What belongs to a server says so:
each file, folder, favourite and followed download carries its number, so that a film goes on playing and a transfer goes on
when another server is chosen.

GeckoView never tells the app which cookies go with a download. A small built-in extension (`assets/bridge`) remembers the
headers of recent navigations and hands them over. It also notices the videos of a page, and puts the buttons beside them.
They are in the page rather than over it because a page only grants full screen to a real touch of its own.

Which way the browser goes out is `Exits.java`: it sets the proxy of the engine, or turns on the WireGuard of the app (`Vpn.java`). No tab loads
anything before one is chosen (`Tab.wake`). The engine cannot seal what it says to a proxy, so the server gives it a pass, that the
extension shows when asked.

Downloads go to a server, or to the phone itself (`Web.java`, `PhoneTransfers.java`): the only way without a server. A video in
pieces is then put together by Media3 (`VideoMaker.java`), without converting anything. Platforms such as YouTube need yt-dlp, so a
server: its versions for Android are under the GPL, which this project is not.

The terminal is ours too: `Screen.java` works out what the programs draw, and knows nothing of Android, so that it is tested against what real
programs send (`src/test/resources/terminal`, checked with tmux). `TerminalView.java` draws it, `Shell.java` speaks SSH with JSch.

An application is drawn by the video decoder of the phone (`Film.java`), straight to the screen. `AppStream.java` holds the connection, and `RemoteView.java` turns fingers into a mouse. Each
application is a task of Android by itself, so that two can be side by side.

Casting (`Cast.java`) speaks the protocol of the Chromecasts directly, without Google's library: that one is not free software, and needs
Google Play. `test/television.py` stands in for a television, and shows what is said.

uBlock Origin is the real extension, installed from Mozilla on first use. The app refuses any other.
