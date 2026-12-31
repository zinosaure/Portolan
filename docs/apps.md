# Applications of your computer

One program of the computer, alone on the screen of the phone: no desktop around it, the size of the screen, sharp text. The fingers are its mouse, the
keyboard of the phone is its keyboard, and what it plays is heard. Several can be open, side by side if the phone splits its screen.

**The program stays open when you leave it**, at home or because the connection was lost, and you find it as it was. It closes when you quit it
from its menu, when it ends by itself, or after two hours without anyone looking.

They run in containers, which see only the folders you give them. Three come ready to build:

| Name | What it holds |
| --- | --- |
| `vscode` | Visual Studio Code, with its extensions and its terminal |
| `appimage` | the programs that you add as an [AppImage](https://appimage.org), a single file that holds all of it: Krita, LibreOffice, Kdenlive and hundreds of others |
| `windows` | the programs made for Windows that you add, through [Wine](https://www.winehq.org) or Proton |

## Turn them on

Once, on the computer. In `.env`, name those you want, then `./launch.sh`:

```sh
PORTOLAN_APPS=vscode,appimage,windows
```

Their images are then built on your computer: a few minutes, and 1 to 3 GB each. Nothing of them is published with Portolan: each program has its own licence, which is between you and those who make it.

Give them folders in `docker-compose.override.yaml`, as you did for Portolan. The programs find them in `/files`, or on the disk `F:` of Windows:

```yaml
services:
    vscode:
        volumes:
            - /home/me/projects:/files/projects
    windows:
        volumes:
            - /home/me/Documents:/files/Documents
```

**Through a proxy**, the address `/stream` has to let WebSockets by. In Nginx Proxy Manager, it is the switch *Websockets Support* of the host.

**To turn them off**, empty `PORTOLAN_APPS`, or take a name out of it, then `./launch.sh`. What they kept stays in `.data/apps`. Before going back to a version older than 0.1.14, take
`docker-compose.apps.yaml` out of `COMPOSE_FILE` in `.env`, and their folders out of `docker-compose.override.yaml`.

## Add a program, from the phone

1. Have the file on the server: download it with Portolan, for example.
2. In **Files**, touch its three dots, then **Add to the applications**. It is a `.AppImage`, or a `.exe` for Windows: Portolan then asks whether it needs the folder around it, as most do.
   When that folder is one that only holds programs, such as `bin` or `Win64`, the one above goes with it: the question says its name.
3. It is copied, and appears in **Applications**, at the bottom of the home. A tap opens it, once the phone is unlocked.

A program for Windows has to be one that begins as it is, often called *portable*: an installer is a program too, but what it installs is not found afterwards. The first time takes longer, up to a minute.

To take one away, touch its three dots in Applications. Its settings go too, and what was saved in the folder of a program for Windows. The file you added it from stays, and so do the
documents saved in its usual folders (Documents, Desktop...): they are in `.data/apps`, out of reach of the phones. What you want among your files is better saved there: the folders you gave,
the disk F: for Windows.

## Windows: Wine, or Proton

Wine comes with the image, and runs most small programs of 64 bits. **Proton** is the Wine that Valve makes for games: it also runs programs of 32 bits, and turns the 3D of Windows into that of your graphics card. Put
one in `.data/apps/windows/proton`, extracted: a release of [GE-Proton](https://github.com/GloriousEggroll/proton-ge-custom), or any build of Wine with DXVK and VKD3D-Proton in folders beside it. It is used from then on.

Not every program works: [the database of Wine](https://appdb.winehq.org) and [ProtonDB](https://www.protondb.com) say which. Each has a disk `C:` of its own, of about 700 MB, so that none disturbs another.

## With the fingers

| On the phone | In the program |
| --- | --- |
| tap | click |
| slide one finger | the wheel |
| hold | right click |
| hold, then slide | drag, or choose text |
| spread two fingers | look closer: nothing changes in the program |

When a window is larger than the phone, all of it is shown smaller: two fingers then look closer. The phone can be turned, and the program takes the new shape.

The bar above the keyboard has the keys that phones lack: Ctrl, Alt, Escape, Tab, the arrows. Its menu copies what is chosen to the phone, pastes from it, and
sets the size of the text, which counts from the next time the program opens.

## What it costs

A picture is sent only when something changes: a program that waits sends nothing. When the connection is slow, there are fewer pictures rather than late ones.
A graphics card films without tiring the processor: AMD, and Intel when its free driver knows how. With another one, or none, the processor does it. Each container may use 4 GB of memory:
`APPS_MEMORY=8g` in `.env` for more.

## With an image of your own

For a program that is neither, a `Dockerfile` that begins with the image `portolan-apps-base`, installs a program and says how to begin it is enough:

```dockerfile
FROM portolan-apps-base
RUN apt-get update && apt-get install -y --no-install-recommends gimp && rm -rf /var/lib/apt/lists/*
ENV APP_NAME=GIMP APP_COMMAND=gimp
```

Make the folder of its settings yourself first, with the account of `PUID` (`mkdir -p /home/me/gimp/data`): Docker would give it to root, and the program would keep nothing.
Then, in `docker-compose.override.yaml`, a service that takes the rest from those of Portolan, and its name in `PORTOLAN_APPS`:

```yaml
services:
    portolan:
        networks: [gimp]
    gimp:
        extends: { file: docker-compose.apps.yaml, service: app }
        image: portolan-app-gimp
        build:
            context: /home/me/gimp
            additional_contexts: { portolan-apps-base: "service:app" }
        profiles: [gimp]
        networks: [gimp]
        volumes:
            - /home/me/gimp/data:/data
            - /home/me/Pictures:/files/Pictures
networks:
    gimp:
```

The program finds in its environment `APP_SCALE` (2.00 for letters twice as large) and `APP_DPI` (192 then), for those that have to be told.

## Who can do what

- A phone opens an application with its own key, as it does for everything else, and all that is shown and typed is encrypted between it and your server.
  Any paired phone can open them, and see what another one left open.
- The program runs as your account, without any right on the computer but the folders you gave it. **What you can do in it, the one who holds the phone can too**: VS Code
  has a terminal, in its container.
- It can reach the internet, and your local network as any program of the computer can.
