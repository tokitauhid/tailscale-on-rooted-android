#!/usr/bin/env bash
set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
WATCHDOG_SH="$SCRIPT_DIR/../magisk-module/bin/gateway-watchdog.sh"

TMP_ROOT="$(mktemp -d)"
trap 'rm -rf "$TMP_ROOT"' EXIT

STUB_BIN="$TMP_ROOT/bin"
mkdir -p "$STUB_BIN"

# Stub pidof, timeout, sleep, date, ip, ping, curl, cmd, svc, reboot, tailscale, jq
cat > "$STUB_BIN/timeout" <<'EOF'
#!/usr/bin/env bash
shift
exec "$@"
EOF

cat > "$STUB_BIN/date" <<'EOF'
#!/usr/bin/env bash
if [[ "${1:-}" == "+%s" ]]; then
  cat "${STUB_STATE}/now_ts"
else
  /bin/date "$@"
fi
EOF

cat > "$STUB_BIN/ip" <<'EOF'
#!/usr/bin/env bash
case "$*" in
  *"-o -4 addr show dev wlan0"*)
    [[ "${STUB_WLAN_UP:-1}" == "1" ]] && echo "30: wlan0    inet ${STUB_WLAN_CIDR:-192.168.0.76/24} brd 192.168.0.255 scope global wlan0"
    ;;
  *"route show table wlan0"*)
    [[ "${STUB_WLAN_GW_PRESENT:-1}" == "1" ]] && echo "default via 192.168.0.1 dev wlan0 proto static"
    ;;
  *"neigh show dev wlan0"*)
    if [[ "${STUB_BOUND_LAN_OK:-1}" == "1" ]]; then
      echo "192.168.0.1 lladdr ${STUB_GW_MAC:-3c:78:95:5f:53:88} REACHABLE"
    else
      echo "192.168.0.1 lladdr ${STUB_GW_MAC:-3c:78:95:5f:53:88} FAILED"
    fi
    ;;
  *"rule show"*)
    cat "${STUB_STATE}/ip_rules" 2>/dev/null || true
    ;;
  *"rule del pref "*)
    p="${*##*pref }"
    p="${p%% *}"
    grep -q "^${p}:" "${STUB_STATE}/ip_rules" 2>/dev/null || exit 1
    grep -v "^${p}:" "${STUB_STATE}/ip_rules" > "${STUB_STATE}/ip_rules.tmp" || true
    mv "${STUB_STATE}/ip_rules.tmp" "${STUB_STATE}/ip_rules"
    echo "ip rule del pref $p" >> "${STUB_STATE}/actions.log"
    ;;
  *"rule add pref "*)
    p="$(echo "$*" | sed -n 's/.*pref \([0-9]*\).*/\1/p')"
    echo "${p}: $*" >> "${STUB_STATE}/ip_rules"
    echo "ip rule add $*" >> "${STUB_STATE}/actions.log"
    ;;
  *"link set wlan0 "*)
    echo "ip $*" >> "${STUB_STATE}/actions.log"
    ;;
  *"route get "*)
    echo "192.168.0.1 dev wlan0"
    ;;
esac
EOF

cat > "$STUB_BIN/ping" <<'EOF'
#!/usr/bin/env bash
if [[ "$*" == *"-I wlan0"* ]]; then
  if [[ "$*" == *"192.168.0.1"* ]]; then
    [[ "${STUB_BOUND_LAN_OK:-1}" == "1" ]] && exit 0 || exit 1
  else
    [[ "${STUB_BOUND_WAN_OK:-1}" == "1" ]] && exit 0 || exit 1
  fi
else
  [[ "${STUB_UNBOUND_WAN_OK:-1}" == "1" ]] && exit 0 || exit 1
fi
EOF

cat > "$STUB_BIN/curl" <<'EOF'
#!/usr/bin/env bash
if [[ "$*" == *"20241/ready"* ]]; then
  [[ "${STUB_CF_OK:-1}" == "1" ]] && exit 0 || exit 1
elif [[ "$*" == *"8080/api/stats"* ]]; then
  [[ "${STUB_DASH_OK:-1}" == "1" ]] && exit 0 || exit 1
elif [[ "$*" == *"--interface wlan0"* ]]; then
  [[ "${STUB_BOUND_WAN_OK:-1}" == "1" ]] && exit 0 || exit 1
else
  [[ "${STUB_UNBOUND_WAN_OK:-1}" == "1" ]] && exit 0 || exit 1
fi
EOF

