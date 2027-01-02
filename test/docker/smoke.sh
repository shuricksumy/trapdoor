#!/usr/bin/env bash
# Docker smoke test: the compose setup with a locally built image, started from
# the files the configurator writes (configurator/render.mjs).
# A fresh install is set up with the setup wizard's API, the web API issues
# certificates, and a VPN client on the host connects through the container.
#
# Needs: docker compose, node, openvpn and curl on the host, sudo (tun device).
# Usage: test/docker/smoke.sh <image>
# shellcheck disable=SC2024 # sudo … >log: the log is written as this user on purpose
set -euo pipefail

IMAGE=${1:?usage: smoke.sh <image>}
REPO=$(cd "$(dirname "$0")/../.." && pwd)
WORK=$(mktemp -d)
WEB=http://127.0.0.1:18080
TOKEN=smoke-web-token
CLIENT_PID=
BOB_PID=

log() { echo "==> $*"; }
dc() { docker compose -f "$WORK/docker-compose.yml" -p tdsmoke "$@"; }
# "cmd | has text" instead of "cmd | grep -q text": with pipefail, grep stopping
# at the first match makes cmd (e.g. "docker compose logs") fail on the closed
# pipe. This one reads everything (grep does not when it prints to /dev/null).
has() { grep "$@" | cat >/dev/null; }
vpnlog() { dc logs vpn 2>&1 | has -F -- "$1"; }
# A second machine: the configurator's files for a node (vpn + agent with TLS, no web).
dr() { docker compose -f "$WORK/remote/docker-compose.yml" --env-file "$WORK/remote/.env" -p tdremote "$@"; }
remotelog() { dr logs agent 2>&1 | has -F -- "$1"; }
api() { curl -fsS -H "Authorization: Bearer $TOKEN" "$@"; }
fail() {
	echo "FAIL: $*" >&2
	dc ps -a || true
	dc logs --tail 40 || true
	[[ -f $WORK/client.log ]] && tail -20 "$WORK/client.log"
	exit 1
}
cleanup() {
	[[ -n $CLIENT_PID ]] && sudo kill "$CLIENT_PID" 2>/dev/null || true
	[[ -n $BOB_PID ]] && sudo kill "$BOB_PID" 2>/dev/null || true
	sudo wg-quick down /etc/wireguard/tdsmoke.conf >/dev/null 2>&1 || true
	sudo rm -f /etc/wireguard/tdsmoke.conf
	dr down -v >/dev/null 2>&1 || true
	dc down -v --remove-orphans >/dev/null 2>&1 || true
	sudo rm -rf "$WORK"
}
trap cleanup EXIT

node "$REPO/configurator/render.mjs" "$WORK" '{"tz":"Europe/Dublin","ovpnPort":11194,"ovpn2":true,"ovpn2Port":11195,"ovpn2Proto":"tcp",
	"wg":true,"wgPort":15182,"awg":true,"awgPort":15183,"webPort":18080,"passphrase":true,"joinSecret":true}'
mkdir -p "$WORK/openvpn"
# Only what the test itself needs on top (the last line of a name counts).
cat >>"$WORK/.env" <<ENV
TD_IMAGE=$IMAGE
TD_WEB_API_TOKEN=$TOKEN
TD_SCRIPTS=on
TD_COOKIE_SECURE=false
ENV

log "image runs as non-root and reports its version"
docker run --rm "$IMAGE" version
[[ $(docker run --rm --entrypoint id "$IMAGE" -u) == 10001 ]] || fail "image does not run as uid 10001"

log "compose up (the vpn container waits for server.conf)"
(cd "$WORK" && dc up -d)
for _ in $(seq 60); do curl -fs "$WEB/healthz" >/dev/null 2>&1 && break; sleep 1; done
curl -fs "$WEB/healthz" >/dev/null || fail "web not healthy"
curl -fs "$WEB/" | has 'id="app"' || fail "UI not served"

log "setup wizard: needed, container port fixed, then create the server"
api "$WEB/api/v1/servers/openvpn/setup" >"$WORK/setup-status.json"
grep -q '"needed":true' "$WORK/setup-status.json" || fail "setup not needed: $(cat "$WORK/setup-status.json")"
grep -q '"fixed_port":1194' "$WORK/setup-status.json" || fail "no fixed port: $(cat "$WORK/setup-status.json")"
grep -q '"public_port":11194' "$WORK/setup-status.json" || fail "public port not from VPN_PORT"
api -H "Content-Type: application/json" -m 90 \
	-d '{"public_host":"127.0.0.1","public_port":11194,"subnet":"10.77.0.0/24","dns":["10.77.0.1"],"server_cert_days":3650,"pki":{"ca_days":7300,"cert_days":400,"crl_days":180,"dn":"org","country":"US","org":"Smoke Test"}}' \
	"$WEB/api/v1/servers/openvpn/setup" >"$WORK/setup.json" || fail "setup failed"
grep -q '"running":true' "$WORK/setup.json" || fail "OpenVPN not running after setup: $(cat "$WORK/setup.json")"
vpnlog "NAT 10.77.0.0/255.255.255.0" || fail "NAT not derived from server.conf"
sudo grep -q "^remote 127.0.0.1 11194$" "$WORK/openvpn/client-template.txt" || fail "client template"
code=$(curl -s -o /dev/null -w '%{http_code}' -H "Authorization: Bearer $TOKEN" -H "Content-Type: application/json" \
	-d '{"public_host":"127.0.0.1"}' "$WEB/api/v1/servers/openvpn/setup")
[[ $code == 409 ]] || fail "second setup answered $code, want 409"

log "certificate settings from the setup: <pki>/vars, a 20-year CA, a 10-year server certificate, org names"
PKI=$WORK/openvpn/easy-rsa/pki
sudo grep -q '^set_var EASYRSA_CA_EXPIRE    "7300"$' "$PKI/vars" || fail "vars: $(sudo cat "$PKI/vars")"
sudo openssl x509 -in "$PKI/ca.crt" -noout -subject | has "O *= *Smoke Test" || fail "CA subject: $(sudo openssl x509 -in "$PKI/ca.crt" -noout -subject)"
sudo openssl x509 -in "$PKI/ca.crt" -noout -checkend $((7290 * 86400)) >/dev/null || fail "CA shorter than 20 years"
sudo openssl x509 -in "$PKI/issued/server.crt" -noout -checkend $((3640 * 86400)) >/dev/null || fail "server certificate shorter than 10 years"
sudo openssl crl -in "$PKI/crl.pem" -noout -nextupdate >/dev/null || fail "no CRL"

log "agent reaches OpenVPN's management interface (shared network namespace)"
for _ in $(seq 60); do api "$WEB/api/v1/status" | has '"openvpn_version":"OpenVPN' && break; sleep 1; done
api "$WEB/api/v1/status" | has '"openvpn_version":"OpenVPN' || fail "agent cannot reach management"
dc exec -T vpn sh -c 'netstat -ltn 2>/dev/null || ss -ltn' | has '127.0.0.1:2080' || fail "management not on 127.0.0.1"

log "admin user via CLI in the web container, login with cookie"
echo "smoke-admin-password" | dc exec -T web trapdoor user add admin >/dev/null
JAR=$WORK/jar
curl -fsS -c "$JAR" -H "Content-Type: application/json" -d '{"username":"admin","password":"smoke-admin-password"}' "$WEB/api/v1/auth/login" >/dev/null || fail "login"

