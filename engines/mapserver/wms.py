#!/usr/local/bin/python3
"""Dispatch authenticated ADDP requests to the server-owned Mapfile."""
import hmac
import os
from pathlib import Path
import re
from urllib.parse import parse_qsl, urlencode, urlsplit

TOKEN_FILE = Path("/run/addp-mapserver/token")
WMS_PATH = re.compile(r"/wms/(addp-[0-9a-f]{32})")
CAPABILITIES_KEYS = {"SERVICE", "VERSION", "REQUEST"}
MAP_KEYS = CAPABILITIES_KEYS | {"LAYERS", "STYLES", "FORMAT", "SRS", "BBOX", "WIDTH", "HEIGHT"}


def reply(status, body=""):
    print(f"Status: {status}\r\nContent-Type: text/plain\r\nCache-Control: no-store\r\n\r\n{body}", end="")


def main():
    if os.environ.get("REQUEST_METHOD") != "GET":
        reply("405 Method Not Allowed")
        return
    path = urlsplit(os.environ["REQUEST_URI"]).path
    if path == "/health" and not os.environ.get("HTTP_AUTHORIZATION"):
        reply("200 OK", "alive")
        return
    token = TOKEN_FILE.read_bytes().strip()
    authorization = os.environ.get("HTTP_AUTHORIZATION", "").encode()
    if len(token) < 32 or not hmac.compare_digest(authorization, b"Bearer " + token):
        reply("401 Unauthorized")
        return
    if path == "/health":
        reply("200 OK", "addp-mapserver/1")
        return
    match = WMS_PATH.fullmatch(path)
    if not match:
        reply("404 Not Found")
        return
    alias = match.group(1)
    try:
        pairs = parse_qsl(os.environ.get("QUERY_STRING", ""), keep_blank_values=True, strict_parsing=True, max_num_fields=len(MAP_KEYS))
    except ValueError:
        reply("400 Bad Request")
        return
    values = dict(pairs)
    operation = values.get("REQUEST")
    if (len(values) != len(pairs) or values.get("SERVICE") != "WMS" or values.get("VERSION") != "1.1.1"
            or (operation == "GetCapabilities" and values.keys() != CAPABILITIES_KEYS)
            or (operation == "GetMap" and (values.keys() != MAP_KEYS or values.get("LAYERS") != alias
                                         or values.get("STYLES") != "" or values.get("FORMAT") != "image/png"))
            or operation not in ("GetCapabilities", "GetMap")):
        reply("400 Bad Request")
        return
    mapfile = Path("/var/lib/addp/mapserver") / f"{alias}.map"
    if mapfile.is_symlink() or not mapfile.is_file():
        reply("404 Not Found")
        return
    environment = {
        "REQUEST_METHOD": "GET",
        "QUERY_STRING": urlencode(values),
        "MAPSERVER_CONFIG_FILE": "/etc/mapserver.conf",
        "MS_MAPFILE": str(mapfile),
        "PGPASSFILE": "/run/addp-mapserver/pgpass",
    }
    os.execve("/opt/mapserver/mapserv", ["mapserv"], environment)


if __name__ == "__main__":
    main()
