"""The API of kDrive as the server sees it, over a folder of this machine: the number of a file is that of its inode."""
import json
import os
import re
import shutil
import sys
import threading
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from pathlib import Path
from urllib.parse import parse_qs, urlparse

TOP, TRASH, TOKEN = Path("/tmp/kdrive"), Path("/tmp/kdrive-trash"), Path("/tmp/kdrive-token")
(TOP / "Private").mkdir(parents=True, exist_ok=True)
TRASH.mkdir(exist_ok=True)
TOKEN.write_text("letmein")  # the good one, which a test may change
sessions = {}


def find(number):
    return TOP if number == 1 else next((p for p in TOP.rglob("*") if p.stat().st_ino == number), None)


def told(path):
    about = path.stat()
    return {"id": about.st_ino, "name": path.name, "type": "dir" if path.is_dir() else "file", "size": 0 if path.is_dir() else about.st_size,
            "last_modified_at": int(about.st_mtime), "path": "/" + str(path.relative_to(TOP))}


def free(folder, name):
    stem, dot, extension = name.partition(".")
    count = 1
    while (folder / name).exists():
        count += 1
        name = f"{stem} ({count}){dot}{extension}"
    return folder / name


class Api(BaseHTTPRequestHandler):
    protocol_version = "HTTP/1.1"

    def reply(self, data, status=200, **more):
        body = json.dumps({"result": "success", "data": data, **more} if status == 200 else {"result": "error", "error": {"code": data}}).encode()
        self.send_response(status)
        self.send_header("Content-Length", str(len(body)))
        self.end_headers()
        self.wfile.write(body)

    def save(self, path, content, modified):
        coming = TRASH / f"{threading.get_ident()}.coming"  # it appears whole, as the real one does
        coming.write_bytes(content)
        if modified:
            os.utime(coming, (int(modified), int(modified)))
        coming.rename(path)
        return told(path)

    def handle_one(self, method):
        content = self.rfile.read(int(self.headers["Content-Length"] or 0))
        address = urlparse(self.path)
        query = {name: values[0] for name, values in parse_qs(address.query).items()}

        if self.headers["Authorization"] != "Bearer " + TOKEN.read_text():
            return self.reply("not_authorized", 401)
        if address.path == "/1/accounts":
            return self.reply([{"id": 7}])
        if address.path == "/2/drive":
            return self.reply([{"id": 42, "name": "Family", "size": 3 * 10 ** 12, "used_size": 10 ** 12}, {"id": 43, "name": "Work", "size": 10 ** 12, "used_size": 0}])
        what = re.sub(r"^/[23]/drive/42/?", "", address.path)
        if what == address.path:
            return self.reply("access_denied", 403)
        if what == "":
            return self.reply({"id": 42, "name": "Family", "size": 3 * 10 ** 12, "used_size": 10 ** 12})
        if what == "files/search":
            return self.reply([told(p) for p in find(int(query["directory_id"])).rglob("*") if query["query"].lower() in p.name.lower()])
        if what == "upload":
            return self.reply(self.save(free(find(int(query["directory_id"])), query["file_name"]), content, query.get("last_modified_at")))
        if what == "upload/session/start":
            sessions[str(len(sessions))] = {"order": json.loads(content), "pieces": {}}
            return self.reply({"token": str(len(sessions) - 1), "upload_url": ""})
        if piece := re.fullmatch(r"upload/session/(\d+)/(chunk|finish)", what):
            session = sessions[piece[1]]
            if piece[2] == "chunk":
                session["pieces"][int(query["chunk_number"])] = content
                return self.reply({"status": "ok"})
            order = session["order"]
            whole = b"".join(session["pieces"][i + 1] for i in range(order["total_chunks"]))
            return self.reply({"file": self.save(free(find(order["directory_id"]), order["file_name"]), whole, order.get("last_modified_at"))})
        number, _, what = what.removeprefix("files/").partition("/")
        path = find(int(number))
        order = json.loads(content or "{}")

        if path is None:
            return self.reply("object_not_found", 404)
        if what == "files":
            return self.reply([told(p) for p in sorted(path.iterdir())], has_more=False)
        if what in ("sizes", "count"):
            below = list(path.rglob("*"))
            files = [p for p in below if p.is_file()]
            return self.reply({"size": sum(p.stat().st_size for p in files), "files": len(files), "directories": len(below) - len(files)})
        if what == "directory":
            (path / order["name"]).mkdir()
            return self.reply(told(path / order["name"]))
        if what == "rename":
            if (path.parent / order["name"]).exists():
                return self.reply("conflict_error", 409)
            return self.reply(bool(path.rename(path.parent / order["name"])))
        if method == "DELETE":
            return self.reply({"cancel_id": str(path.rename(free(TRASH, path.name)))})
        if to := re.fullmatch(r"(move|copy)/(\d+)", what):
            target = free(find(int(to[2])), path.name)
            if to[1] == "move":
                path.rename(target)
            elif path.is_dir():
                shutil.copytree(path, target)
            else:
                shutil.copy2(path, target)
            return self.reply({"cancel_id": "x"})
        size = path.stat().st_size  # download
        begin = int((self.headers["Range"] or "bytes=0-")[6:-1])
        self.send_response(206 if begin else 200)
        if begin:
            self.send_header("Content-Range", f"bytes {begin}-{size - 1}/{size}")
        self.send_header("Content-Length", str(size - begin))
        self.end_headers()
        with path.open("rb") as file:
            file.seek(begin)
            shutil.copyfileobj(file, self.wfile)

    def do_GET(self):
        self.handle_one("GET")

    def do_POST(self):
        self.handle_one("POST")

    def do_DELETE(self):
        self.handle_one("DELETE")

    def log_message(self, form, *what):
        print(form % what, file=sys.stderr, flush=True)


ThreadingHTTPServer(("127.0.0.1", 8020), Api).serve_forever()
