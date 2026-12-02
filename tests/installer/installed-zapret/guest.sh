#!/usr/bin/env bash
set -Eeuo pipefail
test "$(hostname)" = solovey-engine-proof
test "$(systemd-detect-virt --container)" = systemd-nspawn
test "$(ls /sys/class/net)" = lo
test -z "$(ip -4 route show default)$(ip -6 route show default)"
ip link set lo up
root=/mnt/solovey-proof
state=/var/tmp/solovey-engine-proof
provider=$(< "$root/provider")
[[ "$provider" == sing-box || "$provider" == shtorm-extended ]]
trap 'rc=$?; printf "INSTALLED_ENGINE_RESULT=%s:%d\n" "$provider" "$rc"; systemctl --no-block exit "$rc"' EXIT
trap 'printf "PROOF_FAILED_LINE=%d COMMAND=%s\n" "$LINENO" "$BASH_COMMAND"; journalctl -u solovey-privileged-broker -u solovey-ui -u ssh.service -u ssh.socket -n 40 --no-pager; nft list tables; cat /proc/net/netfilter/nfnetlink_queue; tail -n 20 "$state/receiver.log" "$state/open.log" 2>/dev/null || :' ERR
install -m 0700 -d "$state"
engine=/usr/local/lib/solovey-ui/zapret-engine
profile=/etc/solovey-ui/zapret.json
db=/var/lib/solovey-ui/db/solovey-ui.db
ready() {
  for _ in {1..30}; do
    if "$@"; then return 0; fi
    sleep 1
  done
  return 1
}
api() { python3 "$root/panel.py" "$@"; }
panel_ready() {
  local status
  status=$(curl --noproxy '*' -sS --max-time 2 --output /dev/null --write-out '%{http_code}' "$1") &&
    [[ "$status" =~ ^[234][0-9][0-9]$ ]]
}
wire() { python3 -u "$root/wire.py" "$@"; }
assert_wire() {
  wire flow "$1"
  test "$(tail -n 1 "$state/receiver.log")" = "PAYLOAD_SEGMENTS=$2 BYTES_OK=True"
}
install_panel() (
  source "$root/$1/install.sh"
  BINARY_PROFILE=full
  CORE_PROVIDER="$provider"
  COMPONENT_PAYLOAD_DIR="$root/$1/packs"
  load_component_ids_from_payload "$COMPONENT_PAYLOAD_DIR"
  install_payload "$root/$1/product"
  test "$(< /etc/solovey-ui/deployment-profile)" = native-hardened
  cmp "$root/$1/product/systemd/solovey-ui-native-hardened.service" /etc/systemd/system/solovey-ui.service
  cmp "$root/$1/product/systemd/solovey-privileged-broker.service" /etc/systemd/system/solovey-privileged-broker.service
  cmp "$root/$1/product/BUILD_INFO.txt" /usr/local/solovey-ui/releases/current/BUILD_INFO.txt
  cmp "$root/$1/product/solovey-ui" /usr/local/solovey-ui/releases/current/solovey-ui
  cmp "$root/$1/product/solovey-privileged-broker" /usr/local/solovey-ui/releases/current/solovey-privileged-broker
  grep -F '"id": "zapret"' /usr/local/solovey-ui/components/installed.json
)
install_engine() {
  install -d -m 0755 "$engine/lua"
  install -m 0755 "$root/$1/engine/nfqws2" "$engine/nfqws2"
  install -m 0644 "$root/$1/engine/source.json" "$engine/"
  install -m 0644 "$root/$1/engine/lua/"*.lua "$engine/lua/"
  cmp "$root/$1/engine/nfqws2" "$engine/nfqws2"
}
assert_empty() {
  local tables
  tables=$(nft list tables) && [[ "$tables" != *solovey_zapret* ]] && ! pgrep -x nfqws2 >/dev/null &&
    test -r /proc/net/netfilter/nfnetlink_queue && test -z "$(cat /proc/net/netfilter/nfnetlink_queue)"
}
switch_panel() {
  systemctl stop solovey-ui.service solovey-privileged-broker.service solovey-privileged-broker.socket solovey-privileged-proof.socket
  install_panel "$1"
  systemctl start solovey-privileged-broker.service
  ready panel_ready http://127.0.0.1:15443/
}
deny_handle() {
  nft -j -a list tables inet | python3 -c '
import json, sys

tables = [item["table"] for item in json.load(sys.stdin)["nftables"] if "table" in item]
handles = [t.get("handle") for t in tables if t["family"] == "inet" and t["name"] == "solovey_zapret_deny"]
if len(handles) != 1 or type(handles[0]) is not int or handles[0] <= 0:
    sys.exit(f"expected one positive inet solovey_zapret_deny handle, got {handles!r}")
print(handles[0])
'
}
verify_running() {
  local pid
  pid=$(pgrep -x nfqws2)
  cmp "$engine/nfqws2" "/proc/$pid/exe"
  awk '/^Uid:/ {uid=$2} /^Gid:/ {gid=$2} /^NoNewPrivs:/ {nnp=$2} /^CapEff:/ {eff=$2} /^CapPrm:/ {prm=$2} END {
    printf "ENGINE_POLICY uid=%s gid=%s nnp=%s capEff=%s capPrm=%s\n", uid, gid, nnp, eff, prm
    exit !(uid==65534 && gid==65534 && nnp==1 && eff=="0000000000003000" && prm==eff)
  }' "/proc/$pid/status"
  test -n "$(cat /proc/net/netfilter/nfnetlink_queue)"
  assert_wire 18180 '[9, 55]'
  assert_wire 18181 '[64]'
}