cat > "$STUB_BIN/cmd" <<'EOF'
#!/usr/bin/env bash
if [[ "$*" == *"wifi status"* ]]; then
  echo "Wifi is connected to \"${STUB_SSID:-**Mim**}\""
elif [[ "$*" == *"wifi list-networks"* ]]; then
  printf "Network Id      SSID\n2            **Mim**\n"
fi
EOF

cat > "$STUB_BIN/svc" <<'EOF'
#!/usr/bin/env bash
echo "svc $*" >> "${STUB_STATE}/actions.log"
EOF

cat > "$STUB_BIN/pidof" <<'EOF'
#!/usr/bin/env bash
case "$1" in
  tailscaled) [[ "${STUB_TS_PID:-1}" == "1" ]] && echo 100 || exit 1 ;;
  cloudflared) [[ "${STUB_CF_OK:-1}" == "1" ]] && echo 101 || exit 1 ;;
  tailscale-dash) [[ "${STUB_DASH_OK:-1}" == "1" ]] && echo 102 || exit 1 ;;
esac
EOF

cat > "$STUB_BIN/tailscale" <<'EOF'
#!/usr/bin/env bash
if [[ "${STUB_TS_OK:-1}" == "1" ]]; then
  echo '{"BackendState":"Running","Self":{"Online":true},"Health":[]}'
else
  echo '{"BackendState":"Stopped","Self":{"Online":false},"Health":["not running"]}'
fi
EOF

cat > "$STUB_BIN/jq" <<'EOF'
#!/usr/bin/env bash
python3 -c '
import sys, json
d = json.load(sys.stdin)
q = sys.argv[-1]
if "BackendState" in q: print(d.get("BackendState", ""))
elif "Self.Online" in q: print("true" if d.get("Self", {}).get("Online") else "false")
elif "Health" in q: print("; ".join(d.get("Health") or []))
' "$@"
EOF

cat > "$STUB_BIN/reboot" <<'EOF'
#!/usr/bin/env bash
echo "REBOOT" >> "${STUB_STATE}/actions.log"
EOF

cat > "$STUB_BIN/sleep" <<'EOF'
#!/usr/bin/env bash
exit 0
EOF

cat > "$STUB_BIN/mock_svc" <<'EOF'
#!/usr/bin/env bash
echo "restart:$*" >> "${STUB_STATE}/actions.log"
EOF

