#!/usr/bin/env bash
# A node on another machine that connects to the web UI by itself: the web UI
# behind Traefik with HTTPS, the node on a network from which only Traefik can be
# reached, and no agent port open. The connection survives being idle and comes
# back after the proxy, the web UI or the network was away. The proxy's certificate is
# one that nobody trusts: the node checks the web UI's own key instead.
#
# Needs: docker compose, curl, node, openssl, python3. KEEP=1 leaves everything running.
# Usage: test/docker/connect.sh <image>
set -euo pipefail
IMAGE=${1:?usage: connect.sh <image>}
REPO=$(cd "$(dirname "$0")/../.." && pwd)
WORK=$(mktemp -d)
WEB=http://127.0.0.1:${WEB_PORT:-18095}
TOKEN=connect-web-token
HOST=vpn-admin.example.com

log() { echo "==> $((SECONDS))s $*"; }
# Reads everything, so pipefail does not see a closed pipe.
has() { grep "$@" | cat >/dev/null; }
wc_() { docker compose --project-directory "$WORK/web" -f "$WORK/web/docker-compose.yml" -p tdcweb "$@"; }
nc_() { docker compose --project-directory "$WORK/node" -f "$WORK/node/docker-compose.yml" -f "$WORK/node/net.yml" -p tdcnode "$@"; }
fail() {
	echo "FAIL: $*" >&2
	wc_ logs --tail 20 web >&2 || true
	nc_ logs --tail 20 agent >&2 || true
	docker logs --tail 10 tdcproxy >&2 || true
	exit 1
}
cleanup() {
	[[ -n ${KEEP:-} ]] && { echo "kept: $WORK"; return; }
	docker rm -f tdcproxy >/dev/null 2>&1 || true
	# The containers wrote these files as root.
	docker run --rm -u root --entrypoint sh -v "$WORK:/w" "$IMAGE" -c 'rm -rf /w/web/* /w/node/*/' >/dev/null 2>&1 || true
	for p in tdcweb tdcnode; do docker compose -p $p down -v --remove-orphans >/dev/null 2>&1 || true; done
	docker network rm tdcedge >/dev/null 2>&1 || true
	rm -rf "$WORK"
}
trap cleanup EXIT

api() { curl -sS --fail-with-body -m 60 -X "$1" -H "Authorization: Bearer $TOKEN" -H "Content-Type: application/json" ${3:+-d "$3"} "$WEB/api/v1$2"; }
# node PYTHON: an expression over the node n ({} when there is none)
node_() { api GET /nodes | python3 -c "import json,sys; n=(json.load(sys.stdin) or [{}])[0]; print($1)"; }
key_() { api GET /nodes/key | python3 -c "import json,sys; k=json.load(sys.stdin); print($1)"; }
checks() { [[ $(node_ 'n.get("web_key","")') == "$1" ]]; }
since() { node_ 'n.get("connected_since","")'; }
up() { [[ $(node_ 'bool(n.get("connects") and n.get("connected_since") and not n.get("error"))') == True ]]; }
down() { [[ $(node_ 'n.get("error","")') == *"not connected"* ]]; }
new_connection() { up && [[ $(since) != "$OLD" ]]; }
until_ok() { # SECONDS COMMAND…
	local end=$((SECONDS + $1))
	shift
	until "$@" >/dev/null 2>&1; do
		((SECONDS < end)) || return 1
		sleep 1
	done
}

log "the web UI behind Traefik with HTTPS, on a network of its own"
mkdir -p "$WORK/proxy"
openssl req -x509 -newkey rsa:2048 -nodes -days 2 -subj "/CN=$HOST" -addext "subjectAltName=DNS:$HOST" \
	-keyout "$WORK/proxy/key.pem" -out "$WORK/proxy/cert.pem" 2>/dev/null
