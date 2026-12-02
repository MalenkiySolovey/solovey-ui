#!/usr/bin/env bash
# Only in a disposable Actions PID, mount and network namespace.
set -Eeuo pipefail
trap 'printf "WireGuard peer proof failed at line %s: %s\n" "$LINENO" "$BASH_COMMAND" >&2' ERR
test "$GITHUB_ACTIONS" = true
test "$$" -eq 1
test "$(readlink /proc/self/ns/net)" != "${SOLOVEY_TEST_PARENT_NETNS:?}"
test "$(ip -o link show | wc -l)" -eq 1
test -z "$(ip -4 route show; ip -6 route show)"
binary=${1:?pinned Product test binary}

unshare --net sleep infinity &
peer=$!
for _ in {1..50}; do
  test "$(readlink "/proc/$peer/ns/net")" != "$(readlink /proc/self/ns/net)" && break
  sleep 0.02
done
peer_exec() { nsenter -t "$peer" -n "$@"; }
test -n "$(readlink "/proc/$peer/ns/net")"
test "$(readlink "/proc/$peer/ns/net")" != "$(readlink /proc/self/ns/net)"
test "$(peer_exec ip -o link show | wc -l)" -eq 1
test -z "$(peer_exec ip -4 route show; peer_exec ip -6 route show)"
peer_exec sysctl -q -w net.ipv4.ip_forward=0
peer_exec sysctl -q -w net.ipv6.conf.all.forwarding=0

ip link set lo up
ip link add wireouter type veth peer name peerouter
ip link set peerouter netns "$peer"
ip addr add 198.18.0.1/30 dev wireouter
ip link set wireouter up
ip route add default via 198.18.0.2 dev wireouter
peer_exec ip addr add 198.18.0.2/30 dev peerouter
peer_exec ip link set peerouter up
test "$(peer_exec sysctl -n net.ipv4.ip_forward)" = 0
test -z "$(peer_exec ip -4 route show default; peer_exec ip -6 route show default)"
peer_exec ip link add wgproof type wireguard
peer_exec ip addr add 10.91.0.2/30 dev wgproof
peer_exec ip link set wgproof up

umask 077
keys=$(mktemp -d "${RUNNER_TEMP:?}/wireguard-keys.XXXXXXXX")
trap 'rm -f -- "$keys/server.key" "$keys/client.key"; rmdir -- "$keys"' EXIT
wg genkey >"$keys/server.key"
peer_key=$(wg pubkey <"$keys/server.key")
peer_exec wg set wgproof listen-port 45124 private-key "$keys/server.key"

peer_exec nft -f - <<'NFT'
table inet fixture {
  counter outer_udp {}
  chain count_input {
    type filter hook input priority 0; policy accept;
    iifname "peerouter" ip saddr 198.18.0.1 udp dport 45124 counter name "outer_udp"
  }
}
NFT
peer_exec python3 -u - <<'PY' &
import socket
with socket.create_server(('10.91.0.2', 19082)) as listener:
    while True:
        conn, _ = listener.accept()
        with conn:
            conn.settimeout(2)
            conn.sendall(conn.recv(16))
PY
echo_pid=$!
for _ in {1..50}; do
  peer_exec ss -Hlt '( sport = :19082 )' | grep -q '10.91.0.2:19082' && break
  kill -0 "$echo_pid"
  sleep 0.02
done
peer_exec ss -Hlt '( sport = :19082 )' | grep '10.91.0.2:19082'
peer_exec nft list counter inet fixture outer_udp
uname -r

for stage in off admitted refused; do
  printf 'WIREGUARD_OUTER_DETOUR %s: START\n' "$stage"
  wg genkey >"$keys/client.key"
  client_key=$(wg pubkey <"$keys/client.key")
  peer_exec wg set wgproof peer "$client_key" allowed-ips 10.91.0.1/32
  peer_exec nft reset counter inet fixture outer_udp >/dev/null
  SOLOVEY_WG_STAGE="$stage" SOLOVEY_WG_PRIVATE="$(cat "$keys/client.key")" SOLOVEY_WG_PEER="$peer_key" \
    "$binary" -test.run '^TestWireGuardExplicitOuterDetourAgainstKernelPeer$' -test.v -test.timeout=20s
  count=$(peer_exec nft -j list counter inet fixture outer_udp | python3 -c \
    'import json,sys; print(next(x["counter"]["packets"] for x in json.load(sys.stdin)["nftables"] if "counter" in x))')
  if [[ $stage == refused ]]; then
    test "$count" -eq 0
  else
    test "$count" -gt 0
  fi
  peer_exec wg set wgproof peer "$client_key" remove
  printf 'WIREGUARD_OUTER_DETOUR %s: PASS (udp=%s)\n' "$stage" "$count"
done