log "issue alice through the UI's API and connect from the host"
curl -fsS -b "$JAR" -H "Origin: $WEB" -H "Content-Type: application/json" -d '{"name":"alice"}' "$WEB/api/v1/servers/openvpn/certs" >/dev/null
curl -fsS -b "$JAR" "$WEB/api/v1/servers/openvpn/certs/alice/ovpn" >"$WORK/alice.ovpn" || fail "download profile"
sudo openvpn --config "$WORK/alice.ovpn" >"$WORK/client.log" 2>&1 &
CLIENT_PID=$!
for _ in $(seq 30); do grep -q "Initialization Sequence Completed" "$WORK/client.log" 2>/dev/null && break; sleep 1; done
grep -q "Initialization Sequence Completed" "$WORK/client.log" || fail "alice could not connect"
sudo openssl x509 -in "$PKI/issued/alice.crt" -noout -subject | has "C *= *US, O *= *Smoke Test, CN *= *alice" || fail "alice subject: $(sudo openssl x509 -in "$PKI/issued/alice.crt" -noout -subject)"
! sudo openssl x509 -in "$PKI/issued/alice.crt" -noout -checkend $((401 * 86400)) >/dev/null || fail "alice longer than 400 days"
for _ in $(seq 15); do curl -fsS -b "$JAR" "$WEB/api/v1/servers/openvpn/sessions" | has '"name":"alice"' && break; sleep 1; done
curl -fsS -b "$JAR" "$WEB/api/v1/servers/openvpn/sessions" | has '"name":"alice"' || fail "alice not in live sessions"
ping -c 2 -W 2 10.77.0.1 >/dev/null || fail "no traffic through the tunnel"

log "tools: ping, traceroute and the route to alice from the server's network (the agent shares the vpn container's)"
alice_ip=$(curl -fsS -b "$JAR" "$WEB/api/v1/servers/openvpn/sessions" | python3 -c 'import json,sys; print([s["virtual_address"] for s in json.load(sys.stdin)["sessions"] if s["name"]=="alice"][0])')
tool() { curl -sS -b "$JAR" -H "Origin: $WEB" -H "Content-Type: application/json" -d "$2" "$WEB/api/v1/servers/openvpn/tools/$1"; }
tool ping "{\"target\":\"$alice_ip\",\"count\":2}" | has '"ok":true' || fail "tools: no ping to alice: $(tool ping "{\"target\":\"$alice_ip\",\"count\":2}")"
tool traceroute "{\"target\":\"$alice_ip\"}" | has '"ok":true' || fail "tools: traceroute to alice: $(tool traceroute "{\"target\":\"$alice_ip\"}")"
tool route "{\"target\":\"$alice_ip\"}" | has "dev tun" || fail "tools: alice is not routed through the tunnel: $(tool route "{\"target\":\"$alice_ip\"}")"
tool ping '{"target":"-c 99 127.0.0.1"}' | has '"error"' || fail "tools: an option was accepted as a target"

log "speed limits: written by the agent, applied by the vpn container with tc (alice's address from her session)"
vpntc() { dc exec -T vpn sh -c "tc $1 show dev \$(ls /sys/class/net | grep -E '^tun[0-9]+\$' | head -1)"; }
api -X PUT -H "Content-Type: application/json" -m 30 -d '{"down":3000,"up":1000}' \
	"$WEB/api/v1/servers/openvpn/limits/clients/alice" >"$WORK/lim.json" || fail "save alice's speed"
grep -q '"applied":true' "$WORK/lim.json" || fail "speed limits not applied: $(cat "$WORK/lim.json")"
grep -q "\"alice\":\"$alice_ip\"" "$WORK/lim.json" || fail "alice's session address not used: $(cat "$WORK/lim.json")"
vpntc class | has "rate 3Mbit" || fail "no HTB class in the container: $(vpntc class)"
dc exec -T vpn ip link show tq-openvpn >/dev/null || fail "no IFB device for uploads"
vpnlog "speed limits applied" || fail "no apply log"
ping -c 2 -W 2 10.77.0.1 >/dev/null || fail "no traffic with a speed limit"
# The part that applies them ("trapdoor vpn") comes back by itself when it ends.
dc exec -T vpn sh -c 'pkill -KILL -f "^trapdoor vpn" && tc qdisc del dev $(ls /sys/class/net | grep -E "^tun[0-9]+\$" | head -1) root'
for _ in $(seq 15); do vpntc class | has "rate 3Mbit" && break; sleep 1; done
vpntc class | has "rate 3Mbit" || fail "speed limits not back after 'trapdoor vpn' was killed"
api -X PUT -H "Content-Type: application/json" -m 30 -d '{}' "$WEB/api/v1/servers/openvpn/limits/clients/alice" | has '"applied":true' || fail "clearing the speed not applied"
! vpntc qdisc | has htb || fail "HTB left without limits: $(vpntc qdisc)"

log "revoke disconnects alice"
curl -fsS -b "$JAR" -H "Origin: $WEB" -X POST "$WEB/api/v1/servers/openvpn/certs/alice/revoke" >/dev/null
for _ in $(seq 10); do curl -fsS -b "$JAR" "$WEB/api/v1/servers/openvpn/sessions" | has '"name":"alice"' || break; sleep 1; done
! curl -fsS -b "$JAR" "$WEB/api/v1/servers/openvpn/sessions" | has '"name":"alice"' || fail "revoked alice still online"

log "server config: change via the web API, restart through management (supervised SIGTERM)"
wj() { curl -fsS -b "$JAR" -H "Origin: $WEB" -H "Content-Type: application/json" "$@"; }
wj "$WEB/api/v1/servers/openvpn/server/config" >"$WORK/sc.json"
python3 - "$WORK/sc.json" >"$WORK/sc-new.json" <<'PY'
import json, sys
c = json.load(open(sys.argv[1]))
s = c["settings"]
s["dns"] = ["9.9.9.9"]
print(json.dumps({"base_version": c["version"], "settings": s}))
PY
wj -X PUT -d @"$WORK/sc-new.json" "$WEB/api/v1/servers/openvpn/server/config" >/dev/null || fail "save server config"
wj -X POST -d '{"rollback":true}' "$WEB/api/v1/servers/openvpn/server/restart" >"$WORK/restart.json"
grep -q '"ok":true' "$WORK/restart.json" || fail "restart: $(cat "$WORK/restart.json")"
# Not "(restart requested)": 'trapdoor vpn' was killed above, and the new one does not see the exit code of the OpenVPN it took over.
vpnlog "openvpn: exited, starting again" || fail "supervisor did not restart OpenVPN"
api "$WEB/api/v1/status" | has '"openvpn_version":"OpenVPN' || fail "agent lost OpenVPN after restart (network namespace)"

log "UDP and TCP on one port (OpenVPN 2.7): a client falls back to TCP when UDP does not answer"
wj "$WEB/api/v1/servers/openvpn/server/config" >"$WORK/sc3.json"
grep -q '"udp_tcp_supported":true' "$WORK/sc3.json" || fail "image's OpenVPN cannot listen on UDP and TCP"
setproto() {
	python3 - "$WORK/sc3.json" "$1" >"$WORK/sc-proto.json" <<'PY'
import json, sys
c = json.load(open(sys.argv[1]))
c["settings"]["proto"] = sys.argv[2]
print(json.dumps({"base_version": c["version"], "settings": c["settings"]}))
PY
	wj -X PUT -d @"$WORK/sc-proto.json" "$WEB/api/v1/servers/openvpn/server/config" >"$WORK/sc3.json" || fail "save proto $1"
	wj -X POST -d '{"rollback":true}' "$WEB/api/v1/servers/openvpn/server/restart" | has '"ok":true' || fail "restart with proto $1"
}
setproto udp+tcp
sudo grep -q "^local \* 1194 tcp-server$" "$WORK/openvpn/server.conf" || fail "no TCP socket in server.conf"
grep -q '"proto":"udp+tcp"' "$WORK/sc3.json" || fail "settings do not read back as udp+tcp"
curl -fsS -b "$JAR" -H "Origin: $WEB" -H "Content-Type: application/json" -d '{"name":"carol"}' "$WEB/api/v1/servers/openvpn/certs" >/dev/null
curl -fsS -b "$JAR" "$WEB/api/v1/servers/openvpn/certs/carol/ovpn" >"$WORK/carol.ovpn" || fail "download carol's profile"
grep -q "^remote 127.0.0.1 11194 udp$" "$WORK/carol.ovpn" && grep -q "^remote 127.0.0.1 11194 tcp-client$" "$WORK/carol.ovpn" &&
	grep -q "^server-poll-timeout 10$" "$WORK/carol.ovpn" || fail "profile has no UDP + TCP remotes: $(grep -E '^(remote|proto|server-poll)' "$WORK/carol.ovpn")"
