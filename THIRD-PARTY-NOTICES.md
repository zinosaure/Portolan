# Third-party notices

Portolan itself is under the [MIT licence](LICENSE). What it is made with keeps its own.

## In the Docker image

The server is written with the standard library of Go only (BSD-3-Clause, © The Go Authors). The image is Alpine
Linux with these programs, unmodified, which the server starts as separate programs. Their sources are at Alpine
(<https://pkgs.alpinelinux.org>) and at the addresses below.

| Program | Licence | Source |
| --- | --- | --- |
| 7-Zip | LGPL-2.1-or-later, BSD-3-Clause, and the unRAR restriction: its code may not be used to make a RAR archiver | <https://www.7-zip.org> |
| FFmpeg | GPL-2.0-or-later, LGPL-2.1-or-later | <https://ffmpeg.org> |
| Mesa | MIT, SGI-B-2.0, BSL-1.0 | <https://www.mesa3d.org> |
| Python | PSF-2.0 | <https://www.python.org> |
| Deno | MIT | <https://deno.land> |
| libqrencode | LGPL-2.1-or-later | <https://fukuchi.org/works/qrencode> |

With `PORTOLAN_SITES=on`, the server downloads yt-dlp (Unlicense) and yt-dlp-ejs from PyPI. They are not in the image.

## Beside it, if you ask for them

Downloaded from their authors by Docker, and not part of Portolan: [Gluetun](https://github.com/passteque/gluetun) (MIT) and
[linuxserver/wireguard](https://github.com/linuxserver/docker-wireguard) (GPL-3.0-only).

## In the app

The list, with the full texts, is in the app (Settings, Open-source licences) and in
[android/app/src/main/assets/notices.txt](android/app/src/main/assets/notices.txt).

uBlock Origin (GPL-3.0) is not in the app: it is installed from Mozilla's add-on site on first use.
