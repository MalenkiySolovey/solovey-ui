"""One-off kernel witness; run only inside a new, loopback-only namespace."""

from errno import EPERM
import os
import socket
import struct
import subprocess
import sys


def attribute(kind, data):
    return struct.pack("=HH", len(data) + 4, kind) + data + bytes(-len(data) % 4)


def fields(data):
    while data:
        length, kind = struct.unpack_from("=HH", data)
        assert 4 <= length <= len(data)
        yield kind, data[4:length]
        data = data[(length + 3) & ~3:]


def message(kind, seq, port, *, family=1, flags=1, attrs=b"", subsystem=0):
    body = struct.pack("!BBH", family, 0, subsystem) + attrs
    return struct.pack("=IHHII", 16 + len(body), kind, flags, seq, port) + body


def netfilter_socket():
    conn = socket.socket(socket.AF_NETLINK, socket.SOCK_RAW, 12)  # NETLINK_NETFILTER
    conn.bind((0, 0))
    conn.settimeout(3)
    return conn


def receive(conn):
    packet, sender = conn.recvfrom(32768)
    assert sender == (0, 0)
    while packet:
        length, kind, _, seq, _ = struct.unpack_from("=IHHII", packet)
        assert 16 <= length <= len(packet)
        yield kind, seq, packet[16:length]
        packet = packet[(length + 3) & ~3:]


SUBSYSTEM = 10  # NFNL_SUBSYS_NFTABLES
NFT = SUBSYSTEM << 8
NAME = attribute(1, b"owner_recovery_proof\0")  # NFTA_TABLE_NAME
PERSIST = 4
OWNER = 2
ERESTART = 85  # kernel reply to stale NFNL_BATCH_GENID


def get(conn, op, expected, family=1, attrs=b""):
    conn.sendto(message(NFT | op, 1, conn.getsockname()[0], family=family, attrs=attrs), (0, 0))
    (kind, seq, reply), = receive(conn)
    assert kind == NFT | expected and seq == 1 and len(reply) >= 4
    return dict(fields(reply[4:]))


def generation(conn):
    genid = int.from_bytes(get(conn, 16, 15, family=0)[1], "big")  # GETGEN / NEWGEN
    assert genid != 0
    return genid


def table(conn):
    attrs = get(conn, 1, 0, attrs=NAME)  # GETTABLE / NEWTABLE
    assert attrs[1] == b"owner_recovery_proof\0"
    count, handle = int.from_bytes(attrs[3], "big"), int.from_bytes(attrs[4], "big")
    assert count == 1 and handle != 0 and b"owner-fixture" in attrs[6]
    return handle, int.from_bytes(attrs[2], "big"), int.from_bytes(attrs.get(7, b""), "big")


def reclaim(conn, genid):
    port = conn.getsockname()[0]
    batch = message(0x10, 10, port, family=0, subsystem=SUBSYSTEM,
                    attrs=attribute(1, struct.pack("!I", genid)))  # NFNL_BATCH_GENID
    batch += message(NFT, 11, port, flags=5, attrs=NAME + attribute(2, struct.pack("!I", OWNER | PERSIST)))
    batch += message(0x11, 12, port, family=0, subsystem=SUBSYSTEM)
    conn.sendto(batch, (0, 0))
    (kind, seq, reply), = receive(conn)
    assert kind == 2 and seq in (10, 11) and len(reply) >= 4  # NLMSG_ERROR/ACK
    return -struct.unpack_from("=i", reply)[0]


def check_deny():
    ping = ["ping", "-n", "-q", "-c", "1", "-W", "1"]
    subprocess.run([*ping, "127.0.0.1"], check=True, timeout=3, capture_output=True)
    denied = subprocess.run([*ping, "127.0.0.2"], timeout=3, capture_output=True)
    assert denied.returncode != 0, "denied loopback endpoint became reachable"


def main():
    parent, root = sys.argv[1:]
    assert os.readlink("/proc/self/ns/net") != parent
    assert [name for _, name in socket.if_nameindex()] == ["lo"]
    subprocess.run(["ip", "link", "set", "lo", "up"], check=True)
    nft = [f"{root}/lib/ld-musl-x86_64.so.1", "--library-path", f"{root}/lib:{root}/usr/lib", f"{root}/usr/sbin/nft"]
    subprocess.run([*nft, "--version"], check=True)
    subprocess.run([*nft, "-f", "-"], check=True, text=True, input="""\
add table inet owner_recovery_proof { flags owner,persist; comment "owner-fixture"; }
add chain inet owner_recovery_proof deny { type filter hook output priority 100; policy accept; }
add rule inet owner_recovery_proof deny ip daddr 127.0.0.2 drop
""")
    check_deny()
    with netfilter_socket() as observer, netfilter_socket() as owner:
        before = generation(observer)
        handle, flags, port = table(observer)
        assert (flags, port) == (PERSIST, 0) and generation(observer) == before
        subprocess.run([*nft, "add", "table", "inet", "foreign_recovery_proof"], check=True)
        assert reclaim(owner, before) == ERESTART
        assert table(observer) == (handle, PERSIST, 0)
        check_deny()

        observed = generation(observer)
        assert observed != before and table(observer) == (handle, PERSIST, 0)
        assert generation(observer) == observed and reclaim(owner, observed) == 0
        assert table(observer) == (handle, PERSIST | OWNER, owner.getsockname()[0])
        assert reclaim(observer, generation(observer)) == EPERM
        check_deny()

        owner.close()
        assert table(observer) == (handle, PERSIST, 0)
        check_deny()
        subprocess.run([*nft, "list", "table", "inet", "foreign_recovery_proof"], check=True)
    print(f"NFT_OWNER_RECOVERY=PASS handle={handle} stale_generation={before} observed_generation={observed}")


if __name__ == "__main__":
    main()