# UDP to a port nobody answers on; TCP straight to the container (its 1194/tcp is not published).
vpnip=$(docker inspect -f '{{range .NetworkSettings.Networks}}{{.IPAddress}}{{end}}' "$(dc ps -q vpn)")
sed -e "s/^remote 127.0.0.1 11194 udp$/remote 127.0.0.1 11999 udp/" -e "s/^remote 127.0.0.1 11194 tcp-client$/remote $vpnip 1194 tcp-client/" "$WORK/carol.ovpn" >"$WORK/carol-fallback.ovpn"
sudo openvpn --config "$WORK/carol-fallback.ovpn" >"$WORK/client.log" 2>&1 &
for _ in $(seq 60); do grep -q "Initialization Sequence Completed" "$WORK/client.log" 2>/dev/null && break; sleep 1; done
grep -q "Initialization Sequence Completed" "$WORK/client.log" || fail "carol could not connect over TCP"
grep -q "TCP" "$WORK/client.log" || fail "carol did not use TCP"
for _ in $(seq 15); do curl -fsS -b "$JAR" "$WEB/api/v1/servers/openvpn/sessions" | has '"name":"carol"' && break; sleep 1; done
curl -fsS -b "$JAR" "$WEB/api/v1/servers/openvpn/sessions" | has '"name":"carol"' || fail "carol (TCP) not in live sessions"
sudo pkill -f "carol-fallback.ovpn" || true
setproto udp
! sudo grep -q "^local " "$WORK/openvpn/server.conf" || fail "local lines left after going back to UDP"

log "a config that passes the checks but cannot start is rolled back"
wj "$WEB/api/v1/servers/openvpn/server/config" >"$WORK/sc2.json"
python3 - "$WORK/sc2.json" >"$WORK/sc-bad.json" <<'PY'
import json, sys
c = json.load(open(sys.argv[1]))
print(json.dumps({"base_version": c["version"], "raw": c["raw"] + "local 203.0.113.99\n"}))
PY
wj -X PUT -d @"$WORK/sc-bad.json" "$WEB/api/v1/servers/openvpn/server/config" >/dev/null || fail "save bad-at-start config"
curl -sS -b "$JAR" -H "Origin: $WEB" -H "Content-Type: application/json" -m 150 -X POST -d '{"rollback":true}' "$WEB/api/v1/servers/openvpn/server/restart" >"$WORK/rollback.json"
grep -q '"rolled_back":true' "$WORK/rollback.json" || fail "no rollback: $(cat "$WORK/rollback.json")"
grep -q "running again" "$WORK/rollback.json" || fail "OpenVPN not back after rollback: $(cat "$WORK/rollback.json")"
! sudo grep -q "203.0.113.99" "$WORK/openvpn/server.conf" || fail "bad config still in place"
grep -q "9.9.9.9" "$WORK/openvpn/server.conf" || fail "rolled back to the wrong version"

log "access rules: written by the agent, applied by the vpn container (TD_FIREWALL=file)"
api -X PUT -H "Content-Type: application/json" -m 30 \
	-d '{"enabled":true,"default":"deny","rules":[{"to":"10.77.0.1","proto":"icmp","action":"allow"}]}' \
	"$WEB/api/v1/servers/openvpn/firewall" >"$WORK/fw.json" || fail "save access rules"
grep -q '"applied":true' "$WORK/fw.json" || fail "rules not applied: $(cat "$WORK/fw.json")"
dc exec -T vpn iptables -S TD-FWD | has -- "-d 10.77.0.1/32 -p icmp -j ACCEPT" || fail "rule not in the container"
dc exec -T vpn iptables -C FORWARD -i tun+ -j TD-FWD || fail "no FORWARD jump"
vpnlog "access rules applied" || fail "no apply log"
# They hold while the part that applies them is gone, and it takes changes again when it is back.
dc exec -T vpn pkill -KILL -f "^trapdoor vpn"
dc exec -T vpn iptables -C FORWARD -i tun+ -j TD-FWD || fail "access rules gone with 'trapdoor vpn'"
api -X PUT -H "Content-Type: application/json" -m 30 \
	-d '{"enabled":true,"default":"deny","rules":[{"to":"10.77.0.1","proto":"icmp","action":"allow"},{"to":"10.77.0.9","proto":"icmp","action":"allow"}]}' \
	"$WEB/api/v1/servers/openvpn/firewall" | has '"applied":true' || fail "access rules not applied after 'trapdoor vpn' was killed"
dc exec -T vpn iptables -S TD-FWD | has -- "-d 10.77.0.9/32 -p icmp -j ACCEPT" || fail "changed rule not in the container"
[[ $(dc exec -T vpn iptables -S FORWARD | grep -c -- "-j TD-FWD") == 1 ]] || fail "more than one jump to TD-FWD"
# The new one takes over the running OpenVPN.
ovpid() { dc exec -T vpn pgrep -f "^openvpn --config" | tr -d '\r'; }
pid=$(ovpid)
dc exec -T vpn pkill -KILL -f "^trapdoor vpn"
sleep 4
[[ -n $pid && $(ovpid) == "$pid" ]] || fail "OpenVPN was started again with 'trapdoor vpn'"
! dc exec -T agent iptables -N TD-PROBE >/dev/null 2>&1 || fail "agent container can change the firewall"

log "WireGuard: created through the web API, run by the vpn container (TD_WIREGUARD=file)"
api -H "Content-Type: application/json" \
	-d '{"type":"wireguard","id":"wg0","name":"Smoke","port":15182,"public_host":"127.0.0.1","subnet":"10.78.0.0/24","allowed_ips":["10.78.0.0/24"]}' \
	"$WEB/api/v1/servers" >"$WORK/wg.json" || fail "create WireGuard server"
wgrunning() { api "$WEB/api/v1/status" | has '"id":"wg0"[^}]*"running":true'; }
for _ in $(seq 20); do wgrunning && break; sleep 1; done
wgrunning || fail "wg0 not running: $(api "$WEB/api/v1/status")"
vpnlog "wireguard wg0: up (10.78.0.1/24)" || fail "no wg0 up log"
sudo head -1 "$WORK/wireguard/wg0.dump" | has '^(hidden)' || fail "private key in the dump file"
api -H "Content-Type: application/json" -d '{"name":"wgsmoke"}' "$WEB/api/v1/servers/wg0/peers" >/dev/null || fail "add WireGuard client"
sudo mkdir -p /etc/wireguard
api "$WEB/api/v1/servers/wg0/peers/wgsmoke/conf" | sudo sh -c 'umask 077; cat >/etc/wireguard/tdsmoke.conf'
sudo wg-quick up /etc/wireguard/tdsmoke.conf >/dev/null 2>&1 || fail "host WireGuard client"
wgping() { ping -c 1 -W 1 10.78.0.1 >/dev/null 2>&1; }
for _ in $(seq 15); do wgping && break; sleep 1; done
wgping || fail "no ping through WireGuard: $(dc logs --tail 20 vpn)"
! sudo awk -F'\t' 'NR > 1 && $2 != "(hidden)"' "$WORK/wireguard/wg0.dump" | has . || fail "preshared key in the dump file"
for _ in $(seq 10); do api "$WEB/api/v1/servers/wg0/sessions" | has '"name":"wgsmoke"' && break; sleep 1; done
api "$WEB/api/v1/servers/wg0/sessions" | has '"name":"wgsmoke"' || fail "wgsmoke not in live sessions"
log "WireGuard NAT off (a routed setup) and on again: the vpn container follows, the client stays connected"
wgnat() { dc exec -T vpn iptables -t nat -S POSTROUTING | has -- "-s 10.78.0.0/24 .*MASQUERADE"; }
wgnat || fail "no NAT rule for wg0: $(dc exec -T vpn iptables -t nat -S POSTROUTING)"
api "$WEB/api/v1/servers/wg0/settings" | sed 's/"nat":true/"nat":false/' |
	api -X PUT -H "Content-Type: application/json" -d @- "$WEB/api/v1/servers/wg0/settings" | has '"nat":false' || fail "NAT off not saved"
