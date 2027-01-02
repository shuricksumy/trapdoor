#!/usr/bin/env bash
# A server group with real OpenVPN: the nodes of examples/nodes on one compose
# network, clients in containers of their own. A client moves to another server
# when its own stops; a client revoked while a node is away is refused there
# once the node is back; settings reach every server; a removed server is gone.
#
# Needs: docker compose, curl, python3. KEEP=1 leaves everything running.
# Usage: test/docker/group.sh <image>
set -euo pipefail
IMAGE=${1:?usage: group.sh <image>}
REPO=$(cd "$(dirname "$0")/../.." && pwd)
WORK=$(mktemp -d)
WEB=http://127.0.0.1:${WEB_PORT:-18090}
P=tdgroup
TOKEN=group-web-token

log() { echo "==> $((SECONDS))s $*"; }
# As in smoke.sh: reads everything, so pipefail does not see a closed pipe.
has() { grep "$@" | cat >/dev/null; }
dc() { docker compose -f "$WORK/docker-compose.yml" -f "$WORK/custom.yml" --project-directory "$WORK" -p $P "$@"; }
fail() {
	echo "FAIL: $*" >&2
	for c in alice bob carol; do docker logs --tail 25 "$P-$c" 2>&1 | sed "s/^/$c: /" >&2 || true; done
	dc logs --tail 12 vpn-main vpn-office web >&2 || true
	exit 1
}
cleanup() {
	[[ -n ${KEEP:-} ]] && { echo "kept: $WORK"; return; }
	docker rm -f $P-alice $P-bob $P-carol >/dev/null 2>&1 || true
	# The containers wrote these files as root.
	dc run --rm -T --no-deps --entrypoint sh -v "$WORK:/w" vpn-main -c 'rm -rf /w/main /w/office /w/guest' >/dev/null 2>&1 || true
	dc down -v --remove-orphans >/dev/null 2>&1 || true
	rm -rf "$WORK"
}
trap cleanup EXIT

cp "$REPO/examples/nodes/docker-compose.yml" "$WORK/"
# office takes over own scripts, guest does not.
cat >"$WORK/custom.yml" <<'YML'
services:
  agent-office: { environment: { TD_GROUP_CUSTOM_CONFIG: "on" } }
