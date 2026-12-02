import hashlib
import json
import os
from pathlib import Path
import socket
import sqlite3
import struct
import subprocess
import sys
import tempfile

PEER = ["ip", "netns", "exec", "zep-wire"]
TARGET = "10.91.0.2"
PORT = 19082
OUTER_PORT = 45124


def run(*args, data=None):
    return subprocess.check_output(args, input=data)


def prepare(db, engine):
    private = run("wg", "genkey")
    remote = run("wg", "genkey")
    public = run("wg", "pubkey", data=private).decode().strip()
    remote_public = run("wg", "pubkey", data=remote).decode().strip()
    run(*PEER, "ip", "link", "add", "wg-proof", "type", "wireguard")
    with tempfile.NamedTemporaryFile() as key:
        key.write(remote)
        key.flush()
        run(*PEER, "wg", "set", "wg-proof", "private-key", key.name,
            "listen-port", str(OUTER_PORT), "peer", public, "allowed-ips", "10.91.0.1/32")
    run(*PEER, "ip", "addr", "add", TARGET + "/30", "dev", "wg-proof")
    run(*PEER, "ip", "link", "set", "wg-proof", "up")
    run(*PEER, "nft", "add", "table", "inet", "wg_proof")
    run(*PEER, "nft", "add", "chain", "inet", "wg_proof", "input",
        "{ type filter hook input priority 0; policy accept; }")
    run(*PEER, "nft", "add", "rule", "inet", "wg_proof", "input",
        "iifname", "zep-in", "ip", "daddr", "198.18.0.2", "udp", "dport", str(OUTER_PORT), "counter")
    endpoint = {"address": ["10.91.0.1/30"], "detour": "proof-a", "workers": 2,
                "private_key": private.decode().strip(), "peers": [{"public_key": remote_public,
                "allowed_ips": [TARGET + "/32"], "address": "198.18.0.2", "port": OUTER_PORT}]}
    with sqlite3.connect(db) as conn:
        conn.execute("INSERT INTO endpoints (type,tag,options) VALUES ('wireguard','wg-proof',?)",
                     (json.dumps(endpoint).encode(),))
        row, = conn.execute("SELECT options FROM outbounds WHERE tag='proof-a'").fetchone()
        opts = json.loads(row)
        opts["bind_interface"] = "zep-out"
        conn.execute("UPDATE outbounds SET options=? WHERE tag='proof-a'", (json.dumps(opts).encode(),))
        cfg, = conn.execute("SELECT value FROM settings WHERE key='config'").fetchone()
        effective = json.loads(cfg)
        effective["route"]["auto_detect_interface"] = True
        effective["route"]["rules"][0]["outbound"] = "wg-proof"
        conn.execute("UPDATE settings SET value=? WHERE key='config'", (json.dumps(effective),))
    strategy = {"schema": "solovey.zapret-strategy/v1", "id": "proof-strategy", "revision": "",
                "assets": ["upstream:zapret-lib", "upstream:zapret-antidpi"],
                "profiles": [{"id": "wireguard-outer", "protocol": "udp", "ports": [OUTER_PORT], "pass": True}]}
    strategy["revision"] = hashlib.sha256(json.dumps(strategy, separators=(",", ":")).encode()).hexdigest()
    with open(engine, "rb") as fh:
        print(json.dumps({"schema": "native-linux-systemd-nft-nfqueue/v1", "outboundRefs": ["proof-a"],
                          "interface": "zep-out", "engineSHA256": hashlib.file_digest(fh, "sha256").hexdigest(),
                          "strategies": [strategy]}))


def receive():
    with socket.create_server((TARGET, PORT)) as server:
        print("READY", flush=True)
        while True:
            conn, _ = server.accept()
            with conn:
                conn.settimeout(4)
                try:
                    conn.sendall(read(conn, 16))
                except (OSError, EOFError):
                    continue


def read(conn, size):
    result = bytearray()
    while len(result) < size:
        chunk = conn.recv(size - len(result))
        if not chunk:
            raise EOFError("connection did not return the expected octets")
        result.extend(chunk)
    return bytes(result)


def flow(denied):
    try:
        with socket.create_connection(("127.0.0.1", 18180), timeout=7) as conn:
            conn.sendall(b"\x05\x01\x00")
            assert read(conn, 2) == b"\x05\x00"
            conn.sendall(b"\x05\x01\x00\x01" + socket.inet_aton(TARGET) + struct.pack("!H", PORT))
            reply = read(conn, 4)
            assert reply[0] == 5 and reply[2] == 0
            if reply[1]:
                if denied:
                    return
                raise AssertionError(f"SOCKS connection refused: {reply[1]}")
            read(conn, {1: 4, 4: 16}[reply[3]] + 2)
            token = os.urandom(16)
            conn.sendall(token)
            assert read(conn, 16) == token
    except (ConnectionError, TimeoutError, EOFError):
        if denied:
            return
        raise
    assert not denied, "retained denial allowed a new inner TCP round trip"


assert Path("/etc/hostname").read_text().strip() == "solovey-engine-proof"
assert run("systemd-detect-virt", "--container").strip() == b"systemd-nspawn"
mode = sys.argv[1]
if mode == "prepare":
    prepare(*sys.argv[2:])
elif mode == "receive":
    receive()
elif mode == "packets":
    rules = json.loads(run(*PEER, "nft", "-j", "list", "chain", "inet", "wg_proof", "input"))["nftables"]
    total, = [expr["counter"]["packets"] for rule in rules if "rule" in rule
              for expr in rule["rule"]["expr"] if "counter" in expr]
    print(total)
else:
    assert mode in ("flow", "denied")
    flow(mode == "denied")