for _ in $(seq 15); do wgnat || break; sleep 1; done
! wgnat || fail "NAT rule still there: $(dc exec -T vpn iptables -t nat -S POSTROUTING)"
vpnlog "wireguard wg0: NAT off" || fail "no NAT off log"
wgping || fail "no ping through WireGuard with NAT off"
api "$WEB/api/v1/servers/wg0/settings" | sed 's/"nat":false/"nat":true/' |
	api -X PUT -H "Content-Type: application/json" -d @- "$WEB/api/v1/servers/wg0/settings" | has '"nat":true' || fail "NAT on not saved"
for _ in $(seq 15); do wgnat && break; sleep 1; done
wgnat || fail "NAT rule not back"
api -X PUT -H "Content-Type: application/json" -m 30 -d '{"enabled":true,"default":"deny","rules":[]}' \
	"$WEB/api/v1/servers/wg0/firewall" >"$WORK/wgfw.json" || fail "save WireGuard rules"
grep -q '"applied":true' "$WORK/wgfw.json" || fail "WireGuard rules not applied by the container: $(cat "$WORK/wgfw.json")"
dc exec -T vpn iptables -C FORWARD -i wg0 -j TD-wg0 || fail "no jump to TD-wg0 in the container"
sleep 1
! wgping || fail "ping passes although the WireGuard rules block everything"
api -X PUT -H "Content-Type: application/json" -m 30 -d '{"enabled":true,"default":"deny","rules":[{"client":"wgsmoke","proto":"icmp","action":"allow"}]}' \
	"$WEB/api/v1/servers/wg0/firewall" | has '"applied":true' || fail "allow rule not applied"
for _ in $(seq 5); do wgping && break; sleep 1; done
wgping || fail "allowed ping blocked"
# A network added behind a running client gets its route at once, and nobody is disconnected.
wgindex() { dc exec -T vpn cat /sys/class/net/wg0/ifindex | tr -d '\r'; }
index=$(wgindex)
api -X PUT -H "Content-Type: application/json" -d '{"lan":["192.168.177.0/24"],"settings":{}}' "$WEB/api/v1/servers/wg0/peers/wgsmoke" >"$WORK/wgnet.json" || fail "add a network behind wgsmoke"
wgroute() { dc exec -T vpn ip route show dev wg0 | has "192.168.177.0/24"; }
for _ in $(seq 10); do wgroute && break; sleep 1; done
wgroute || fail "no route to the network behind wgsmoke: $(cat "$WORK/wgnet.json")"
api -X PUT -H "Content-Type: application/json" -d '{"lan":[],"settings":{}}' "$WEB/api/v1/servers/wg0/peers/wgsmoke" >/dev/null || fail "remove the network"
for _ in $(seq 10); do wgroute || break; sleep 1; done
! wgroute || fail "the route is still there"
[[ $(wgindex) == "$index" ]] || fail "wg0 was made again"
# Own scripts (TD_SCRIPTS=on): run by the vpn container while wg0 is up, undone when cleared.
api -X PUT -H "Content-Type: application/json" \
	-d '{"isolate":true,"up":"#!/bin/sh\niptables -I INPUT 1 -i \"$IFACE\" -p icmp -j REJECT\n","down":"#!/bin/sh\niptables -D INPUT -i \"$IFACE\" -p icmp -j REJECT\n"}' \
	"$WEB/api/v1/servers/wg0/scripts" >"$WORK/scripts.json" || fail "save scripts: $(cat "$WORK/scripts.json")"
scriptsok() { api "$WEB/api/v1/servers/wg0/scripts" | has '"state":"ok"'; }
for _ in $(seq 10); do scriptsok && break; sleep 1; done
scriptsok || fail "scripts not applied: $(api "$WEB/api/v1/servers/wg0/scripts"; vpnlog scripts)"
dc exec -T vpn iptables -S FORWARD | has -- "-A FORWARD -i wg0 -j TDH-wg0" || fail "no TDH-wg0 chain for the isolation preset"
! wgping || fail "ping passes although the start script rejects it"
api -X PUT -H "Content-Type: application/json" -d '{}' "$WEB/api/v1/servers/wg0/scripts" >/dev/null || fail "clear scripts"
for _ in $(seq 10); do wgping && break; sleep 1; done
wgping || fail "ping still blocked after the scripts were cleared"
! dc exec -T vpn sh -c 'iptables -S; iptables -t nat -S' | has TDH || fail "TDH rules left after the scripts were cleared"
log "WireGuard scripts: presets and an own start script applied, undone when cleared"
api -X PUT -H "Content-Type: application/json" -d '{"disabled":true}' "$WEB/api/v1/servers/wg0/peers/wgsmoke" >/dev/null
for _ in $(seq 10); do vpnlog "wireguard wg0: peers updated" && break; sleep 1; done
sleep 1
! wgping || fail "disabled WireGuard client still gets through"
# An end date in the past keeps it off the interface; none brings it back.
api -X PUT -H "Content-Type: application/json" -d '{"disabled":false,"settings":{"expires_at":"2000-01-01T00:00:00Z"}}' \
	"$WEB/api/v1/servers/wg0/peers/wgsmoke" | has '"expired":true' || fail "past end date not reported as expired"
sleep 3
! wgping || fail "expired WireGuard client gets through"
api -X PUT -H "Content-Type: application/json" -d '{"settings":{}}' "$WEB/api/v1/servers/wg0/peers/wgsmoke" >/dev/null
for _ in $(seq 15); do wgping && break; sleep 1; done
wgping || fail "client without an end date blocked"
log "WireGuard end date: an expired client is off the interface, back without one"
sudo wg-quick down /etc/wireguard/tdsmoke.conf >/dev/null 2>&1 || true
api -X DELETE "$WEB/api/v1/servers/wg0" || fail "remove WireGuard server"
for _ in $(seq 10); do dc exec -T vpn ip link show wg0 >/dev/null 2>&1 || break; sleep 1; done
! dc exec -T vpn ip link show wg0 >/dev/null 2>&1 || fail "wg0 still up after remove"
for _ in $(seq 10); do dc exec -T vpn iptables -S TD-wg0 >/dev/null 2>&1 || break; sleep 1; done
! dc exec -T vpn iptables -S TD-wg0 >/dev/null 2>&1 || fail "TD-wg0 left after remove"
log "WireGuard client connected through the container; disable and remove work"