YML
cat >"$WORK/.env" <<ENV
TD_IMAGE=$IMAGE
TD_AGENT_TOKEN=group-main-agent-token
TD_OFFICE_AGENT_TOKEN=group-office-agent-token
TD_GUEST_AGENT_TOKEN=group-guest-agent-token
TD_JOIN_SECRET=group-join-secret-0123456789abcdef
TD_WEB_API_TOKEN=$TOKEN
TD_COOKIE_SECURE=false
WEB_BIND=${WEB#http://}
MAIN_OVPN_PORT=21194
MAIN_OVPN2_PORT=21195
MAIN_WG_PORT=25182
MAIN_AWG_PORT=25183
OFFICE_OVPN_PORT=21294
OFFICE_WG_PORT=25192
OFFICE_AWG_PORT=25193
GUEST_OVPN_PORT=21394
GUEST_WG_PORT=25202
GUEST_AWG_PORT=25203
ENV

# api METHOD PATH [BODY]
api() { curl -sS --fail-with-body -m 90 -X "$1" -H "Authorization: Bearer $TOKEN" -H "Content-Type: application/json" ${3:+-d "$3"} "$WEB/api/v1$2"; }
# ask PATH PYTHON: an expression over the answer d
ask() { api GET "$1" | python3 -c "import json,sys; d=json.load(sys.stdin); print($2)"; }
until_ok() { # SECONDS COMMAND…
	local end=$((SECONDS + $1))
	shift
	until "$@" >/dev/null 2>&1; do
		((SECONDS < end)) || return 1
		sleep 1
	done
}
on() { [[ $(ask /servers/openvpn/sessions "' '.join(s.get('server') or 'openvpn' for s in d['sessions'] if s['name']=='$1')") == "$2" ]]; }
member() { [[ $(ask /servers "[m for s in d if s.get('group') for m in s['group']['servers'] if m['id']=='$1'][0].get('$2')") == "$3" ]]; }
client() { # NAME: (re)start it with its profile
	docker rm -f "$P-$1" >/dev/null 2>&1 || true
	api GET "/servers/openvpn/certs/$1/ovpn" >"$WORK/$1.ovpn"
	docker run -d --name "$P-$1" --network ${P}_default -u root --cap-add NET_ADMIN --device /dev/net/tun \
		-v "$WORK/$1.ovpn:/c.ovpn:ro" --entrypoint openvpn "$IMAGE" --config /c.ovpn >/dev/null
}

log "three nodes: main with the web UI, office and guest join"
mkdir -p "$WORK"/{main,office,guest}/{openvpn,wireguard,amneziawg}
dc up -d >/dev/null 2>&1 || fail "compose up"
until_ok 90 curl -fsS "$WEB/healthz" || fail "web not healthy"
nodes() { [[ $(ask /status "len([h for h in d['agent']['hosts'] if not h.get('error')])") == 2 ]]; }
until_ok 90 nodes || fail "the nodes did not join: $(api GET /nodes)"

log "the main server, two clients, alice with a fixed address"
api POST /servers/openvpn/setup '{"public_host":"vpn-main","public_port":1194,"subnet":"10.71.0.0/24","dns":["10.71.0.1"]}' >/dev/null || fail "setup"
for c in alice bob; do api POST /servers/openvpn/certs "{\"name\":\"$c\"}" >/dev/null || fail "issue $c"; done
api PUT /servers/openvpn/certs/alice/network '{"static_ip":"10.71.0.50"}' >/dev/null || fail "fixed address"

log "a group with office"
G=$(api POST /groups '{"name":"Home VPN","main":"openvpn"}' | python3 -c 'import json,sys; print(json.load(sys.stdin)["id"])') || fail "make a group"
api POST "/groups/$G/servers" '{"server":"office.openvpn","public_host":"vpn-office","port":1194,"subnet":"10.72.0.0/24"}' >"$WORK/join.json" || fail "add office: $(cat "$WORK/join.json")"
grep -q '"running":true' "$WORK/join.json" || fail "office does not run: $(cat "$WORK/join.json")"
until_ok 40 member office.openvpn synced True || fail "office not in sync"
[[ -z $(dc exec -T vpn-office sh -c 'grep -rl "PRIVATE KEY" /etc/openvpn | grep -v "group-server.key\|trapdoor-agent.key"') ]] || fail "private keys on office: $(dc exec -T vpn-office grep -rl 'PRIVATE KEY' /etc/openvpn)"

log "one profile with both servers"
for c in alice bob; do client $c; done
grep -A1 "^remote vpn-main 1194" "$WORK/alice.ovpn" | has "^remote vpn-office 1194" || fail "profile: $(grep remote "$WORK/alice.ovpn")"
until_ok 40 on alice openvpn || fail "alice not on main"
until_ok 40 on bob openvpn || fail "bob not on main"
until_ok 15 docker exec $P-alice ping -c 2 -W 2 10.71.0.1 || fail "no traffic to main"

log "main stops: both move to office, alice keeps the last number of her address"
T=$SECONDS
api POST /servers/openvpn/stop >/dev/null || fail "stop main"
until_ok 180 on alice office.openvpn || fail "alice did not move"
echo "    alice was on office after $((SECONDS - T)) s"
until_ok 60 on bob office.openvpn || fail "bob did not move"
has_ip() { docker exec $P-alice ip -4 addr show tun0 | has "10.72.0.50/24"; } # the device is opened again after the session is there
until_ok 15 has_ip || fail "alice's address: $(docker exec $P-alice ip -4 addr show tun0)"
until_ok 15 docker exec $P-alice ping -c 2 -W 2 10.72.0.1 || fail "no traffic to office"
api POST /servers/openvpn/start >/dev/null || fail "start main"
until_ok 40 member openvpn stopped False || fail "main not back"

log "office's machine goes away: both move to main"
T=$SECONDS
dc stop -t 2 agent-office vpn-office >/dev/null 2>&1
until_ok 240 on alice openvpn || fail "alice did not come back"
echo "    alice was on main after $((SECONDS - T)) s"
until_ok 60 on bob openvpn || fail "bob did not come back"

log "bob is revoked while office is away: said so, and refused there when it is back"
api POST /servers/openvpn/certs/bob/revoke >/dev/null || fail "revoke bob"
until_ok 60 member office.openvpn still_accepts "['bob']" || fail "no word about office: $(api GET /servers)"
dc start vpn-office agent-office >/dev/null 2>&1
until_ok 120 member office.openvpn synced True || fail "office not in sync again"
member office.openvpn still_accepts None || fail "still said"
# Straight to office: after main's refusal he would wait a minute before he tries it.
grep -v "^remote vpn-main" "$WORK/bob.ovpn" >"$WORK/bob2.ovpn" && cat "$WORK/bob2.ovpn" >"$WORK/bob.ovpn"
docker restart -t 1 $P-bob >/dev/null
refused() { dc logs vpn-office 2>&1 | has "certificate revoked"; }
until_ok 60 refused || fail "bob was not refused on office"
on bob "" || fail "bob is connected"

log "settings changed on main reach office, both restart"
V=$(ask /servers/openvpn/server/config "json.dumps({'base_version': d['version'], 'settings': dict(d['settings'], dns=['9.9.9.9'])})")
api PUT /servers/openvpn/server/config "$V" >/dev/null || fail "save settings"
api POST /servers/openvpn/server/restart '{"rollback":true}' | has '"ok":true' || fail "restart"
dns() { dc exec -T vpn-office grep -q 'dhcp-option DNS 9.9.9.9' /etc/openvpn/server.conf; }
until_ok 60 dns || fail "office has the old settings: $(dc exec -T vpn-office cat /etc/openvpn/server.conf)"
until_ok 90 member office.openvpn restart_pending None || fail "office did not restart"
dc exec -T vpn-office grep -q '^server 10.72.0.0' /etc/openvpn/server.conf || fail "office lost its own network"

log "office leaves the group"
api DELETE "/groups/$G/servers/office.openvpn" >/dev/null || fail "remove office"
gone() { dc exec -T vpn-office sh -c '! pidof openvpn && [ ! -e /etc/openvpn/server.conf ] && [ ! -e /etc/openvpn/group-server.key ]'; }
until_ok 30 gone || fail "OpenVPN still runs on office"
[[ $(api GET /servers/openvpn/certs/alice/ovpn | grep -c "^remote ") == 1 ]] || fail "office is still in the profile"
until_ok 180 on alice openvpn || fail "alice is not on main"
api DELETE "/groups/$G" || fail "undo the group"

log "a main server on UDP and TCP: the one added listens on both, a client reaches it over TCP"
V=$(ask /servers/openvpn/server/config "json.dumps({'base_version': d['version'], 'settings': dict(d['settings'], proto='udp+tcp')})")
api PUT /servers/openvpn/server/config "$V" >/dev/null || fail "save UDP + TCP"
api POST /servers/openvpn/server/restart '{"rollback":true}' | has '"ok":true' || fail "restart with UDP + TCP"
G=$(api POST /groups '{"name":"Both","main":"openvpn"}' | python3 -c 'import json,sys; print(json.load(sys.stdin)["id"])') || fail "make the second group"
api POST "/groups/$G/servers" '{"server":"office.openvpn","public_host":"vpn-office","port":1194,"subnet":"10.72.0.0/24"}' >"$WORK/join.json" || fail "add office: $(cat "$WORK/join.json")"
until_ok 40 member office.openvpn synced True || fail "office not in sync"
for l in "local \* 1194 udp" "local \* 1194 tcp-server"; do
	dc exec -T vpn-office grep -q "^$l" /etc/openvpn/server.conf || fail "office lacks $l: $(dc exec -T vpn-office cat /etc/openvpn/server.conf)"
done
client alice
grep "^remote " "$WORK/alice.ovpn" | sed 's/^/    /'
grep -v "^remote vpn-main\|^remote vpn-office 1194 udp" "$WORK/alice.ovpn" >"$WORK/tcp.ovpn" && cat "$WORK/tcp.ovpn" >"$WORK/alice.ovpn"
[[ $(grep -c "^remote " "$WORK/alice.ovpn") == 1 ]] || fail "no TCP address of office: $(grep "^remote " "$WORK/alice.ovpn")"
docker restart -t 1 $P-alice >/dev/null
until_ok 60 on alice office.openvpn || fail "alice is not on office over TCP"
docker logs $P-alice 2>&1 | has "TCPv4_CLIENT link remote" || fail "alice did not use TCP"

log "an own client-connect script on main: office says that the file is missing"
# own NODE EXIT-CODE: the admin puts the script there
own() { dc exec -T "vpn-$1" sh -c "mkdir -p /etc/openvpn/own && printf '#!/bin/sh\nexit $2\n' >/etc/openvpn/own/check.sh && chmod 755 /etc/openvpn/own /etc/openvpn/own/check.sh"; }
own main 0
V=$(ask /servers/openvpn/server/config "json.dumps({'base_version': d['version'], 'raw': chr(10).join(l + ' force-cookie' if l.startswith('tls-crypt-v2 ') else l for l in d['raw'].rstrip().split(chr(10))) + chr(10) + 'script-security 2' + chr(10) + 'setenv opt client-connect /etc/openvpn/own/check.sh' + chr(10) + 'ifconfig-pool-persist ipp.txt' + chr(10) + 'writepid /tmp/vpn.pid' + chr(10)})")
api PUT /servers/openvpn/server/config "$V" >/dev/null || fail "save the script line"
says() { ask /servers "[m.get('config_error') or '' for s in d if s.get('group') for m in s['group']['servers'] if m['id']=='office.openvpn'][0]" | has "$1"; }
# needs NODE: what the web UI shows the admin: allowed, ready, problems with the files
needs() { ask "/groups/$G/needs?server=$1.openvpn" "(d['allowed'], d['ready'], sorted(f['directive'] for f in d['files'] if f.get('problem')))"; }
[[ $(ask "/groups/$G/needs?server=office.openvpn" "[x for x in d['left_out'] if x in ('writepid', 'ifconfig-pool-persist')]") == "['writepid']" ]] || fail "left out on office: $(api GET "/groups/$G/needs?server=office.openvpn")"
[[ $(needs guest) == "(False, False, ['client-connect'])" ]] || fail "what guest needs: $(needs guest)"
until_ok 60 says "client-connect: /etc/openvpn/own/check.sh is missing" || fail "nothing about the missing script: $(api GET /servers)"
! dc exec -T vpn-office grep -q client-connect /etc/openvpn/server.conf || fail "office took the line over without the script"
code=$(curl -s -o "$WORK/guest.json" -w '%{http_code}' -X POST -H "Authorization: Bearer $TOKEN" -H "Content-Type: application/json" \
	-d '{"server":"guest.openvpn","public_host":"vpn-guest","port":1194,"subnet":"10.73.0.0/24"}' "$WEB/api/v1/groups/$G/servers")
[[ $code == 409 ]] && has "TD_GROUP_CUSTOM_CONFIG=on" "$WORK/guest.json" || fail "guest answered $code: $(cat "$WORK/guest.json")"
dc exec -T vpn-guest sh -c '[ ! -e /etc/openvpn/server.conf ]' || fail "guest is set up in spite of that"

log "with the script on office: exit 0 lets alice in, exit 1 does not"
own office 0
[[ $(needs office) == "(True, True, [])" ]] || fail "what office needs: $(needs office)"
until_ok 60 member office.openvpn config_error None || fail "office still refuses: $(api GET /servers)"
api POST /servers/openvpn/server/restart '{"rollback":true}' | has '"ok":true' || fail "restart with the script"
until_ok 90 member office.openvpn restart_pending None || fail "office did not restart"
dc exec -T vpn-office grep -q 'client-connect /etc/openvpn/own/check.sh' /etc/openvpn/server.conf || fail "no script line on office"
dc exec -T vpn-office sh -c 'grep -q "^ifconfig-pool-persist ipp.txt" /etc/openvpn/server.conf && [ -e /etc/openvpn/ipp.txt ]' || fail "office does not remember addresses"
dc exec -T vpn-office grep -q "^tls-crypt-v2 group-tls.key force-cookie$" /etc/openvpn/server.conf || fail "force-cookie is lost on office: $(dc exec -T vpn-office grep ^tls /etc/openvpn/server.conf)"
docker restart -t 1 $P-alice >/dev/null
# Traffic, not the list of sessions: that has a client before the script answered.
until_ok 60 docker exec $P-alice ping -c 1 -W 1 10.72.0.1 || fail "alice is not let in with exit 0"
own office 1
docker restart -t 1 $P-alice >/dev/null
denied() { dc logs --since 60s vpn-office 2>&1 | has "(--client-connect): external program exited with error status: 1"; }
until_ok 60 denied || fail "the script did not refuse alice"
! docker exec $P-alice ping -c 3 -W 1 10.72.0.1 >/dev/null 2>&1 || fail "alice is let in with exit 1"
own office 0
docker restart -t 1 $P-alice >/dev/null # a refused client quits
until_ok 60 docker exec $P-alice ping -c 1 -W 1 10.72.0.1 || fail "alice is not let in again"

log "an outside CA: guest plays the company whose CA the clients come from"
COMPANY=/servers/guest.openvpn
api POST $COMPANY/setup '{"public_host":"vpn-guest","public_port":1194,"subnet":"10.73.0.0/24"}' >/dev/null || fail "setup of guest"
api POST $COMPANY/certs '{"name":"carol"}' >/dev/null || fail "issue carol"
# company NODE FILE…: the admin copies the company's files to a node
company() {
	local node=$1 f
	shift
	for f in "$@"; do dc exec -T vpn-guest cat "/etc/openvpn/easy-rsa/pki/$f" | dc exec -T "vpn-$node" sh -c "cat >/etc/openvpn/own/company-$f && chmod 644 /etc/openvpn/own/company-$f"; done
}
company main ca.crt crl.pem
V=$(ask /servers/openvpn/server/config "json.dumps({'base_version': d['version'], 'raw': chr(10).join('ca own/company-ca.crt' if l.startswith('ca ') else 'crl-verify own/company-crl.pem' if l.startswith('crl-verify ') else l for l in d['raw'].split(chr(10)))})")
api PUT /servers/openvpn/server/config "$V" >/dev/null || fail "save the outside CA"
until_ok 60 says 'file of the "ca" line is missing' || fail "nothing about the missing CA: $(api GET /servers)"
[[ $(needs office) == "(True, False, ['ca', 'crl-verify'])" ]] || fail "what office needs: $(needs office)"
company office ca.crt
until_ok 60 says "crl-verify: own/company-crl.pem is missing" || fail "nothing about the missing CRL: $(api GET /servers)"
company office crl.pem
[[ $(needs office) == "(True, True, [])" ]] || fail "what office still needs: $(needs office)"
until_ok 60 member office.openvpn config_error None || fail "office still refuses: $(api GET /servers)"
api POST /servers/openvpn/server/restart '{"rollback":true}' | has '"ok":true' || fail "restart with the outside CA"
until_ok 90 member office.openvpn restart_pending None || fail "office did not restart"
# Carol's certificate is the company's; the servers' is trapdoor's, as in alice's profile.
api GET /servers/openvpn/certs/alice/ovpn >"$WORK/a.ovpn"
api GET $COMPANY/certs/carol/ovpn >"$WORK/c.ovpn"
python3 - "$WORK" <<'PY'
import re, sys
w = sys.argv[1]
a, c = open(w + '/a.ovpn').read(), open(w + '/c.ovpn').read()
for b in ('cert', 'key'):
    block = re.search(f'<{b}>.*?</{b}>', c, re.S).group(0)
    a = re.sub(f'<{b}>.*?</{b}>', lambda _: block, a, flags=re.S)
a = '\n'.join(l for l in a.split('\n') if not l.startswith('remote vpn-main'))
open(w + '/carol.ovpn', 'w').write(a)
PY
docker run -d --name "$P-carol" --network ${P}_default -u root --cap-add NET_ADMIN --device /dev/net/tun \
	-v "$WORK/carol.ovpn:/c.ovpn:ro" --entrypoint openvpn "$IMAGE" --config /c.ovpn >/dev/null
until_ok 60 docker exec $P-carol ping -c 1 -W 1 10.72.0.1 || fail "carol is not let in on office"
on carol office.openvpn || fail "carol is not in the list"

log "\"disable\" in carol's client file on main: refused on office without a new CRL"
on_office() { dc exec -T vpn-office sh -c "$1"; }
dc exec -T vpn-main sh -c 'echo disable >/etc/openvpn/ccd/carol && chmod 644 /etc/openvpn/ccd/carol'
until_ok 60 on_office 'grep -q disable /etc/openvpn/ccd/carol' || fail "office did not get carol's file"
docker restart -t 1 $P-carol >/dev/null
disabled() { dc logs --since 60s vpn-office 2>&1 | has "'disable' directive"; }
until_ok 60 disabled || fail "carol was not refused: $(dc logs --since 60s vpn-office 2>&1 | tail -20)"
! docker exec $P-carol ping -c 3 -W 1 10.72.0.1 >/dev/null 2>&1 || fail "carol is still let in with disable"
dc exec -T vpn-main rm /etc/openvpn/ccd/carol
until_ok 60 on_office '[ ! -e /etc/openvpn/ccd/carol ]' || fail "carol's file is still on office"
docker restart -t 1 $P-carol >/dev/null
until_ok 60 docker exec $P-carol ping -c 1 -W 1 10.72.0.1 || fail "carol is not let in again"

log "the company revokes carol: refused on office once the admin put the new CRL there"
api POST $COMPANY/certs/carol/revoke >/dev/null || fail "revoke carol"
company office crl.pem
docker restart -t 1 $P-carol >/dev/null
lost() { dc logs --since 60s vpn-office 2>&1 | has "certificate revoked: CN=carol"; }
until_ok 60 lost || fail "carol was not refused"
! docker exec $P-carol ping -c 3 -W 1 10.72.0.1 >/dev/null 2>&1 || fail "carol is still let in"

log "PASS"
