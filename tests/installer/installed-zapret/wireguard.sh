# Loaded by the existing installed proof service only inside its private guest.
install_engine next
install_panel next
systemctl start solovey-privileged-broker.service ssh.socket
ready panel_ready http://127.0.0.1:2095/
ready runuser -u solovey-ui -- "$root/seed-db" db-ready "$db"
systemctl stop solovey-ui.service
runuser -u solovey-ui -- "$root/seed-db" seed "$db"
bash "$root/network.sh"
nft list table inet engine_proof_management >"$state/foreign-before"

wg_fixture() { python3 -u "$root/wireguard.py" "$@"; }
wg_fixture prepare "$db" "$engine/nfqws2" >"$state/wg-profile"
install -m 0644 "$state/wg-profile" "$profile"
ip netns exec zep-wire python3 -u "$root/wireguard.py" receive >"$state/wg-peer.log" 2>&1 &
ip netns exec zep-wire python3 -u "$root/wire.py" receive >"$state/receiver.log" 2>&1 &
ready grep -Fxq READY "$state/wg-peer.log"
ready grep -Fxq READY "$state/receiver.log"
api prepare
systemctl start solovey-ui.service
ready panel_ready http://127.0.0.1:15443/
api enable
assert_empty
wg_packets() { wg_fixture packets; }
queue_sequence() {
  awk 'NF >= 8 {sequence = $8; count++} END {if (count != 1) exit 1; print sequence}' /proc/net/netfilter/nfnetlink_queue
}

start=$(wg_packets)
wg_fixture flow
test "$(wg_packets)" -gt "$start"
echo WIREGUARD_OFF_CONTROL=PASS

api on
start=$(wg_packets)
sequence=$(queue_sequence)
wg_fixture flow
passed=$(wg_packets)
after=$(queue_sequence)
test "$passed" -gt "$start"
test "$after" -gt "$sequence"
printf 'WIREGUARD_INSTALLED_NFQUEUE=PASS outer_packets=%d queued_packets=%d\n' "$((passed-start))" "$((after-sequence))"
assert_wire 18181 '[64]'
wire management

wg_engine=$(pgrep -x nfqws2)
before=$(deny_handle)
systemctl kill --kill-whom=main --signal=SIGKILL solovey-privileged-broker.service
ready test ! -e "/proc/$wg_engine"
test "$(deny_handle)" = "$before"
start=$(wg_packets)
wg_fixture denied
test "$(wg_packets)" -eq "$start"
assert_wire 18181 '[64]'
wire management
echo WIREGUARD_BROKER_LOSS_NO_OUTER_UDP=PASS

systemctl start solovey-privileged-broker.service
api restart
wg_fixture flow
api off
ready assert_empty
wg_fixture flow
nft list table inet engine_proof_management | diff - "$state/foreign-before"
echo INSTALLED_WIREGUARD_NAMED_DIRECT=PASS
