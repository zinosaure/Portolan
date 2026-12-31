<img src="docs/images/logo.svg" alt="" width="96" align="right">

# Portolan

**Your home server, in your pocket.** An Android app, and a small server you run at home.

[![Release](https://img.shields.io/github/v/release/zinosaure/Portolan?color=4f46e5)](https://github.com/zinosaure/Portolan/releases)
[![Licence](https://img.shields.io/badge/licence-MIT-4f46e5)](LICENSE)
[![Buy me a coffee](https://img.shields.io/badge/Buy%20me%20a%20coffee-FFDD00?logo=buymeacoffee&logoColor=black)](https://buymeacoffee.com/zinosaure)

You are on the bus, and find a film of 2 GB that you want to keep. Tap it, and put the phone away: **your computer at home downloads it**, not your phone.
Tonight it is on your disk. You watch it on the television, and the phone is the remote control.

<p>
<img src="docs/images/home.png" alt="The home: what was being watched, a download under way, the disks" width="19%">
<img src="docs/images/download.png" alt="A file of a page, about to be downloaded by the server" width="19%">
<img src="docs/images/transfers.png" alt="Three downloads, with their speed and the time left" width="19%">
<img src="docs/images/files.png" alt="A folder of the server" width="19%">
<img src="docs/images/terminal.png" alt="The terminal, and the commands one keeps" width="19%">
</p>

No account, no subscription, and nobody in the middle: the app talks to your server, and to nothing of ours.

## Why Portolan?

To use the computer at home from elsewhere, the usual way is a remote desktop, such as RDP or VNC. It brings the whole screen of the computer to the phone, for a small thing most of the
time: looking into a folder, starting one program, downloading a file. That screen was made for a mouse and a large display, and each movement travels there and back.

Portolan works the other way round. You browse, sort and choose **on the phone**, in an app made for a thumb. **The computer does the work**, where the files, the fast connection and the power are.

| You want to | With a remote desktop | With Portolan |
| --- | --- | --- |
| download a file to the computer | open the desktop, then its browser, sign in, find the page again | tap it in the browser of the phone, where you are signed in already |
| look after your files | aim at small windows | a list under your thumb, or a terminal over SSH |
| watch your films and series, listen to your music | the picture of a screen, sent as well as the connection allows | the film or the song itself, with its subtitles, or converted to suit the connection |
| use one program of the computer | open the whole desktop around it | [open that program alone](docs/apps.md) |

**What you gain**

- **It bears a poor connection.** On a journey, where the internet crawls and a remote desktop lags, a list of files or the order to download one weighs next to nothing.
- **Your phone rests.** A download uses the connection of your home, not your data plan. It fills neither the memory of the phone nor its battery, and goes on once it is in your pocket.
- **Your own library goes with you.** The films, series and music on your disks play on the phone, wherever you are, and pick up where you stopped. Music goes on with the screen off.
  At home, a film goes to the television.
- **That library fills up in one gesture**: from the page straight to the right folder of your server.
- **It keeps your other home servers going.** Take [GameFlex](https://github.com/zinosaure/gameflex), by the same author, which plays the games of your computer from anywhere: with Portolan you
  put a new game in its folder, extract it, move it to another disk or make room, all from the phone. The same goes for Jellyfin, Immich, and whatever reads a folder of yours.
- **The computer needs no screen, and nobody loses theirs.** A small server without any desktop will do. On a computer that someone is using, nothing moves under their hands.
- **You give only what you choose**: some folders, and not the whole computer. A lost phone is removed in one tap.
- **The power stays within reach**: Visual Studio Code, programs made for Windows, and all that a phone cannot run. Only the program you asked for is shown, the size of the screen, and
  several can be open side by side.

This is how Portolan began. Its author used a remote desktop, and it was not up to it: it gave the whole computer, but with a poor picture, at the mercy of the connection, and finding or
downloading a file was a chore. What was missing was not a screen further away. It was an app.

> **Early days.** Portolan is used every day by its author, and by hardly anyone else yet. Keep a backup of the folders you give it, and
> [tell what goes wrong](https://github.com/zinosaure/Portolan/issues).

## What it does

**Browse, and download at home**

- A real browser, on Firefox's engine: tabs, private tabs, favourites, history, and uBlock Origin.
- What you tap is fetched by the server, with your session, into the folder you chose. It resumes after a cut, and goes on with the phone turned off.
- The video of a page, or only its sound. All the files of an "Index of" page at once, with its folders.
- Your choice of [VPN](docs/vpn.md) when the browser opens: none, your home (WireGuard), or a country (Gluetun). The downloads go the same way.

**Look after your files**

- Search, sort, rename, move, copy, zip and extract (RAR and 7z too). A trash that forgives, large files and duplicates.
- From the phone to the server and back, and from any app that shares files.
- Folders behind a one-time code, from any authenticator app.
- Your [clouds](docs/clouds.md) beside your disks: kDrive, and all those that speak WebDAV, such as Nextcloud or a Synology box. Copy both ways, or download straight to them.

**Watch and listen**

- The films, series and music of your disks play as they come, with subtitles, and pick up where you stopped.
- Music goes on behind the other apps and with the screen off, with its buttons on the lock screen.
- What the phone cannot read is converted by the server, on its graphics card when there is one.
- On a television, by Chromecast.

**And also**

- [Friends](docs/friends.md): two servers show each other the folders you choose, to look, play and copy, with rights for each.
- A terminal on your computer, over SSH, opened by the lock of the phone. Your own commands are in its menu.
- [One application of the computer](docs/apps.md) by itself, the size of the screen, with its sound: VS Code, a program made for Windows, or yours.

In English and in French, in three looks, light and dark.

## How it works

```mermaid
flowchart LR
    phone["📱 The app"] -- "encrypted with a key<br>of its own" --> server["🏠 Your server<br>(one Docker container)"]
    server --> disks["💾 Your folders"]
    server --> web["🌍 The sites you download from"]
    server -.-> cloud["☁️ Your cloud, if you add one"]
    server -.-> friend["🏠 The server of a friend,<br>if you invite one"]
```

The server is one container, written in Go with its standard library alone. The app has no Google service in it.

## Install

You need a computer that stays on, with Linux on a 64-bit PC and [Docker](https://docs.docker.com/engine/install/), and an Android phone, version 11 or later.

```sh
git clone https://github.com/zinosaure/Portolan.git
cd Portolan
./launch.sh
```

It prints the address of a page, and its password. Open that page on a computer, then:

1. **Install the app**: scan the code of the page with the phone's camera. Android asks whether to trust the file, since it does not come from the Play Store.
2. **Pair the phone**: the page shows six digits, good for five minutes. In the app, "Pair this phone", then type them, or scan the code beside them.

That is all. The phones only see your `Downloads` folder until you [give them others](docs/folders.md). To use it away from home:
[reach your server from outside](docs/remote-access.md).

No server yet? The app is also a browser of its own: files, videos and sounds are then saved on the phone.
It is on the page of the [releases](https://github.com/zinosaure/Portolan/releases).

More: [installing by hand, updating, commands](docs/install.md), and [when something goes wrong](TROUBLESHOOTS.md).

## Is it safe?

A paired phone can read and delete what you share, so this was the first concern, not the last:

- every phone has its own key, and **every exchange is encrypted with it**, even over plain HTTP or through a proxy;
- the server **cannot reach your home network** on behalf of a web page: it refuses every private address;
- it only shows the folders you mount, and what is hidden in them only if you allow it; the programs that open files from the internet run locked in by the kernel.

[SECURITY.md](SECURITY.md) says how, what leaves your home and when, and what remains your job. No outside expert has audited it.

## Questions

**Is there an iPhone app?** No. The app is made for Android, around Firefox's engine.

**Does it run on a Raspberry Pi?** Not yet: the image is for 64-bit PCs (x86-64). It is on the [roadmap](docs/roadmap.md).

**Do I need a domain name, or to open a port?** Not at home, nor through a VPN. Only to reach it from anywhere without one.

**Why is the app so large?** It brings a whole browser engine: about 110 MB.

**Can it download from the video platforms?** That is switched off, and yours to decide: see the [disclaimer](DISCLAIMER.md). It never breaks a digital lock (DRM).

**How do updates come?** The app finds its own on the [releases](https://github.com/zinosaure/Portolan/releases) page and asks you. For the server: `git pull && ./launch.sh`.

## What comes next

Small ARM servers. See the [roadmap](docs/roadmap.md) and the [changelog](CHANGELOG.md).

## Taking part

Bug reports and ideas are welcome in the [issues](https://github.com/zinosaure/Portolan/issues), in English or in French. To change the code, read
[CONTRIBUTING.md](CONTRIBUTING.md) first. Found a security problem? [Say it in private](SECURITY.md#report-a-vulnerability).

Portolan is free and open source. If it is useful to you, you can [buy me a coffee](https://buymeacoffee.com/zinosaure).

## Licence

[MIT](LICENSE). What Portolan relies on keeps its own licences: [THIRD-PARTY-NOTICES.md](THIRD-PARTY-NOTICES.md).

A *portolan* was the chart that sailors used to find their way from port to port.