chmod +x "$STUB_BIN"/*

setup_case() {
  local name="$1"
  CASE_DIR="$TMP_ROOT/$name"
  rm -rf "$CASE_DIR"
  mkdir -p "$CASE_DIR/data" "$CASE_DIR/tmp" "$CASE_DIR/state"
  echo "1796800000" > "$CASE_DIR/state/now_ts"
  echo "1" > "$CASE_DIR/state/usb_present"
  echo "73" > "$CASE_DIR/state/bat_cap"
  echo "500.0 500.0" > "$CASE_DIR/state/uptime"
  : > "$CASE_DIR/state/ip_rules"
  : > "$CASE_DIR/state/actions.log"

  export PATH="$STUB_BIN:/usr/bin:/bin"
  export STUB_STATE="$CASE_DIR/state"
  export WATCHDOG_DATA_DIR="$CASE_DIR/data"
  export WATCHDOG_TMP_DIR="$CASE_DIR/tmp"
  export WATCHDOG_CONF="$CASE_DIR/data/watchdog.conf"
  export WATCHDOG_WAKE_LOCK="$CASE_DIR/tmp/wake_lock"
  export WATCHDOG_WAKE_UNLOCK="$CASE_DIR/tmp/wake_unlock"
  export WATCHDOG_USB_PRESENT="$CASE_DIR/state/usb_present"
  export WATCHDOG_BAT_CAP="$CASE_DIR/state/bat_cap"
  export WATCHDOG_PROC_UPTIME="$CASE_DIR/state/uptime"
  export WATCHDOG_TS_BIN="$STUB_BIN/tailscale"
  export WATCHDOG_JQ_BIN="$STUB_BIN/jq"
  export WATCHDOG_TS_SVC="$STUB_BIN/mock_svc tailscaled"
  export WATCHDOG_CF_SVC="$STUB_BIN/mock_svc cloudflared"
  export WATCHDOG_DASH_SVC="$STUB_BIN/mock_svc tailscale-dash"
  export WATCHDOG_TS_LOG="$CASE_DIR/data/ts.log"
  export WATCHDOG_TS_LOG_BAK="$CASE_DIR/data/ts.log.bak"
  export WATCHDOG_CF_LOG="$CASE_DIR/data/cf.log"
  export WATCHDOG_REBOOT_BIN="$STUB_BIN/reboot"
  export SKIP_BOOT_GRACE=1

  export STUB_WLAN_UP=1 STUB_WLAN_CIDR="192.168.0.76/24" STUB_WLAN_GW_PRESENT=1
  export STUB_GW_MAC="3c:78:95:5f:53:88" STUB_SSID="**Mim**"
  export STUB_BOUND_LAN_OK=1 STUB_BOUND_WAN_OK=1 STUB_UNBOUND_WAN_OK=1
  export STUB_TS_PID=1 STUB_TS_OK=1 STUB_CF_OK=1 STUB_DASH_OK=1
}

run_tick_at() {
  echo "$1" > "$STUB_STATE/now_ts"
  sh "$WATCHDOG_SH" --once >/dev/null
}

assert_eq() {
  local got="$1" want="$2" msg="$3"
  if [[ "$got" != "$want" ]]; then
    echo "FAIL [$msg]: got '$got', want '$want'" >&2
    exit 1
  fi
}

assert_grep() {
  local pat="$1" file="$2" msg="$3"
  if ! grep -q "$pat" "$file" 2>/dev/null; then
    echo "FAIL [$msg]: pattern '$pat' not found in $file" >&2
    cat "$file" >&2 || true
    exit 1
  fi
}

assert_not_grep() {
  local pat="$1" file="$2" msg="$3"
  if grep -q "$pat" "$file" 2>/dev/null; then
    echo "FAIL [$msg]: unexpected pattern '$pat' in $file" >&2
    exit 1
  fi
}

# 1. CIDR validation rejects /8 and 100.64.0.0/10, accepts 192.168.0.0/24
setup_case cidr_reject
STUB_WLAN_CIDR="192.0.0.1/8"
run_tick_at 1796800000
assert_not_grep "12900:" "$STUB_STATE/ip_rules" "reject /8 CIDR"
STUB_WLAN_CIDR="100.64.5.1/24"
run_tick_at 1796800060
assert_not_grep "12900:" "$STUB_STATE/ip_rules" "reject 100.64/10 CIDR"
STUB_WLAN_CIDR="192.168.0.76/24"
run_tick_at 1796800120
assert_grep "12900:.*192.168.0.0/24 lookup wlan0" "$STUB_STATE/ip_rules" "accept 192.168.0.0/24"

# 2. ROUTE_BROKEN: bound pass + unbound fail -> escalates 3m/8m/20m
setup_case route_broken
STUB_UNBOUND_WAN_OK=0
run_tick_at 1796800000
assert_eq "$(cat "$WATCHDOG_TMP_DIR/state")" "ROUTE_BROKEN" "route_broken state"
run_tick_at 1796800200
assert_grep "restart:tailscaled" "$STUB_STATE/actions.log" "route_broken 3m restarts tailscaled"
run_tick_at 1796800500
assert_grep "svc wifi disable" "$STUB_STATE/actions.log" "route_broken 8m toggles wifi"
run_tick_at 1796801250
assert_grep "REBOOT" "$STUB_STATE/actions.log" "route_broken 20m reboots"

# 3. 24h ISP_OUTAGE: 0 reboots
setup_case isp_outage
STUB_BOUND_WAN_OK=0 STUB_UNBOUND_WAN_OK=0
for dt in 0 300 900 3600 43200 86400; do
  run_tick_at $((1796800000 + dt))
done
assert_eq "$(cat "$WATCHDOG_TMP_DIR/state")" "ISP_OUTAGE" "isp_outage state"
assert_not_grep "REBOOT" "$STUB_STATE/actions.log" "24h ISP_OUTAGE never reboots"

# 4. LAN_DOWN 25m on mains (usb/present=1, 73%) -> 1 reboot
setup_case lan_down_mains
STUB_BOUND_LAN_OK=0
run_tick_at 1796800000
run_tick_at 1796800200
assert_grep "svc wifi enable" "$STUB_STATE/actions.log" "lan_down tier1"
run_tick_at 1796800500
assert_grep "svc wifi disable" "$STUB_STATE/actions.log" "lan_down tier2"
run_tick_at 1796801500
assert_grep "REBOOT" "$STUB_STATE/actions.log" "lan_down 25m mains reboots"

# 5. LAN_DOWN during mains outage (usb/present=0, 73%) -> 0 reboots, 1 toggle at 15m
setup_case lan_down_usb0
echo "0" > "$STUB_STATE/usb_present"
STUB_BOUND_LAN_OK=0
run_tick_at 1796800000
run_tick_at 1796800500
assert_not_grep "svc wifi disable" "$STUB_STATE/actions.log" "usb0 skips tier2 at 8m"
run_tick_at 1796800950
assert_grep "svc wifi disable" "$STUB_STATE/actions.log" "usb0 allows 1 toggle at 15m"
run_tick_at 1796801500
assert_not_grep "REBOOT" "$STUB_STATE/actions.log" "usb0 never reboots"

# 6. Reboot budget exhausted (3 in 24h) -> 0 further reboots
setup_case reboot_budget
printf '1796790000\n1796794000\n1796798000\n' > "$WATCHDOG_DATA_DIR/reboots.history"
STUB_BOUND_LAN_OK=0
run_tick_at 1796800000
run_tick_at 1796801500
assert_not_grep "REBOOT" "$STUB_STATE/actions.log" "budget exhausted skips reboot"
assert_grep "svc wifi disable" "$STUB_STATE/actions.log" "budget exhausted continues tier2"

# 7. WRONG_NETWORK debounce (3 ticks) + MAC mismatch with WAN OK ignored
setup_case wrong_net_and_mac
STUB_GW_MAC="aa:bb:cc:dd:ee:ff"
run_tick_at 1796800000
run_tick_at 1796800060
assert_eq "$(cat "$WATCHDOG_TMP_DIR/state")" "HEALTHY" "mac mismatch with WAN OK stays HEALTHY"
assert_not_grep "svc wifi disable" "$STUB_STATE/actions.log" "mac mismatch with WAN OK does not toggle"

STUB_SSID="Repeater" STUB_BOUND_WAN_OK=0 STUB_UNBOUND_WAN_OK=0
run_tick_at 1796800120
run_tick_at 1796800180
assert_not_grep "svc wifi disable" "$STUB_STATE/actions.log" "wrong_network debounces 2 ticks"
run_tick_at 1796800240
assert_grep "svc wifi disable" "$STUB_STATE/actions.log" "wrong_network toggles on 3rd tick"

# 8. DAEMON_DOWN: tailscale-dash not restarted while tailscaled unhealthy; backoff works
setup_case daemon_down
STUB_TS_OK=0 STUB_DASH_OK=0
run_tick_at 1796800000
assert_grep "restart:tailscaled" "$STUB_STATE/actions.log" "tailscaled restarted"
assert_not_grep "restart:tailscale-dash" "$STUB_STATE/actions.log" "dash not restarted while tailscaled down"
: > "$STUB_STATE/actions.log"
run_tick_at 1796800060
assert_not_grep "restart:tailscaled" "$STUB_STATE/actions.log" "daemon backoff blocks immediate 2nd restart"

# 9. 2-pass hysteresis
setup_case hysteresis
STUB_BOUND_LAN_OK=0
run_tick_at 1796800000
STUB_BOUND_LAN_OK=1
run_tick_at 1796800060
assert_eq "$(cat "$WATCHDOG_TMP_DIR/ok_streak")" "1" "1 pass gives ok_streak=1"
assert_eq "$(cat "$WATCHDOG_TMP_DIR/state")" "LAN_DOWN" "1 pass does not clear state"
run_tick_at 1796800120
assert_eq "$(cat "$WATCHDOG_TMP_DIR/state")" "HEALTHY" "2 passes transition to HEALTHY"

# 10. disable file -> log-only, 0 rule changes / restarts / reboots
setup_case disable_file
touch "$WATCHDOG_DATA_DIR/disable"
STUB_BOUND_LAN_OK=0
run_tick_at 1796800000
run_tick_at 1796801500
assert_not_grep "ip rule add" "$STUB_STATE/actions.log" "disable skips rules"
assert_not_grep "svc wifi" "$STUB_STATE/actions.log" "disable skips wifi"
assert_not_grep "REBOOT" "$STUB_STATE/actions.log" "disable skips reboot"

# 11. Pre-2024 clock -> no reboot
setup_case pre_2024_clock
STUB_BOUND_LAN_OK=0
run_tick_at 1000
run_tick_at 2500
assert_not_grep "REBOOT" "$STUB_STATE/actions.log" "pre-2024 clock blocks reboot"

echo "ALL 11 WATCHDOG STATE-MACHINE TESTS PASSED"
