import http.cookiejar
import json
import os
import pathlib
import secrets
import sqlite3
import subprocess
import sys
import urllib.error
import urllib.parse
import urllib.request

origin = "http://127.0.0.1:15443"
scratch = pathlib.Path("/var/tmp/solovey-engine-proof")
credential = scratch / "api-password"
db = "/var/lib/solovey-ui/db/solovey-ui.db"
operation = sys.argv[1]
if operation == "prepare":
    assert pathlib.Path("/etc/hostname").read_text().strip() == "solovey-engine-proof"
    password = secrets.token_urlsafe(30)
    os.umask(0o077)
    with credential.open("x") as handle:
        handle.write(password)
    with sqlite3.connect(db) as conn:
        conn.execute("INSERT INTO settings(key, value) VALUES ('webPath', '/') ON CONFLICT(key) DO UPDATE SET value = excluded.value")
    subprocess.run(["runuser", "-u", "solovey-ui", "--", "env", "SUI_DB_FOLDER=/var/lib/solovey-ui/db",
                    "/usr/local/solovey-ui/releases/current/solovey-ui", "admin", "-username", "guest-operator",
                    "-password", password], check=True, stdout=subprocess.DEVNULL)
    sys.exit(0)

client = urllib.request.build_opener(urllib.request.ProxyHandler({}),
                                     urllib.request.HTTPCookieProcessor(http.cookiejar.CookieJar()))


def request(route, form=None, csrf=None, body=None):
    headers = {"Origin": origin, "X-Requested-With": "XMLHttpRequest"}
    if csrf:
        headers["X-CSRF-Token"] = csrf
    if body is not None:
        headers["Content-Type"] = "application/json"
        data = body
    else:
        data = None if form is None else urllib.parse.urlencode(form).encode()
    with client.open(urllib.request.Request(origin + "/api/" + route, data, headers), timeout=30) as response:
        return json.load(response)


def csrf():
    return request("csrf")["obj"]["token"]


assert request("login", {"user": "guest-operator", "pass": credential.read_text()}, csrf()).get("success") is True
if operation == "restart":
    result = request("restartSb", {}, csrf())
else:
    if operation == "enable":
        payload = {"zapret.enabled": "true"}
        obj, action = "settings", "set"
    else:
        assert operation in {"on", "off", "on-rejected"}
        with sqlite3.connect(f"file:{db}?mode=ro", uri=True) as conn:
            row_id, = conn.execute("SELECT id FROM outbounds WHERE tag = 'proof-a'").fetchone()
        payload = {"id": row_id, "type": "direct", "tag": "proof-a", "zapret":
                   {"outboundRef": "proof-a", "enabled": operation != "off", "strategyRef": "proof-strategy"}}
        if pathlib.Path("/mnt/solovey-proof/wireguard.sh").is_file():
            payload["bind_interface"] = "zep-out"
        obj, action = "outbounds", "edit"
    result = request("save", {"object": obj, "action": action, "data": json.dumps(payload)}, csrf())

if operation == "on-rejected":
    message = result.get("msg", "")
    assert result.get("success") is False and "ZAPRET_PACKET_PATH_UNQUALIFIED" in message, message
    assert sys.argv[2] in message, message
    print("PANEL_REJECTION=" + sys.argv[2])
else:
    assert result.get("success") is True, result.get("msg")
print(f"PANEL_API_{operation.upper()}=PASS")
