#!/bin/sh
# Runs the VPN servers for the "vpn" compose service (named "openvpn" before).
# The work is done by `trapdoor vpn` (internal/vpnd): OpenVPN, WireGuard and
# AmneziaWG servers, NAT, access rules, scripts, speed limits and emergency
# access. This script prepares the container and starts it again if it ever
# ends: the servers go on meanwhile, and the new process takes them over.
#
# Settings: OPENVPN_CONFIG, OVPN_SERVERS_DIR, WG_DIR, AWG_DIR; VPN_NAT_SUBNET
# (auto = the "server" line of each server.conf, or a CIDR for the first server;
# empty = no NAT, also for WireGuard / AmneziaWG), VPN_NAT_IFACE.
set -eu

if [ ! -c /dev/net/tun ]; then
	mkdir -p /dev/net
	mknod /dev/net/tun c 10 200
	chmod 600 /dev/net/tun
fi

# Servers stopped in trapdoor have a "stopped" marker (OpenVPN:
# trapdoor.stopped in its directory, WireGuard: <id>.stopped). Autostart off
# ("noautostart" marker): they stay stopped when this container starts.
OPENVPN_DIR=$(dirname "${OPENVPN_CONFIG:-/etc/openvpn/server.conf}")
for d in "$OPENVPN_DIR" "${OVPN_SERVERS_DIR:-$OPENVPN_DIR/servers}"/*; do
	if [ -f "$d/trapdoor.noautostart" ]; then
		touch "$d/trapdoor.stopped"
		echo "$(basename "$d"): autostart off, stays stopped"
	fi
done
for f in "${WG_DIR:-/etc/wireguard}"/*.noautostart "${AWG_DIR:-/etc/amnezia/amneziawg}"/*.noautostart; do
	if [ -f "$f" ]; then
		touch "${f%.noautostart}.stopped"
		echo "$(basename "${f%.noautostart}"): autostart off, stays stopped"
	fi
done

# What `trapdoor vpn` keeps about what is in effect: nothing is, in a container
# that was just started.
rm -rf /run/trapdoor-ovpn /run/trapdoor-scripts /run/trapdoor-emergency /run/trapdoor-wg /run/trapdoor-rules

stopping=0 vpn=
trap 'stopping=1; [ -n "$vpn" ] && kill -TERM "$vpn" 2>/dev/null || true' TERM INT
while [ "$stopping" = 0 ]; do
	trapdoor vpn &
	vpn=$!
	[ "$stopping" = 0 ] || kill -TERM "$vpn" 2>/dev/null || true # it came just before
	# wait also returns when a signal arrives; then it is still ending.
	while kill -0 "$vpn" 2>/dev/null; do wait "$vpn" || true; done
	[ "$stopping" = 0 ] || break
	echo "vpn: 'trapdoor vpn' ended, starting it again"
	sleep 1
done
exit 0