grep -E '^(NAME|VERSION)=' /etc/os-release
uname -r
systemctl --version | sed -n '1p'
if [[ -r "$root/wireguard.sh" ]]; then
  source "$root/wireguard.sh"
  exit 0
fi
install_engine old
install_panel old
systemctl start solovey-privileged-broker.service
if grep -qx 'ID=debian' /etc/os-release; then
  systemctl start ssh.service
else
  systemctl start ssh.socket
fi
ready panel_ready http://127.0.0.1:2095/
ready runuser -u solovey-ui -- "$root/seed-db" db-ready "$db"
systemctl stop solovey-ui.service
runuser -u solovey-ui -- "$root/seed-db" seed "$db"
api prepare
systemctl start solovey-ui.service
ready "$root/seed-db" off-flow "$db"

bash "$root/network.sh"
nft list table inet engine_proof_management >"$state/foreign-before"
python3 - "$engine/nfqws2" >"$state/old-profile" <<'PY'
import hashlib, json, sys
strategy = {"schema":"solovey.zapret-strategy/v1", "id":"proof-strategy", "revision":"",
            "assets":["upstream:zapret-lib", "upstream:zapret-antidpi"],
            "profiles":[{"id":"http-ab", "protocol":"tcp", "ports":[18080], "payload":"http_req", "splitAt":9}]}
strategy["revision"] = hashlib.sha256(json.dumps(strategy,separators=(",", ":")).encode()).hexdigest()
with open(sys.argv[1], "rb") as engine:
    print(json.dumps({"schema":"native-linux-systemd-nft-nfqueue/v1", "outboundRefs":["proof-a"], "interface":"zep-out",
                      "engineSHA256":hashlib.file_digest(engine,"sha256").hexdigest(), "strategies":[strategy]}))
PY
install -m 0644 "$state/old-profile" "$profile"
ip netns exec zep-wire python3 -u "$root/wire.py" receive >"$state/receiver.log" 2>&1 &
ready grep -Fxq READY "$state/receiver.log"
api enable
api on
verify_running
api off
ready assert_empty
assert_wire 18180 '[64]'
printf 'PREVIOUS_INSTALLED_PAIR=PASS\n'

switch_panel next
api on-rejected 'broker lifetime support'
assert_empty
python3 - "$state/old-profile" "$root/next/engine/nfqws2" >"$state/next-profile" <<'PY'
import hashlib, json, sys
with open(sys.argv[1]) as profile, open(sys.argv[2], "rb") as engine:
    value = json.load(profile)
    value["engineSHA256"] = hashlib.file_digest(engine,"sha256").hexdigest()
    print(json.dumps(value))
PY
install -m 0644 "$state/next-profile" "$profile"
api on-rejected 'operator-pinned artifact'
assert_empty
install -m 0644 "$state/old-profile" "$profile"
install_engine next
api on-rejected 'operator-pinned artifact'
assert_empty
assert_wire 18180 '[64]'
install -m 0644 "$state/next-profile" "$profile"
api on
verify_running
wire management
printf 'INSTALLED_ENGINE_UPGRADE=PASS\n'

old_engine=$(pgrep -x nfqws2)
old_queue=$(awk 'NR==1 {print $1}' /proc/net/netfilter/nfnetlink_queue)
before=$(deny_handle)
[[ "$old_queue" =~ ^[0-9]+$ && "$before" =~ ^[0-9]+$ ]]
received_before=$(wc -l <"$state/receiver.log")
wire flow 18180 "$state/release-fault" >"$state/open.log" 2>&1 &
opened=$!
ready grep -Fxq OPEN_A_READY "$state/open.log"
systemctl kill --kill-whom=main --signal=SIGKILL solovey-privileged-broker.service
ready test ! -e "/proc/$old_engine"
awk -v queue="$old_queue" '$1==queue {exit 1}' /proc/net/netfilter/nfnetlink_queue
test "$(deny_handle)" = "$before"
touch "$state/release-fault"
wait "$opened"
grep -Fxq OPEN_A_DENIED=PASS "$state/open.log"
wire denied 18180
test "$(wc -l <"$state/receiver.log")" -eq "$((received_before + 1))"
test "$(deny_handle)" = "$before"
test -z "$(pgrep -x nfqws2 || true)"
assert_wire 18181 '[64]'
wire management
printf 'INSTALLED_BROKER_LOSS_AND_RETAINED_DENY=PASS handle=%s queue=%s\n' "$before" "$old_queue"

systemctl start solovey-privileged-broker.service
api restart
verify_running
api off
ready assert_empty
assert_wire 18180 '[64]'
printf 'INSTALLED_RECOVERY_AND_OFF=PASS\n'

install_engine old
install -m 0644 "$state/old-profile" "$profile"
switch_panel old
cmp "$state/old-profile" "$profile"
api on
verify_running
api off
ready assert_empty
assert_wire 18180 '[64]'
diff -u "$state/foreign-before" <(nft list table inet engine_proof_management)
wire management
printf 'INSTALLED_ENGINE_AND_PROFILE_ROLLBACK=PASS\n'
