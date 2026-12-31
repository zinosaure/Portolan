"""A box that speaks WebDAV, for clouds.py: one folder, one name, one password."""
import base64
import os
import shutil
import time
from email.utils import formatdate
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from pathlib import Path
from urllib.parse import quote, unquote, urlparse
from xml.sax.saxutils import escape

FOLDER = Path("/tmp/dav")
KEY = "Basic " + base64.b64encode(b"me:sesame").decode()


class Box(BaseHTTPRequestHandler):
    protocol_version = "HTTP/1.1"

    def reply(self, status, body=b""):
        self.send_response(status)
        self.send_header("Content-Length", str(len(body)))
        self.end_headers()
        self.wfile.write(body)

    def handle_all(self):
        sent = self.rfile.read(int(self.headers["Content-Length"] or 0))
        if self.headers["Authorization"] != KEY:
            return self.reply(401)
        at = unquote(self.path).strip("/")
        here = FOLDER / at
        if self.command == "MKCOL":
            here.mkdir()
            return self.reply(201)
        if self.command == "PUT":
            here.write_bytes(sent)
            return self.reply(201)
        if not here.exists():
            return self.reply(404)
        if self.command == "PROPFIND":
            if at == "Slow":  # as a large folder is, far away
                time.sleep(15)
            shown = [here] + (sorted(here.iterdir()) if here.is_dir() and self.headers["Depth"] == "1" else [])
            body = '<?xml version="1.0"?><D:multistatus xmlns:D="DAV:">'
            for one in shown:
                about, place = one.stat(), "" if one == FOLDER else str(one.relative_to(FOLDER))
                kind = "<D:resourcetype><D:collection/></D:resourcetype>" if one.is_dir() else f"<D:resourcetype/><D:getcontentlength>{about.st_size}</D:getcontentlength>"
                body += (f"<D:response><D:href>{escape(quote('/' + place))}</D:href><D:propstat><D:prop>{kind}"
                         f"<D:getlastmodified>{formatdate(about.st_mtime, usegmt=True)}</D:getlastmodified></D:prop><D:status>HTTP/1.1 200 OK</D:status></D:propstat></D:response>")
            return self.reply(207, (body + "</D:multistatus>").encode())
        if self.command == "DELETE":
            shutil.rmtree(here) if here.is_dir() else here.unlink()
            return self.reply(204)
        if self.command in ("MOVE", "COPY"):
            to = FOLDER / unquote(urlparse(self.headers["Destination"]).path).strip("/")
            if to.exists():
                return self.reply(412)
            os.rename(here, to) if self.command == "MOVE" else shutil.copy(here, to)
            return self.reply(201)
        self.reply(200, here.read_bytes())

    do_PROPFIND = do_GET = do_PUT = do_MKCOL = do_MOVE = do_COPY = do_DELETE = handle_all


FOLDER.mkdir(exist_ok=True)
ThreadingHTTPServer(("", 8021), Box).serve_forever()
