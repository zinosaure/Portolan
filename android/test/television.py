"""Stands in for a Chromecast: answers its protocol, and fetches what it is told to play."""
import json
import socket
import ssl
import struct
import subprocess
import sys
import threading
import time
import urllib.request

LOG = open(sys.argv[1], "w", buffering=1)
subprocess.run("openssl req -x509 -newkey rsa:2048 -nodes -keyout /tmp/tv.key -out /tmp/tv.crt -days 2 -subj /CN=tv", shell=True, check=True, capture_output=True)
context = ssl.SSLContext(ssl.PROTOCOL_TLS_SERVER)
context.load_cert_chain("/tmp/tv.crt", "/tmp/tv.key")
CONNECTION, HEARTBEAT = "urn:x-cast:com.google.cast.tp.connection", "urn:x-cast:com.google.cast.tp.heartbeat"
CONTROL, MEDIA = "urn:x-cast:com.google.cast.receiver", "urn:x-cast:com.google.cast.media"


def number(value):
    out = b""
    while True:
        out += bytes([value & 127 | (128 if value > 127 else 0)])
        value >>= 7
        if not value:
            return out


def pack(source, to, about, what):
    message = b"\x08\x00"
    for i, text in ((2, source), (3, to), (4, about)):
        message += bytes([i << 3 | 2]) + number(len(text)) + text.encode()
    text = json.dumps(what).encode()
    message += b"\x28\x00\x32" + number(len(text)) + text
    return struct.pack(">I", len(message)) + message


def unpack(message):
    fields, at = {}, 0

    def value():
        nonlocal at
        result = shift = 0
        while True:
            result |= (message[at] & 127) << shift
            at, shift = at + 1, shift + 7
            if message[at - 1] < 128:
                return result
    while at < len(message):
        tag = value()
        if tag & 7:
            size = value()
            fields[tag >> 3] = message[at:at + size].decode()
            at += size
        else:
            value()
    return fields[2], fields[3], fields[4], json.loads(fields[6])


def fetch(media):
    """As the real one: by parts for a file, the list and its pieces for a conversion."""
    try:
        ask = urllib.request.Request(media["contentId"], headers={"Range": "bytes=0-99"} if "mpegURL" not in media["contentType"] else {})
        with urllib.request.urlopen(ask, timeout=60) as answer:
            data, status = answer.read(), answer.status
        if "mpegURL" in media["contentType"]:
            with urllib.request.urlopen(media["contentId"].replace("film.m3u8", "1.ts"), timeout=60) as piece:
                LOG.write(f"piece {len(piece.read()) > 1000}\n")
        LOG.write(f"fetched {status} {len(data)} {media['contentType']}\n")
        for track in media.get("tracks", []):
            with urllib.request.urlopen(track["trackContentId"], timeout=20) as text:
                LOG.write(f"subtitles {text.read().decode()[:60]!r}\n")
        return True
    except Exception as e:
        LOG.write(f"not fetched {e}\n")
        return False


def serve(client):
    state = {"state": "PLAYING", "at": 0.0, "since": time.time(), "media": None, "level": 0.5}
    here = lambda: state["at"] + (time.time() - state["since"] if state["state"] == "PLAYING" else 0)

    def receiver(running=True):
        applications = [{"appId": "CC1AD845", "transportId": "web-1", "sessionId": "session-1"}] if running else []
        return pack("receiver-0", "sender-0", CONTROL, {"type": "RECEIVER_STATUS", "status": {"applications": applications, "volume": {"level": state["level"]}}})

    def media():
        return pack("web-1", "*", MEDIA, {"type": "MEDIA_STATUS", "status": [{"mediaSessionId": 7, "playerState": state["state"], "currentTime": here(), "media": state["media"]}]})
    while True:
        head = client.recv(4)
        if not head:
            return
        size, message = struct.unpack(">I", head)[0], b""
        while len(message) < size:
            message += client.recv(size - len(message))
        source, to, about, what = unpack(message)
        kind = what["type"]
        if about != HEARTBEAT:
            LOG.write(f"{to} {kind} {what.get('currentTime', '')} {what.get('volume', {}).get('level', '')}\n")
        if kind == "PING":
            client.sendall(pack(to, source, HEARTBEAT, {"type": "PONG"}))
        elif kind == "LAUNCH":
            client.sendall(receiver(False))
            time.sleep(1)
            client.sendall(receiver())
        elif kind == "LOAD":
            state.update(media=what["media"], at=what["currentTime"], since=time.time())
            fine = fetch(what["media"])
            client.sendall(media() if fine else pack("web-1", "*", MEDIA, {"type": "LOAD_FAILED"}))
        elif kind in ("PLAY", "PAUSE", "SEEK", "GET_STATUS"):
            state.update(at=what["currentTime"] if kind == "SEEK" else here(), since=time.time(),
                         state={"PLAY": "PLAYING", "PAUSE": "PAUSED"}.get(kind, state["state"]))
            client.sendall(media())
        elif kind == "SET_VOLUME":
            state["level"] = what["volume"]["level"]
            client.sendall(receiver())
        elif kind == "STOP":
            client.sendall(receiver(False))


server = socket.create_server(("0.0.0.0", 8009))
while True:
    client, _ = server.accept()
    try:
        client = context.wrap_socket(client, server_side=True)
    except OSError as e:
        LOG.write(f"no TLS: {e}\n")
        continue
    threading.Thread(target=serve, args=(client,), daemon=True).start()