# Each level in turn on the same port: 2.0 (the default) and 3.1 (header
# protection, random trailers, no cookie replies, client timings).
for level in 2.0 3.1; do
	id=awg${level%%.*}
	log "AmneziaWG $level: obfuscated server $id in the container (userspace), a client from the image connects"
	api -H "Content-Type: application/json" \
		-d '{"type":"amneziawg","id":"'"$id"'","port":15183,"public_host":"127.0.0.1","subnet":"10.79.0.0/24","allowed_ips":["10.79.0.0/24"],"awg_level":"'"$level"'"}' \
		"$WEB/api/v1/servers" >"$WORK/awg.json" || fail "create AmneziaWG $level server"
	grep -q '"level":"'"$level"'"' "$WORK/awg.json" || fail "no $level obfuscation: $(cat "$WORK/awg.json")"
	awgrunning() { api "$WEB/api/v1/status" | has '"id":"'"$id"'"[^}]*"running":true'; }
	for _ in $(seq 20); do awgrunning && break; sleep 1; done
	awgrunning || fail "$id not running: $(api "$WEB/api/v1/status"; dc logs --tail 20 vpn)"
	dc exec -T vpn awg show "$id" | has "h4: " || fail "$id has no obfuscation settings"
	api -H "Content-Type: application/json" -d '{"name":"awgsmoke"}' "$WEB/api/v1/servers/$id/peers" >/dev/null || fail "add AmneziaWG client"
	api "$WEB/api/v1/servers/$id/peers/awgsmoke/conf" >"$WORK/awgc.conf"
	grep -q "^S3 = " "$WORK/awgc.conf" && grep -q "^H1 = [0-9]*-[0-9]*$" "$WORK/awgc.conf" || fail "client config lacks obfuscation: $(grep -v Key "$WORK/awgc.conf")"
	if [[ $level == 3.1 ]]; then
		grep -q "^HeaderProtectionKey = " "$WORK/awgc.conf" && grep -q "^RandomTrailers = on$" "$WORK/awgc.conf" &&
			grep -q "^RekeyAfterTime = " "$WORK/awgc.conf" || fail "client config lacks 3.1 settings: $(grep -v Key "$WORK/awgc.conf")"
	fi
	# The image has the AmneziaWG tools: run the client from it, in the host's network.
	docker run --rm --network host --cap-add NET_ADMIN --device /dev/net/tun -u root --entrypoint bash \
		-v "$WORK/awgc.conf:/c.conf:ro" "$IMAGE" -c '
		mkdir -p /etc/amnezia/amneziawg && install -m 600 /c.conf /etc/amnezia/amneziawg/tdawgc.conf
		awg-quick up tdawgc >/dev/null 2>&1 || exit 2
		for i in $(seq 15); do ping -c 1 -W 1 10.79.0.1 >/dev/null 2>&1 && ok=1 && break; done
		awg-quick down tdawgc >/dev/null 2>&1
		[ -n "${ok:-}" ]' || fail "no ping through AmneziaWG $level (rc $?)"
	api -X DELETE "$WEB/api/v1/servers/$id" || fail "remove AmneziaWG server"
	for _ in $(seq 10); do dc exec -T vpn ip link show "$id" >/dev/null 2>&1 || break; sleep 1; done
	! dc exec -T vpn ip link show "$id" >/dev/null 2>&1 || fail "$id still up after remove"
	log "AmneziaWG $level client connected through the obfuscated tunnel; remove works"
done

log "second OpenVPN server: added through the web API, TCP, run by the vpn container"
J=(-H "Content-Type: application/json")
api "${J[@]}" -d '{"type":"openvpn","id":"ovpn-tcp","name":"TCP","port":11195,"proto":"tcp"}' \
	"$WEB/api/v1/servers" >"$WORK/ovpn2.json" || fail "add OpenVPN server"
api "$WEB/api/v1/servers/ovpn-tcp/setup" | has '"needed":true' || fail "setup status of the second server"
api "${J[@]}" -m 60 -d '{"public_host":"127.0.0.1","subnet":"10.80.0.0/24"}' \
	"$WEB/api/v1/servers/ovpn-tcp/setup" >"$WORK/setup2.json" || fail "setup of the second server"
grep -q '"running":true' "$WORK/setup2.json" || fail "second OpenVPN not running: $(cat "$WORK/setup2.json")"
vpnlog "ovpn-tcp: NAT 10.80.0.0/255.255.255.0" || fail "no NAT for the second server"
dc exec -T vpn ip link show ovpn-tcp >/dev/null || fail "no ovpn-tcp device"
api "${J[@]}" -d '{"name":"bob"}' "$WEB/api/v1/servers/ovpn-tcp/certs" >/dev/null || fail "issue bob"
api "$WEB/api/v1/servers/ovpn-tcp/certs/bob/ovpn" >"$WORK/bob.ovpn" || fail "download bob's profile"
grep -q "^remote 127.0.0.1 11195" "$WORK/bob.ovpn" && grep -q "^proto tcp" "$WORK/bob.ovpn" || fail "bob's profile: $(head -20 "$WORK/bob.ovpn")"
# A client script for bob (and not for others): runs as nobody, without the agent's secrets.
CS=$WEB/api/v1/client-scripts
api -X PUT "${J[@]}" -d '{"grace_minutes":1}' "$WEB/api/v1/presence" >/dev/null || fail "presence settings"
cat >"$WORK/cs.json" <<'JSON'
{"version":"","content":"#!/bin/bash\n[[ $TD_EVENT == online || $TD_EVENT == offline ]] || exit 9\necho \"$TD_EVENT $TD_SERVER_ID/$TD_CLIENT $TD_VPN_ADDRESS uid=$(id -u) token=[$TD_AGENT_TOKEN]\"\ncat /etc/openvpn/easy-rsa/pki/private/ca.key 2>/dev/null\ntrue\n"}
JSON
api -X PUT "${J[@]}" -d @"$WORK/cs.json" "$CS/-/bob.sh" >"$WORK/cs.out" || fail "save the client script: $(cat "$WORK/cs.out")"
api -X PUT "${J[@]}" -d '{"on":true,"online":true,"offline":true,"clients":["ovpn-tcp/bob"]}' "$CS/-/bob.sh/rule" >/dev/null || fail "client script rule"
api "${J[@]}" -d '{"event":"online"}' "$CS/-/bob.sh/test" | has '"output":"online openvpn/my-phone 10.8.0.10 uid=65534 token=\[\]"' || fail "client script test: $(api "${J[@]}" -d '{"event":"online"}' "$CS/-/bob.sh/test")"
code=$(curl -s -o /dev/null -w '%{http_code}' -H "Authorization: Bearer $TOKEN" -X PUT "${J[@]}" -d '{"version":"","content":"if true; then"}' "$CS/-/broken.sh")
[[ $code == 422 ]] || fail "a script with a syntax error answered $code, want 422"
csran() { api "$CS" | has -F "\"output\":\"$1 ovpn-tcp/bob 10.80.0."; }
sudo openvpn --config "$WORK/bob.ovpn" >"$WORK/bob.log" 2>&1 &
BOB_PID=$!
for _ in $(seq 30); do grep -q "Initialization Sequence Completed" "$WORK/bob.log" 2>/dev/null && break; sleep 1; done
grep -q "Initialization Sequence Completed" "$WORK/bob.log" || fail "bob could not connect over TCP: $(tail -20 "$WORK/bob.log")"
ping -c 2 -W 2 10.80.0.1 >/dev/null || fail "no traffic through the second server"
for _ in $(seq 15); do api "$WEB/api/v1/servers/ovpn-tcp/sessions" | has '"name":"bob"' && break; sleep 1; done
api "$WEB/api/v1/servers/ovpn-tcp/sessions" | has '"name":"bob"' || fail "bob not in the second server's sessions"
! api "$WEB/api/v1/servers/openvpn/certs" | has '"name":"bob"' || fail "bob in the first server's clients"
for _ in $(seq 60); do csran online && break; sleep 1; done
csran online || fail "the client script did not run for bob: $(api "$CS")"
log "client script: runs as nobody when bob comes online"
api -X PUT "${J[@]}" -m 30 -d '{"enabled":true,"default":"deny","rules":[{"to":"10.80.0.1","proto":"icmp","action":"allow"}]}' \
	"$WEB/api/v1/servers/ovpn-tcp/firewall" >"$WORK/fw2.json" || fail "save access rules of the second server"
grep -q '"applied":true' "$WORK/fw2.json" || fail "second server's rules not applied: $(cat "$WORK/fw2.json")"
dc exec -T vpn iptables -C FORWARD -i ovpn-tcp -j TD-ovpn-tcp || fail "no jump to TD-ovpn-tcp"

