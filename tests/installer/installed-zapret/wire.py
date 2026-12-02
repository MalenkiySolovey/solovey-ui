import os
import socket
import struct
import sys
import threading
import time
import urllib.error
import urllib.request

DEST = "203.0.113.2"
family = socket.AF_INET6 if ":" in DEST else socket.AF_INET
target = socket.inet_pton(family, DEST)
PORT = 18080
HEAD = b"GET /engine HTTP/1.1\r\nHost: example.test\r\nX-Pad: "
PAYLOAD = HEAD + b"x" * (64 - len(HEAD) - 4) + b"\r\n\r\n"


def read_exact(sock, size):
    data = bytearray()
    while len(data) < size:
        part = sock.recv(size - len(data))
        if not part:
            raise EOFError(f"received {len(data)}/{size} bytes")
        data += part
    return bytes(data)


def receive():
    seen = {}
    capture = socket.socket(socket.AF_PACKET, socket.SOCK_RAW, socket.htons(0x86DD if family == socket.AF_INET6 else 0x0800))
    capture.bind(("zep-in", 0))

    def observe():
        while True:
            packet = capture.recv(65535)
            if family == socket.AF_INET6:
                if len(packet) < 74 or packet[20] != 6 or packet[38:54] != target:
                    continue
                tcp = 54
                layer4 = struct.unpack_from("!H", packet, 18)[0]
            else:
                if len(packet) < 54 or packet[23] != 6 or packet[30:34] != target:
                    continue
                ihl = (packet[14] & 15) * 4
                tcp = 14 + ihl
                layer4 = struct.unpack_from("!H", packet, 16)[0] - ihl
            sport, dport, seq = struct.unpack_from("!HHI", packet, tcp)
            size = layer4 - (packet[tcp + 12] >> 4) * 4
            if dport == PORT and size > 0:
                seen.setdefault(sport, {})[seq] = size

    def connection(sock, sport):
        with sock:
            sock.settimeout(25)
            while True:
                try:
                    data = read_exact(sock, len(PAYLOAD))
                except (EOFError, TimeoutError):
                    return
                time.sleep(0.15)
                trace = seen.pop(sport, {})
                print(f"PAYLOAD_SEGMENTS={[trace[seq] for seq in sorted(trace)]} BYTES_OK={data == PAYLOAD}")
                sock.sendall(data)

    threading.Thread(target=observe, daemon=True).start()
    with socket.socket(family, socket.SOCK_STREAM) as listener:
        listener.setsockopt(socket.SOL_SOCKET, socket.SO_REUSEADDR, 1)
        listener.bind((DEST, PORT))
        listener.listen(5)
        print("READY")
        while True:
            sock, peer = listener.accept()
            threading.Thread(target=connection, args=(sock, peer[1]), daemon=True).start()

class RouteRejected(Exception):
    pass


def socks(proxy):
    sock = socket.create_connection(("127.0.0.1", proxy), timeout=5)
    sock.sendall(b"\x05\x01\x00")
    assert read_exact(sock, 2) == b"\x05\x00"
    atyp = b"\x04" if family == socket.AF_INET6 else b"\x01"
    sock.sendall(b"\x05\x01\x00" + atyp + target + struct.pack("!H", PORT))
    reply = read_exact(sock, 4)
    assert reply[0] == 5 and reply[2] == 0, reply.hex()
    if reply[1]:
        sock.close()
        raise RouteRejected(f"SOCKS reply {reply[1]}")
    read_exact(sock, {1: 4, 4: 16}[reply[3]] + 2)
    return sock


def flow(proxy, fault=None):
    with socks(proxy) as sock:
        sock.sendall(PAYLOAD)
        assert read_exact(sock, len(PAYLOAD)) == PAYLOAD
        print(f"CORE_PROXY={proxy} ROUNDTRIP=PASS")
        if fault is None:
            return
        print("OPEN_A_READY")
        deadline = time.monotonic() + 20
        while not os.path.exists(fault):
            assert time.monotonic() < deadline, "fault was not injected"
            time.sleep(0.05)
        sock.settimeout(2)
        try:
            sock.sendall(PAYLOAD)
            received = sock.recv(len(PAYLOAD))
        except (ConnectionError, TimeoutError):
            received = b""
        assert not received, "old Direct A relayed payload after owner loss"
        print("OPEN_A_DENIED=PASS")

if sys.argv[1] == "receive":
    receive()
elif sys.argv[1] == "flow":
    flow(int(sys.argv[2]), sys.argv[3] if len(sys.argv) == 4 else None)
elif sys.argv[1] == "denied":
    try:
        flow(int(sys.argv[2]))
    except (RouteRejected, EOFError, ConnectionError, TimeoutError) as error:
        print(f"NEW_A_DENIED=PASS ({type(error).__name__})")
    else:
        raise AssertionError("Direct A relayed payload without a live broker generation")
elif sys.argv[1] == "management":
    try:
        with urllib.request.urlopen("http://127.0.0.1:15443/", timeout=3) as response:
            assert response.status < 500
    except urllib.error.HTTPError as response:
        # The normal installer can place the panel behind a generated base path.
        assert response.code == 404, response.code
    with socket.create_connection(("127.0.0.1", 22), timeout=3) as ssh:
        assert ssh.recv(128).startswith(b"SSH-2.0-")
    print("PANEL_HTTP_AND_SSH=PASS")