chmod 755 "$WORK" "$WORK/proxy"
chmod 644 "$WORK/proxy/"*.pem
cat >"$WORK/proxy/routes.yml" <<YML
http:
  routers:
    web: { rule: "Host(\`$HOST\`)", entryPoints: [websecure], service: web, tls: {} }
  services:
    web: { loadBalancer: { servers: [{ url: "http://web:8080" }] } }
tls:
  certificates: [{ certFile: /etc/proxy/cert.pem, keyFile: /etc/proxy/key.pem }]
YML
node "$REPO/configurator/render.mjs" "$WORK/web" '{"ovpnPort":22194,"webPort":'"${WEB##*:}"'}'
printf 'TD_IMAGE=%s\nTD_WEB_API_TOKEN=%s\n' "$IMAGE" "$TOKEN" >>"$WORK/web/.env"
wc_ up -d >/dev/null 2>&1 || fail "start the web UI"
docker network create tdcedge >/dev/null
docker run -d --name tdcproxy --network tdcweb_default -v "$WORK/proxy:/etc/proxy:ro" traefik:v3 \
	--entrypoints.websecure.address=:443 --providers.file.filename=/etc/proxy/routes.yml >/dev/null
docker network connect --alias $HOST tdcedge tdcproxy
until_ok 40 api GET /nodes || fail "the web UI does not answer"

log "the node: the configurator's files, with a one-time token"
KEY=$(key_ 'k["fingerprint"]')
JT=$(api POST /nodes/tokens '{"name":"office","hours":1}' | python3 -c 'import json,sys; print(json.load(sys.stdin)["token"])')
node "$REPO/configurator/render.mjs" "$WORK/node" '{"layout":"node","connect":"out","node":"office","machine":"machine-b","ovpnPort":22294,
	"wg":true,"wgPort":25282,"joinUrl":"https://'$HOST'","joinToken":"'"$JT"'","joinFingerprint":"'"$KEY"'"}'
echo "TD_IMAGE=$IMAGE" >>"$WORK/node/.env"
# The node gets only the edge network.
cat >"$WORK/node/net.yml" <<YML
networks:
  default: { name: tdcedge, external: true }
YML
nc_ up -d >/dev/null 2>&1 || fail "start the node"
until_ok 40 up || fail "the node did not connect: $(api GET /nodes)"
FIRST=$(since) T0=$SECONDS
[[ $(node_ 'n["name"]+" "+n["machine"]+" "+n["url"]') == "office machine-b " ]] || fail "node: $(api GET /nodes)"