log "emergency access: refused bob is let in for a while, reached at his address, and refused again afterwards"
EM=$WEB/api/v1/servers/ovpn-tcp/emergency
api -X POST "$WEB/api/v1/servers/ovpn-tcp/certs/bob/revoke" >/dev/null || fail "revoke bob"
for _ in $(seq 40); do vpnlog "certificate revoked: CN=bob" && break; sleep 1; done
vpnlog "certificate revoked: CN=bob" || fail "revoked bob does not try again"
for _ in $(seq 40); do api "$WEB/api/v1/servers/ovpn-tcp/attempts" | python3 -c 'import json,sys; sys.exit(0 if any(r["name"]=="bob" and r["revoked"] for r in json.load(sys.stdin)["refused"]) else 1)' && break; sleep 1; done
api "$WEB/api/v1/servers/ovpn-tcp/attempts" | has '"refused":\[{"name":"bob"' || fail "bob not listed as refused: $(api "$WEB/api/v1/servers/ovpn-tcp/attempts")"
code=$(curl -s -o /dev/null -w '%{http_code}' -H "Authorization: Bearer $TOKEN" "${J[@]}" -d '{"client":"bob","minutes":10}' "$EM")
[[ $code == 409 ]] || fail "a revoked client was let in without asking ($code)"
api "${J[@]}" -m 40 -d '{"client":"bob","minutes":10,"allow_revoked":true}' "$EM" >"$WORK/em.json" || fail "emergency access did not start"
for _ in $(seq 60); do api "$EM" | has '"state":"connected"' && break; sleep 1; done
api "$EM" | has '"state":"connected"' || fail "bob did not get in: $(api "$EM")"
api "$WEB/api/v1/servers/ovpn-tcp/sessions" | has '"emergency":true' || fail "bob's session is not marked"
bob_ip=$(api "$EM" | python3 -c 'import json,sys; print(json.load(sys.stdin)["active"]["address"])')
api "${J[@]}" -d "{\"target\":\"$bob_ip\",\"count\":2}" "$WEB/api/v1/servers/ovpn-tcp/tools/ping" | has '"ok":true' || fail "bob is not reachable at $bob_ip"
! ping -c 1 -W 2 10.80.0.1 >/dev/null || fail "bob can open connections himself"
api "$WEB/api/v1/status" | has '"client":"bob"' || fail "emergency access not in the status"
# He stays connected when the part that runs it ends and is started again.
emstarts() { dc logs vpn 2>&1 | grep -c "ovpn-tcp: emergency access on" || true; }
starts=$(emstarts)
dc exec -T vpn pkill -KILL -f "^trapdoor vpn"
sleep 5
api "${J[@]}" -d "{\"target\":\"$bob_ip\",\"count\":2}" "$WEB/api/v1/servers/ovpn-tcp/tools/ping" | has '"ok":true' || fail "bob is gone with 'trapdoor vpn'"
[[ $(emstarts) == "$starts" ]] || fail "emergency access was started again"
[[ $(dc exec -T vpn sh -c 'TZ=UTC LD_PRELOAD=/usr/lib/faketime/libfaketime.so.1 FAKETIME="@2019-12-30 23:00:00" date +%Y' | tr -d '\r') == 2019 ]] || fail "no libfaketime for expired certificates"
dc exec -T vpn conntrack -L >/dev/null 2>&1 || fail "conntrack does not work in the vpn container"
api -X DELETE "$EM" || fail "end emergency access"
for _ in $(seq 10); do dc exec -T vpn sh -c 'iptables-save | grep -q TDE- || ip -br link | grep -q "^tde"' || break; sleep 1; done
! dc exec -T vpn sh -c 'iptables-save | grep -q TDE- || ip -br link | grep -q "^tde"' || fail "emergency access left something behind"
sudo test ! -e "$WORK/openvpn/servers/ovpn-tcp/trapdoor-emergency" || fail "emergency files left"
api -X POST "$WEB/api/v1/servers/ovpn-tcp/certs/bob/unrevoke" >/dev/null || fail "restore bob"

sudo kill "$BOB_PID" 2>/dev/null || true
BOB_PID=
log "the vpn container's sign of life: paused, the web UI hears that it stopped applying changes; resumed, it is fine again"
ALIVE=$WORK/openvpn/trapdoor-vpn.alive
sudo test -f "$ALIVE" || fail "the vpn container gives no sign of life"
! api "$WEB/api/v1/status" | has vpn_silent_since || fail "a working vpn container is reported as silent"
dc pause vpn >/dev/null 2>&1
sudo touch -d "10 minutes ago" "$ALIVE"
api "$WEB/api/v1/status" | has vpn_silent_since || fail "a stuck vpn container is not reported: $(api "$WEB/api/v1/status")"
dc unpause vpn >/dev/null 2>&1
for _ in $(seq 20); do api "$WEB/api/v1/status" | has vpn_silent_since || break; sleep 1; done
! api "$WEB/api/v1/status" | has vpn_silent_since || fail "still reported as silent after it went on"

# Before the server is removed below: that switches off the scripts of its clients.
# (The address can be the one of the emergency access above.)
csoff() { api "$CS" | has -F '"output":"offline ovpn-tcp/bob '; }
for _ in $(seq 120); do csoff && break; sleep 1; done
csoff || fail "the client script did not run when bob went offline: $(api "$CS")"
! api "$CS" | has -F 'PRIVATE KEY' || fail "a client script could read the CA key"
log "client script: ran again after bob went offline"

log "per-server backup: ovpn-tcp saved, removed, restored from the file; bob connects with his old profile"
api -H "Content-Type: application/json" -d '{"passphrase":"server pass"}' "$WEB/api/v1/servers/ovpn-tcp/backup" -o "$WORK/ovpn-tcp.tdbackup" || fail "server backup"
[[ $(head -c 8 "$WORK/ovpn-tcp.tdbackup") == TDBACKUP ]] || fail "server backup not encrypted"
api -X DELETE "$WEB/api/v1/servers/ovpn-tcp" || fail "remove before restore"
for _ in $(seq 15); do dc exec -T vpn ip link show ovpn-tcp >/dev/null 2>&1 || break; sleep 1; done
api -F passphrase="server pass" -F file=@"$WORK/ovpn-tcp.tdbackup" "$WEB/api/v1/servers/restore" >"$WORK/restored.json" || fail "restore the server"
grep -q '"id":"ovpn-tcp"' "$WORK/restored.json" || fail "restore answer: $(cat "$WORK/restored.json")"
ovpntcp() { api "$WEB/api/v1/status" | has '"id":"ovpn-tcp"[^}]*"openvpn_version":"OpenVPN'; }
for _ in $(seq 40); do ovpntcp && break; sleep 1; done
ovpntcp || fail "ovpn-tcp not running after restore: $(dc logs --tail 20 vpn)"
sudo openvpn --config "$WORK/bob.ovpn" >"$WORK/bob2.log" 2>&1 &
BOB_PID=$!
for _ in $(seq 30); do grep -q "Initialization Sequence Completed" "$WORK/bob2.log" 2>/dev/null && break; sleep 1; done
grep -q "Initialization Sequence Completed" "$WORK/bob2.log" || fail "bob could not connect after restore: $(tail -20 "$WORK/bob2.log")"
ping -c 2 -W 2 10.80.0.1 >/dev/null || fail "no traffic through the restored server"
dc exec -T vpn iptables -C FORWARD -i ovpn-tcp -j TD-ovpn-tcp || fail "access rules not back after restore"
sudo kill "$BOB_PID" 2>/dev/null || true
BOB_PID=
api -X DELETE "$WEB/api/v1/servers/ovpn-tcp" || fail "remove the second OpenVPN server"
for _ in $(seq 15); do dc exec -T vpn ip link show ovpn-tcp >/dev/null 2>&1 || break; sleep 1; done
! dc exec -T vpn ip link show ovpn-tcp >/dev/null 2>&1 || fail "ovpn-tcp still up after remove"
for _ in $(seq 10); do dc exec -T vpn iptables -S TD-ovpn-tcp >/dev/null 2>&1 || break; sleep 1; done
! dc exec -T vpn iptables -S TD-ovpn-tcp >/dev/null 2>&1 || fail "TD-ovpn-tcp left after remove"
for _ in $(seq 10); do vpnlog "ovpn-tcp: removed, stopped" && break; sleep 1; done # docker logs lag a little
vpnlog "ovpn-tcp: removed, stopped" || fail "no remove log"
sudo sh -c "ls -d '$WORK'/openvpn/servers/.removed/ovpn-tcp-*" >/dev/null || fail "removed server's files not kept"
api "$WEB/api/v1/status" | has '"openvpn_version":"OpenVPN' || fail "the first server stopped too"
log "second OpenVPN server: client over TCP, own clients and access rules; remove works"

