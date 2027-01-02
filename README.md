# trapdoor

[![CI](https://github.com/shuricksumy/trapdoor/actions/workflows/ci.yml/badge.svg)](https://github.com/shuricksumy/trapdoor/actions/workflows/ci.yml)
[![Build](https://github.com/shuricksumy/trapdoor/actions/workflows/docker-publish.yml/badge.svg)](https://github.com/shuricksumy/trapdoor/actions/workflows/docker-publish.yml)
[![CodeQL](https://github.com/shuricksumy/trapdoor/actions/workflows/codeql.yml/badge.svg)](https://github.com/shuricksumy/trapdoor/actions/workflows/codeql.yml)
[![Release](https://img.shields.io/github/v/release/shuricksumy/trapdoor)](https://github.com/shuricksumy/trapdoor/releases)
[![License: MIT](https://img.shields.io/badge/license-MIT-blue)](LICENSE)
[![Go](https://img.shields.io/github/go-mod/go-version/shuricksumy/trapdoor)](go.mod)
[![Image](https://img.shields.io/badge/image-ghcr.io%2Fshuricksumy%2Ftrapdoor-2496ED?logo=docker&logoColor=white)](https://github.com/shuricksumy/trapdoor/pkgs/container/trapdoor)
[![Platforms](https://img.shields.io/badge/platforms-amd64%20%7C%20arm64-555)](https://github.com/shuricksumy/trapdoor/pkgs/container/trapdoor)
[![Configurator](https://img.shields.io/badge/set%20up-configurator-0e6e78)](https://shuricksumy.github.io/trapdoor/)

A web UI for your own OpenVPN, WireGuard and AmneziaWG servers: several of them, on one
machine or several. Set a server up in a few clicks, create a profile for every phone and
laptop, see who is connected and how much traffic each device used, decide which networks
each device may reach, and back it all up.

> **New here? Start with the [configurator](https://shuricksumy.github.io/trapdoor/).** Pick the VPN servers and ports, and it
> gives you a ready `docker-compose.yml` and `.env` with fresh secrets, plus the commands to
> run. It works entirely in your browser: nothing is sent anywhere.
>
> [<img src="docs/screenshots/configurator.png" width="800" alt="The configurator: choices on the left, the files on the right">](https://shuricksumy.github.io/trapdoor/)

| Home: every server at a glance, and who is connected from where |
| --- |
| <img src="docs/screenshots/home.png" width="800"> |

| Overview | Phone (dark theme) |
| --- | --- |
| <img src="docs/screenshots/overview.png" width="560"> | <img src="docs/screenshots/mobile-dark.png" width="220"> |

| Servers (all machines) |
| --- |
| <img src="docs/screenshots/servers.png" width="800"> |

| A server group: the same clients on two nodes |
| --- |
| <img src="docs/screenshots/group.png" width="800"> |

| Network: who reaches what, with fixes |
| --- |
| <img src="docs/screenshots/network.png" width="800"> |

| Routing (dark) | WireGuard network (dark) |
| --- | --- |
| <img src="docs/screenshots/network-routing-dark.png" width="400"> | <img src="docs/screenshots/network-wireguard-dark.png" width="400"> |

| Uptime: status bars with outages, every up and down | Tools (dark) |
| --- | --- |
| <img src="docs/screenshots/uptime.png" width="400"> | <img src="docs/screenshots/tools-dark.png" width="400"> |

| Limits: speed and usage per client |
| --- |
| <img src="docs/screenshots/limits.png" width="800"> |

| Admin area: accounts, admin or read-only | Audit log: who did what, from where |
| --- | --- |
| <img src="docs/screenshots/admins.png" width="400"> | <img src="docs/screenshots/audit.png" width="400"> |

| Client scripts: your own bash script when a client goes online or offline |
| --- |
| <img src="docs/screenshots/scripts.png" width="800"> |

| The map (dark): who is connected, from where, to which node |
| --- |
| <img src="docs/screenshots/map.png" width="800"> |

| People & places: where a person connected from, their devices and connections |
| --- |
| <img src="docs/screenshots/people.png" width="800"> |

| Clients | A client's page |
| --- | --- |
| <img src="docs/screenshots/clients.png" width="400"> | <img src="docs/screenshots/client.png" width="400"> |

| Traffic | Access rules |
| --- | --- |
| <img src="docs/screenshots/traffic-dark.png" width="400"> | <img src="docs/screenshots/access.png" width="400"> |

## Features

**Servers**

- **OpenVPN, WireGuard and AmneziaWG** side by side, as many as you need (e.g. OpenVPN on UDP
  1194 and TCP 443, a WireGuard and an AmneziaWG server), on this machine and on other hosts
  from one web UI: nodes connect to it by themselves and need no open port for it ([how](docs/guide.md#nodes))
- **Server groups**: the same clients on OpenVPN servers on several nodes. One profile with every
  address, so a device connects to another server when one is down; create, change and revoke
  clients in one place ([how](docs/guide.md#server-groups))
- **Home**: with several servers, every one at a glance (who is online, traffic today,
  this month or last month, in total and per server) and what needs attention anywhere; a chip per server above every page to switch
  ([how](docs/guide.md#home-and-switching-servers))
- **Servers page**: every server on every machine with its state, clients, connected devices
  and today's traffic; start, stop, autostart on / off, backup, remove
- **Backup and restore**: one server (also to move it to another machine) or everything at
  once, optionally encrypted with a passphrase; **scheduled** daily or weekly into a folder,
  the newest N kept; **check** a file without restoring it ([how](docs/guide.md#backup-and-restore))
- **Scripts and extra rules** per server: presets (DNS redirect to your AdGuard / Pi-hole,
  block DNS-over-TLS, isolate clients) and own start / stop scripts, run by the vpn
  container while the server is up ([how](docs/guide.md#scripts-and-extra-rules))
- **Client scripts**: your own bash script runs when a client goes online or offline (home
  automation, a push message, a ticket), for every client or the ones you choose; written in
  the web UI or as files on the host, tested with one click, with a history of its runs
  ([how](docs/guide.md#client-scripts))
- **Client lifetimes**: OpenVPN certificates from 30 days to 10 years or until a date, a
  default per server; WireGuard / AmneziaWG clients with an end date (e.g. guests), taken
  off the server when it passes
- **Email and Telegram**: send a client its profile or WireGuard config (with QR code) and how
  to set it up; notifications when a backup fails, a node stops answering or certificates
  expire, by email and / or your own Telegram bot ([how](docs/guide.md#email))
- **Tools** per server: ping, traceroute, DNS, TCP ports, HTTP(S) with certificate and timing, routes, run
  from the VPN server's own network ([how](docs/guide.md#tools))
- **Limits** per client: speed (download / upload), priority (high / normal / low), a usage
  limit per day, week or month, and then slowed down or blocked until the period ends;
  defaults per server, reset, messages at 80% and 100%; per server traffic alarms (per hour,
  day, month) and the price of traffic, with this month's cost on the Overview
  ([how](docs/guide.md#limits))
- **Sign in with Authelia** (or another OIDC provider) by group, next to the admin password:
  every person gets their own account at the first sign-in ([how](docs/oidc.md))
- **Admin area** (*Admin* at the bottom of the menu): servers, nodes, backups, notifications and the
  accounts: **admins** change things, **read-only** accounts see everything but change
  nothing and download no keys; turn an account off, set a password, log it out everywhere
  ([how](docs/guide.md#admin-area))
- **Audit log**: every change, sign-in and failed sign-in with who, how and from where; filters
  and CSV export, kept for two years
- **Uptime** page for any period back to the first record: status bars per client, a month
  calendar, every up and down with filters and CSV export ([how](docs/guide.md#uptime))
- **Online / offline messages** for the clients you pick: when they connect or disconnect, by
  email and / or Telegram, quiet for quick reconnects ([how](docs/guide.md#client-online--offline))

**OpenVPN**

- **Setup** that creates the certificate authority, keys and `server.conf` with modern
  defaults (tls-crypt-v2, AES-GCM, TLS 1.2+) ([what it asks](docs/guide.md#setup))
- **Certificate settings**: how long the CA, server and client certificates and the CRL are
  valid, and organization names, in the setup and on the Server page; kept in easyrsa's
  `vars` file, so easyrsa on the same folder makes the same certificates
  ([how](docs/guide.md#certificate-settings-easyrsa-vars))
- **Clients**: create, download the `.ovpn` profile, block, unblock, renew (also in bulk),
  optional key passphrase; a display name ("Anna's phone") shown on every page; warnings
  before certificates expire; the CRL renewed before it ends (an expired CRL locks out every
  client)
- **People & places**: people, places (a home with its routers) and their devices, with each
  device's connections by node, who is online, the traffic of all their connections, and all
  their profiles in one email; a lost device is blocked on every node with one button ([how](docs/guide.md#people--places))
- **World map** on Home: nodes, clients and the lines between them, by IP address (looked up on your
  own server) or at a fixed location, and where each client, device or person connected from over
  time ([how](docs/guide.md#the-map))
- **A page per client** (every VPN type): online now or last seen, traffic by day and month, 30 days
  of uptime, last connections, addresses, profile, network and limits, with every action,
  a note, and an *always on* mark for routers and the like that says when one is offline
  ([how](docs/guide.md#clients-and-a-clients-page))
- **Linux machines as clients** (every VPN type): every command to run one as a service, ready to copy,
  and an OpenVPN profile that logs in by itself ([how](docs/guide.md#a-linux-machine-as-a-client))
- **Two-factor login** per client with an authenticator app (QR code) and/or a static password
- **Connected now**: live sessions with traffic, disconnect a device
- **Check this client**: why a device cannot connect, or cannot reach an address, step by step
  with a link to the fix ([how](docs/guide.md#check-this-client))
- **Failed attempts**: who was turned away and why (wrong password, revoked or expired
  certificate, old profile, no cipher in common, failed TLS handshake), profiles used on two
  devices, and clients that keep reconnecting
- **Emergency access**: an old device comes back online after years and is refused (password,
  expired certificate, old ciphers)? You see it, and can let that one device in for a limited time
  to install a new profile ([how](docs/guide.md#emergency-access-for-an-old-device))
  ([how](docs/guide.md#failed-attempts))
- **Traffic history** per client and for the whole server: any date range, by day, month or
  year, CSV export; kept forever or for a set time (e.g. 90 days, for privacy rules)
- **Network per client**: fixed VPN address, routes, networks behind a client (site-to-site),
  all traffic through the VPN; named networks (e.g. "Office LAN") given to several clients at once
- **Access rules**: which client may reach which network or port; everything else allowed or
  blocked; a diagram with a switch per destination
- **UDP and TCP on one port** (OpenVPN 2.7): profiles try UDP and fall back to TCP where UDP is
  blocked ([how](docs/guide.md#udp-and-tcp-on-one-port))
- **Split DNS**: domains that clients look up only on the VPN's DNS servers
  ([how](docs/guide.md#split-dns))
- **Server settings** in a form or as raw `server.conf`, checked by OpenVPN before saving,
  with a preview of the changes, backups and restart with automatic rollback
- **Profile template** (`client-template.txt`) edited in the UI, with a check and backups

**WireGuard and AmneziaWG**

- **Clients** with a QR code for the apps; add one or many at once, a display name shown on every page, your own address,
  the device's own key if you prefer, per-client DNS, allowed IPs, MTU and keepalive
  ([how](docs/guide.md#wireguard-servers))
- **AmneziaWG** hides the VPN from blocking: obfuscation levels 1.5, 2.0 (default) and 3.1,
  random values within the AmneziaWG limits; no kernel module needed in Docker
- Live state from the interface, traffic history, access rules and the Network page as for
  OpenVPN; the default allowed IPs are the routing
- Changes apply without disconnecting anybody (`wg syncconf`)

**Everywhere**

- **Network page** for every server type: a map of clients, the server and the networks they
  reach (behind which client, or through the server), *Needs attention* with a fix button
  (e.g. *Add the route*), and tabs for the clients, the routing and the named networks
  ([how](docs/guide.md#the-network-page))
- Light / dark / auto theme, works on phones
- Secure by design: the web UI has no privileges, admin passwords are hashed, login attempts
  are throttled, no external scripts or CDNs

## Which setup fits you

| One machine | Several machines, one web UI | A server group |
| --- | --- | --- |
| <img src="configurator/diagrams/one.svg" width="270" alt="One machine with the VPN servers and the web UI"> | <img src="configurator/diagrams/many.svg" width="270" alt="Two machines, one web UI, each with its own clients"> | <img src="configurator/diagrams/group.svg" width="270" alt="Two machines with the same clients"> |
| The web UI and the VPN servers together. Right for most people. | For example home and office, each with its own clients ([nodes](docs/guide.md#nodes)). | The same OpenVPN clients on several machines: if one stops, they connect to another ([server groups](docs/guide.md#server-groups)). |

Start with one machine: the others can be added later. The [configurator](https://shuricksumy.github.io/trapdoor/) has the steps and
the files for all three.

## Quick start (Docker)

You need a Linux server with Docker and a UDP port reachable from the internet (one per VPN
server; the compose file publishes OpenVPN UDP 1194, a second OpenVPN on TCP 1195, WireGuard
UDP 51820 and AmneziaWG UDP 51830 by default).

**Easiest:** the [configurator](https://shuricksumy.github.io/trapdoor/) writes `docker-compose.yml` and `.env` for you: pick the
VPN servers, ports, Traefik or not, and get the files with fresh secrets and the commands to run.
It runs in your browser only: nothing is sent anywhere. Later, open your `.env` there to change
the setup, e.g. add WireGuard: secrets and other settings stay. Or by hand:

```bash
mkdir trapdoor && cd trapdoor
curl -fsSLO https://raw.githubusercontent.com/shuricksumy/trapdoor/main/docker-compose.yml
curl -fsSL -o .env https://raw.githubusercontent.com/shuricksumy/trapdoor/main/.env.example
sed -i "s/^TD_AGENT_TOKEN=.*/TD_AGENT_TOKEN=$(openssl rand -hex 32)/" .env
nano .env                                    # time zone (TD_TZ), VPN port; the rest can stay
docker compose up -d
docker compose exec -it web trapdoor user add admin    # choose your admin password
```

1. Open the web UI. It listens on `127.0.0.1:8080` of the server, so either put it behind
   your reverse proxy ([below](#reverse-proxy)) or, for a first look, open an SSH tunnel:
   `ssh -L 8080:127.0.0.1:8080 <server>` and browse to http://localhost:8080.
2. Log in. The setup opens: enter the address clients connect to (a hostname or your public
   IP), pick the options and press **Create the server**.
3. Forward the VPN port (`VPN_PORT`, UDP 1194 by default) from your router or cloud firewall
   to this server.
4. **Clients → New client**, then **Download profile** and import it in the OpenVPN app on the
   device (OpenVPN Connect, Tunnelblick, network-manager-openvpn, …).
5. More servers: **Add a server** (top right) for WireGuard, AmneziaWG or another OpenVPN
   server; forward its port too. Other machines and isolated networks: **Nodes**
   ([how](docs/guide.md#nodes)).

## Moving from openvpn-ui

trapdoor reads openvpn-ui's directory as it is (`server.conf`, `client-template.txt`,
`easy-rsa/pki`, `ccd/`): certificates, profiles, routes and two-factor logins keep working,
and devices keep their profiles. Try it on a copy first: [guide](docs/guide.md#moving-from-openvpn-ui).

1. Back up the directory and stop the openvpn-ui container.
2. In a copy of it, change `server.conf`:
   - `auth-user-pass-verify "/usr/local/bin/trapdoor auth-verify --ccd /etc/openvpn/ccd" via-file`
     instead of openvpn-ui's `auth_client.sh`;
   - `port 1194`: the container listens there; set `VPN_PORT` / `VPN_PROTO` in `.env` to the
     old port and protocol, so profiles keep their `remote` line;
   - `ncp-ciphers` → `data-ciphers` (OpenVPN 2.7);
   - a `management 127.0.0.1 2080` line (openvpn-ui's `0.0.0.0` works too).
3. In `.env` set `OPENVPN_DIR` to the copy, then `docker compose up -d` and create an admin as
   above. The Server page points out anything else.
4. If openvpn-ui's container was on another Docker network that clients reach (pushed routes,
   DNS), add that network to the `vpn` service.

Admin users are not taken over: create them with `trapdoor user add`.

## Reverse proxy

Put the web UI behind HTTPS. With **Traefik** use the ready-made override:

```bash
curl -fsSLO https://raw.githubusercontent.com/shuricksumy/trapdoor/main/docker-compose.traefik.yml
# in .env: COMPOSE_FILE=docker-compose.yml:docker-compose.traefik.yml, TD_HOSTNAME, TRAEFIK_NETWORK
docker compose up -d
```

It removes the host port, joins your Traefik network and adds the router labels; adjust the
entrypoint, certificate resolver and middlewares (an Authelia line is included, commented
out) in the file. With **Caddy, nginx** or anything else, proxy to `WEB_BIND` and set
`TD_TRUSTED_PROXIES` to the proxy's address so login throttling sees real client IPs.

## Updating

```bash
docker compose pull && docker compose up -d
```

**Coming from a version with an `openvpn` service** (compose files before November 2026): the
service is now called `vpn`. Take the new `docker-compose.yml` (keep your `.env`), then run
`docker compose up -d --remove-orphans` once: it replaces the old `openvpn` container, which
would otherwise keep the VPN ports. Your files stay where they are. A compose file you keep
with the old name works too.

The `agent` container uses the network of the `vpn` container. After restarting
`vpn` on its own, restart `agent` too (`docker compose restart agent`), otherwise the
agent cannot reach OpenVPN; `docker compose up -d` handles this by itself.

Images on GitHub Container Registry, `ghcr.io/shuricksumy/trapdoor` (amd64 and arm64):

| Tag | Built from |
| --- | --- |
| `latest` | the `main` branch |
| `1.2.3`, `1.2` | releases (set `TD_IMAGE=ghcr.io/shuricksumy/trapdoor:1.2` in `.env` for a stable setup) |

## Backups

Every server's page has *Backup* for that server alone (keys, clients, settings, history);
*Add a server → From a backup* restores it, also on another machine.

Account → Backup downloads one file with everything: the certificate authority and client
keys, server settings, WireGuard and AmneziaWG servers, access rules, admins, traffic
history and the other nodes. Give it a passphrase: the file is then encrypted (it holds your
CA keys). Restore on a fresh machine, with trapdoor stopped:

```bash
docker compose run --rm --no-deps -v ./trapdoor-backup.tdbackup:/b:ro --entrypoint trapdoor vpn restore agent /b
docker compose run --rm --no-deps -v ./trapdoor-backup.tdbackup:/b:ro web restore web /b
docker compose up -d
```

**Scheduled backups** (Account → Scheduled backups): every day or week into `/data/backups`
of the web container (or a host folder you mount), encrypted with `TD_BACKUP_PASSPHRASE`
from `.env`, the newest N of each kept. Copy that folder off the machine as well.

Details (other nodes, `--force`, without Docker, scheduled) are in the [guide](docs/guide.md#backup-and-restore).

## Settings

Set in `.env` next to `docker-compose.yml`:

| Variable | Default | Meaning |
| --- | --- | --- |
| `TD_AGENT_TOKEN` | — | Shared secret between the web UI and the agent; required, long and random |
| `TD_TZ` | `UTC` | Time zone for days, months and years in traffic reports, e.g. `Europe/Berlin` |
| `OPENVPN_DIR` | `./openvpn` | OpenVPN directory on the host |
| `VPN_PORT` / `VPN_PROTO` | `1194` / `udp` | Port and protocol published for the first OpenVPN server |
| `VPN2_PORT` / `VPN2_PROTO` | `1195` / `tcp` | A second OpenVPN server (the same port inside and outside) |
| `WIREGUARD_DIR` / `WG_PORT` | `./wireguard` / `51820` | WireGuard servers' files on the host, and the UDP port published for them |
| `AMNEZIAWG_DIR` / `AWG_PORT` | `./amneziawg` / `51830` | The same for AmneziaWG |
| `VPN_NAT_SUBNET` | `auto` | NAT for VPN clients: `auto` follows `server.conf`, or a subnet, or empty for none (every server of the container; WireGuard / AmneziaWG can also turn NAT off per server on the Network page) |
| `WEB_BIND` | `127.0.0.1:8080` | Where the web UI listens on the host |
| `TD_COOKIE_SECURE` | `true` | `false` only for testing over plain HTTP |
| `TD_TRUSTED_PROXIES` | — | Reverse proxy addresses (CIDRs) allowed to pass the client IP |
| `TD_FRAME_ANCESTORS` | — | Sites that may show the web UI in an iframe, e.g. `https://admin.example.com` (a dashboard); empty = none |
| `TD_BACKUP_PASSPHRASE` | — | Encrypts scheduled backups (Account → Scheduled backups) |
| `TD_SCRIPTS` | `off` | `on` for an agent: client scripts and own start / stop scripts editable in the web UI |
| `TD_WEB_API_TOKEN` | — | Optional token for scripts: `Authorization: Bearer …` ([API](docs/api.md)) |
| `TD_EXPIRY_WARN_DAYS` | `30` | Warn this many days before a client certificate expires |
| `TD_UPDATE_CHECK` | `on` | Ask GitHub once a day for a newer release and show it in the Admin area; `off` = never ([details](docs/guide.md#new-releases)) |
| `TD_SESSION_IDLE` | `12h` | Admin logout after this much inactivity |
| `TD_TOTP_ISSUER` | `trapdoor` | Name shown in authenticator apps |
| `TD_IMAGE` | `…/trapdoor:latest` | Image to run |

Every setting, also those the compose files already set: [docs/settings.md](docs/settings.md).

## Without Docker

Each [release](https://github.com/shuricksumy/trapdoor/releases) has Linux binaries
(amd64, arm64, armv7) with the web UI built in. Run `trapdoor agent` as root next to
OpenVPN (and `wireguard-tools` / `amneziawg-tools` for those servers) and `trapdoor web` as
an unprivileged user, with the same `TD_AGENT_TOKEN`; see
[docs/guide.md](docs/guide.md#admin-login-and-security) for how the parts fit together and
[docs/settings.md](docs/settings.md) for every setting.

## Documentation

- [Deployment examples](examples/): all in one; several nodes in one compose file (each with
  its own network stack, one also on the host's network); nodes on other machines joining
  with a token
- [How trapdoor works](docs/guide.md): setup, profiles, two-factor login, server settings,
  client networks and named networks, access rules, scripts and extra rules, traffic
  history, more OpenVPN servers, WireGuard and AmneziaWG, nodes, backups (also scheduled),
  email, moving from openvpn-ui, security
- [HTTP API](docs/api.md)
- [Development](docs/development.md): building, tests, GitHub Actions, releases
- [Roadmap](ROADMAP.md) · [Release notes](docs/releases/)

## Contributing and security

Ideas, bug reports and pull requests are welcome: see [CONTRIBUTING.md](CONTRIBUTING.md).
Security problems: please report them privately, see [SECURITY.md](SECURITY.md).

## License

[MIT](LICENSE)
