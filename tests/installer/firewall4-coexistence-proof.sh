#!/usr/bin/env bash
# Run only as PID 1 in fresh network, mount and PID namespaces with mount-proc. The rootfs
# is an expendable, hash-verified x86/64 25.12.5 image with the overlay staged.
set -euo pipefail
test "$(readlink /proc/self/ns/net)" != "${SOLOVEY_TEST_PARENT_NETNS:?}"
test "$$" -eq 1
test "$(readlink /proc/self/ns/net)" = "$(readlink /proc/1/ns/net)"
test "$(ip -o link show | wc -l)" -eq 1
test -z "$(ip -4 route show; ip -6 route show)"
root=${1:?disposable rootfs}
test -f "$root/etc/openwrt_release"
grep -qx "DISTRIB_TARGET='x86/64'" "$root/etc/openwrt_release"
grep -qx "DISTRIB_RELEASE='25.12.5'" "$root/etc/openwrt_release"
mount -t proc proc "$root/proc"
mount -t tmpfs tmpfs "$root/dev"
mknod -m 666 "$root/dev/null" c 1 3
chroot "$root" /bin/sh -n /sbin/fw4
install -d "$root/var/run/ubus" "$root/etc/solovey-ui"
printf 'solovey-zapret-fw4/v1\n' > "$root/etc/solovey-ui/fw4-coexistence"
chroot "$root" /sbin/ubusd &
for i in {1..50}; do
  test -S "$root/var/run/ubus/ubus.sock" && break
  sleep 0.02
done
chroot "$root" /bin/ubus list

unshare --net sleep infinity &
peer=$!
for i in {1..50}; do
  test "$(readlink "/proc/$peer/ns/net")" != "$(readlink /proc/self/ns/net)" && break
  sleep 0.02
done
test -n "$(readlink "/proc/$peer/ns/net")"
test "$(readlink "/proc/$peer/ns/net")" != "$(readlink /proc/self/ns/net)"
test "$(nsenter -t "$peer" -n ip -o link show | wc -l)" -eq 1
test -z "$(nsenter -t "$peer" -n ip -4 route show; nsenter -t "$peer" -n ip -6 route show)"
ip link set lo up
ip link add fw4test type veth peer name opposite
ip link set opposite netns "$peer"
ip addr add 198.18.0.1/30 dev fw4test
ip link set fw4test up
nsenter -t "$peer" -n ip addr add 198.18.0.2/30 dev opposite
nsenter -t "$peer" -n ip link set opposite up
nsenter -t "$peer" -n python3 -u - <<'PY' &
import selectors, socket
s = selectors.DefaultSelector()
for kind in (socket.SOCK_STREAM, socket.SOCK_DGRAM):
    for port in (19080, 19081):
        sock = socket.socket(socket.AF_INET, kind)
        sock.bind(('198.18.0.2', port))
        if kind == socket.SOCK_STREAM:
            sock.listen()
        s.register(sock, selectors.EVENT_READ, kind)
while True:
    for key, _ in s.select():
        sock = key.fileobj
        if key.data == socket.SOCK_STREAM:
            stream, _ = sock.accept()
            with stream:
                stream.sendall(b'ok')
        else:
            data, addr = sock.recvfrom(256)
            sock.sendto(data, addr)
PY

fw4() { chroot "$root" /sbin/fw4 "$@"; }
uci() { chroot "$root" /sbin/uci "$@"; }
nft() { chroot "$root" /usr/sbin/nft "$@"; }
probe() {
  python3 - "$@" <<'PY'
import socket, sys
kind, port, mark, expect = sys.argv[1:]
with socket.socket(socket.AF_INET, socket.SOCK_DGRAM if kind == 'udp' else socket.SOCK_STREAM) as s:
    s.settimeout(1)
    s.setsockopt(socket.SOL_SOCKET, socket.SO_MARK, int(mark, 0))
    try:
        s.connect(('198.18.0.2', int(port)))
        if kind == 'udp':
            s.send(b'ok')
        assert s.recv(2) == b'ok'
    except (ConnectionRefusedError, PermissionError, TimeoutError):
        assert expect == 'blocked', sys.argv[1:]
    else:
        assert expect == 'allowed', sys.argv[1:]
PY
}

for i in {1..20}; do
  probe tcp 19080 0 allowed 2>/dev/null && break
  sleep 0.05