log "second host: vpn + agent from the configurator's node files, managed from this web UI over TLS"
REMOTE_TOKEN=$(openssl rand -hex 16)
remote_files() { # <more options as JSON members>
	TD_AGENT_TOKEN=$REMOTE_TOKEN node "$REPO/configurator/render.mjs" "$WORK/remote" '{"layout":"node","agentPort":19443,"ovpnPort":12194,
		"ovpn2":true,"ovpn2Port":12195,"wg":true,"wgPort":15282,"awg":true,"awgPort":15283,'"$1"'}'
	echo "TD_IMAGE=$IMAGE" >>"$WORK/remote/.env"
}
remote_files '"connect":"in","join":false'
dr up -d
for _ in $(seq 30); do dr exec -T agent trapdoor health https://127.0.0.1:9443 >/dev/null 2>&1 && break; sleep 1; done
dr exec -T agent trapdoor health https://127.0.0.1:9443 || fail "remote agent not healthy: $(dr logs --tail 20 agent)"
FP=$(dr exec -T agent trapdoor agent-cert)
remotelog "fingerprint=$FP" || fail "agent log does not show the fingerprint $FP"
# The web container reaches the other machine's agent on its network.
docker network connect tdremote_default tdsmoke-web-1
RIP=$(docker inspect -f '{{.NetworkSettings.Networks.tdremote_default.IPAddress}}' tdremote-vpn-1)
code=$(curl -s -o "$WORK/host-bad.json" -w "%{http_code}" -H "Authorization: Bearer $TOKEN" -H "Content-Type: application/json" \
	-d '{"name":"remote","url":"https://'"$RIP"':9443","token":"'"$REMOTE_TOKEN"'","fingerprint":"sha256:'"$(printf '0%.0s' $(seq 64))"'"}' "$WEB/api/v1/hosts")
[[ $code == 400 ]] && grep -q "does not match" "$WORK/host-bad.json" || fail "wrong fingerprint accepted ($code): $(cat "$WORK/host-bad.json")"
api -H "Content-Type: application/json" -d '{"name":"remote","url":"https://'"$RIP"':9443","token":"'"$REMOTE_TOKEN"'","fingerprint":"'"$FP"'"}' \
	"$WEB/api/v1/hosts" >"$WORK/host.json" || fail "add host"
api -X DELETE "$WEB/api/v1/nodes/remote" || fail "remove the node added by hand"
log "node added by hand (pinned certificate; a wrong one refused) and removed"

# The node joins by itself: a one-time token from the web API in its .env.
JT=$(api -H "Content-Type: application/json" -d '{"name":"remote","hours":1}' "$WEB/api/v1/nodes/tokens" | python3 -c 'import json,sys; print(json.load(sys.stdin)["token"])') || fail "join token"
remote_files '"connect":"in","join":true,"node":"remote","machine":"machine-b","joinUrl":"https://vpn-admin.example.com","nodeUrl":"https://tdremote-vpn-1:9443","joinToken":"'"$JT"'"'
echo "TD_JOIN_URL=http://tdsmoke-web-1:8080" >>"$WORK/remote/.env" # no HTTPS proxy in the test
dr up -d agent
joined() { api "$WEB/api/v1/nodes" | has '"name":"remote","machine":"machine-b"'; }
for _ in $(seq 30); do joined && break; sleep 1; done
joined || fail "node did not join: $(api "$WEB/api/v1/nodes"; dr logs --tail 20 agent)"
remotelog "joined the web UI" || fail "agent log does not show the join"
[[ $(dr exec -T agent trapdoor agent-cert) == "$FP" ]] || fail "the agent's certificate changed"
code=$(curl -s -o /dev/null -w "%{http_code}" -H "Content-Type: application/json" \
	-d '{"token":"'"$JT"'","name":"other","url":"https://'"$RIP"':9443","fingerprint":"'"$FP"'","agent_token":"'"$REMOTE_TOKEN"'"}' "$WEB/api/v1/nodes/join")
[[ $code == 401 ]] || fail "a used join token was accepted ($code)"
log "node joined by itself with a one-time join token (used token refused)"
api -H "Content-Type: application/json" \
	-d '{"host":"remote","type":"wireguard","id":"wg0","port":15282,"public_host":"127.0.0.1","subnet":"10.81.0.0/24"}' \
	"$WEB/api/v1/servers" | has '"id":"remote.wg0"' || fail "create a WireGuard server on the remote host"
remoterunning() { api "$WEB/api/v1/status" | has '"id":"remote.wg0"[^}]*"running":true'; }
for _ in $(seq 20); do remoterunning && break; sleep 1; done
remoterunning || fail "remote.wg0 not running: $(api "$WEB/api/v1/status"; dr logs --tail 20 vpn)"
dr exec -T vpn ip link show wg0 >/dev/null || fail "no wg0 on the remote host"
! dc exec -T vpn ip link show wg0 >/dev/null 2>&1 || fail "wg0 on the main host"
api -H "Content-Type: application/json" -d '{"name":"remotephone"}' "$WEB/api/v1/servers/remote.wg0/peers" >/dev/null || fail "add a client on the remote host"
api "$WEB/api/v1/servers/remote.wg0/peers/remotephone/conf" | has "^Endpoint = 127.0.0.1:15282" || fail "remote client config"
api -X DELETE "$WEB/api/v1/servers/remote.wg0" || fail "remove the remote server"
api -X DELETE "$WEB/api/v1/hosts/remote" || fail "remove the host"
! api "$WEB/api/v1/status" | has '"remote\.' || fail "remote servers still listed"
log "second node: server and client created there; removed"

log "scheduled backups: schedule, back up now, encrypted files in /data/backups"
api -X PUT -H "Content-Type: application/json" -d '{"every":"daily","hour":3,"keep":2,"servers":true}' "$WEB/api/v1/backups/schedule" >/dev/null || fail "save the backup schedule"
api -X POST "$WEB/api/v1/backups/run" >"$WORK/run.json" || fail "back up now: $(cat "$WORK/run.json")"
grep -q '"ok":true' "$WORK/run.json" || fail "backup run failed: $(cat "$WORK/run.json")"
api "$WEB/api/v1/backups" >"$WORK/backups.json"
grep -q '"encrypted":true' "$WORK/backups.json" && grep -q '"name":"trapdoor-all-' "$WORK/backups.json" && grep -q '"name":"trapdoor-server-openvpn-' "$WORK/backups.json" ||
	fail "backup files: $(cat "$WORK/backups.json")"
F=$(python3 -c 'import json,sys; print([f["name"] for f in json.load(open(sys.argv[1]))["files"] if f["name"].startswith("trapdoor-all-")][0])' "$WORK/backups.json")
[[ $(dc exec -T web head -c 8 "/data/backups/$F") == TDBACKUP ]] || fail "scheduled backup not encrypted in the volume"
api "$WEB/api/v1/backups/files/$F" -o "$WORK/scheduled.tdbackup" && [[ $(head -c 8 "$WORK/scheduled.tdbackup") == TDBACKUP ]] || fail "download a scheduled backup"
api -X POST -H "Content-Type: application/json" -d '{}' "$WEB/api/v1/backups/files/$F/check" >"$WORK/check.json" || fail "check a scheduled backup"
grep -q '"encrypted":true' "$WORK/check.json" && grep -q '"type":"openvpn","id":"openvpn"' "$WORK/check.json" && ! grep -q '"problems"' "$WORK/check.json" || fail "scheduled backup's check: $(cat "$WORK/check.json")"
log "scheduled backups: files written, encrypted, listed, downloadable and checked"

