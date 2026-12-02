#!/usr/bin/env bash
set -Eeuo pipefail
test "$(hostname)" = solovey-engine-proof
test "$(systemd-detect-virt --container)" = systemd-nspawn
test "$(ls /sys/class/net)" = lo
test -z "$(ip -4 route show default)$(ip -6 route show default)"
ip netns add zep-wire
ip link add zep-out type veth peer name zep-in netns zep-wire
ip addr add 198.18.0.1/29 dev zep-out
ip link set zep-out up
ip -n zep-wire addr add 198.18.0.2/29 dev zep-in
ip -n zep-wire addr add 203.0.113.2/32 dev lo
ip -n zep-wire link set lo up
ip -n zep-wire link set zep-in up
ip route add 203.0.113.2/32 via 198.18.0.2 dev zep-out
nft add table inet engine_proof_management
nft add chain inet engine_proof_management input '{ type filter hook input priority 0; policy accept; }'
