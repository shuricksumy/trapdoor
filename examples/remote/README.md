# Remote machines

The web UI on one machine, nodes on others: a VPS abroad, a box at home, an office.
Each remote machine runs a node: only `vpn` and `agent`
([`docker-compose.remote.yml`](../../docker-compose.remote.yml)); the main machine runs the
usual [`docker-compose.yml`](../../docker-compose.yml) (or any example here).

```
 machine A (main)                                  machine B (remote)
 ┌──────────────────────────────────┐              ┌───────────────────────────────────┐
 │ web ──▶ agent ──▶ vpn            │              │ agent (TLS :9443) ──▶ vpn         │
 │  │      (its own VPN servers)    │              │  ▲                    ├ OpenVPN   │
 │  │                               │  TLS 1.3,    │  │                    ├ WireGuard │
 │  └──────────────────────────────────── pinned ──────┘                    └ AmneziaWG │
 │                                  │  certificate │                                   │
 └──────────────────────────────────┘  + token     └───────────────────────────────────┘
                                                      ▲ VPN clients connect to machine B
```

This is the picture when the web UI connects to the node. **Recommended since 0.25:** the node
connects to the web UI instead. Then the arrow between the machines starts at machine B's agent and
ends at machine A's HTTPS address, and nothing but the VPN ports is open on machine B. What runs
inside is the same: TLS with the pinned certificate, and the token.

Only management goes between A and B. VPN clients of machine B's servers connect to machine B
directly; if machine A is down, they keep working (only the UI and the traffic history pause).

## Setup

The easy way: in the web UI on **machine A**, **Nodes → Add a node** asks
for the node's name and VPN servers and gives machine B's `docker-compose.yml` and
`.env`, filled in (join token, a fresh agent token, ports), with the commands to run. Save both
on machine B, then `chmod 600 .env && docker compose up -d`. By hand, step by step:

1. In the web UI on **machine A**: **Nodes → Add a node**. Choose *The node connects to
   this web UI* and give the node a name (e.g. `vps`) and the machine name. Its `.env` tab has, among the rest, these lines:

   ```bash
   TD_JOIN_URL=https://vpn-admin.example.com   # this web UI, as machine B reaches it
   TD_JOIN_TOKEN=tdj_…                        # one-time, valid for 1 hour to 7 days
   TD_JOIN_FINGERPRINT=sha256:…               # machine A's key, checked before the token is sent
   TD_NODE_NAME=vps
   TD_MACHINE=vps
   TD_AGENT_LISTEN=127.0.0.1:9443             # no port for the agent
   ```

   With *This web UI connects to the node* there is `TD_NODE_URL=https://203.0.113.5:9443`
   (machine B's address as machine A reaches it) instead of the last line.

2. On **machine B**:

   ```bash
   mkdir trapdoor && cd trapdoor
   curl -fsSLO https://raw.githubusercontent.com/shuricksumy/trapdoor/main/docker-compose.remote.yml
   curl -fsSL -o .env https://raw.githubusercontent.com/shuricksumy/trapdoor/main/.env.example
   sed -i "s/^TD_AGENT_TOKEN=.*/TD_AGENT_TOKEN=$(openssl rand -hex 32)/" .env   # its own token
   cat >>.env <<'ENV'
   # the six lines from step 1
   ENV
   docker compose -f docker-compose.remote.yml up -d
   ```

The node appears under **Nodes** and keeps trying until machine A answers. Then **Add a
server**, node `vps`. How each way works: [guide](../../docs/guide.md#nodes).

The token works once; later restarts of machine B join with the same certificate and
agent token and need none. `TD_JOIN_URL` must be reachable from machine B and should be HTTPS:
your reverse proxy in front of the web UI.

**Without a join token** (e.g. machine A is not reachable from machine B): leave the join
lines out, run `docker compose -f docker-compose.remote.yml exec agent trapdoor agent-cert`
on machine B and use **Nodes → Add a node → This web UI connects to the node → By hand** with the name, the address, machine B's
`TD_AGENT_TOKEN` and the fingerprint. trapdoor connects once before it saves the node.

## How the connection is protected

- The agent serves TLS 1.3 with a self-signed certificate it makes on its first start
  (`trapdoor-agent.crt` / `.key` in its OpenVPN directory). The web UI trusts exactly that
  certificate, by its SHA-256 fingerprint, like an SSH host key; a different certificate
  (another machine, a man in the middle) is refused.
- Every request carries machine B's token. The web UI keeps it in its database (include it
  in your backups' protection: use a backup passphrase).
- The certificate stays the same across restarts, updates and restores of machine B, so the
  node does not need to be added again.

## Who can reach the agent port

Nobody has to when the node connects to the web UI. This is for the other way.

The agent can change every VPN server on machine B, so its port should be reachable only
from machine A. Pick one:

**A private network between the machines (recommended)**

Put both machines on Tailscale, a WireGuard tunnel or a VPC, and publish the agent port only
on that address:

```bash
# machine B's .env
AGENT_BIND=100.101.102.103     # machine B's Tailscale / WireGuard / VPC address
AGENT_PORT=9443
```

Use `https://100.101.102.103:9443` as the node address. The port is then not on the public address at
all.

**A public address, with the provider's firewall**

In machine B's cloud firewall (security group) or router, allow TCP 9443 only from machine A's public
address. This needs an address of machine A that does not change.

`ufw` on machine B is not enough: ports published by Docker usually bypass its rules. Check from a
machine that is not machine A; it must not connect:

```bash
nc -vz -w 5 <machine B> 9443
```

## Ports on machine B

| Variable | Default | For |
| --- | --- | --- |
| `AGENT_BIND` / `AGENT_PORT` | `0.0.0.0` / `9443` | the agent API for the web UI |
| `VPN_PORT` / `VPN_PROTO` | `1194` / `udp` | its first OpenVPN server |
| `VPN2_PORT` / `VPN2_PROTO` | `1195` / `tcp` | a second OpenVPN server |
| `WG_PORT`, `AWG_PORT` | `51820`, `51830` | its first WireGuard and AmneziaWG servers |

A remote machine without OpenVPN: set `TD_OPENVPN: "off"` for its agent; it then lists no
"openvpn" server. A remote machine can also run several nodes: copy the `office` blocks of
[nodes](../nodes/) (without the web service), publish each agent's port 9443 on its own host
port and give each node its own join token.

## Day to day

- **Servers page**: machine B's servers are grouped under its machine › node, with start / stop and
  autostart like local ones; their ids are `vps.<id>` in the API and the traffic history.
- **Unreachable**: the Nodes page and the Servers page show the error; everything else keeps
  working, and the history continues when it answers again.
- **Backups**: *Account → Download a backup* includes machine B (`hosts/vps/…`); restore
  that part on machine B with `trapdoor restore agent --host vps <file>`. A single server's
  backup can also be restored on another machine (*Add a server → From a backup*), which
  moves it.
- **Removing the node** only forgets it in the web UI: its VPN servers keep running there.
  With join settings in its `.env` it joins again at its next start: remove them first.
- **Updating**: `docker compose -f docker-compose.remote.yml pull && … up -d` on machine B;
  the web UI and the agents talk the same API, so update both sides around the same time.

## Tested

The remote setup is part of the Docker smoke test in CI (a second compose project from
`docker-compose.remote.yml`, added with its fingerprint, a wrong fingerprint refused, a
WireGuard server and a client created through the main web UI) and was checked by hand with
Docker, including `AGENT_BIND` limiting the published agent port to one address.
