# Install, update, commands

## With the script

`./launch.sh` starts Portolan. The first time it writes two files, which are yours from then on:

- `.env`: the settings, explained in [.env.example](../.env.example);
- `docker-compose.override.yaml`: [your folders](folders.md).

After changing one of them, run it again. With `--build`, the image is made from the sources instead of downloaded.

## By hand

```sh
cp .env.example .env                 # then change it: PUID, PGID and PORTOLAN_LOCAL at least
mkdir .data && chmod 700 .data
docker compose up -d
docker exec portolan portolan password
```

The page is then at <http://127.0.0.1:8097/active/pairing>, from the server itself. From another computer:
`ssh -L 8097:127.0.0.1:8097 your-server`, then the same address. Or set `PORTOLAN_PAGE_ADDRESS` to the address of the
server on your local network.

## Update

```sh
git pull && ./launch.sh
```

Downloads in progress stop for a moment and go on by themselves.

The app updates by itself, on its own side: when it is opened, it looks at the [releases](https://github.com/zinosaure/Portolan/releases) once a day at most, and says so on its home. The two need
not have the same number, but keep them close.

**While developing**, `./release.sh dev` makes an image whose server offers its own app to the phones, so that a change can be tried before anything is published.

## Commands

`docker exec portolan portolan <command>`, or `docker exec -it` for a QR code in colour:

| Command | What it does |
| --- | --- |
| `password` | a new password for the pairing page, unless `PORTOLAN_PASSWORD` gives it |
| `pair` | turns pairing mode on, without the page: the code, the addresses, and the same as a code to scan |
| `list` | the paired phones |
| `revoke <id>` | removes one |
| `code` | a new key for the one-time codes of protected folders |

## What it needs

- Linux, on a 64-bit PC (x86-64). ARM is not ready yet.
- Kernel 5.13 or later for archives and videos, 6.7 or later for the video platforms: see [SECURITY.md](../SECURITY.md).
- 2 GB of memory at most, far less most of the time. A graphics card with VA-API (Intel, AMD) makes the conversion of films far quicker.
