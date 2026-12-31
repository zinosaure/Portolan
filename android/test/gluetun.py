"""A Gluetun as the server sees it: the settings of its VPN, and a proxy. Whatever the name, the proxy leads to the site of the tests."""
import json
import select
import socket
import sys
import threading
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from pathlib import Path

LISTS = Path("/tmp/harbour/gluetun/servers")
LISTS.mkdir(parents=True, exist_ok=True)
LISTS.joinpath("protonvpn.json").write_text(json.dumps({"version": 4, "servers": [
    {"vpn": "wireguard", "country": name} for name in ("Switzerland", "France", "Spain", "Japan", "France")] + [{"vpn": "openvpn", "country": "Peru"}]}))
now = {"country": "france", "address": 1}


def say(*what):
    print(*what, file=sys.stderr, flush=True)


class Control(BaseHTTPRequestHandler):
    def reply(self, status, **answer):
        body = json.dumps(answer).encode()
        self.send_response(status)
        self.send_header("Content-Length", str(len(body)))
        self.end_headers()
        self.wfile.write(body)

    def do_GET(self):
        if self.headers["X-API-Key"] != "sesame":
            self.reply(401)
        elif self.path == "/v1/publicip/ip":
            self.reply(200, public_ip=f"198.51.100.{now['address']}")
        else:
            self.reply(200, type="wireguard", provider={"name": "protonvpn", "server_selection": {"countries": [now["country"]]}})

    def do_PUT(self):
        asked = json.loads(self.rfile.read(int(self.headers["Content-Length"])))["provider"]["server_selection"]["countries"][0]
        now.update(country=asked.lower(), address=now["address"] + 1)
        say("country", asked)
        self.reply(200, outcome="running")

    def log_message(self, *_):
        pass


class Proxy(BaseHTTPRequestHandler):
    def do_CONNECT(self):
        say("CONNECT", self.path)
        with socket.create_connection(("10.0.2.2", 8000)) as site:
            self.send_response(200)
            self.end_headers()
            while True:
                for one in select.select([site, self.connection], [], [])[0]:
                    data = one.recv(65536)
                    if not data:
                        return
                    (self.connection if one is site else site).sendall(data)

    def log_message(self, *_):
        pass


threading.Thread(target=ThreadingHTTPServer(("127.0.0.1", 8005), Control).serve_forever).start()
ThreadingHTTPServer(("127.0.0.1", 8006), Proxy).serve_forever()
