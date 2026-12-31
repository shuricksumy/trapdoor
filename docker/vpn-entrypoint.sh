#!/bin/sh
# Runs the VPN servers for the "vpn" compose service (named "openvpn" before).
# - OpenVPN: the first server ($OPENVPN_CONFIG, waited for on fresh installs)
#   and every server added in trapdoor ($OVPN_SERVERS_DIR/<id>/server.conf,
#   started when it appears, stopped when it is removed).
# - NAT for VPN clients: VPN_NAT_SUBNET=auto (the "server" line of each
#   server.conf, checked at every start) or a CIDR for the first server
#   (added servers always use auto); empty = none, also for WireGuard /
#   AmneziaWG. [VPN_NAT_IFACE=eth0]
# - supervises each OpenVPN: when it exits (trapdoor restarts it with SIGTERM
#   through the management interface, or it crashes) it is started again in
#   this container, so the agent sharing this network namespace keeps working.
#   docker stop still stops everything.
# - everything else is `trapdoor vpn` (internal/vpnd), started here: WireGuard and
#   AmneziaWG servers, access rules, scripts of each server, speed limits,
#   emergency access and the sign of life for the agent.
set -eu

CONF=${OPENVPN_CONFIG:-/etc/openvpn/server.conf}

if [ ! -c /dev/net/tun ]; then
	mkdir -p /dev/net
	mknod /dev/net/tun c 10 200
	chmod 600 /dev/net/tun
fi

WG_DIR=${WG_DIR:-/etc/wireguard}
AWG_DIR=${AWG_DIR:-/etc/amnezia/amneziawg}
OVPN_SERVERS_DIR=${OVPN_SERVERS_DIR:-$(dirname "$CONF")/servers}