log "backup: download through the web API (encrypted), restore into a fresh setup"
cainfo() { api "$WEB/api/v1/status" | python3 -c 'import json,sys; s=[x for x in json.load(sys.stdin)["agent"]["servers"] if x["id"]=="openvpn"][0]; print(s["ca_name"], s["ca_not_after"])'; }
cainfo >"$WORK/ca-before.txt" || fail "CA before backup"
api "$WEB/api/v1/servers/openvpn/certs" | python3 -c 'import json,sys; print(sorted(c["name"] + ":" + c["status"] for c in json.load(sys.stdin)))' >"$WORK/certs-before.txt"
api -H "Content-Type: application/json" -d '{"passphrase":"smoke backup pass"}' "$WEB/api/v1/backup" -o "$WORK/backup.tdbackup" || fail "download backup"
[[ $(head -c 8 "$WORK/backup.tdbackup") == TDBACKUP ]] || fail "backup is not encrypted"
! grep -qa "BEGIN" "$WORK/backup.tdbackup" || fail "keys readable in the encrypted backup"
chmod 644 "$WORK/backup.tdbackup"
api -F passphrase="smoke backup pass" -F file=@"$WORK/backup.tdbackup" "$WEB/api/v1/backups/check" >"$WORK/check.json" || fail "check the uploaded backup"
! grep -q '"problems"' "$WORK/check.json" || fail "uploaded backup's check: $(cat "$WORK/check.json")"
[[ $(curl -s -o /dev/null -w '%{http_code}' -H "Authorization: Bearer $TOKEN" -F passphrase=wrong -F file=@"$WORK/backup.tdbackup" "$WEB/api/v1/backups/check") == 400 ]] || fail "a wrong passphrase passed the check"
dc down -v >/dev/null 2>&1
for d in openvpn wireguard amneziawg; do sudo mv "$WORK/$d" "$WORK/$d.before"; mkdir -p "$WORK/$d"; done
run_restore() { # <service> <part>
	dc run --rm --no-deps -T -e TD_BACKUP_PASSPHRASE="$3" -v "$WORK/backup.tdbackup:/backup.tdbackup:ro" \
		--entrypoint trapdoor "$1" restore "$2" /backup.tdbackup
}
! run_restore vpn agent "wrong pass" 2>"$WORK/restore-wrong.log" || fail "restore with a wrong passphrase worked"
grep -q "passphrase" "$WORK/restore-wrong.log" || fail "wrong passphrase not reported: $(cat "$WORK/restore-wrong.log")"
run_restore vpn agent "smoke backup pass" || fail "restore agent"
run_restore web web "smoke backup pass" || fail "restore web"
(cd "$WORK" && dc up -d)
for _ in $(seq 60); do api "$WEB/api/v1/status" 2>/dev/null | has '"openvpn_version":"OpenVPN' && break; sleep 1; done
api "$WEB/api/v1/status" | has '"openvpn_version":"OpenVPN' || fail "OpenVPN not running after restore: $(dc logs --tail 20 vpn)"
cainfo >"$WORK/ca-after.txt" || fail "CA after restore"
diff "$WORK/ca-before.txt" "$WORK/ca-after.txt" || fail "CA changed by the restore"
api "$WEB/api/v1/servers/openvpn/certs" | python3 -c 'import json,sys; print(sorted(c["name"] + ":" + c["status"] for c in json.load(sys.stdin)))' >"$WORK/certs-after.txt"
diff "$WORK/certs-before.txt" "$WORK/certs-after.txt" || fail "clients differ after restore"
rm -f "$JAR"
curl -fsS -c "$JAR" -H "Content-Type: application/json" -d '{"username":"admin","password":"smoke-admin-password"}' "$WEB/api/v1/auth/login" >/dev/null || fail "admin login after restore"
log "backup restored: same CA and clients, OpenVPN running, admin can log in"

log "start / stop: a WireGuard server and the first OpenVPN server; autostart off survives a container restart"
J=(-H "Content-Type: application/json")
api "${J[@]}" -d '{"type":"wireguard","id":"wg9","port":15182,"public_host":"127.0.0.1","subnet":"10.82.0.0/24"}' "$WEB/api/v1/servers" >/dev/null || fail "create wg9"
wgup() { dc exec -T vpn ip link show wg9 >/dev/null 2>&1; }
for _ in $(seq 20); do wgup && break; sleep 1; done
wgup || fail "wg9 not up"
api -X POST "$WEB/api/v1/servers/wg9/stop" | has '"stopped":true' || fail "stop wg9"
for _ in $(seq 15); do wgup || break; sleep 1; done
! wgup || fail "wg9 still up after stop"
api -X POST "$WEB/api/v1/servers/wg9/start" | has '"stopped":false' || fail "start wg9"
for _ in $(seq 15); do wgup && break; sleep 1; done
wgup || fail "wg9 not up after start"
api "${J[@]}" -X PUT -d '{"autostart":false}' "$WEB/api/v1/servers/wg9/autostart" | has '"autostart":false' || fail "autostart off"
api -X POST "$WEB/api/v1/servers/openvpn/stop" | has '"stopped":true' || fail "stop OpenVPN"
mgmtup() { dc exec -T vpn sh -c 'netstat -ltn 2>/dev/null || ss -ltn' | has '127.0.0.1:2080'; }
for _ in $(seq 15); do mgmtup || break; sleep 1; done
! mgmtup || fail "OpenVPN still running after stop: $(dc logs --tail 10 vpn)"
for _ in $(seq 10); do vpnlog "openvpn: stopped" && break; sleep 1; done
vpnlog "openvpn: stopped" || fail "no stop log for OpenVPN"
api -X POST -m 60 "$WEB/api/v1/servers/openvpn/start" >"$WORK/ovpn-start.json" || fail "start OpenVPN"
grep -q '"openvpn_version":"OpenVPN' "$WORK/ovpn-start.json" || fail "OpenVPN not running after start: $(cat "$WORK/ovpn-start.json")"
# The VPN container restarts: wg9 (autostart off) stays stopped, OpenVPN runs.
dc restart vpn >/dev/null 2>&1
dc restart agent >/dev/null 2>&1 # it shares the vpn container's network
for _ in $(seq 60); do api "$WEB/api/v1/status" 2>/dev/null | has '"openvpn_version":"OpenVPN' && break; sleep 1; done
api "$WEB/api/v1/status" | has '"openvpn_version":"OpenVPN' || fail "OpenVPN not back after the restart"
api "$WEB/api/v1/status" | has '"id":"wg9"[^}]*"stopped":true' || fail "wg9 started although autostart is off: $(api "$WEB/api/v1/status")"
sleep 3
! wgup || fail "wg9 interface up although autostart is off"
api "$WEB/api/v1/servers" | has '"id":"wg9"' || fail "servers overview"
api -X DELETE "$WEB/api/v1/servers/wg9" || fail "remove wg9"
log "stop / start work; autostart off keeps a server stopped after a restart"

log "web container is locked down"
[[ $(docker inspect -f '{{.HostConfig.ReadonlyRootfs}}' tdsmoke-web-1) == true ]] || fail "web rootfs not read-only"
[[ $(dc exec -T web id -u) == 10001 ]] || fail "web not running as uid 10001"
[[ $(docker inspect -f '{{json .HostConfig.PortBindings}}' tdsmoke-vpn-1) != *2080* ]] || fail "management port published"

log "PASS"