done
probe tcp 19080 0 allowed
probe udp 19080 0 allowed
uci batch <<'UCI'
set firewall.sol_fixture_set=ipset
set firewall.sol_fixture_set.name=sol_fixture_set
add_list firewall.sol_fixture_set.match=dest_ip
set firewall.sol_fixture_set.loadfile=/etc/sol-fixture-set
set firewall.sol_fixture_drop=rule
set firewall.sol_fixture_drop.name=fixture-output-drop
set firewall.sol_fixture_drop.family=ipv4
set firewall.sol_fixture_drop.proto=tcp
set firewall.sol_fixture_drop.dest_port=19081
set firewall.sol_fixture_drop.ipset=sol_fixture_set
set firewall.sol_fixture_drop.target=DROP
set firewall.sol_fixture_mark=rule
set firewall.sol_fixture_mark.name=fixture-routing-bit
set firewall.sol_fixture_mark.family=ipv4
add_list firewall.sol_fixture_mark.proto=tcp
add_list firewall.sol_fixture_mark.proto=udp
set firewall.sol_fixture_mark.dest_port=19080
set firewall.sol_fixture_mark.target=MARK
set firewall.sol_fixture_mark.set_xmark=0x40000000/0xc0000000
commit firewall
UCI
printf '198.18.0.2\n' > "$root/etc/sol-fixture-set"

nft add table inet independent
flags='flags owner,persist;'
if ! nft --check add table inet solovey_zapret_deny "{ $flags }"; then
  test "${SOLOVEY_FW4_REQUIRE_PERSIST:-false}" != true
  flags=''
fi
printf '%s\n' "table inet solovey_zapret_deny { $flags
  chain retained_fixture {
    type filter hook postrouting priority 300; policy accept;
    meta mark & 0x01000000 == 0x01000000 counter drop
  }
}" | nft -f -
retained=$(nft -s -a list table inet solovey_zapret_deny)
check_traffic() {
  test "$retained" = "$(nft -s -a list table inet solovey_zapret_deny)"
  nft list table inet independent >/dev/null
  probe tcp 19080 0 allowed
  probe udp 19080 0 allowed
  probe tcp 19081 0 blocked
  probe tcp 19080 0x01000001 blocked
  probe udp 19080 0x01000001 blocked
}
fw4 restart
fw4 check
nft list chain inet fw4 solovey_zapret_fw4_v1
check_traffic
fw4 reload
check_traffic
fw4 reload-sets
check_traffic

before=$(nft -s -a list ruleset)
state=$(sha256sum "$root/var/run/fw4.state")
reject() {
  if fw4 "$1"; then
    echo "incompatible firewall4 $1 succeeded" >&2
    return 1
  fi
  test "$before" = "$(nft -s -a list ruleset)"
  test "$state" = "$(sha256sum "$root/var/run/fw4.state")"
}
uci set firewall.sol_fixture_mark.set_xmark=0
reject reload
reject restart
uci revert firewall
printf 'counter\n' > "$root/etc/nftables.d/99-fixture.nft"
reject reload
rm "$root/etc/nftables.d/99-fixture.nft"
printf 'exit 42\n' > "$root/etc/fixture-include.sh"
uci set firewall.sol_fixture_include=include
uci set firewall.sol_fixture_include.path=/etc/fixture-include.sh
reject restart
uci revert firewall
uci set firewall.@defaults[0].flow_offloading=1
reject reload
uci revert firewall
mv "$root/etc/solovey-ui/fw4-coexistence" "$root/etc/solovey-ui/fixture.disabled"
reject restart
mv "$root/etc/solovey-ui/fixture.disabled" "$root/etc/solovey-ui/fw4-coexistence"
check_traffic
fw4 stop
if nft list table inet fw4 >/dev/null 2>&1; then
  echo 'scoped stop left fw4 active' >&2
  exit 1
fi
test "$retained" = "$(nft -s -a list table inet solovey_zapret_deny)"
nft list table inet independent >/dev/null
probe tcp 19080 0x01000001 blocked
fw4 start
check_traffic
fw4 restart
check_traffic
test -z "$(find "$root/var/run" -maxdepth 1 -name 'fw4.state.*' -print)"
printf 'FW4_COEXISTENCE=PASS kernel=%s flags=%s\n' "$(uname -r)" "${flags:-fixture-only}"
