#!/usr/bin/env bash
# A server removed in trapdoor while the vpn container starts it must not stop
# the work on the other servers. The race is made certain with programs in front
# of the real ones that remove the server first: awg-quick, and iptables-restore
# (an OpenVPN server's access rules come right before its start).
#
# Usage: test/docker/remove-race.sh <image>
set -euo pipefail
IMAGE=${1:?usage: remove-race.sh <image>}
NAME=tdrace-$$
trap 'docker rm -f "$NAME" >/dev/null 2>&1 || true' EXIT
fail() {
	echo "FAIL: $*" >&2
	docker logs "$NAME" 2>&1 | tail -20 >&2
	exit 1
}

docker run -d --name "$NAME" -u root --cap-add NET_ADMIN --device /dev/net/tun --entrypoint sh "$IMAGE" -c '
	set -e
	A=/etc/amnezia/amneziawg O=/etc/openvpn/servers/ovpn-gone
	mkdir -p /stub $A $O
	cat >/stub/awg-quick <<STUB
#!/bin/sh
case "\$*" in *awg-gone.conf) rm -f $A/awg-gone.conf $A/awg-gone.json; touch /stub/awg-raced ;; esac
exec $(command -v awg-quick) "\$@"
STUB
	cat >/stub/iptables-restore <<STUB
#!/bin/sh
case "\$*" in *TD-ovpn-gone*) rm -rf $O; touch /stub/ovpn-raced ;; esac
exec $(command -v iptables-restore) "\$@"
STUB
	chmod +x /stub/awg-quick /stub/iptables-restore
	echo "{}" >$A/awg-gone.json
	printf "[Interface]\nPrivateKey = %s\nAddress = 10.91.0.1/24\nListenPort = 15991\n" "$(awg genkey)" >$A/awg-gone.conf
	echo "{}" >$O/trapdoor.json
	touch $O/server.conf
	printf "*filter\n:TD-ovpn-gone - [0:0]\nCOMMIT\n" >$O/trapdoor-firewall.rules
	export PATH=/stub:$PATH
	exec vpn-entrypoint.sh' >/dev/null

in_vpn() { docker exec "$NAME" "$@"; }
for _ in $(seq 20); do in_vpn sh -c '[ -f /stub/awg-raced ] && [ -f /stub/ovpn-raced ]' 2>/dev/null && break; sleep 1; done
sleep 3
[[ $(docker inspect -f '{{.State.Running}}' "$NAME") == true ]] || fail "the container stopped after a server was removed"
in_vpn sh -c '[ -f /stub/awg-raced ] && [ -f /stub/ovpn-raced ]' || fail "the race did not happen"
[[ $(docker logs "$NAME" 2>&1 | grep -c "starting it again") == 0 ]] || fail "'trapdoor vpn' ended"

# The work goes on: a server made afterwards comes up.
in_vpn sh -c 'cd /etc/amnezia/amneziawg && printf "[Interface]\nPrivateKey = %s\nAddress = 10.92.0.1/24\nListenPort = 15992\n" "$(awg genkey)" >late.conf && echo "{}" >late.json'
for _ in $(seq 15); do in_vpn ip link show late >/dev/null 2>&1 && break; sleep 1; done
in_vpn ip link show late >/dev/null 2>&1 || fail "servers are not applied any more after one was removed"
! in_vpn ip link show awg-gone >/dev/null 2>&1 || fail "the removed server is up"
! in_vpn sh -c 'ps | grep "[o]vpn-gone"' || fail "the removed OpenVPN server runs"
! in_vpn sh -c 'iptables -S | grep TD-ovpn-gone' || fail "the removed server's access rules are left"
echo "PASS: servers removed while they are started"
