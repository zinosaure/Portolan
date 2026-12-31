# Memory

What an assistant, or a newcomer, should know and could not guess from the code. One fact for each entry, with its reason.
A decision that changes is replaced here, and told in [JOURNAL.md](JOURNAL.md).

## Decisions of the owner

- **The name is Portolan, the licence is MIT, for everything** (2026-12-30).
- **The repository stays private until a first release is published and tested.** Its history will be public: nothing
  private may ever enter it.
- **GameFlex's closed code stays out** (its video gateway, streamex, Remote Play). One may be inspired by what the program
  does, never by its sources: "it would be silly to have closed code in one project, and the same in the open in another".
- **Applications of the server** are added from the phone, without touching a setting: one container holds the AppImages, another the programs made for Windows, with Wine or Proton (2026-12-31, which replaces
  "a container for each"). A program that needs more has its own, like VS Code. What was tried with the owner stays installed for them to use.
- **From any part of the app to any other** (2026-12-31): a small button over all the screens, moved with the finger along the edges, faint when it is not used, with a list that opens beside it. The bar of the
  browser only has the address, the tabs and the menu.
- **What a page offers to download is ticked by kinds**, all but texts, HTML, styles and scripts.
- **Pairing is a link and a code**, as in GameFlex: `/active/pairing` shows six digits good for five minutes, the phone types them with
  an address of the server, local or public, at least one of the two (2026-12-30). Scanning is only a shortcut for that.
- **One phone, several servers**, not one for one.
- **The app is useful without a server**: files, videos and sounds are then saved on the phone, and only there (2026-12-30).
- **Secondary buttons are ghosts**: their text alone, without a background or a border. The main one takes the whole width.
- **GitHub and Buy me a coffee are in a footer that is always visible**, on the page and in the settings, as in GameFlex.
- **The terminal will go through SSH, and only on the local address** (at home or through the VPN). The public address will never
  carry it.
- **Portolan stands alone**: its service, its commands and its settings are not those of the stack it was born in.
- **The VPN is chosen when the browser opens**, in a list, since there can be several (2026-12-31): none, WireGuard, each Gluetun and its country. **The downloads always go through the
  one that was chosen** (2026-12-30, which replaces an earlier answer). Both are optional and stand alone: other people must be able to do the same.
- **Between friends, reading only by default**. Three rights, for each folder: read, add, change and delete. Their folders are beside ours in the app, and our server
  asks theirs: a friend knows nothing of our phones. The servers find each other by their public addresses (2026-12-30).
- **Operations have to be fast** (2026-12-30): nothing is copied that can be renamed, nothing is read twice without a reason. The owner had asked for one trash on a disk of
  its own; deleting 54 GB then meant copying them. The trash is still one list, but each disk keeps what was deleted from it, as the
  owner then asked for.
- **Updates of the app come from GitHub once it is published** (2026-12-31). Only the server of someone who develops Portolan offers its own app (`./release.sh dev`). The
  owner's home runs that one.
- **Clouds are beside the folders, like the friends**: kDrive (2026-12-30), then all that speaks WebDAV (2026-12-31). The code that reads it comes from GameFlex, from its public part, with the permission of the
  owner. The token is typed in the app and stays on the server.
- **The icon is two arrows going opposite ways**, white on indigo: from the phone to the server and back. Chosen by the owner,
  drawn for Portolan.
- **Menus rise from the bottom**, but for the list of the floating button, and are arranged by sections, with large icons; every folder above is one tap away.
- **Sliding the bar of the browser changes tab**, from anywhere on it and with a short move.
- **Hidden files can be seen, when the owner of the server allows it** (2026-12-31, on request): never the keys, never by friends.
- **Lists rather than what goes beyond the screen**, and three dots beside each thing for what can be done with it (2026-12-31).
- **Texts are simple**, "vous" in French, without long dashes.
- **Documents live in the repository**, and nowhere else.
- **Two kinds of secrets** (2026-12-30, which replaces an earlier answer): passwords, tokens and keys that exist only once, like the one
  that signs the app, are with the owner's other credentials. What the server makes and keeps for itself is data, and stays
  with the data of the other services, in a folder that asks the phones for a one-time code.
- **The password of the page comes from the settings** (`PORTOLAN_PASSWORD`). The page is for the local network and the VPN only; 8096 is the
  port of the phones, and the only one that may go through a proxy.
- **A version is tried on a real phone before it is published.**

## Facts worth keeping

- Android will ask the developers of apps installed outside the Play Store to register, worldwide, in 2027. The app will
  need it. The Play Store itself would probably refuse an app that downloads from video platforms.
- Google Drive asks for a verification, and a paid security assessment, for full access. rclone has had kDrive since 1.76.
- "RemoteApp" is the name of a feature of Microsoft: not to be used here.
- yt-dlp only lives a few weeks before sites break it: that is why the server fetches it, instead of the image holding it.
  Versions younger than a day are left alone, in case they are withdrawn.
- 7-Zip comes from its own site: the one of Alpine cannot read RAR.
- GeckoView weighs about 90 MB for each architecture, hence one APK for each.
- **The identifier of an upload to kDrive** has from 16 to 36 characters, letters, digits, `_`, `!` and `-`. An upload in pieces has none, and stays open for four hours if nobody cancels it.
- **Wine only has numbers for about seven keys** beyond those of a real keyboard: the letters that a keyboard does not have are lent six keys, in turn.
- **Where programs to try with are published**: Audacity, 7-Zip and Notepad++ on GitHub (a portable Audacity is also at PortableApps), Krita and Kdenlive at KDE, the AppImages of LibreOffice at
  `appimages.libreitalia.org`.
