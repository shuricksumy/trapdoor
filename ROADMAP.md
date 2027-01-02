# Roadmap

## v1 — manage an existing OpenVPN server

- [x] Repo skeleton: single binary (`agent` / `web`), config via `TD_*` env, agent API with token auth, CI
- [x] Native Go PKI with easyrsa-compatible storage (`index.txt`, `serial`, `crl.pem`, `issued/`, `private/`)
  - [x] Read existing PKI (list certs, status, expiry)
  - [x] Issue client cert (optional passphrase, encrypted PKCS#8)
  - [x] Revoke / un-revoke, CRL generation
  - [x] Renew — including expired certs
  - [x] Remove cert completely
  - [x] Compatibility tests against real easyrsa 3.2 in CI
- [x] `.ovpn` generation from templates (tls-crypt / tls-auth / tls-crypt-v2)
- [x] Edit `client-template.txt` on the Server page (remote host and port, client options), checked and backed up
- [x] End-to-end test with a real OpenVPN server and client in CI
- [ ] ~~QR code for `.ovpn`~~ dropped: a profile with keys (~5-8 kB) is larger than a QR code can hold
- [x] Live sessions via OpenVPN management interface: list, traffic, kick; revoke/delete disconnects
- [x] Session history & traffic statistics API (web): sessions + hourly traffic per user in SQLite,
      any date range with day / month / year grouping per user and for the whole server,
      presets, CSV export, gaps marked as estimated
- [x] Statistics page in the UI: date range with presets, day/month/year chart, per-client table with share, CSV export
- [x] Client 2FA: TOTP and/or static password, `trapdoor auth-verify` for OpenVPN, compatible with openvpn-ui's ccd format, QR enrolment in the UI
- [x] Web: SQLite + migrations
- [x] Web: admin login (users CLI, secure session cookie, throttling, CSRF protection)
- [x] Web: certificate and session management endpoints (proxy to the agent, audit log lines)
- [x] Web UI (Svelte 5, embedded): login, overview with today's timeline, clients, live sessions, account; light/dark/auto theme; phone layout
- [x] Docker image (amd64/arm64, GHCR) + compose: openvpn / agent / web, smoke-tested in CI with a real VPN client
- [ ] ~~Migration command from openvpn-ui~~ dropped: trapdoor uses an openvpn-ui folder as it is (PKI, `ccd` 2FA lines, profiles); the steps are in the guide (*Moving from openvpn-ui*)

## v2 — setup and configuration

- [x] Setup wizard: CA, server cert, key type, port/proto, subnet, DNS, tls-crypt(-v2)/tls-auth, 2FA; NAT follows the subnet in Docker
- [x] Server config editor: form for common options + raw editor, OpenVPN-checked before saving, diff preview, backups, restart with automatic rollback
- [x] Routing: per-client routes (`push route`), LAN behind a client (`iroute`), static client IPs, full/split tunnel
- [x] Named networks reusable across clients (openvpn-ui "routes"): written into each client's ccd file
- [x] Certificate expiry warnings (clients, server, CA; UI + daily log) and bulk renew
- [x] CRL end dates: trapdoor's own CRL renewed before it ends (easyrsa's last 180 days), others (e.g. a company CA's) flagged in the UI, log, email and Telegram (#120)
- [x] Access rules (firewall) per client or for all: networks, ports, allow/block, default policy; iptables chain applied by the agent or the OpenVPN container

## v3 — several servers, WireGuard and AmneziaWG

Like [WGDashboard](https://github.com/WGDashboard/WGDashboard), but for OpenVPN, WireGuard and
AmneziaWG side by side: several VPN servers of any type on one host, managed in one UI.

- [x] **Servers** as their own objects: each has a type (OpenVPN / WireGuard / AmneziaWG), name,
      port, subnet; clients, live sessions, traffic history and access rules belong to a server;
      server switcher in the UI; existing setups become the first OpenVPN server
  - [x] API per server (`/v1/servers/{id}/…`, `/api/v1/servers/{id}/…`), history keyed by
        server, existing setup is server `openvpn`, switcher shown when there are several
- [x] Agent backends behind one interface (create / remove client, sessions, traffic, apply config)
  - [x] Host with OpenVPN and WireGuard servers; WireGuard servers created / removed at runtime
- [x] **WireGuard** server: setup, `wg0.conf` written by the agent and applied live with
      `wg syncconf` (no disconnects), peers with key pairs and addresses, AllowedIPs for routing
      and site-to-site, optional preshared key, `.conf` download + QR code, live status and traffic
      from `wg show dump` (connected = recent handshake), remove = revoke (no certificates)
  - [x] Agent: create / remove servers, clients (keys, PSK, next free address, LANs, disable),
        `.conf` download, live state and sessions for history, `direct` / `file` modes,
        e2e with a real client
  - [x] Web API and UI (clients page, QR code, create-server form)
- [x] **AmneziaWG** server: the WireGuard backend with `awg` tools and the obfuscation settings
      (junk packets, S1–S4, H1–H4 single values or ranges, optional I1–I5; levels 1.5 and 2.0,
      2.0 by default), random values within the documented limits, matching client configs
      for the AmneziaWG apps; `amneziawg-go` built into the image (no kernel module needed)
  - [x] AmneziaWG 3.1 level: header protection, random trailers, no cookie replies, client
        timing ranges, optional content padding; smoke-tested with a real 3.1 client
- [x] Several OpenVPN servers (e.g. UDP 1194 + TCP 443), each with its own directory, PKI,
      management port and tun device; the container supervisor runs all of them
- [x] Access rules for WireGuard / AmneziaWG interfaces; two-factor login
      stays OpenVPN-only (WireGuard has no login step)
  - [x] WireGuard and AmneziaWG: chain `TD-<id>` per server, same Access page, direct and file (Docker) mode
- [x] Docker: WireGuard / AmneziaWG in the `vpn` container (called `openvpn` before), ports per server
  - [x] Container renamed `vpn`; the old entrypoint name still works
  - [x] WireGuard in the same container (`TD_WIREGUARD=file`), `WG_PORT`, smoke-tested with a real client
  - [x] AmneziaWG in the same container (userspace `amneziawg-go`), `AWG_PORT`, smoke-tested
- [x] Servers page: all servers on all machines, start / stop, autostart on / off
- [x] One UI for several hosts: `docker-compose.remote.yml` (vpn + agent with TLS), hosts added in
      the UI with the agent's pinned certificate fingerprint; servers `<host>.<id>`
- [x] Nodes: an agent + vpn container anywhere, joining the web UI by itself (one-time join token
      from the UI, or `TD_JOIN_SECRET` in the same compose file); UI as machine › node › server;
      `examples/nodes` (several nodes in one compose file) replaces separate containers

## v4 — extras

- [x] OIDC login (e.g. Authelia): an account per person, role by group, password login stays
- [x] Backup / restore (PKI + config + DB, every host): one file from the UI, optionally
      encrypted; `trapdoor restore agent|web`
  - [x] Per server: backup on the server's page, restore (or move to another host) with
        *Add a server → From a backup*, traffic history included
  - [x] Scheduled: daily / weekly into `TD_BACKUP_DIR`, everything and optionally each server,
        encrypted with `TD_BACKUP_PASSPHRASE`, newest N kept, status on the Account and Servers pages
- [x] Email (SMTP): profiles and configs to clients with instructions; notifications to the
      admins (backup failed, node down / back, certificates expiring)
- [x] Client lifetimes: per-server certificate lifetime (up to 10 years, or until a date);
      WireGuard / AmneziaWG end dates enforced by the agent
- [x] Scripts and extra rules per server: presets (DNS redirect, block 853, isolate clients) and
      own start / stop scripts run by the vpn container; editable in the UI with `TD_SCRIPTS=on`
- [x] Display names for OpenVPN clients (`#TD_NOTE:` in ccd); the same Overview and Server
      pages for every server type, Overview opens after switching servers
- [x] Display names on every page (Overview, Connected, Traffic, Network, Access)
- [x] Access diagram: what the rules mean per destination, a switch for each (writes the rule)
- [x] Network page for every server type: map of who reaches what, *Needs attention* with
      fixes (missing route, LAN nobody reaches, overlapping LANs), tabs for clients, routing
      (moved from the Server page) and named networks; WireGuard client network in place
- [x] Telegram notifications (own bot): the admin notifications; client online / offline
      messages by email and / or Telegram, per client, quiet for quick reconnects
- [x] Uptime history per client: when it was online, as bars and a calendar
- [x] Uptime page: any period, status bars with server outages, calendar, ups and downs
- [x] Tools page: ping, traceroute, DNS, TCP ports, HTTP(S), routes from the server's network
- [x] Limits page: speed per client (tc: HTB, IFB for uploads), usage limits per day / week /
      month that slow down or block until the period ends, defaults per server, reset, messages
- [x] Limits: priorities per client (with the server's link speed), traffic alarms per server
      (hour / day / month), price of traffic with the month's cost on the Overview
- [x] Audit log: in the database (two years), a page with filters, pages and CSV; sign-ins and failed sign-ins too
- [x] Several admins and read-only accounts; Admin area (accounts, servers, nodes, backups,
      notifications, audit log)
- [x] UDP and TCP on one port (OpenVPN 2.7 multi-socket): profiles fall back to TCP (#119)
- [x] Split DNS: domains that clients resolve only through the VPN's DNS (`--dns resolve-domains`, #157)
- [x] Failed connection attempts (OpenVPN) with the reason, and a warning for clients that keep
      reconnecting
- [x] *Check this client*: did it try to connect, was it accepted, which routes and access rules
      apply, does the target answer, with a plain answer at the end
- [x] More from OpenVPN's log: no cipher in common, failed TLS handshakes, a profile used on two
      devices, dropped connections, packets from an unknown address, and the device's app
- [x] Emergency access: devices that are back but refused are shown, and one of them can be let in
      with its old profile for a limited time to install a new one
- [x] Home: every server on every node at a glance with what needs attention anywhere; server
      chips above every page instead of the dropdown
- [x] Home: traffic of all nodes today, this month or last month, with the total of both directions
- [x] A page per client (traffic, uptime, connections, addresses, profile, network, limits, every
      action) and one client list for every VPN type: last online, traffic, search, sorting
- [x] Notes on clients, and an always-on mark: Home and Overview say when such a client is offline
- [x] People & places: whom the clients of every server belong to, their total traffic, all of a person's
      profiles in one email, and what each server is for
- [x] Devices of people and places, with their connections by node and a button to add a missing one;
      what each node is for; search and pages for long lists
- [x] Block a lost device: all its connections on every node at once, with how it went for each
- [x] A blocked device that tries to connect (OpenVPN): a warning, a mark on the map and a message
- [x] World map on Home: nodes and clients, by IP address (DB-IP's free file, looked up locally) or at a
      fixed location
- [x] The map on every server's Overview, with its own clients
- [x] The map for one client, device or person: where it connected from over time
- [x] Set up a WireGuard / AmneziaWG client on Linux: the commands for its service
- [x] Set up an OpenVPN client on Linux: a profile that names its password file, and the commands to
      install it as a service or replace it
- [x] NAT off for a routed network: per WireGuard / AmneziaWG server on the Network page, and
      `VPN_NAT_SUBNET=` (empty) for the whole vpn container (#179)
- [x] How long the connection history is kept (sessions, traffic per client, attempts): forever
      by default, deleted daily past the limit, with a preview of what goes (#182)
- [x] Clients the server's own settings turn away (`disable`, client-connect / tls-verify scripts,
      key usage checks) are refused, not connected; Check this client for names without a trapdoor
      certificate, and from the Connected page (#180)
- [x] easyrsa `vars` in the native PKI: CA / certificate / CRL lifetimes and the name fields
      (`EASYRSA_DN` org mode: country, province, city, org, OU, email) from `<pki>/vars`, set in
      the setup and on the Server page, so new certificates match what easyrsa and openvpn-ui
      made (checked against easyrsa 3.2 in CI) (#170)
- [x] Configurator on GitHub Pages: pick the servers, ports and Traefik, get `docker-compose.yml`
      and `.env` with fresh secrets (made in the browser, nothing sent); all in one or a remote node
- [x] Configurator: open an existing `.env` to change the setup (secrets and unknown settings stay),
      and single sign-on settings
- [x] In the web UI: Nodes → Add a node gives the new node's compose file and `.env`, filled in
      (join token, fresh agent token, VPN ports, the web UI's release), from the configurator's code
- [x] Nodes on other machines need no open agent port: the agent connects to the web UI ([#265](https://github.com/shuricksumy/trapdoor/issues/265))
- [x] The web UI's own key: nodes check it before they send anything, whatever certificate is in front; shown and
      replaced under Nodes
- [x] A notice in the Admin area when a newer release is out (one request a day to GitHub, can be turned off)
- [x] Check a backup without restoring it: passphrase, every byte, and what is inside
- [x] A warning when the vpn container stops applying changes (its sign of life every 10 s)
- [x] Client files changed outside trapdoor (copied from another node, easyrsa by hand): the new CRL is
      put in use, revoked clients are disconnected, access rules follow changed addresses (#249, step 1)
- [x] Server groups: OpenVPN servers on several nodes with one list of clients and one profile per
      client with every address; changes reach a server that was away as soon as it is back (#249)
- [x] Client scripts: an own bash script when a client goes online or offline, on every VPN type; written
      in the web UI (`TD_SCRIPTS=on`) or as files on the host (#183)
- [x] Own scripts and plugins in a server group: a node takes over the main server's lines for them when
      its own settings allow it (`TD_GROUP_CUSTOM_CONFIG=on`) and it has the files (#249)
- [x] A server group with an outside CA: its files are the admin's on every node, trapdoor checks them and
      warns about a CRL that ends or falls behind (#249)
- [ ] easyrsa `vars`, the rest: key type and size (`EASYRSA_ALGO`, `_CURVE`, `_KEY_SIZE`) and
      digest (`EASYRSA_DIGEST`) for new keys; a `vars` file outside the PKI folder
      (`TD_EASYRSA_VARS`, openvpn-ui keeps it next to easyrsa)
- [ ] ~~Optional easyrsa backend for the PKI interface~~ deferred: the native PKI already writes
      easyrsa's layout (checked against easyrsa 3.2 in CI) and easyrsa can be used next to it;
      a backend would only add hardware-held CA keys (HSM / PKCS#11) at the cost of a shell and
      openssl in the agent image. Revisit if that is needed