# Servers stopped in trapdoor have a "stopped" marker (OpenVPN:
# trapdoor.stopped in its directory, WireGuard: <id>.stopped). Autostart off
# ("noautostart" marker): they stay stopped when this container starts.
for d in "$(dirname "$CONF")" "$OVPN_SERVERS_DIR"/*; do
	if [ -f "$d/trapdoor.noautostart" ]; then
		touch "$d/trapdoor.stopped"
		echo "$(basename "$d"): autostart off, stays stopped"
	fi
done
for f in "$WG_DIR"/*.noautostart "$AWG_DIR"/*.noautostart; do
	if [ -f "$f" ]; then
		touch "${f%.noautostart}.stopped"
		echo "$(basename "${f%.noautostart}"): autostart off, stays stopped"
	fi
done

# The parts written in Go (internal/vpnd). Started again when it ends; what it
# keeps in /run then says what is in effect.
RULES_STATE=/run/trapdoor-rules
# A restarted container has no interfaces or rules yet.
rm -rf /run/trapdoor-scripts /run/trapdoor-emergency /run/trapdoor-wg "$RULES_STATE"
helper=
helper_start() {
	if [ -n "$helper" ]; then
		kill -0 "$helper" 2>/dev/null && return 0
		echo "vpn: 'trapdoor vpn' ended, starting it again"
	fi
	OPENVPN_CONFIG=$CONF OVPN_SERVERS_DIR=$OVPN_SERVERS_DIR WG_DIR=$WG_DIR AWG_DIR=$AWG_DIR trapdoor vpn &
	helper=$!
}
helper_start
# rules_wait <rules file> <chain>: a server starts when its access rules (if it
# has any) are in place, so that nobody gets in before them.
rules_wait() {
	n=0
	while [ -f "$1" ] && [ "$(sha256sum "$1" 2>/dev/null | cut -d' ' -f1)" != "$(cat "$RULES_STATE/$2/sum" 2>/dev/null)" ]; do
		n=$((n + 1))
		if [ "$n" -gt 50 ]; then
			echo "vpn: the access rules in $1 were not applied within 10 s"
			return 0
		fi
		sleep 0.2
	done
}

# OpenVPN servers: the first one ($CONF) and the ones added in trapdoor
# ($OVPN_SERVERS_DIR/<id>/server.conf, each with its own tun device <id>).
OVPN_SERVERS_DIR=${OVPN_SERVERS_DIR:-$(dirname "$CONF")/servers}
OVPN_STATE=/run/trapdoor-ovpn
rm -rf "$OVPN_STATE"
mkdir -p "$OVPN_STATE"

# ovpn_supervise <name> <server.conf>: runs OpenVPN from the config's
# directory and starts it again when it exits (trapdoor restarts it with
# SIGTERM through the management interface). Ends when the config is gone
# (an added server was removed) or the container stops.
ovpn_supervise() {
	name=$1 conf=$2 pid='' stopping=0 nat_rule=''
	trap 'stopping=1; [ -n "$pid" ] && kill -TERM "$pid" 2>/dev/null || true' TERM INT
	# The NAT rule follows the VPN subnet; auto re-reads it before every start.
	nat() {
		want=${VPN_NAT_SUBNET:-}
		[ "$name" = openvpn ] || [ "$want" = "" ] || want=auto # a CIDR is for the first server
		if [ "$want" = auto ]; then
			want=$(awk '$1 == "server" && NF >= 3 { print $2 "/" $3; exit }' "$conf")
		fi
		[ "$want" = "$nat_rule" ] && return 0
		IFACE=${VPN_NAT_IFACE:-$(ip route | awk '/^default/ { print $5; exit }')}
		if [ -n "$nat_rule" ]; then
			iptables -t nat -D POSTROUTING -s "$nat_rule" -o "$IFACE" -j MASQUERADE 2>/dev/null || true
		fi
		nat_rule=$want
		[ -n "$want" ] || return 0
		if ! iptables -t nat -C POSTROUTING -s "$want" -o "$IFACE" -j MASQUERADE 2>/dev/null; then
			iptables -t nat -A POSTROUTING -s "$want" -o "$IFACE" -j MASQUERADE
		fi
		echo "$name: NAT $want via $IFACE"
	}
	cd "$(dirname "$conf")"
	stop_marker=$(dirname "$conf")/trapdoor.stopped
	while [ -f "$conf" ] && [ ! -f "$stop_marker" ]; do
		nat || echo "$name: NAT setup failed"
		openvpn --config "$conf" &
		pid=$!
		set +e
		wait "$pid"
		rc=$?
		# wait returns early when a trapped signal arrives; wait for the real exit.
		while kill -0 "$pid" 2>/dev/null; do wait "$pid"; rc=$?; done
		set -e
		pid=
		if [ "$stopping" = 1 ]; then # docker stop, or stopped in trapdoor (main loop)
			if [ -f "$stop_marker" ]; then echo "$name: stopped"; fi
			exit 0
		fi
		if [ ! -f "$conf" ] || [ -f "$stop_marker" ]; then
			break
		elif [ "$rc" = 0 ]; then
			echo "$name: exited, starting again (restart requested)"
		else
			echo "$name: exited with $rc, starting again in 5s"
			sleep 5
		fi
	done
	if [ -n "$nat_rule" ]; then
		iptables -t nat -D POSTROUTING -s "$nat_rule" -o "${VPN_NAT_IFACE:-$(ip route | awk '/^default/ { print $5; exit }')}" -j MASQUERADE 2>/dev/null || true
	fi
	if [ -f "$stop_marker" ] && [ -f "$conf" ]; then
		echo "$name: stopped"
	else
		echo "$name: removed, stopped"
	fi
}

stopping=0
trap 'stopping=1; for f in "$OVPN_STATE"/*.pid; do [ -f "$f" ] && kill -TERM "$(cat "$f")" 2>/dev/null; done; true' TERM INT

waited=0
while [ "$stopping" = 0 ]; do
	helper_start
	if [ -f "$CONF" ] && ! [ -f "$OVPN_STATE/openvpn.pid" ] && ! [ -f "$(dirname "$CONF")/trapdoor.stopped" ]; then
		rules_wait "$(dirname "$CONF")/trapdoor-firewall.rules" TD-FWD
		ovpn_supervise openvpn "$CONF" &
		echo $! >"$OVPN_STATE/openvpn.pid"
	elif ! [ -f "$CONF" ] && [ "$waited" = 0 ]; then
		echo "openvpn: waiting for $CONF"
		waited=1
	fi
	for conf in "$OVPN_SERVERS_DIR"/*/server.conf; do
		[ -f "$conf" ] || continue
		dir=$(dirname "$conf")
		id=$(basename "$dir")
		[ -f "$dir/trapdoor.json" ] || continue # only servers trapdoor manages
		[ "$id" = openvpn ] && continue
		[ -f "$OVPN_STATE/$id.pid" ] && continue
		[ -f "$dir/trapdoor.stopped" ] && continue
		rules_wait "$dir/trapdoor-firewall.rules" "TD-$id"
		[ -f "$conf" ] || continue # removed meanwhile
		echo "$id: starting OpenVPN"
		ovpn_supervise "$id" "$conf" &
		echo $! >"$OVPN_STATE/$id.pid"
	done
	# Supervisors that ended (removed or stopped servers): forget them. A
	# stopped server whose OpenVPN did not exit (management unreachable) is
	# stopped here.
	for f in "$OVPN_STATE"/*.pid; do
		[ -f "$f" ] || continue
		id=$(basename "$f" .pid)
		sdir=$OVPN_SERVERS_DIR/$id
		[ "$id" = openvpn ] && sdir=$(dirname "$CONF")
		if kill -0 "$(cat "$f")" 2>/dev/null; then
			if [ -f "$sdir/trapdoor.stopped" ]; then kill -TERM "$(cat "$f")" 2>/dev/null || true; fi
			continue
		fi
		rm -f "$f"
	done
	sleep 2 &
	wait $! || true
done

# Stopping: wait for every OpenVPN to exit.
for f in "$OVPN_STATE"/*.pid; do
	[ -f "$f" ] || continue
	p=$(cat "$f")
	while kill -0 "$p" 2>/dev/null; do wait "$p" 2>/dev/null || sleep 0.2; done
done
# The Go part runs the servers' stop scripts, takes the WireGuard / AmneziaWG
# interfaces down and undoes the rest: on the host's network all of it would outlive
# the container.
if [ -n "$helper" ]; then
	kill -TERM "$helper" 2>/dev/null || true
	wait "$helper" 2>/dev/null || true
fi
# The access rules last, when no server is there any more.
trapdoor vpn remove-rules || true
exit 0
