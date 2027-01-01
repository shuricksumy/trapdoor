#!/usr/bin/env bash
# End-to-end test: a real OpenVPN server and client on localhost, using only
# certificates, CRL and .ovpn profiles produced by trapdoor.
#
# Needs root (tun device), openvpn and curl. Usage: test/e2e/run.sh [bin]
set -euo pipefail

BIN=$(realpath "${1:-bin/trapdoor}")
WORK=$(mktemp -d)
PORT=11940
TOKEN=e2e
API=http://127.0.0.1:19090
PIDS=()

# "cmd | has text" instead of "cmd | grep -q text": with pipefail, grep stopping
# at the first match can make cmd fail on the closed pipe. This reads everything.
has() { grep "$@" | cat >/dev/null; }

cleanup() {
	for p in "${PIDS[@]}"; do kill "$p" 2>/dev/null || true; done
	wait 2>/dev/null || true
	ip netns exec twc ip link del tdwc 2>/dev/null || true
	ip link del tdwg0 2>/dev/null || true
	for c in INPUT FORWARD; do iptables -D "$c" -i tdwg0 -j TD-tdwg0 2>/dev/null || true; done
	iptables -F TD-tdwg0 2>/dev/null && iptables -X TD-tdwg0 2>/dev/null || true
	rm -f /etc/wireguard/tdwg0.* /etc/wireguard/tdwc.conf
	ip netns del twc 2>/dev/null || true
	ip link del twh 2>/dev/null || true
	for c in INPUT FORWARD; do iptables -D "$c" -i tun+ -j TD-FWD 2>/dev/null || true; done
	iptables -F TD-FWD 2>/dev/null && iptables -X TD-FWD 2>/dev/null || true
	[[ "${KEEP:-}" == 1 ]] || rm -rf "$WORK"
}
trap cleanup EXIT