log "nothing is open for the agent, and the node cannot reach the web UI past the proxy"
[[ $(docker inspect -f '{{json .HostConfig.PortBindings}}' tdcnode-vpn-1) != *9443* ]] || fail "the agent port is published"
NIP=$(docker inspect -f '{{.NetworkSettings.Networks.tdcedge.IPAddress}}' tdcnode-vpn-1)
! docker exec tdcproxy nc -z -w 3 "$NIP" 9443 || fail "the agent port answers on the node's network"
! nc_ exec -T agent wget -q -T 3 -O /dev/null http://web:8080/healthz 2>/dev/null || fail "the node reaches the web UI directly"
until_ok 40 nc_ exec -T agent trapdoor health https://127.0.0.1:9443 || fail "the agent's own health check"
code=$(docker run --rm --network tdcedge --entrypoint wget "$IMAGE" -S -q -T 5 --no-check-certificate -O /dev/null https://$HOST/api/v1/nodes 2>&1 | grep -oE 'HTTP/[0-9.]+ [0-9]+' | tail -1 || true)
[[ $code == *401 ]] || fail "the API without a login through the proxy: $code"

log "it checks the web UI's key; the key is replaced while it is connected"
checks "$KEY" || fail "the node does not check the key: $(api GET /nodes)"
api POST /nodes/key/replace | has '"updated":\["office"\]' || fail "replace the key"
NEW=$(key_ 'k["fingerprint"]')
if [[ $NEW == "$KEY" ]] || ! checks "$NEW"; then fail "the node does not have the new key: $(api GET /nodes)"; fi
api DELETE /nodes/key/previous >/dev/null || fail "end the old key"
[[ $(since) == "$FIRST" ]] || fail "replacing the key cut the connection"

log "a server and a client on it, and a backup through the connection"
api POST /servers '{"host":"office","type":"wireguard","id":"wg0","port":25282,"public_host":"127.0.0.1","subnet":"10.83.0.0/24"}' | has '"id":"office.wg0"' || fail "create a server"
running() { api GET /status | has '"id":"office.wg0"[^}]*"running":true'; }
until_ok 30 running || fail "office.wg0 is not running"
api POST /servers/office.wg0/peers '{"name":"phone"}' >/dev/null || fail "add a client"
api GET /servers/office.wg0/peers/phone/conf | has "^Endpoint = 127.0.0.1:25282" || fail "client profile"
api POST /backup '{"passphrase":"connect backup"}' >"$WORK/b.tdbackup" || fail "backup"
curl -fsS -m 60 -H "Authorization: Bearer $TOKEN" -F passphrase="connect backup" -F file=@"$WORK/b.tdbackup" "$WEB/api/v1/backups/check" >"$WORK/check.json" || fail "check the backup"
has '"id":"wg0"' <"$WORK/check.json" || fail "the node's server is not in the backup: $(cat "$WORK/check.json")"

iface() { nc_ exec -T vpn ip link show wg0; }
W=$((65 - (SECONDS - T0)))
((W > 0)) && sleep $W # longer than the proxy's 60 s timeouts
if [[ $(since) != "$FIRST" ]] || ! up; then fail "the connection did not last: $(api GET /nodes)"; fi
log "still the first connection after $((SECONDS - T0)) s; now the network between them is gone for a while"
docker network disconnect tdcedge tdcproxy
until_ok 50 down || fail "a dead connection was not noticed: $(api GET /nodes)"
iface >/dev/null || fail "the VPN server stopped with the connection"
[[ -n $(node_ 'n.get("last_seen","")') ]] || fail "no last seen"
docker network connect --alias $HOST tdcedge tdcproxy
until_ok 70 up || fail "the node did not come back"

log "the proxy restarts, then the web UI"
OLD=$(since)
docker restart -t 2 tdcproxy >/dev/null
until_ok 60 new_connection || fail "not back after the proxy's restart"
OLD=$(since)
wc_ restart -t 5 web >/dev/null 2>&1
until_ok 60 new_connection || fail "not back after the web UI's restart"
until_ok 20 running || fail "the node's server after the restarts"

log "someone else answers for the web UI: the node sends nothing and stays away until the right one is back"
OLD=$(since)
nc_ exec -T agent sh -c 'cp /etc/openvpn/trapdoor-web.json /etc/openvpn/w.bak && sed -i "s/\"fingerprint\":\"sha256:......../\"fingerprint\":\"sha256:00000000/" /etc/openvpn/trapdoor-web.json'
nc_ restart -t 5 agent >/dev/null 2>&1
wrong() { nc_ logs --since 30s agent 2>&1 | has "does not have the web UI's key"; }
until_ok 20 wrong || fail "the node does not notice a wrong key"
down || fail "connected in spite of the wrong key"
nc_ exec -T agent mv /etc/openvpn/w.bak /etc/openvpn/trapdoor-web.json
nc_ restart -t 5 agent >/dev/null 2>&1
until_ok 30 new_connection || fail "not back with the right key"

log "removed in the web UI: the node stays away"
api DELETE /nodes/office >/dev/null || fail "remove the node"
gone() { nc_ logs agent 2>&1 | has "this node was removed in the web UI"; }
until_ok 10 gone || fail "the agent does not say that it was removed"
sleep 4
[[ $(api GET /nodes) == "[]" ]] || fail "the removed node came back: $(api GET /nodes)"
nc_ restart -t 5 agent >/dev/null 2>&1
refused() { nc_ logs --since 20s agent 2>&1 | has "join token"; }
until_ok 20 refused || fail "a used token let the node in again"

log "PASS"
