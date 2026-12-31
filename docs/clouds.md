# Clouds

A cloud can be beside your folders in the app: a **kDrive** (Infomaniak), whatever its offer, or anything that speaks **WebDAV**, such as Nextcloud, ownCloud, Koofr, or a Synology or
QNAP box at home. Your server speaks to it: the phones never do, and never have its token or its password.

## Adding a kDrive

1. In the app: Files, **Clouds**, "Add a cloud", kDrive.
2. Open [the page of the tokens](https://manager.infomaniak.com/v3/ng/profile/user/token/list) at Infomaniak and create a token for kDrive ("drive").
   Without an end date, it works until you revoke it, or until it has not been used for a year.
3. Copy it, paste it in the app, and choose the kDrive if you have several.

A token for the files only may not say which kDrive it opens. The app then asks for its number: it is in the address of your kDrive on the web, after
`/drive/`.

## Adding a WebDAV

"Add a cloud", WebDAV, then:

- **Address**: that of the site is enough for Nextcloud and ownCloud (`https://cloud.example.org`). Others give one that is longer: Koofr `https://app.koofr.net/dav/Koofr`, a Synology
  `https://its-name:5006` once its *WebDAV Server* package is installed. It begins with `https`, but for a box of your own network or of a VPN such as Tailscale, where `http` works too.
- **User name** and **password**. Nextcloud and others can make a password for one application alone: use such a one, which can be taken back by itself. It is needed when the account asks for a second factor.

A few things differ from a kDrive, because of what WebDAV is:

- **What is deleted may be so for good.** Nextcloud has a trash, many others have none, and none says so: the app asks each time.
- A large file goes up in one piece. After a cut, it begins again.
- A search, or the size of a folder, reads the folders one by one: it takes longer, and stops after fifteen seconds with what it has found.
- Some do not say how full they are: there is no gauge then.

## What you can do there

- Look, search (from three letters on), play films and music, open pictures and texts.
- **Copy both ways**, between the cloud and your folders. Your server does it, and goes on with the phone turned off. A large file goes up in pieces, several at a time. A cut or
  a pause only delays them. If the server itself restarts, the file under way begins again, and those already there stay.
- **Download straight to it**: choose the cloud when the app asks where. The file first comes to your server whole, in a hidden folder of the disk that has the most room, then
  goes up, and leaves nothing there. If the cloud does not answer, it waits there, and is not downloaded twice.
- Send files from the phone.
- New folder, rename, move and copy inside the cloud, which does it by itself: at once on a kDrive, while some WebDAV boxes take as long as for any copy.
- Delete: on a kDrive it goes to **the trash of the cloud**, not to that of Portolan. How long it stays there depends on your offer.

Not possible from the cloud: converting a film that the phone cannot read, casting to a TV, compressing and extracting. Copy to your folders first.

## The token, the password

They are in `.data/clouds.json` and `.data/webdav.json`, which only the account of the server can read, and are never sent back to a phone. The token of a kDrive goes to `infomaniak.com` and nowhere else, a password only to
the address you gave with it. Whoever has them can read and change the files of that cloud: if your server is stolen, revoke them there.

When one was revoked or has changed, the cloud says so in Files. "Give it a new token", or a new password, keeps its place and your favourites.