log() { echo "==> $*"; }
fail() { echo "FAIL: $*" >&2; for f in "$WORK"/*.log; do echo "--- $f"; tail -20 "$f"; done; exit 1; }
api() { curl -fsS -H "X-Trapdoor-Token: $TOKEN" "$@"; }

export TD_AGENT_TOKEN=$TOKEN TD_AGENT_LISTEN=127.0.0.1:19090 \
	TD_OPENVPN_DIR=$WORK TD_PKI_DIR=$WORK/pki TD_CRL_COPIES=$WORK/crl-copy.pem \
	TD_OPENVPN_MGMT=127.0.0.1:12080 TD_WIREGUARD=direct TD_WIREGUARD_DIR=/etc/wireguard \
	TD_WEB_LISTEN=127.0.0.1:18080 TD_AGENT_URL=$API TD_DB_PATH=$WORK/td.db \
	TD_WEB_API_TOKEN=e2e-web-token TD_POLL_INTERVAL=5s TD_TZ=UTC TD_COOKIE_SECURE=false
WEB=http://127.0.0.1:18080
webapi() { curl -fsS -H "Authorization: Bearer e2e-web-token" "$@"; }

log "init PKI and start agent"
"$BIN" init-pki 2>/dev/null
"$BIN" agent >"$WORK/agent.log" 2>&1 &
AGENT=$!
PIDS+=("$AGENT")
for _ in $(seq 50); do curl -fs "$API/healthz" >/dev/null 2>&1 && break; sleep 0.1; done

log "start web (records session history every 5s)"
"$BIN" web >"$WORK/web.log" 2>&1 &
PIDS+=($!)
for _ in $(seq 50); do curl -fs "$WEB/healthz" >/dev/null 2>&1 && break; sleep 0.1; done
curl -s -o /dev/null -w "%{http_code}" "$WEB/api/v1/servers/openvpn/stats" | has 401 || fail "web API open without login"
if curl -fsS "$WEB/" | has 'id="app"'; then
	curl -fsSI "$WEB/certificates" | has -i "content-security-policy: default-src 'self'" || fail "UI served without CSP"
	log "web UI served (with CSP)"
fi
TD_ADMIN_PASSWORD=e2e-admin-password "$BIN" user add admin >/dev/null
JAR=$WORK/cookies
code=$(curl -s -o /dev/null -w "%{http_code}" -c "$JAR" -H "Content-Type: application/json" \
	-d '{"username":"admin","password":"wrong-password"}' "$WEB/api/v1/auth/login")
[[ $code == 401 ]] || fail "wrong admin password accepted ($code)"
curl -fsS -c "$JAR" -H "Content-Type: application/json" \
	-d '{"username":"admin","password":"e2e-admin-password"}' "$WEB/api/v1/auth/login" >/dev/null || fail "admin login failed"
curl -fsS -b "$JAR" "$WEB/api/v1/auth/me" | has '"username":"admin"' || fail "session cookie not accepted"
log "admin logged in"

log "issue server and client certificates"
api -d '{"name":"server","kind":"server"}' "$API/v1/servers/openvpn/certs" >/dev/null
api -d '{"name":"alice"}' "$API/v1/servers/openvpn/certs" >/dev/null

openvpn --genkey tls-crypt-v2-server "$WORK/tls-crypt-v2.key"
cat >"$WORK/server.conf" <<CONF
port $PORT
proto udp
dev tun
topology subnet
server 10.99.0.0 255.255.255.0
ca pki/ca.crt
cert pki/issued/server.crt
key pki/private/server.key
dh none
tls-crypt-v2 tls-crypt-v2.key
crl-verify pki/crl.pem
keepalive 2 6
client-config-dir ccd
management 127.0.0.1 12080
verb 3
CONF
cat >"$WORK/client-template.txt" <<CONF
client
proto udp
remote 127.0.0.1 $PORT
dev tun
nobind
remote-cert-tls server
verify-x509-name server name
connect-retry-max 1
verb 3
CONF

mkdir -p "$WORK/ccd"
log "start OpenVPN server"
(cd "$WORK" && openvpn --config server.conf >"$WORK/server.log" 2>&1) &
PIDS+=($!)
for _ in $(seq 50); do grep -q "Initialization Sequence Completed" "$WORK/server.log" && break; sleep 0.2; done
grep -q "Initialization Sequence Completed" "$WORK/server.log" || fail "server did not start"

# connect <profile> <log>: true if the client finished initialization
connect() {
	openvpn --config "$1" >"$2" 2>&1 &
	local pid=$!
	for _ in $(seq 75); do
		if grep -q "Initialization Sequence Completed" "$2"; then kill "$pid"; wait "$pid" 2>/dev/null || true; return 0; fi
		kill -0 "$pid" 2>/dev/null || break
		sleep 0.2
	done
	kill "$pid" 2>/dev/null || true; wait "$pid" 2>/dev/null || true
	return 1
}

log "download alice.ovpn and connect"
api "$API/v1/servers/openvpn/certs/alice/ovpn" >"$WORK/alice.ovpn"
connect "$WORK/alice.ovpn" "$WORK/client1.log" || fail "alice could not connect"
log "alice connected"

log "edit client-template.txt through the API: the next download uses it"
tmpl_ver() { api "$API/v1/servers/openvpn/client-template" | sed -n 's/.*"version":"\([^"]*\)".*/\1/p'; }
tmpl_put() { # tmpl_put <remote line>
	local raw
	raw=$(sed "s/^remote .*/$1/" "$WORK/client-template.txt" | awk '{printf "%s\\n", $0}')
	api -X PUT -H "Content-Type: application/json" -d "{\"base_version\":\"$(tmpl_ver)\",\"raw\":\"$raw\"}" \
		"$API/v1/servers/openvpn/client-template" >/dev/null
}
tmpl_put "remote 127.0.0.1 $((PORT + 1))" || fail "template save failed"
api "$API/v1/servers/openvpn/certs/alice/ovpn" >"$WORK/alice-moved.ovpn"
grep -q "^remote 127.0.0.1 $((PORT + 1))$" "$WORK/alice-moved.ovpn" || fail "profile does not use the saved template"
connect "$WORK/alice-moved.ovpn" "$WORK/client-moved.log" && fail "profile with a wrong remote port connected"
tmpl_put "remote 127.0.0.1 $PORT" || fail "template restore failed"
api "$API/v1/servers/openvpn/certs/alice/ovpn" >"$WORK/alice.ovpn"
connect "$WORK/alice.ovpn" "$WORK/client-restored.log" || fail "alice could not connect after the template was restored"
api "$API/v1/servers/openvpn/client-template/backups" | has '"client-template.txt\.' || fail "no template backup"

# wait_for <seconds> <command...>: retry until the command succeeds
wait_for() {
	local n=$(($1 * 5)); shift
	for _ in $(seq "$n"); do "$@" && return 0; sleep 0.2; done
	return 1
}
online() { api "$API/v1/servers/openvpn/sessions" | has "\"name\":\"$1\""; }
offline() { ! online "$1"; }

log "live session: alice shows up, kick disconnects her"
openvpn --config "$WORK/alice.ovpn" >"$WORK/live.log" 2>&1 &
LIVE=$!
PIDS+=("$LIVE")
wait_for 15 online alice || fail "alice not in /v1/sessions"
ping -c 3 -i 0.3 -W 1 10.99.0.1 >/dev/null 2>&1 || true # some traffic through the tunnel
sleep 6 # let the web process record at least one poll
webapi "$WEB/api/v1/servers/openvpn/check/alice?target=10.99.0.1" >"$WORK/check.json" || fail "check alice"
python3 - "$WORK/check.json" <<'PY' || fail "check alice: $(cat "$WORK/check.json")"
import json, sys
c = json.load(open(sys.argv[1]))
steps = {s["title"]: s for s in c["steps"]}
assert steps["Connection"]["status"] == "ok" and "Online: connected" in steps["Connection"]["text"], steps
assert "VPN server's own address" in steps["On the server"]["text"], steps
assert steps["Answer"]["status"] == "ok", steps
PY
webapi "$WEB/api/v1/servers/openvpn/check/nobody" | has '"status":"bad"' || fail "check of an unknown client"
log "Check this client: alice is online and reaches the server's VPN address"
api "$API/v1/info" | has '"openvpn_version":"OpenVPN 2' || fail "no openvpn_version in /v1/info"
api -X DELETE "$API/v1/servers/openvpn/certs/alice/sessions" | has '"killed":1' || fail "kick did not kill 1 session"
wait_for 5 offline alice || fail "alice still online after kick"
log "alice kicked (her client reconnects on its own after the ping timeout)"

log "revoke while connected: session is dropped and cannot come back"
wait_for 30 online alice || fail "alice did not reconnect after kick"
api -X POST "$API/v1/servers/openvpn/certs/alice/revoke" >/dev/null
wait_for 5 offline alice || fail "revoked alice still online"
wait_for 30 grep -q "CRL CHECK FAILED\|certificate revoked" "$WORK/server.log" || fail "server did not reject her reconnect by CRL"
offline alice || fail "revoked alice came back"
kill "$LIVE" 2>/dev/null || true
log "revoked alice disconnected and rejected by CRL"
api -X POST "$API/v1/servers/openvpn/certs/alice/unrevoke" >/dev/null

log "revoke alice: connection must be refused"
api -X POST "$API/v1/servers/openvpn/certs/alice/revoke" >/dev/null
connect "$WORK/alice.ovpn" "$WORK/client2.log" && fail "revoked alice still connected"
grep -q "CRL CHECK FAILED\|certificate revoked" "$WORK/server.log" || fail "server did not reject by CRL"
log "alice rejected by CRL"
refused() { api "$API/v1/servers/openvpn/connlog" | has '"kind":"revoked","name":"alice"'; }
wait_for 10 refused || fail "her refusal is not in OpenVPN's recent log: $(api "$API/v1/servers/openvpn/connlog")"
attempted() { webapi "$WEB/api/v1/servers/openvpn/attempts" | has '"kind":"revoked","name":"alice","ip":"127.0.0.1"'; }
wait_for 25 attempted || fail "her refusal is not among the failed attempts: $(webapi "$WEB/api/v1/servers/openvpn/attempts")"
log "her refused attempt is listed in the web UI's failed attempts"

log "unrevoke alice and connect again"
api -X POST "$API/v1/servers/openvpn/certs/alice/unrevoke" >/dev/null
connect "$WORK/alice.ovpn" "$WORK/client3.log" || fail "unrevoked alice could not connect"

log "OpenVPN's log tells more: the device, a profile used twice, no cipher in common"
# Every management command adds lines to the 250 OpenVPN remembers: poll
# slowly here and read the log once, or the lines to find roll out.
slowly() { # slowly <seconds> <command...>
	local n=$1; shift
	for _ in $(seq "$n"); do "$@" && return 0; sleep 1; done
	return 1
}
slowly 15 offline alice || fail "alice still online"
openvpn --config "$WORK/alice.ovpn" >"$WORK/first.log" 2>&1 &
FIRST=$!
PIDS+=("$FIRST")
slowly 15 online alice || fail "first alice not online"
connect "$WORK/alice.ovpn" "$WORK/second.log" || fail "second alice could not connect"
kill "$FIRST" 2>/dev/null || true
slowly 15 offline alice || fail "alice still online after both left"
sleep 6 # the web process records her disconnect before the next attempt
sed 's/^cipher .*//' "$WORK/alice.ovpn" >"$WORK/alice-cbc.ovpn"
echo "data-ciphers AES-128-CBC" >>"$WORK/alice-cbc.ovpn"
connect "$WORK/alice-cbc.ovpn" "$WORK/client-cbc.log" && fail "a client without a common cipher connected"
sleep 3 # connlog leaves out the last 2 seconds
api "$API/v1/servers/openvpn/connlog" >"$WORK/connlog.json"
for want in '"kind":"connect","name":"alice","address":"127.0.0.1:[0-9]*","detail":"OpenVPN 2\.[0-9.]* on linux"' \
	'"kind":"duplicate","name":"alice"' '"kind":"cipher","name":"alice","address":"127.0.0.1:[0-9]*","detail":"AES-128-CBC"'; do
	grep -q "$want" "$WORK/connlog.json" || fail "not in the connlog: $want: $(cat "$WORK/connlog.json")
server.log: $(grep -i "cipher\|MULTI: new" "$WORK/server.log" | tail -20)"
done
recorded() { webapi "$WEB/api/v1/servers/openvpn/attempts" | has '"kind":"cipher","name":"alice"' &&
	webapi "$WEB/api/v1/servers/openvpn/attempts" | has '"kind":"duplicate","name":"alice"'; }
wait_for 25 recorded || fail "not among the failed attempts: $(webapi "$WEB/api/v1/servers/openvpn/attempts")"
slowly 15 offline alice || fail "the refused alice stays online" # OpenVPN drops her after a few seconds
sleep 6 # and the web process records that
webapi "$WEB/api/v1/servers/openvpn/check/alice" >"$WORK/check2.json" || fail "check alice"
python3 - "$WORK/check2.json" <<'PY' || fail "check alice: $(cat "$WORK/check2.json")"
import json, sys
c = json.load(open(sys.argv[1]))
steps = {s["title"]: s for s in c["steps"]}
assert "no data cipher in common" in c["answer"] and "AES-128-CBC" in c["answer"], c["answer"]
assert "Shared profile" in steps or "Reconnects" in steps, steps
assert steps["Device"]["text"].startswith("At its last connect it reported OpenVPN 2."), steps
PY
log "the device, the shared profile and the cipher show up in the attempts and in Check this client"

log "a client turned away by 'disable' in its ccd file is refused, not connected"
api -d '{"name":"erin"}' "$API/v1/servers/openvpn/certs" >/dev/null || fail "issue erin"
api "$API/v1/servers/openvpn/certs/erin/ovpn" >"$WORK/erin.ovpn"
echo disable >"$WORK/ccd/erin"
connect "$WORK/erin.ovpn" "$WORK/client-erin.log" && fail "erin connected although her ccd file has disable"
sleep 3 # connlog leaves out the last 2 seconds
api "$API/v1/servers/openvpn/connlog" >"$WORK/connlog-erin.json"
grep -q '"kind":"rejected","name":"erin","address":"127.0.0.1:[0-9]*","detail":"disable"' "$WORK/connlog-erin.json" ||
	fail "erin not rejected in the connlog: $(cat "$WORK/connlog-erin.json")
server.log: $(grep -i "erin\|disable\|AUTH_FAILED" "$WORK/server.log" | tail -20)"
rejected() { webapi "$WEB/api/v1/servers/openvpn/check/erin" | has "its client file (ccd) has disable"; }
slowly 30 rejected || fail "check erin: $(webapi "$WEB/api/v1/servers/openvpn/check/erin")"
rm -f "$WORK/ccd/erin"
log "erin's refusal shows up in the connlog and in Check this client"

log "expired CRL: OpenVPN rejects every client; the agent reports it and renews it when it starts"
# trapdoor's CA signs a CRL that ends after one second (as an easyrsa CRL
# taken over from openvpn-ui ends after 180 days).
cat >"$WORK/ca.cnf" <<CNF
[ca]
default_ca = d
[d]
database = $WORK/pki/index.txt
default_md = sha256
CNF
openssl ca -batch -config "$WORK/ca.cnf" -gencrl -keyfile "$WORK/pki/private/ca.key" -cert "$WORK/pki/ca.crt" \
	-crlsec 1 -out "$WORK/pki/crl.pem" >"$WORK/openssl.log" 2>&1 || fail "openssl could not make a short CRL"
sleep 2
# crl_state: "expired", "valid" or "missing" for trapdoor's own pki/crl.pem in /v1/info
crl_state() {
	api "$API/v1/info" | python3 -c '
import json, sys, datetime
for s in json.load(sys.stdin)["servers"]:
    for c in s.get("crls") or []:
        if c["path"] == "pki/crl.pem" and c["own"]:
            end = datetime.datetime.fromisoformat(c["next_update"].replace("Z", "+00:00"))
            print("expired" if end < datetime.datetime.now(datetime.timezone.utc) else "valid"); sys.exit()
print("missing")'
}
crl_is() { [[ $(crl_state) == "$1" ]]; } # a function, so wait_for asks again each time
crl_is expired || fail "/v1/info does not show the expired CRL: $(crl_state)"
connect "$WORK/alice.ovpn" "$WORK/client-crl.log" && fail "alice connected with an expired CRL"
grep -q "CRL has expired" "$WORK/server.log" || fail "server did not reject by the expired CRL"
kill "$AGENT"; wait "$AGENT" 2>/dev/null || true
"$BIN" agent >>"$WORK/agent.log" 2>&1 &
AGENT=$!
PIDS+=("$AGENT")
for _ in $(seq 50); do curl -fs "$API/healthz" >/dev/null 2>&1 && break; sleep 0.1; done
wait_for 10 crl_is valid || fail "the agent did not renew the CRL: $(crl_state)"
grep -q "CRL renewed before its end" "$WORK/agent.log" || fail "no renewal in the agent log"
connect "$WORK/alice.ovpn" "$WORK/client-crl2.log" || fail "alice could not connect after the CRL was renewed"
log "the expired CRL locked everyone out; the agent renewed it and alice is back"

log "renew alice: new profile works, old one is rejected"
cp "$WORK/alice.ovpn" "$WORK/alice-old.ovpn"
api -X POST "$API/v1/servers/openvpn/certs/alice/renew" >/dev/null
api "$API/v1/servers/openvpn/certs/alice/ovpn" >"$WORK/alice.ovpn"
connect "$WORK/alice.ovpn" "$WORK/client4.log" || fail "renewed alice could not connect"
connect "$WORK/alice-old.ovpn" "$WORK/client5.log" && fail "superseded profile still connected"

log "clients kept on another node: its PKI is copied here, the agent follows without a restart"
mkdir -p "$WORK/node1"
cp -a "$WORK/pki" "$WORK/node1/pki"
TD_AGENT_LISTEN=127.0.0.1:19091 TD_OPENVPN_DIR=$WORK/node1 TD_PKI_DIR=$WORK/node1/pki TD_CRL_COPIES=- \
	TD_OPENVPN_MGMT=127.0.0.1:1 TD_WIREGUARD=off TD_FIREWALL=off "$BIN" agent >"$WORK/agent-node1.log" 2>&1 &
NODE1=$!
PIDS+=("$NODE1")
API1=http://127.0.0.1:19091
for _ in $(seq 50); do curl -fs "$API1/healthz" >/dev/null 2>&1 && break; sleep 0.1; done
copy_pki() { (cd "$WORK/node1/pki" && tar cf - --exclude=.trapdoor.lock .) | tar xf - -C "$WORK/pki"; }
api -d '{"name":"frank"}' "$API1/v1/servers/openvpn/certs" >/dev/null || fail "issue frank on node 1"
copy_pki
api "$API/v1/servers/openvpn/certs/frank/ovpn" >"$WORK/frank.ovpn" || fail "frank is not known here after the copy"
openvpn --config "$WORK/frank.ovpn" --connect-retry-max unlimited >"$WORK/frank.log" 2>&1 &
FRANK=$!
PIDS+=("$FRANK")
wait_for 20 online frank || fail "frank could not connect"
sleep 21 # the agent has looked at the files since
api -X POST "$API1/v1/servers/openvpn/certs/frank/revoke" >/dev/null || fail "revoke frank on node 1"
online frank || fail "frank is gone before the copy"
refusals=$(grep -c "CRL CHECK FAILED\|certificate revoked" "$WORK/server.log" || true)
copy_pki
wait_for 40 offline frank || fail "frank is still connected although node 1 revoked the certificate"
refused_again() { (($(grep -c "CRL CHECK FAILED\|certificate revoked" "$WORK/server.log") > refusals)); }
wait_for 30 refused_again || fail "frank's reconnect was not rejected by the copied CRL"
offline frank || fail "frank came back"
grep -q "client revoked outside trapdoor.*frank" "$WORK/agent.log" || fail "not in the agent's log"
cmp "$WORK/pki/crl.pem" "$WORK/crl-copy.pem" || fail "the new CRL was not copied to TD_CRL_COPIES"
kill "$FRANK" "$NODE1" 2>/dev/null || true
log "frank, revoked on the other node, was disconnected here and cannot come back"

log "passphrase key: profile carries the encrypted key"
api -d '{"name":"bob","passphrase":"bobpass1"}' "$API/v1/servers/openvpn/certs" >/dev/null
api "$API/v1/servers/openvpn/certs/bob/ovpn" >"$WORK/bob.ovpn"
grep -q "BEGIN ENCRYPTED PRIVATE KEY" "$WORK/bob.ovpn" || fail "bob key not encrypted"
echo bobpass1 >"$WORK/bob.pass"
echo "askpass $WORK/bob.pass" >>"$WORK/bob.ovpn"
connect "$WORK/bob.ovpn" "$WORK/client6.log" || fail "bob could not connect with passphrase"

log "web: admin issues carol and downloads her profile through the web API"
curl -fsS -b "$JAR" -H "Origin: $WEB" -H "Content-Type: application/json" -d '{"name":"carol"}' "$WEB/api/v1/servers/openvpn/certs" >/dev/null || fail "web issue failed"
curl -fsS -b "$JAR" "$WEB/api/v1/servers/openvpn/certs/carol/ovpn" >"$WORK/carol.ovpn" || fail "web download failed"
connect "$WORK/carol.ovpn" "$WORK/client7.log" || fail "carol could not connect"
grep -q '"action":"cert.issue"\|action=cert.issue' "$WORK/web.log" || fail "no audit log line"

log "certificate settings (Server page): org names and a 90-day CRL in pki/vars, used for dave"
curl -fsS -b "$JAR" -H "Origin: $WEB" -H "Content-Type: application/json" -X PUT \
	-d '{"cert_days":400,"crl_days":90,"dn":"org","country":"us","org":"E2E Test","email":"pki@example.com"}' \
	"$WEB/api/v1/servers/openvpn/pki/settings" >"$WORK/pki-settings.json" || fail "save certificate settings"
grep -q '"crl_days":90' "$WORK/pki-settings.json" || fail "settings: $(cat "$WORK/pki-settings.json")"
grep -q '^set_var EASYRSA_REQ_ORG      "E2E Test"$' "$WORK/pki/vars" || fail "vars: $(cat "$WORK/pki/vars")"
crl_days=$(openssl crl -in "$WORK/pki/crl.pem" -noout -lastupdate -nextupdate | python3 -c '
import sys, datetime
d = dict(l.strip().split("=", 1) for l in sys.stdin)
p = lambda s: datetime.datetime.strptime(s, "%b %d %H:%M:%S %Y %Z")
print((p(d["nextUpdate"]) - p(d["lastUpdate"])).days)')
[[ $crl_days == 90 ]] || fail "the CRL was not renewed with 90 days: $crl_days"
curl -fsS -b "$JAR" -H "Origin: $WEB" -H "Content-Type: application/json" -d '{"name":"dave"}' "$WEB/api/v1/servers/openvpn/certs" >/dev/null || fail "issue dave"
subject=$(openssl x509 -in "$WORK/pki/issued/dave.crt" -noout -subject -nameopt RFC2253)
[[ $subject == "subject=emailAddress=pki@example.com,CN=dave,O=E2E Test,C=US" ]] || fail "dave's subject: $subject"
openssl x509 -in "$WORK/pki/issued/dave.crt" -noout -checkend $((399 * 86400)) >/dev/null || fail "dave shorter than 400 days"
! openssl x509 -in "$WORK/pki/issued/dave.crt" -noout -checkend $((401 * 86400)) >/dev/null || fail "dave longer than 400 days"
grep -q "/C=US/O=E2E Test/CN=dave/emailAddress=pki@example.com" "$WORK/pki/index.txt" || fail "index.txt: $(tail -1 "$WORK/pki/index.txt")"
api "$API/v1/servers/openvpn/certs" | has '"name":"dave"' || fail "dave not listed"
curl -fsS -b "$JAR" "$WEB/api/v1/servers/openvpn/certs/dave/ovpn" >"$WORK/dave.ovpn" || fail "dave's profile"
connect "$WORK/dave.ovpn" "$WORK/client-dave.log" || fail "dave could not connect with the organization in his certificate"
grep -q "dave" "$WORK/server.log" || fail "the server did not see dave"
curl -fsS -b "$JAR" -H "Origin: $WEB" -H "Content-Type: application/json" -X PUT \
	-d '{"dn":"cn_only"}' "$WEB/api/v1/servers/openvpn/pki/settings" >/dev/null || fail "reset certificate settings"
log "dave got the organization, 400 days and a 90-day CRL from the settings, and connected"

log "routing: static VPN address and a pushed route for alice (web API)"
curl -fsS -b "$JAR" -H "Origin: $WEB" -H "Content-Type: application/json" -X PUT \
	-d '{"static_ip":"10.99.0.50","routes":["192.168.123.0/24"],"lan":[],"full_tunnel":false}' \
	"$WEB/api/v1/servers/openvpn/certs/alice/network" >"$WORK/alice-net.json" || fail "set network"
grep -q '"static_ip":"10.99.0.50"' "$WORK/alice-net.json" || fail "network not saved: $(cat "$WORK/alice-net.json")"
connect "$WORK/alice.ovpn" "$WORK/client-net.log" || fail "alice could not connect with network settings"
grep -q "10.99.0.50" "$WORK/client-net.log" || fail "alice did not get 10.99.0.50"
grep -q "192.168.123.0" "$WORK/client-net.log" || fail "alice did not get the pushed route"
code=$(curl -s -o /dev/null -w "%{http_code}" -b "$JAR" -H "Origin: $WEB" -H "Content-Type: application/json" -X PUT \
	-d '{"static_ip":"10.99.0.50","routes":[],"lan":[]}' "$WEB/api/v1/servers/openvpn/certs/carol/network")
[[ $code == 400 ]] || fail "duplicate static address accepted ($code)"
log "alice got 10.99.0.50 and the route; the same address for carol was refused"

log "named network: a route given to alice through a named network (web API)"
curl -fsS -b "$JAR" -H "Origin: $WEB" -H "Content-Type: application/json" -X PUT \
	-d '{"networks":["192.168.124.0/24"],"clients":["alice"]}' \
	"$WEB/api/v1/servers/openvpn/named-networks/Lab" >"$WORK/named.json" || fail "save named network"
connect "$WORK/alice.ovpn" "$WORK/client-named.log" || fail "alice could not connect with a named network"
grep -q "192.168.124.0" "$WORK/client-named.log" || fail "alice did not get the named network's route"
grep -q "192.168.123.0" "$WORK/client-named.log" || fail "alice lost her own route"
curl -fsS -b "$JAR" -H "Origin: $WEB" -X DELETE "$WEB/api/v1/servers/openvpn/named-networks/Lab" >/dev/null || fail "remove named network"
! grep -q "192.168.124.0" "$WORK/ccd/alice" || fail "named route left in ccd/alice"
log "alice got the named network's route next to her own; removing it takes it off"

log "DCO: the agent reports what OpenVPN uses (with DCO a LAN behind a client needs no route line)"
srv_dco=false
grep -q "ovpn-dco device" "$WORK/server.log" && srv_dco=true
curl -fsS -b "$JAR" "$WEB/api/v1/servers/openvpn/network" >"$WORK/srv-net.json" || fail "server network"
grep -q "\"dco\":$srv_dco" "$WORK/srv-net.json" || fail "dco is not $srv_dco: $(cat "$WORK/srv-net.json")"
curl -fsS -b "$JAR" -H "Origin: $WEB" -H "Content-Type: application/json" -X PUT \
	-d '{"routes":[],"lan":["192.168.77.0/24"]}' "$WEB/api/v1/servers/openvpn/certs/carol/network" >"$WORK/carol-net.json" || fail "set carol's LAN"
if [[ $srv_dco == true ]]; then
	! grep -qF 'needs \"route' "$WORK/carol-net.json" || fail "route asked for with DCO: $(cat "$WORK/carol-net.json")"
else
	grep -qF 'needs \"route 192.168.77.0 255.255.255.0' "$WORK/carol-net.json" || fail "no route warning without DCO: $(cat "$WORK/carol-net.json")"
fi
curl -fsS -b "$JAR" -H "Origin: $WEB" -H "Content-Type: application/json" -X PUT \
	-d '{"routes":[],"lan":[]}' "$WEB/api/v1/servers/openvpn/certs/carol/network" >/dev/null || fail "clear carol's LAN"
log "dco is $srv_dco, as OpenVPN logged it, and the route warning follows it"

log "access rules: alice in her own network namespace, filtered by real iptables (direct mode)"
ip netns add twc
ip link add twh type veth peer name twn
ip link set twn netns twc
ip addr add 10.200.0.1/24 dev twh
ip link set twh up
ip netns exec twc ip addr add 10.200.0.2/24 dev twn
ip netns exec twc ip link set twn up
ip netns exec twc ip link set lo up
sed "s/^remote .*/remote 10.200.0.1 $PORT/" "$WORK/alice.ovpn" >"$WORK/alice-ns.ovpn"
ip netns exec twc openvpn --config "$WORK/alice-ns.ovpn" >"$WORK/client-ns.log" 2>&1 &
NSCLIENT=$!
PIDS+=("$NSCLIENT")
wait_for 20 grep -q "Initialization Sequence Completed" "$WORK/client-ns.log" || fail "alice could not connect from the namespace"
nsping() { ip netns exec twc ping -c 1 -W 1 10.99.0.1 >/dev/null 2>&1; }
wait_for 10 nsping || fail "no ping through the tunnel before any rules"
fw() { curl -fsS -b "$JAR" -H "Origin: $WEB" -H "Content-Type: application/json" -X PUT -d "$1" "$WEB/api/v1/servers/openvpn/firewall"; }
fw '{"enabled":true,"default":"deny","rules":[]}' >"$WORK/fw1.json" || fail "save access rules"
grep -q '"applied":true' "$WORK/fw1.json" || fail "rules not applied: $(cat "$WORK/fw1.json")"
iptables -C INPUT -i tun+ -j TD-FWD && iptables -C FORWARD -i tun+ -j TD-FWD || fail "no jump to TD-FWD"
! nsping || fail "ping passes although everything is blocked"
fw '{"enabled":true,"default":"deny","rules":[{"client":"alice","to":"10.99.0.1","proto":"icmp","action":"allow"}]}' >"$WORK/fw2.json"
grep -q '"missing":\[\]' "$WORK/fw2.json" || fail "alice reported without fixed address: $(cat "$WORK/fw2.json")"
iptables -S TD-FWD | has -- "-s 10.99.0.50/32 -d 10.99.0.1/32 -p icmp -j ACCEPT" || fail "alice's rule missing: $(iptables -S TD-FWD)"
wait_for 5 nsping || fail "allowed ping blocked"
fw '{"enabled":true,"default":"allow","rules":[{"client":"alice","proto":"icmp","action":"deny"}]}' >/dev/null
! nsping || fail "ping passes although alice's ICMP is blocked"
# The Access page's switches write rules for all clients (no client, any protocol); the
# server's address comes before the VPN network's because it lies inside it.
fw '{"enabled":true,"default":"allow","rules":[{"to":"10.99.0.1","action":"deny"}]}' >/dev/null
iptables -S TD-FWD | has -- "-d 10.99.0.1/32 -j REJECT" || fail "rule for all clients missing: $(iptables -S TD-FWD)"
! nsping || fail "ping passes although the server is blocked for all clients"
fw '{"enabled":true,"default":"allow","rules":[{"to":"10.99.0.0/24","action":"deny"}]}' >/dev/null
! nsping || fail "ping passes although the VPN network (with the server in it) is blocked"
fw '{"enabled":true,"default":"deny","rules":[{"to":"10.99.0.1","action":"allow"},{"to":"10.99.0.0/24","action":"deny"}]}' >/dev/null
wait_for 5 nsping || fail "the server's allow rule ahead of the VPN network's block does not win"
log "switch-style rules for all clients: server, VPN network, default"
fw '{"enabled":true,"default":"allow","rules":[{"client":"alice","to":"192.168.55.0/24","action":"deny"}]}' >/dev/null
rule_for() { iptables -S TD-FWD | has -- "-s $1/32 -d 192.168.55.0/24"; }
rule_for 10.99.0.50 || fail "alice's rule missing: $(iptables -S TD-FWD)"
sed -i 's/10\.99\.0\.50/10.99.0.51/' "$WORK/ccd/alice"
wait_for 70 rule_for 10.99.0.51 || fail "the rule did not follow the address changed in her ccd file: $(iptables -S TD-FWD)"
sed -i 's/10\.99\.0\.51/10.99.0.50/' "$WORK/ccd/alice"
wait_for 70 rule_for 10.99.0.50 || fail "the rule did not follow her address back: $(iptables -S TD-FWD)"
log "the access rules follow a fixed address that is changed in the ccd file"
fw '{"enabled":false,"default":"deny","rules":[]}' >/dev/null
wait_for 5 nsping || fail "ping blocked although the rules are off"
[[ $(iptables -S TD-FWD | tail -1) == "-A TD-FWD -j RETURN" ]] || fail "disabled chain: $(iptables -S TD-FWD)"
log "speed limits: alice's real download and upload through tc (HTB, IFB), then a usage limit that blocks her"
# 1 MB each way between the server (10.99.0.1) and alice's namespace; prints seconds.
cat >"$WORK/speed.py" <<'PY'
import socket, sys, time
mode, host = sys.argv[1], sys.argv[2]
N = 1_000_000
if mode == "serve":  # serve: send 1 MB to whoever connects, read 1 MB from whoever sends
    s = socket.socket(); s.setsockopt(socket.SOL_SOCKET, socket.SO_REUSEADDR, 1); s.bind((host, 5201)); s.listen(4)
    while True:
        c, _ = s.accept()
        what = c.recv(1)
        if what == b"d":
            c.sendall(b"x" * N)
        else:
            got = 0
            while got < N:
                b = c.recv(65536)
                if not b: break
                got += len(b)
            c.sendall(b"k")
        c.close()
t = time.time()
c = socket.create_connection((host, 5201), timeout=30)
if mode == "down":
    c.sendall(b"d"); got = 0
    while True:
        b = c.recv(65536)
        if not b: break
        got += len(b)
    assert got == N, got
else:
    c.sendall(b"u" + b"x" * N); c.recv(1)
print(f"{time.time() - t:.2f}")
PY
python3 "$WORK/speed.py" serve 10.99.0.1 >/dev/null 2>&1 &
PIDS+=($!)
sleep 0.5
speed() { ip netns exec twc python3 "$WORK/speed.py" "$1" 10.99.0.1; }
fast_down=$(speed down) || fail "no download through the tunnel"
limits() { curl -fsS -b "$JAR" -H "Origin: $WEB" -H "Content-Type: application/json" -X "$1" ${3:+-d "$3"} "$WEB/api/v1/servers/openvpn/limits$2"; }
limits PUT /clients/alice '{"down":2000,"up":2000}' >"$WORK/lim1.json" || fail "save alice's speed"
grep -q '"applied":true' "$WORK/lim1.json" || fail "speed rules not applied: $(cat "$WORK/lim1.json")"
TUN=$(ip -o link show | awk -F': ' '$2 ~ /^tun[0-9]+$/ && !n++ { print $2 }') # reads to the end: leaving early can end ip, and this script, with SIGPIPE
tc class show dev "$TUN" | has "rate 2Mbit" || fail "no HTB class on $TUN: $(tc class show dev "$TUN")"
slow_down=$(speed down) || fail "download with a limit"
slow_up=$(speed up) || fail "upload with a limit"
python3 -c "import sys; d, u = float(sys.argv[1]), float(sys.argv[2]); sys.exit(0 if d >= 3 and u >= 3 else 1)" "$slow_down" "$slow_up" ||
	fail "1 MB at 2 Mbit/s took ${slow_down}s down / ${slow_up}s up (expected about 4s; unlimited: ${fast_down}s)"
limits PUT /clients/alice '{}' >"$WORK/lim2.json" || fail "clear alice's speed"
grep -q '"applied":true' "$WORK/lim2.json" || fail "clearing not applied: $(cat "$WORK/lim2.json")"
! tc qdisc show dev "$TUN" | has htb || fail "HTB left on $TUN with no limits: $(tc qdisc show dev "$TUN")"
again=$(speed down)
python3 -c "import sys; sys.exit(0 if float(sys.argv[1]) < 2 else 1)" "$again" || fail "still slow without a limit: ${again}s"
log "1 MB at 2 Mbit/s: ${slow_down}s down, ${slow_up}s up; without a limit ${again}s (first ${fast_down}s)"
# Usage limit: 1 MB, then blocked (her traffic above is in the history after the next poll).
limits PUT /clients/alice '{"quota_mb":1,"period":"day","block":true}' >/dev/null || fail "save alice's usage limit"
blocked() { limits GET "" | python3 -c "import json, sys; d = json.load(sys.stdin); sys.exit(0 if any(r['name'] == 'alice' and r['state'] == 'blocked' for r in d['clients']) else 1)"; }
wait_for 20 blocked || fail "alice not over 1 MB: $(limits GET "")"
limits PUT /clients/alice '{"quota_mb":1,"period":"day","block":true}' >/dev/null # applied now (the minute check would do it too)
! nsping || fail "alice gets through although she is blocked"
limits POST /clients/alice/reset >/dev/null || fail "reset alice"
wait_for 5 nsping || fail "alice still blocked after the reset"
limits PUT /clients/alice '{}' >/dev/null
log "over her usage limit alice is blocked (still connected); reset lets her through again"
# Usage limit again, now slowing her down instead: 1 MB at full speed, then 2 Mbit/s.
limits POST /clients/alice/reset >/dev/null || fail "reset alice"
limits PUT /clients/alice '{"quota_mb":1,"period":"day","block":false,"slow_down":2000,"slow_up":2000}' >/dev/null || fail "save alice's slow-down"
speed down >/dev/null || fail "download before the limit"
slowed() { limits GET "" | python3 -c "import json, sys; d = json.load(sys.stdin); sys.exit(0 if any(r['name'] == 'alice' and r['state'] == 'slowed' for r in d['clients']) else 1)"; }
wait_for 20 slowed || fail "alice not slowed over 1 MB: $(limits GET "")"
limits PUT /clients/alice '{"quota_mb":1,"period":"day","block":false,"slow_down":2000,"slow_up":2000}' >"$WORK/lim3.json" # applied now
grep -q '"applied":true' "$WORK/lim3.json" || fail "slow-down not applied: $(cat "$WORK/lim3.json")"
over=$(speed down) || fail "download while slowed"
python3 -c "import sys; sys.exit(0 if float(sys.argv[1]) >= 3 else 1)" "$over" || fail "over her limit 1 MB took ${over}s (expected about 4s at 2 Mbit/s)"
limits PUT /clients/alice '{}' >/dev/null
log "over her usage limit alice is slowed to 2 Mbit/s: 1 MB took ${over}s"
# The server's link speed (for priorities): everything is kept under it; alice high.
limits PUT /server '{"link_down":4000,"link_up":4000}' >"$WORK/lim4.json" || fail "save the link speed"
grep -q '"applied":true' "$WORK/lim4.json" || fail "link speed not applied: $(cat "$WORK/lim4.json")"
limits PUT /clients/alice '{"priority":"high"}' >/dev/null || fail "save alice's priority"
tc class show dev "$TUN" | has "rate 4Mbit ceil 4Mbit" || fail "no link class: $(tc class show dev "$TUN")"
tc class show dev "$TUN" | has "prio 0" || fail "alice's class is not high priority: $(tc class show dev "$TUN")"
linked=$(speed down) || fail "download under the link speed"
python3 -c "import sys; sys.exit(0 if float(sys.argv[1]) >= 1.5 else 1)" "$linked" || fail "1 MB under a 4 Mbit/s link took ${linked}s (expected about 2s)"
limits PUT /server '{}' >/dev/null
limits PUT /clients/alice '{}' >/dev/null
log "under a 4 Mbit/s link 1 MB took ${linked}s; alice high priority (prio 0)"
kill "$NSCLIENT"; wait "$NSCLIENT" 2>/dev/null || true
wait_for 15 offline alice || fail "alice still online"
log "rules block and allow alice's real traffic; off means pass-through"
log "tools: ping and the route to the VPN server's address through the agent (real ping, ip)"
api -d '{"target":"10.99.0.1","count":1}' "$API/v1/servers/openvpn/tools/ping" | has '"ok":true' || fail "tools: ping the server: $(api -d '{"target":"10.99.0.1","count":1}' "$API/v1/servers/openvpn/tools/ping")"
api -d '{"target":"10.99.0.1"}' "$API/v1/servers/openvpn/tools/route" | has '"ok":true' || fail "tools: route lookup"
code=$(curl -s -o /dev/null -w "%{http_code}" -H "X-Trapdoor-Token: $TOKEN" -d '{"target":"10.99.0.1; id"}' "$API/v1/servers/openvpn/tools/ping")
[[ $code == 400 ]] || fail "tools: a command in the target was not refused ($code)"

log "server config: push DNS + a route to everyone via the web, restart (SIGHUP), clients get them"
webj() { curl -fsS -b "$JAR" -H "Origin: $WEB" -H "Content-Type: application/json" "$@"; }
webj "$WEB/api/v1/servers/openvpn/server/config" >"$WORK/sc.json"
python3 - "$WORK/sc.json" >"$WORK/sc-new.json" <<'PY'
import json, sys
c = json.load(open(sys.argv[1]))
s = c["settings"]
s["dns"] = ["9.9.9.9"]
s["split_dns"] = ["example.com", "example.net"]
s["push_routes"] = ["192.168.77.0/24"]
s["routes"] = s.get("routes", []) + ["192.168.78.0/24"]  # Network → Routing: into the VPN
print(json.dumps({"base_version": c["version"], "settings": s}))
PY
webj -X PUT -d @"$WORK/sc-new.json" "$WEB/api/v1/servers/openvpn/server/config" >"$WORK/sc-saved.json" || fail "save server config"
grep -q '"restart_pending":true' "$WORK/sc-saved.json" || fail "no restart pending after save"
grep -q 'dhcp-option DNS 9.9.9.9' "$WORK/server.conf" || fail "server.conf not updated"
compgen -G "$WORK/trapdoor-backups/server.conf.*" >/dev/null || fail "no backup written"
webj -X POST -d '{"rollback":true}' "$WEB/api/v1/servers/openvpn/server/restart" >"$WORK/restart.json"
grep -q '"ok":true' "$WORK/restart.json" || fail "restart: $(cat "$WORK/restart.json")"
connect "$WORK/alice.ovpn" "$WORK/client-pushed.log" || fail "alice could not connect after restart"
grep -q "dhcp-option DNS 9.9.9.9" "$WORK/client-pushed.log" || fail "DNS not pushed"
grep -q "192.168.77.0" "$WORK/client-pushed.log" || fail "route not pushed"
grep -q "dns server 0 address 9.9.9.9,dns server 0 resolve-domains example.com example.net" "$WORK/client-pushed.log" || fail "split DNS not pushed"
webj "$WEB/api/v1/servers/openvpn/server/config" | has '"split_dns":\["example.com","example.net"\]' || fail "split DNS not read back from server.conf"
ip route show 192.168.78.0/24 | has "dev tun" || fail "no kernel route into the VPN for 192.168.78.0/24: $(ip route)"
log "OpenVPN restarted with the new config; alice got DNS 9.9.9.9 (split DNS for example.com, example.net) and 192.168.77.0/24; the server routes 192.168.78.0/24 into the tunnel"
# Network → Routing's switches, rendered without saving (a full tunnel would move this host's default route)
python3 - "$WORK/sc-saved.json" >"$WORK/sc-switches.json" <<'PY'
import json, sys
c = json.load(open(sys.argv[1]))
s = c["settings"]
s["full_tunnel"] = True
s["client_to_client"] = True
print(json.dumps({"settings": s}))
PY
webj -X POST -d @"$WORK/sc-switches.json" "$WEB/api/v1/servers/openvpn/server/config/check" >"$WORK/sc-check.json" || fail "check config"
python3 - "$WORK/sc-check.json" <<'PY' || fail "routing switches not rendered: $(cat "$WORK/sc-check.json")"
import json, sys
raw = json.load(open(sys.argv[1]))["raw"]
assert 'push "redirect-gateway def1' in raw, raw
assert "\nclient-to-client" in raw, raw
assert 'route 192.168.78.0 255.255.255.0' in raw and 'push "route 192.168.77.0 255.255.255.0"' in raw, raw
PY
! grep -q "^client-to-client" "$WORK/server.conf" || fail "a check changed server.conf"
log "full tunnel and client-to-client render into server.conf; a check saves nothing"
code=$(curl -s -o /dev/null -w "%{http_code}" -b "$JAR" -H "Origin: $WEB" -H "Content-Type: application/json" -X PUT \
	-d "{\"base_version\":\"$(python3 -c 'import json,sys; print(json.load(open(sys.argv[1]))["version"])' "$WORK/sc.json")\",\"raw\":\"port 1\\n\"}" "$WEB/api/v1/servers/openvpn/server/config")
[[ $code == 422 || $code == 409 ]] || fail "broken/stale config accepted ($code)"

log "2FA: second server checks logins with trapdoor auth-verify"
mkdir -p "$WORK/ccd"
cat >"$WORK/server-2fa.conf" <<CONF
port 11941
proto udp
dev tun
topology subnet
server 10.98.0.0 255.255.255.0
ca pki/ca.crt
cert pki/issued/server.crt
key pki/private/server.key
dh none
tls-crypt-v2 tls-crypt-v2.key
crl-verify pki/crl.pem
script-security 2
auth-user-pass-verify "$BIN auth-verify --ccd $WORK/ccd" via-file
keepalive 2 6
verb 3
CONF
(cd "$WORK" && openvpn --config server-2fa.conf >"$WORK/server-2fa.log" 2>&1) &
PIDS+=($!)
wait_for 10 grep -q "Initialization Sequence Completed" "$WORK/server-2fa.log" || fail "2FA server did not start"

# totp <key> hex|b32: current 6-digit code (HMAC-SHA256, 30 s), computed independently of trapdoor
totp() {
	python3 - "$1" "$2" <<'PY'
import sys, hmac, hashlib, struct, time, base64
k, fmt = sys.argv[1], sys.argv[2]
key = bytes.fromhex(k) if fmt == "hex" else base64.b32decode(k + "=" * (-len(k) % 8))
h = hmac.new(key, struct.pack(">Q", int(time.time()) // 30), hashlib.sha256).digest()
o = h[-1] & 15
print("%06d" % ((struct.unpack(">I", h[o:o + 4])[0] & 0x7FFFFFFF) % 1000000))
PY
}
# profile2fa <name> <user> <password>: the name's profile for the 2FA server with credentials
profile2fa() {
	printf '%s\n%s\n' "$2" "$3" >"$WORK/$1-$2.creds"
	sed 's/^remote 127.0.0.1 .*/remote 127.0.0.1 11941/' "$WORK/$1.ovpn" >"$WORK/$1-2fa.ovpn"
	printf 'auth-user-pass %s\nauth-retry none\n' "$WORK/$1-$2.creds" >>"$WORK/$1-2fa.ovpn"
	echo "$WORK/$1-2fa.ovpn"
}

webput() { curl -fsS -b "$JAR" -H "Origin: $WEB" -H "Content-Type: application/json" -X PUT -d "$2" "$WEB/api/v1/servers/openvpn/certs/$1/auth"; }
webput carol '{"totp":"enable","static_password":"carolpin"}' >"$WORK/carol-2fa.json" || fail "enable 2FA via web"
SECRET=$(python3 -c 'import json,sys; print(json.load(open(sys.argv[1]))["secret"])' "$WORK/carol-2fa.json")
grep -q '"otpauth_uri":"otpauth://totp/' "$WORK/carol-2fa.json" || fail "no otpauth URI"

connect "$(profile2fa carol carol "carolpin$(totp "$SECRET" b32)")" "$WORK/c2fa-ok.log" || fail "carol with password + code could not connect"
log "carol connected with static password + authenticator code"
connect "$(profile2fa carol carol "carolpin000000")" "$WORK/c2fa-bad.log" && fail "wrong code accepted"
grep -q AUTH_FAILED "$WORK/c2fa-bad.log" || fail "wrong code: no AUTH_FAILED"
log "wrong code refused"

curl -fsS -b "$JAR" -H "Origin: $WEB" -H "Content-Type: application/json" -d '{"name":"dan"}' "$WEB/api/v1/servers/openvpn/certs" >/dev/null
curl -fsS -b "$JAR" "$WEB/api/v1/servers/openvpn/certs/dan/ovpn" >"$WORK/dan.ovpn"
connect "$(profile2fa dan carol "carolpin$(totp "$SECRET" b32)")" "$WORK/c2fa-cross.log" && fail "carol's credentials worked with dan's certificate"
log "carol's credentials refused on dan's certificate"

log "a Linux machine: the profile for its service names the password file and logs in by itself"
curl -fsS -b "$JAR" -H "Origin: $WEB" -H "Content-Type: application/json" -d '{"name":"pi"}' "$WEB/api/v1/servers/openvpn/certs" >/dev/null || fail "issue pi"
webput pi '{"static_password":"pi secret"}' >/dev/null || fail "static password for pi"
cp "$WORK/client-template.txt" "$WORK/client-template.keep"
printf 'auth-user-pass\nauth-nocache\n' >>"$WORK/client-template.txt"
curl -fsS -b "$JAR" -D "$WORK/pi.headers" "$WEB/api/v1/servers/openvpn/certs/pi/ovpn?for=linux" >"$WORK/pi.conf" || fail "download pi.conf"
mv "$WORK/client-template.keep" "$WORK/client-template.txt"
grep -q 'filename="pi.conf"' "$WORK/pi.headers" || fail "pi.conf: $(cat "$WORK/pi.headers")"
grep -q "^auth-user-pass /etc/openvpn/client/pi.pass$" "$WORK/pi.conf" || fail "pi.conf does not name the password file"
sed -i 's/^remote 127.0.0.1 .*/remote 127.0.0.1 11941/' "$WORK/pi.conf"
mkdir -p /etc/openvpn/client
printf '%s\n%s\n' pi "pi secret" >/etc/openvpn/client/pi.pass
connect "$WORK/pi.conf" "$WORK/pi.log" || { rm -f /etc/openvpn/client/pi.pass; fail "pi could not log in from its password file"; }
rm -f /etc/openvpn/client/pi.pass

HEXKEY=$(python3 -c 'import os; print(os.urandom(32).hex())')
printf '#2FA OTP and/or static pass for auth.\n#2FA_KEY:%s\n#2FA_USER:dan\n#STATIC_PASS:danpin\n' "$HEXKEY" >"$WORK/ccd/dan"
connect "$(profile2fa dan dan "danpin$(totp "$HEXKEY" hex)")" "$WORK/c2fa-legacy.log" || fail "openvpn-ui style ccd login failed"
log "openvpn-ui style 2FA entry (hex key, plain static password) still works"

curl -fsS -b "$JAR" -H "Origin: $WEB" -H "Content-Type: application/json" -X PUT -d '{"notes":"Dan'"'"'s laptop"}' "$WEB/api/v1/servers/openvpn/certs/dan/notes" | has '"notes":"Dan'"'"'s laptop"' || fail "set display name"
grep -q "^#TD_NOTE: Dan's laptop$" "$WORK/ccd/dan" && grep -q "^#2FA_KEY:$HEXKEY$" "$WORK/ccd/dan" && grep -q '^#STATIC_PASS:danpin$' "$WORK/ccd/dan" || fail "display name: ccd lines lost: $(cat "$WORK/ccd/dan")"
connect "$(profile2fa dan dan "danpin$(totp "$HEXKEY" hex)")" "$WORK/c2fa-note.log" || fail "login failed after setting a display name"
curl -fsS -b "$JAR" "$WEB/api/v1/servers/openvpn/certs" | has '"notes":"Dan'"'"'s laptop"' || fail "display name not in the client list"
log "display name kept in ccd next to the 2FA lines; OpenVPN and auth-verify ignore it"

log "session history: alice's sessions and traffic were recorded"
sleep 6
curl -fsS -b "$JAR" "$WEB/api/v1/servers/openvpn/stats?preset=today" >"$WORK/stats.json" # as logged-in admin
python3 - "$WORK/stats.json" <<'PY' || fail "stats: $(cat "$WORK/stats.json")"
import json, sys
r = json.load(open(sys.argv[1]))
alice = next(u for u in r["users"] if u["name"] == "alice")
assert alice["sessions"] >= 2, alice
assert alice["upload"] > 0 and alice["download"] > 0, alice
assert alice["online_seconds"] > 0, alice
assert r["series"][0]["upload"] == r["total"]["upload"], r
# Refused logins above were connections without a client yet ("UNDEF"): not a client.
assert not any(u["name"] in ("UNDEF", "") for u in r["users"]), [u["name"] for u in r["users"]]
print("    alice:", alice)
PY
webapi "$WEB/api/v1/servers/openvpn/history/sessions?preset=today&name=alice" | has '"disconnected_at"' || fail "no closed session in history"
webapi "$WEB/api/v1/servers/openvpn/stats.csv?preset=today" | has "^[0-9-]*,alice," || fail "csv has no alice row"

if command -v wg >/dev/null && command -v wg-quick >/dev/null; then
	mkdir -p /etc/wireguard
	log "WireGuard: server created through the agent, a client in the namespace connects"
	# 10.97.0.0/24: 10.98 and 10.99 belong to the OpenVPN servers above.
	api -d '{"type":"wireguard","id":"tdwg0","name":"WireGuard e2e","port":51830,"public_host":"10.200.0.1","subnet":"10.97.0.0/24","allowed_ips":["10.97.0.0/24"]}' \
		"$API/v1/servers" >"$WORK/wg-create.json" || fail "create WireGuard server: $(cat "$WORK/wg-create.json")"
	grep -q '"running":true' "$WORK/wg-create.json" || fail "WireGuard interface not up: $(cat "$WORK/wg-create.json")"
	ip link show tdwg0 >/dev/null || fail "no tdwg0 interface"
	api -d '{"name":"wgalice"}' "$API/v1/servers/tdwg0/peers" >/dev/null || fail "add peer"
	! api "$API/v1/servers/tdwg0/info" | has '"error"' || fail "peer not applied: $(api "$API/v1/servers/tdwg0/info")"
	wg show tdwg0 peers | has . || fail "peer not on the interface: $(wgdiag)"
	# Ubuntu's AppArmor profile lets wg-quick read configs only from /etc/wireguard.
	(umask 077 && api "$API/v1/servers/tdwg0/peers/wgalice/conf" >/etc/wireguard/tdwc.conf)
	ip netns exec twc wg-quick up /etc/wireguard/tdwc.conf >"$WORK/wg-client.log" 2>&1 || fail "client wg-quick up"
	wgping() { ip netns exec twc ping -c 1 -W 1 10.97.0.1 >/dev/null 2>&1; }
	wgdiag() {
		for c in "ip -br addr" "ip route" "ip route get 10.97.0.2" "wg show tdwg0 dump" "ip netns exec twc wg show all dump" "iptables -S" "dmesg"; do
			echo "### $c"
			$c 2>&1 | grep -v "^\s*$" | { [[ $c == dmesg ]] && grep -i apparmor | tail -20 || cat; } | cut -c1-220
		done
	}
	wait_for 10 wgping || fail "no ping through the WireGuard tunnel: $(wgdiag)"
	ip netns exec twc ping -c 20 -i 0.2 -s 1000 10.97.0.1 >/dev/null || true
	wgonline() { api "$API/v1/servers/tdwg0/sessions" | has '"name":"wgalice"'; }
	wait_for 10 wgonline || fail "wgalice not in live sessions: $(api "$API/v1/servers/tdwg0/sessions")"
	webapi "$WEB/api/v1/status" | has '"id":"tdwg0"' || fail "web status does not list tdwg0"
	webapi "$WEB/api/v1/servers/tdwg0/sessions" | has '"name":"wgalice"' || fail "web live sessions lack wgalice"
	# The history polls every 5s; let it record the traffic before her session ends.
	sleep 6
	webapi "$WEB/api/v1/servers/tdwg0/stats?preset=today" >"$WORK/wg-stats.json"
	python3 - "$WORK/wg-stats.json" <<'PY' || fail "WireGuard stats: $(cat "$WORK/wg-stats.json")"
import json, sys
r = json.load(open(sys.argv[1]))
a = next(u for u in r["users"] if u["name"] == "wgalice")
assert a["upload"] > 20000 and a["download"] > 20000, a
print("    wgalice:", a)
PY
	log "WireGuard access rules: chain TD-tdwg0 filters wgalice's real traffic"
	wgfw() { curl -fsS -b "$JAR" -H "Origin: $WEB" -H "Content-Type: application/json" -X PUT -d "$1" "$WEB/api/v1/servers/tdwg0/firewall"; }
	wgfw '{"enabled":true,"default":"deny","rules":[]}' >"$WORK/wgfw1.json" || fail "save WireGuard rules"
	grep -q '"applied":true' "$WORK/wgfw1.json" || fail "WireGuard rules not applied: $(cat "$WORK/wgfw1.json")"
	iptables -C INPUT -i tdwg0 -j TD-tdwg0 && iptables -C FORWARD -i tdwg0 -j TD-tdwg0 || fail "no jump to TD-tdwg0"
	! wgping || fail "ping passes although everything is blocked"
	wgfw '{"enabled":true,"default":"deny","rules":[{"client":"wgalice","to":"10.97.0.1","proto":"icmp","action":"allow"}]}' >"$WORK/wgfw2.json"
	iptables -S TD-tdwg0 | has -- "-s 10.97.0.2/32 -d 10.97.0.1/32 -p icmp -j ACCEPT" || fail "wgalice's rule missing: $(iptables -S TD-tdwg0)"
	wait_for 5 wgping || fail "allowed ping blocked"
	wgfw '{"enabled":true,"default":"allow","rules":[{"to":"10.97.0.1","action":"deny"}]}' >/dev/null
	! wgping || fail "ping passes although the server is blocked for all WireGuard clients"
	wgfw '{"enabled":true,"default":"deny","rules":[{"to":"10.97.0.1","action":"allow"},{"to":"10.97.0.0/24","action":"deny"}]}' >/dev/null
	wait_for 5 wgping || fail "the server's allow rule ahead of the VPN network's block does not win"
	wgfw '{"enabled":false,"default":"deny","rules":[]}' >/dev/null
	wait_for 5 wgping || fail "ping blocked although the rules are off"
	iptables -S TD-FWD | has -- "-j RETURN" || fail "OpenVPN chain changed by WireGuard rules"
	log "WireGuard speed limits: wgalice's real download and upload through tc on tdwg0 (IFB for uploads)"
	python3 "$WORK/speed.py" serve 10.97.0.1 >/dev/null 2>&1 &
	PIDS+=($!)
	sleep 0.5
	wgspeed() { ip netns exec twc python3 "$WORK/speed.py" "$1" 10.97.0.1; }
	wglimits() { curl -fsS -b "$JAR" -H "Origin: $WEB" -H "Content-Type: application/json" -X PUT -d "$1" "$WEB/api/v1/servers/tdwg0/limits/clients/wgalice"; }
	wgfast=$(wgspeed down) || fail "no download through WireGuard"
	wglimits '{"down":2000,"up":2000}' >"$WORK/wglim.json" || fail "save wgalice's speed"
	grep -q '"applied":true' "$WORK/wglim.json" || fail "WireGuard speed not applied: $(cat "$WORK/wglim.json")"
	tc class show dev tdwg0 | has "rate 2Mbit" || fail "no HTB class on tdwg0: $(tc class show dev tdwg0)"
	wgdown=$(wgspeed down) || fail "WireGuard download with a limit"
	wgup=$(wgspeed up) || fail "WireGuard upload with a limit"
	python3 -c "import sys; d, u = float(sys.argv[1]), float(sys.argv[2]); sys.exit(0 if d >= 3 and u >= 3 else 1)" "$wgdown" "$wgup" ||
		fail "WireGuard: 1 MB at 2 Mbit/s took ${wgdown}s down / ${wgup}s up (unlimited: ${wgfast}s)"
	wglimits '{}' >"$WORK/wglim2.json" || fail "clear wgalice's speed"
	grep -q '"applied":true' "$WORK/wglim2.json" || fail "WireGuard clearing not applied: $(cat "$WORK/wglim2.json")"
	wgagain=$(wgspeed down)
	python3 -c "import sys; sys.exit(0 if float(sys.argv[1]) < 2 else 1)" "$wgagain" || fail "WireGuard still slow without a limit: ${wgagain}s"
	log "WireGuard 1 MB at 2 Mbit/s: ${wgdown}s down, ${wgup}s up; without a limit ${wgagain}s"
	log "WireGuard routing: the default allowed IPs reach new configs; a client's network changes the interface at once"
	api "$API/v1/servers/tdwg0/settings" >"$WORK/wg-settings.json"
	python3 - "$WORK/wg-settings.json" >"$WORK/wg-settings-new.json" <<'PY'
import json, sys
s = json.load(open(sys.argv[1]))
s["allowed_ips"] = s["allowed_ips"] + ["192.168.79.0/24"]  # Network → Routing
print(json.dumps(s))
PY
	api -X PUT -d @"$WORK/wg-settings-new.json" "$API/v1/servers/tdwg0/settings" >/dev/null || fail "save WireGuard defaults"
	api "$API/v1/servers/tdwg0/peers/wgalice/conf" | has "^AllowedIPs = .*192.168.79.0/24" || fail "default allowed IPs not in the client config"
	# The Network page's client dialog: a LAN behind her plus her own settings, sent back whole.
	api -X PUT -d '{"lan":["192.168.80.0/24"],"settings":{"notes":"e2e router","dns":["9.9.9.9"]}}' "$API/v1/servers/tdwg0/peers/wgalice" >/dev/null || fail "set wgalice's network"
	key=$(api "$API/v1/servers/tdwg0/peers/wgalice" | python3 -c 'import json,sys; print(json.load(sys.stdin)["public_key"])')
	wg show tdwg0 allowed-ips | grep -F "$key" | has "192.168.80.0/24" || fail "LAN not on the interface: $(wg show tdwg0 allowed-ips)"
	api -X PUT -d '{"lan":[],"settings":{"notes":"e2e router","dns":["9.9.9.9"],"allowed_ips":["10.97.0.0/24"]}}' "$API/v1/servers/tdwg0/peers/wgalice" >"$WORK/wg-peer.json" || fail "change wgalice's network"
	python3 - "$WORK/wg-peer.json" <<'PY' || fail "wgalice after the change: $(cat "$WORK/wg-peer.json")"
import json, sys
p = json.load(open(sys.argv[1]))
assert p["notes"] == "e2e router" and p["dns"] == ["9.9.9.9"] and p["allowed_ips"] == ["10.97.0.0/24"], p
assert not p.get("lan"), p
PY
	! wg show tdwg0 allowed-ips | has "192.168.80.0/24" || fail "removed LAN still on the interface"
	wait_for 5 wgping || fail "wgalice lost the tunnel after her network changed"
	api -X PUT -d '{"lan":[],"settings":{"notes":""}}' "$API/v1/servers/tdwg0/peers/wgalice" >/dev/null
	api -X PUT -d @"$WORK/wg-settings.json" "$API/v1/servers/tdwg0/settings" >/dev/null || fail "restore WireGuard defaults"
	log "wgalice connected and shows up live; disable cuts her off without restarting the interface"
	port_before=$(wg show tdwg0 listen-port)
	api -X PUT -d '{"disabled":true}' "$API/v1/servers/tdwg0/peers/wgalice" >/dev/null || fail "disable"
	! wg show tdwg0 peers | has . || fail "disabled peer still on the interface"
	! wgping || fail "disabled client still gets through"
	api -X PUT -d '{"disabled":false}' "$API/v1/servers/tdwg0/peers/wgalice" >/dev/null
	wait_for 30 wgping || fail "enabled client cannot get through" # its next handshake, up to ~15s
	[[ $(wg show tdwg0 listen-port) == "$port_before" ]] || fail "interface was restarted"
	log "a lost device: one call blocks its OpenVPN and WireGuard connections while both are up"
	api -d '{"name":"lost"}' "$API/v1/servers/openvpn/certs" >/dev/null || fail "add the lost phone"
	api "$API/v1/servers/openvpn/certs/lost/ovpn" >"$WORK/lost.ovpn"
	openvpn --config "$WORK/lost.ovpn" >"$WORK/lost.log" 2>&1 &
	LOST=$!
	PIDS+=("$LOST")
	wait_for 15 online lost || fail "the lost phone is not online: $(tail -5 "$WORK/lost.log")"
	dev=$(webj -d '{"name":"Lost phone"}' "$WEB/api/v1/devices" | python3 -c 'import json,sys; print(json.load(sys.stdin)["id"])') || fail "add a device"
	webj -d '{"add":[{"server":"openvpn","name":"lost"},{"server":"tdwg0","name":"wgalice"}]}' "$WEB/api/v1/devices/$dev/clients" >/dev/null || fail "put the connections on the device"
	webj -X POST "$WEB/api/v1/devices/$dev/block" >"$WORK/block.json" || fail "block the device"
	python3 - "$WORK/block.json" <<'PY' || fail "block: $(cat "$WORK/block.json")"
import json, sys
r = json.load(open(sys.argv[1]))["results"]
assert len(r) == 2 and all(x["blocked"] and not x.get("error") for x in r), r
PY
	wait_for 5 offline lost || fail "the blocked phone is still online with OpenVPN"
	! wgping || fail "the blocked phone still gets through WireGuard"
	kill "$LOST" 2>/dev/null || true
	connect "$WORK/lost.ovpn" "$WORK/lost2.log" && fail "the blocked phone connected again"
	tried() { webapi "$WEB/api/v1/owners" | has '"tried":{"ip":"127.0.0.1"'; }
	wait_for 25 tried || fail "the blocked phone's attempts are not shown" # read every 15 s
	webj -X POST "$WEB/api/v1/servers/openvpn/certs/lost/unrevoke" >/dev/null || fail "unblock the phone's OpenVPN client"
	connect "$WORK/lost.ovpn" "$WORK/lost3.log" || fail "the unblocked phone cannot connect: $(tail -5 "$WORK/lost3.log")"
	! wgping || fail "unblocking OpenVPN also unblocked WireGuard"
	log "the phone was cut off on both servers; unblocked on OpenVPN alone it connects there again"
	ip netns exec twc wg-quick down /etc/wireguard/tdwc.conf >/dev/null 2>&1 || true
	api -X DELETE "$API/v1/servers/tdwg0" || fail "remove WireGuard server"
	! ip link show tdwg0 >/dev/null 2>&1 || fail "tdwg0 still there after remove"
	! iptables -S TD-tdwg0 >/dev/null 2>&1 || fail "TD-tdwg0 chain left after remove"
	log "traffic recorded per server; removing the server takes the interface down"
else
	log "WireGuard tools not installed: skipping the WireGuard test"
fi

log "PASS"
