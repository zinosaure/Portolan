# Troubleshooting

Problems that were really met, with how to recognise them. Newest last in each part. If yours is not here, open an
[issue](https://github.com/zinosaure/Portolan/issues).

**Where to start:** `docker logs portolan`, then `docker exec portolan portolan list`.

## Using Portolan

### The app says "The server cannot be reached"

- From the phone's own browser, open `http://<address of the server>:8096/healthz`. It must say `ok`. If not: the phone is
  on another network, or a firewall is in between.
- With the WireGuard app limited to certain apps, Portolan must be one of them. Otherwise the VPN is on and Portolan goes
  around it.
- If the server has moved: its menu in the settings, "Pair again", with the new address.

### The pairing page says "404 page not found"

It only answers inside the local network, and `docker logs portolan` says why it refused. Open it with the address of the server,
such as `http://192.168.0.10:8097/active/pairing`, not through a proxy nor with a public name. A name of your own that leads to a
local address works once it is in `PORTOLAN_LOCAL`.

### Pairing: "No answer at this address"

The phone is on another network, or the address is that of the pairing page: phones use port **8096**, the page 8097.

### Pairing: "This server is not in pairing mode"

The code is more than five minutes old, was used already, or was typed wrong five times. Open `/active/pairing` again.

### The app says "The server does not know this phone any more"

The phone was removed from the server's page, or the server lost its data folder. Pair it again.

### The terminal: "No answer"

SSH has to be on on the computer (`systemctl status ssh`), and the phone at home or on your VPN. If it worked before, a tool such as
fail2ban may have banned the phone after wrong passwords: `sudo fail2ban-client status sshd`.

### The terminal: "This phone cannot check the only key that this machine has"

The machine only has an Ed25519 key, which the SSH library of the app cannot check on Android. `sudo ssh-keygen -A` makes the others, and takes none away;
then restart SSH.

### The terminal: "The machine would refuse the key"

SSH ignores the keys of an account whose folder, or `.ssh`, can be changed by others. On the computer:
`chmod go-w ~ ~/.ssh ~/.ssh/authorized_keys`

### The VPN tile: "the server does not answer through it"

WireGuard never says that nobody answers. Check that the port is forwarded **in UDP**, and that `WIREGUARD_ADDRESS` leads to your home. From
inside your home, many routers do not let a phone reach their own public address: try with the mobile network.

### Gluetun: "does not connect"

`docker logs portolan-gluetun` says why. Most often the key is used elsewhere at the same time, or the account has no server in that country.

### Casting: "No TV found"

- The phone has to be on the same Wi-Fi as the TV. Some routers keep their devices from seeing each other ("client isolation"), and guest
  networks always do.
- A VPN on the phone hides the local network, even the one of your home: turn it off, or type the address of the TV, which its
  settings show.

### Casting: "could not play this"

The TV fetches the film from `PORTOLAN_LOCAL`: it has to be an address of the local network that the TV can reach, with port 8096.

### The button downloads the advert, not the film

Fixed in 0.1.2: what plays is recognised by how long it lasts. If it still happens, start the film itself, then open the menu of the
browser, "Videos found": each one is listed with its length.

### A folder does not appear

Portolan leaves out what it cannot write to: `ls -ld` the folder, and compare with `PUID` and `PGID` in `.env`. A disk that
is not mounted looks the same, on purpose.

### After pairing, downloads go nowhere: "not enough space left on this disk"

10 GB are always kept free, since the system disk is often the one that receives.

### Extracting fails with "landlock" in the log

The kernel is older than 5.13, or has Landlock turned off (`cat /sys/kernel/security/lsm`). Portolan refuses to run 7-Zip
without it rather than run it unconfined.

### A film plays without VPN, then stops

A proxy such as Cloudflare limits video. Use the VPN, or a lower quality.

### "no sound", "no video recognised", "under a digital lock"

The first two depend on the site. The last one is final: Portolan does not touch DRM.

### An application says "It stopped as soon as it began"

What it says is in the journal of its container: `docker logs portolan-appimage`, or `portolan-windows`, `portolan-vscode`. A program made for Windows may need more than Wine has: try Proton, see
[docs/apps.md](docs/apps.md). An installer begins and ends well, but what it installs is not found afterwards.

### An application opens at home, and not from elsewhere

The proxy does not let WebSockets by. In Nginx Proxy Manager: the host, "Websockets Support".

### A program made for Windows asks for `ntdll.dll`, or for `wine32`

It is one of 32 bits. The Wine of the image only runs those of 64 bits: Proton runs both.

### A cloud refuses, and the app does not say why

`docker logs portolan` has all of its answer.

### A transfer says "The server failed during this job"

It is a mistake of Portolan, that the other transfers did not suffer from. `docker logs portolan` has where it happened, after "a job went wrong": please open an issue with it.

## Working on Portolan

### Every form of the pairing page answers 403

"Sec-Fetch-Site is missing, and Origin does not match Host". The page said `Referrer-Policy: no-referrer`, so the browser sent
`Origin: null`. It must be `same-origin`. The Go tests did not see it: only a browser did.

### The texts of the built-in extension are missing from the APK

Android leaves out of the APK every asset folder whose name begins with `_`, so `_locales` too. `ignoreAssetsPattern` in
`app/build.gradle` brings it back.

### `No signature of method: java.lang.String.call()` when building

A variable named `release` in `build.gradle` hides Gradle's own `release(37)`.

### 7-Zip's archive does not open in the Dockerfile

The `tar` of busybox does not read `.tar.xz` made with its options: `xz -dc | tar`.

### A program works alone and fails when confined

`EAFNOSUPPORT`: it wanted a socket. `Permission denied` on a file: it needs one more folder, to add in `becomeConfined`
(`confine.go`), read-only and as narrow as possible. `strace` does not work on it: run it by hand in the image to see what
it opens.

### Films are not converted, and nothing in the log says why

FFmpeg is older than version 6: it does not know the `fd` protocol, by which it is handed a file already open. The image has a
recent one; this happened in the test container, on an older Debian.

### Icons drawn over the texts of a menu, on a Samsung

Android's own menus are drawn by each maker. That is why every menu is a `Sheet`.

### Conversion test: a data race, once in a while

The test touched the session without its lock while the server was tending it. The server was right.

### "Pool overlaps with other one on this address space"

Another test network still holds `10.0.2.0/24`: `docker network ls`, then remove the one that was left behind.

### A program with 3D shows its first picture, then nothing (Wine, Proton)

It waits for the screen to say that a picture was shown, and there is no screen. `VK_KHR_present_wait` is hidden from it by a small layer of Vulkan (`apps/windows/nowait.c`). To see whether it is
that: `docker top`, and all the threads of DXVK are asleep.

### 3D is four times slower than the card allows

One thread, "WSI swapchain q", takes a whole processor: Mesa 25.0 copies the pictures from memory that is slow to read. Mesa 26 does not, hence the backports in `apps/base/Dockerfile`.

### No sound on the phone, and "work failed to complete: 14" in its journal

The description of the sound (`csd-0`) was a part of a larger array. MediaCodec takes the array from its beginning: it has to be a copy.

### `am start -W` never comes back, in the tests

It waits for an activity to be drawn, and one that only comes to the front from another task is not drawn again. Without `-W`, then wait for something on the screen.

### LibreOffice opens and closes at once, the first time

It ends with 81, which means "begin me again": its own launcher does, an AppImage does not. `apps/appimage/begin.sh` does it.

### A job goes well, but fails if it was waiting when the server started

It began before something that it uses was set. `manager.Begin()` comes last in `serve()`: what a job needs goes above it. The other tests make their queue by themselves and do not see it, only
`TestQueueOfAServerThatStarts` does.
