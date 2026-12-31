# Changelog

All notable changes to Portolan are written here, for those who use it. The format follows
[Keep a Changelog](https://keepachangelog.com/en/1.1.0/), and versions follow [Semantic Versioning](https://semver.org).

## [Unreleased]

### Changed

- The image of the server comes from Docker Hub. It is still on GitHub too: `PORTOLAN_IMAGE` in `.env`.

## [0.1.14] - 2026-12-31

First version.

### Added

- Browser with tabs, private tabs, favourites, history and uBlock Origin, whose downloads are done by the server: pause, resume,
  choice of the folder, notifications.
- Videos and sounds of a page: download the video or only its sound, small window, full screen. Video platforms if the owner of the server
  turns them on.
- File explorer: search, sort, rename, move, copy, duplicate, zip, extract, trash, properties, exchange with the
  phone, sharing from other apps. Hidden files too, once the owner of the server allows them (`PORTOLAN_HIDDEN`).
- Favourites on the home: folders, files and pages, with the names you give them, in folders if you like.
- Without any server: files, videos sent in pieces and their sound alone are saved on the phone, with progress and resuming.
- Storage: how full each disk is and of which kind (NVMe, SATA, USB...), large files, duplicates.
- Player for films and music, with subtitles, conversion by the server, small window, and resuming where one stopped.
- Pairing with a six-digit code, typed or scanned, from a page of the server. That page also installs the app, removes phones and
  sets up the one-time codes. Its password is yours, or made for you, and it
  answers 404 outside the local network.
- Several servers on one phone, each with a local and a public address.
- Folders protected by a one-time code.
- Updates of the app, found on GitHub once a day at most and shown on the home, or looked for from its settings. How far the download is shows, and it can be stopped.
- Three looks, light and dark. English and French.
- One trash for every folder, emptied after the days you set. Deleting takes no time: what is deleted stays on its disk until then.
- Moving takes no time within a disk. From one disk to another, both work at once, and nothing is read twice unless something was cut.
- Friends: two servers show each other chosen folders, to read only, to add files, or to change them. Films play from there, copies are done by the servers.
- Clouds: a kDrive, or anything that speaks WebDAV such as Nextcloud or a Synology box, beside your folders and on the home, to look at, to copy to and from, and to change. Downloads can go straight to
  them. Your server keeps the token or the password, the phones never have it.
- Applications of your computer, each alone on the screen of the phone, with its sound: Visual Studio Code, AppImages, and programs made for Windows, with Wine or Proton and the 3D of the graphics card.
  They are added from the files, and stay open when you leave. See docs/apps.md.
- A small button that goes from any part of the app to any other. It is put where you like along the edges, and hardly seen when it is not used.
- Transfers: what goes to the server, to the phone and back, with its progress. Files go to the folder of the phone you choose.
- Several files of a page at once ("Index of" pages and others): each kind of file has its box, and they all go to one folder. Folders too, with all that is below them. The site can be asked about the links that
  do not say what they lead to.
- A terminal on your computer, over SSH, at home or through your VPN: from the home screen, or in any folder. The password is typed once, then
  the lock of the phone opens it. Several tabs if you like. A key of the phone works too. Commands are pasted one or many at a time, seen before they
  run, and what is on the screen is chosen with the finger. Those you use often, scripts and texts too, are kept in its menu.
- Cast to a TV (Chromecast) from the player, converted by the server when the TV cannot read the file. The phone is the remote control.
- What a page plays shows among the media of Android, and goes on behind the other apps.
- A choice of VPN when the browser opens: none, your home by WireGuard, or a country through Gluetun, of which you can have several. The downloads go the same way, and
  nothing goes out by another one when a VPN stops. WireGuard and Gluetun can both come with the server.
