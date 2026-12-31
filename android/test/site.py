"""A site whose files are only served to a logged-in visitor. The page is one big link, easy to tap."""
import os
import secrets
import subprocess
import tempfile
import time
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from pathlib import Path
from urllib.parse import parse_qs, urlparse

TOKEN = secrets.token_hex(8)
RELEASE = Path(os.environ["PORTOLAN_APP"]) / "release.json"
CONTENT = b"reserved to members\n" * 5000

# A video as many sites send it: two qualities, each a list of pieces, fed to the player by a script.
HLS = Path(tempfile.mkdtemp())
subprocess.run(["ffmpeg", "-loglevel", "error", "-f", "lavfi", "-i", "testsrc2=s=640x360:r=15:d=60", "-f", "lavfi", "-i", "sine=440:d=60",
                "-map", "0:v", "-map", "1:a", "-map", "0:v", "-map", "1:a", "-c:v", "libx264", "-preset", "ultrafast", "-pix_fmt", "yuv420p", "-g", "30",
                "-s:v:1", "320x180", "-c:a", "aac", "-f", "hls", "-hls_playlist_type", "vod", "-hls_time", "4", "-hls_segment_type", "fmp4",
                "-hls_fmp4_init_filename", "init.mp4", "-master_pl_name", "all.m3u8", "-var_stream_map", "v:0,a:0 v:1,a:1", "%v/list.m3u8"], cwd=HLS, check=True)
# The advert before it: a plain file, in the same player.
subprocess.run(["ffmpeg", "-loglevel", "error", "-f", "lavfi", "-i", "testsrc2=s=640x360:r=25:d=14,noise=alls=40:allf=t", "-f", "lavfi", "-i", "sine=880:d=14",
                "-c:v", "libx264", "-preset", "ultrafast", "-pix_fmt", "yuv420p", "-c:a", "aac", "-movflags", "+faststart", "before.mp4"], cwd=HLS, check=True)
subprocess.run(["ffmpeg", "-loglevel", "error", "-f", "lavfi", "-i", "sine=330:d=40", "-b:a", "128k", "song.mp3"], cwd=HLS, check=True)
WATCH = """<title>Le grand film</title><meta name=viewport content="width=device-width"><body style="margin:0">
<video id=v style="width:100vw;height:80vh;background:#246"></video><script>
const text = async (url) => (await fetch(url)).text(), bytes = async (url) => (await fetch(url)).arrayBuffer();
v.onclick = async () => {
  const all = await text("/hls/all.m3u8"), first = "/hls/" + all.split("\\n").find((line) => line && !line.startsWith("#"));
  const list = await text(first), base = first.replace("list.m3u8", ""), source = new MediaSource();
  v.src = URL.createObjectURL(source);
  v.play();
  await new Promise((done) => (source.onsourceopen = done));
  const kind = all.match(/CODECS="([^"]+)"/)[1], buffer = source.addSourceBuffer(`video/mp4; codecs="${kind}"`);
  const pieces = [list.match(/URI="([^"]+)"/)[1], ...list.split("\\n").filter((line) => line && !line.startsWith("#"))];
  for (const piece of pieces) {
    buffer.appendBuffer(await bytes(base + piece));
    await new Promise((done) => (buffer.onupdateend = done));
  }
  source.endOfStream();
};
</script>"""
# Its lists do not say what they are: neither their name nor their type.
ADVERT = WATCH.replace("v.onclick = async () => {", """v.onclick = () => {
  v.src = "/before.mp4";
  v.play();
  v.onclick = null;
  v.onended = film;
};
const film = async () => {
  v.onended = null;""").replace("Le grand film", "Après la pub").replace("/hls/", "/film/").replace(".m3u8", ".txt")


class Site(BaseHTTPRequestHandler):
    def reply(self, status, body=b"", **headers):
        self.send_response(status)
        for name, value in headers.items():
            self.send_header(name.replace("_", "-"), value)
        self.send_header("Content-Length", str(len(body)))
        self.end_headers()
        self.wfile.write(body)

    def do_POST(self):
        """Not the server the app looks for."""
        self.reply(501)

    def do_GET(self):
        url = urlparse(self.path)
        if url.path == "/login":  # HttpOnly: page scripts cannot read it
            to = parse_qs(url.query)["to"][0]
            self.reply(302, Location=f"/page?to={to}", Set_Cookie=f"session={TOKEN}; HttpOnly; Path=/")
        elif url.path == "/page":
            to = parse_qs(url.query)["to"][0]
            attribute = "download" if to == "/plain.txt" else ""
            self.reply(200, f"""<meta name=viewport content="width=device-width"><body style="margin:0">
                <a {attribute} href="{to}" style="display:block;height:100vh;background:#8cf">file</a>""".encode(),
                Content_Type="text/html")
        elif url.path == "/releases/latest" and RELEASE.exists():  # GitHub, once something is published
            self.reply(200, RELEASE.read_bytes(), Content_Type="application/json")
        elif url.path == "/portolan-9.9.0.apk":
            whole = (RELEASE.parent / "portolan.apk").read_bytes()
            self.send_response(200)
            self.send_header("Content-Length", str(len(whole)))
            self.end_headers()
            piece = len(whole) // 20 + 1
            for i in range(20):  # slowly, and still for a moment: the screen is only read when nothing moves
                self.wfile.write(whole[i * piece:(i + 1) * piece])
                time.sleep(9 if i == 9 else 0.3)
        elif url.path == "/list/":
            rows = "".join(f'<tr><td><a href="{name}">{name}</a></td><td align="right">2026-12-0{i + 1} 10:00  </td><td align="right"> 98K</td></tr>'
                           for i, name in enumerate(("part%201.bin", "part%202.bin", "part%203.bin", "part%204.bin", "note.txt", "sub/")))
            self.reply(200, f"""<title>Index of /list</title><h1>Index of /list</h1><table><tr><th><a href="?C=N;O=D">Name</a></th></tr>
                <tr><td><a href="/">Parent Directory</a></td></tr>{rows}</table>""".encode(), Content_Type="text/html")
        elif url.path in ("/list/sub/", "/list/sub/deep/"):  # the second leads back to itself
            names = ("inner.bin", "deep/", "/list/", "missing/") if url.path == "/list/sub/" else ("last%20one.bin", "../deep/", "?C=N")
            self.reply(200, f"<title>Index of {url.path}</title><h1>Index of {url.path}</h1><pre>{''.join(f'<a href=%s>%s</a> 98K<br>' % (n, n) for n in names)}</pre>".encode(),
                       Content_Type="text/html")
        elif url.path == "/list/sub/missing/":
            self.reply(404)
        elif url.path == "/whoami":
            known = f"session={TOKEN}" in (self.headers["Cookie"] or "")
            self.reply(200, f"<title>{'member' if known else 'stranger'}</title>{'member' if known else 'stranger'}".encode(),
                       Content_Type="text/html")
        elif url.path == "/new-tab":
            self.reply(200, b"""<title>opener</title><meta name=viewport content="width=device-width"><body style="margin:0">
                <a target=_blank href="/whoami" style="display:block;height:100vh">open</a>""", Content_Type="text/html")
        elif url.path == "/form":
            self.reply(200, b"""<title>form</title><meta name=viewport content="width=device-width"><body style="margin:0">
                <select style="width:100vw;height:80vh" onchange="document.title='chose '+value">
                <option>apple<option>banana</select>""", Content_Type="text/html")
        elif url.path == "/fruits":
            self.reply(200, b"<title>fruits</title>apple banana apple", Content_Type="text/html")
        elif url.path == "/full":
            self.reply(200, b"""<title>full</title><meta name=viewport content="width=device-width"><body style="margin:0">
                <div style="height:100vh" onclick="document.documentElement.requestFullscreen()">tap</div>""",
                Content_Type="text/html")
        elif url.path == "/upload":
            self.reply(200, b"""<title>upload</title><meta name=viewport content="width=device-width"><body style="margin:0">
                <input type=file style="width:100vw;height:90vh" onchange="document.title=files[0].name+' '+files[0].size">""",
                Content_Type="text/html")
        elif url.path == "/links":  # that do not say what they lead to
            self.reply(200, b"""<title>links</title><meta name=viewport content="width=device-width">
                <p><a href="/get?id=7">Download</a> <a href="/get?id=8">Listen</a> <a href="/whoami">About us</a> <a href="/logout?now">Log out</a>""", Content_Type="text/html")
        elif url.path == "/get":
            seven = url.query == "id=7"
            self.reply(200, CONTENT, Content_Type="application/octet-stream" if seven else "audio/mpeg",
                       Content_Disposition='attachment; filename="seven.zip"' if seven else "inline")
        elif url.path == "/music":
            self.reply(200, b"""<title>A song</title><meta name=viewport content="width=device-width"><body style="margin:0">
                <audio id=a src="/song.mp3"></audio><div style="height:100vh" onclick="a.play()">play</div>""", Content_Type="text/html")
        elif url.path == "/song.mp3":
            self.reply(200, (HLS / "song.mp3").read_bytes(), Content_Type="audio/mpeg")
        elif url.path == "/ads":
            self.reply(200, b"""<title>ads</title><meta name=viewport content="width=device-width">
                <img src="https://ad.doubleclick.net/ddm/ad/x.gif">
                <script src="https://pagead2.googlesyndication.com/pagead/js/adsbygoogle.js"></script>""",
                Content_Type="text/html")
        elif f"session={TOKEN}" not in (self.headers["Cookie"] or ""):
            self.reply(403)
        elif url.path == "/watch":
            self.reply(200, WATCH.encode(), Content_Type="text/html")
        elif url.path == "/two-parts":
            self.reply(200, ADVERT.encode(), Content_Type="text/html; charset=utf-8")
        elif url.path == "/before.mp4":
            self.reply(200, (HLS / "before.mp4").read_bytes(), Content_Type="video/mp4")
        elif url.path.startswith("/film/") and ".." not in url.path and (file := HLS / url.path[6:].replace(".txt", ".m3u8")).is_file():
            disguised = url.path.endswith(".txt")
            self.reply(200, file.read_bytes().replace(b".m3u8", b".txt") if disguised else file.read_bytes(),
                       Content_Type="text/plain" if disguised else "application/octet-stream")
        elif url.path.startswith("/hls/") and ".." not in url.path and (HLS / url.path[5:]).is_file():
            self.reply(200, (HLS / url.path[5:]).read_bytes(),
                       Content_Type="application/vnd.apple.mpegurl" if url.path.endswith("m3u8") else "video/mp4")
        elif url.path == "/redirect":
            self.reply(302, Location="/file.zip?key=1")
        elif url.path == "/file.zip":
            self.reply(200, CONTENT, Content_Type="application/zip",
                       Content_Disposition='attachment; filename="film.zip"')
        elif url.path == "/cut.bin":  # hangs up halfway, once, and knows how to go on
            begin = int((self.headers["Range"] or "bytes=0-").removeprefix("bytes=").split("-")[0])
            self.send_response(206 if begin else 200)
            self.send_header("ETag", '"one"')
            self.send_header("Content-Type", "application/octet-stream")
            if begin:
                self.send_header("Content-Range", f"bytes {begin}-{len(CONTENT) - 1}/{len(CONTENT)}")
            self.send_header("Content-Length", str(len(CONTENT) - begin))
            self.end_headers()
            self.wfile.write(CONTENT[begin:] if begin else CONTENT[:40000])
        elif url.path == "/slow.bin":  # seventy seconds
            self.send_response(200)
            self.send_header("Content-Type", "application/octet-stream")
            self.send_header("Content-Length", str(len(CONTENT) * 10))
            self.end_headers()
            for _ in range(10):
                self.wfile.write(CONTENT)
                time.sleep(7)
        elif url.path.startswith(("/list/part", "/list/sub/")):
            self.reply(200, CONTENT + url.path.encode(), Content_Type="application/octet-stream")
        elif url.path == "/films":  # for shots.py: a page as one finds them, whose files take their time
            cards = "".join(f'<a href="/films/{name.replace(" ", "%20")}.mkv"><b>{name}</b><span>{about}</span></a>' for name, about in (
                ("Big Buck Bunny", "10 min · 4K · 1.9 GB"), ("Sintel", "15 min · 4K · 1.4 GB"), ("Tears of Steel", "12 min · 4K · 1.7 GB"),
                ("Cosmos Laundromat", "12 min · 2K · 980 MB"), ("Spring", "8 min · 4K · 1.1 GB")))
            self.reply(200, f"""<title>Open films</title><meta name=viewport content="width=device-width"><style>
                body{{font:17px sans-serif;margin:0;padding:22px;background:#101418;color:#eef}}h1{{font-size:27px;margin:6px 0}}p{{color:#9ab}}
                a{{display:block;background:#1b242c;border-radius:16px;padding:18px;margin:12px 0;color:#eef;text-decoration:none}}
                b{{display:block;font-size:19px;margin-bottom:5px}}span{{color:#8fa3b5}}</style>
                <h1>Open films</h1><p>Free to watch, to keep and to share.</p>{cards}""".encode(), Content_Type="text/html; charset=utf-8")
        elif url.path.startswith("/films/"):
            size = {"B": 1_900_000_000, "S": 1_400_000_000, "T": 1_700_000_000}.get(url.path[7], 980_000_000)
            self.send_response(200)
            self.send_header("Content-Type", "video/x-matroska")
            self.send_header("Content-Disposition", "attachment")
            self.send_header("Content-Length", str(size))
            self.end_headers()
            try:
                for _ in range(size // 2_000_000):
                    self.wfile.write(bytes(2_000_000))
                    time.sleep(0.04 if url.path[7] == "B" else 0.09)
            except OSError:  # cancelled
                pass
        elif url.path == "/plain.txt":
            self.reply(200, CONTENT, Content_Type="text/plain")
        else:
            self.reply(404)


ThreadingHTTPServer(("0.0.0.0", 8000), Site).serve_forever()
