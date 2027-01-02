# How trapdoor works

Details behind the pages of the web UI. For installing, see the [README](../README.md);
for the HTTP API, [api.md](api.md).

- [Setup](#setup)
- [Client profiles](#client-profiles)
- [Client two-factor login](#client-two-factor-login)
- [Server configuration](#server-configuration)
- [OpenVPN 2.7](#openvpn-27)
- [Expiring certificates](#expiring-certificates)
- [Certificate settings (easyrsa vars)](#certificate-settings-easyrsa-vars)
- [Client files changed outside trapdoor](#client-files-changed-outside-trapdoor)
- [Server groups](#server-groups)
- [Client network settings](#client-network-settings)
- [Access rules](#access-rules)
- [Clients and a client's page](#clients-and-a-clients-page)
- [Traffic history](#traffic-history)
- [Home and switching servers](#home-and-switching-servers)
- [Check this client](#check-this-client)
- [Failed attempts](#failed-attempts)
- [Emergency access for an old device](#emergency-access-for-an-old-device)
- [WireGuard servers](#wireguard-servers)
- [AmneziaWG servers](#amneziawg-servers)
- [Admin login and security](#admin-login-and-security)

## Setup

<img src="screenshots/setup.png" width="640">

On a server without `server.conf` the web UI opens the setup after login. It asks for the
public address, protocol and port, the VPN subnet, full or split tunnel, DNS and two-factor
login, then creates the certificate authority (EC P-256 by default; P-384 and RSA are in
"Certificates and encryption"), the `server` certificate, the control channel key
(tls-crypt-v2 by default), `server.conf` and `client-template.txt`, and waits for OpenVPN to
start. Nothing is overwritten: an existing PKI is reused, and the setup refuses when
`server.conf` exists. "Certificates and encryption" also sets how long the CA, the server
certificate, client certificates and the CRL are valid, and whether certificates carry an
organization: see [Certificate settings](#certificate-settings-easyrsa-vars).

In Docker OpenVPN listens on 1194 inside the container; `VPN_PORT` / `VPN_PROTO` in `.env`
set what is published and what client profiles use. `VPN_NAT_SUBNET=auto` (default)
masquerades the `server` subnet of `server.conf` and follows it when it changes.

The generated `server.conf` drops OpenVPN's privileges (`user nobody`), checks the CRL at
every connect, allows TLS 1.2+ with AES-GCM / ChaCha20 data ciphers, and keeps the
management interface on 127.0.0.1.

## Moving from openvpn-ui

openvpn-ui's directory works as trapdoor's `TD_OPENVPN_DIR` with a few edits. Do them on a
copy, start trapdoor on it next to the old server (other ports, or another machine), and
switch when the checks below pass; going back is starting openvpn-ui on the untouched
original.

**`server.conf`**

| openvpn-ui | trapdoor |
|---|---|
| `auth-user-pass-verify /opt/scripts/auth_client.sh via-file` | `auth-user-pass-verify "/usr/local/bin/trapdoor auth-verify --ccd /etc/openvpn/ccd" via-file` |
| `port <old port>` | `port 1194`, and `VPN_PORT` / `VPN_PROTO` = the old port and protocol: profiles keep `remote … <old port>` |
| `ncp-ciphers …` | `data-ciphers …` (removed in OpenVPN 2.7) |
| `log /etc/openvpn/openvpn.log` | optional: without it OpenVPN logs to the `vpn` container (`docker compose logs vpn`) |
| `management 0.0.0.0 2080` | `management 127.0.0.1 2080` (both work) |

The rest stays: `dev tun5` or other names, relative paths (`ca ca.crt`: OpenVPN runs in
the directory), `user nobody` / `group nogroup`, `client-to-client`, pushed routes and DNS.
`crl-verify crl.pem` is kept current: trapdoor copies the CRL there after every revoke
(`TD_CRL_COPIES`), and renews easyrsa's 180-day CRL before it ends (see
[Expiring certificates](#expiring-certificates)).

**Not needed any more:** openvpn-ui's `set_fw.sh` / `rm_fw.sh` (the `vpn` container does NAT
for the server subnet, `VPN_NAT_SUBNET=auto`), its SQL dumps, `.bac` copies and old
`clients/*.ovpn` exports, and a copy of `ca.key` next to `server.conf` if there is one (the
CA key is in `easy-rsa/pki/private/`). Its database is not read: admins are created again;
openvpn-ui's routes come over as the `ccd` lines (create named networks for them if you
like).

**Logins:** `#STATIC_PASS:` and `#2FA_KEY:` in `ccd` work unchanged. A client with neither
must send an empty password; give it a static password if its device sends one.

**Docker network:** if openvpn-ui's container was on a network that clients reach (e.g.
pushed `route 172.20.0.0 …` or a DNS server there), add that network to the `vpn` service:

```yaml
services:
  vpn:
    networks: [default, proxy]
networks:
  proxy:
    external: true
    name: <the network's name>
```

**Checks before switching**

- Clients: the same names, the revoked ones revoked, expiry dates as before.
- Client → Network: fixed address, routes, LANs behind it as in its `ccd` file.
- A profile downloaded from trapdoor has the same `<ca>`, `<cert>`, `<key>` as openvpn-ui's;
  only template lines may differ (trapdoor uses the current `client-template.txt`).
- A real client connects with its old profile and password (point its `remote` at the test
  server in a copy of the profile); a wrong password is refused.

Then make a backup in trapdoor (Account → Backup, with a passphrase) and restore it on the
production machine (`trapdoor restore`, see [Backup and restore](#backup-and-restore)), or
copy the edited directory there.

## Clients and a client's page

*Clients* looks the same for OpenVPN, WireGuard and AmneziaWG: one row per device, with

- its display name, and under it the config name and email address,
- whether it is online and for how long, or when it was last online,
- its VPN address (OpenVPN: the current or the fixed one), this month's traffic, and until when
  it is valid,
- what is wrong with it, if anything: ends soon, ended, blocked, refused, or under
  [emergency access](#emergency-access-for-an-old-device).

The tabs filter (online, offline, end soon, ended, blocked), the search finds names,
addresses, email addresses and notes, and a click on a column's title sorts by it (again: the other way round). *Profile* or
*Config* gives the device what it needs to connect; *Details* opens its page, where every action is, so nothing is
changed by a wrong click in the list. OpenVPN's
replaced certificates are folded below the list.

*Details*, or a click on a client, opens **its page**. Client names on the Overview and Connected pages lead
there too.

<img src="screenshots/client.png" width="720">

- At a glance: online for how long or last online, VPN address, traffic this month and in all, and
  the share of the last 30 days it was online (a newer client: since its first connection).
- **Traffic** per day or month, the last 30 days online, and the last connections.
- The current connection, its profile (validity, two-factor login, certificate) or config (keys,
  DNS, end date), its network (what it can reach through the VPN and, apart from that, what is
  behind it), [limits](#limits) with *Change*, the internet addresses it connects from, and
  its [failed attempts](#failed-attempts) (OpenVPN).
- A **note**: where the device is, how to reach it. Up to 2000 characters, shown on its page and by a 📝 in
  the list. Every admin account can read it, also read-only ones, so keep passwords out.
- A switch for its [online / offline messages](#client-online--offline), and one for **Always on**: this
  device should never be offline, like a router or a camera. When it is, for more than 5 minutes, *Needs
  attention* on Home and on its server's Overview says so, and its offline time is red on its page and under
  [Uptime](#uptime). For other clients, being offline is normal and shown in grey. It sends no message by
  itself: turn the messages on for that.
- *Check* ([Check this client](#check-this-client)) and, under *More*, every action.

The page keeps itself up to date: the connection every 10 seconds, the history every minute and when
the client connects or disconnects.

The traffic and connections go back as far as [the history is kept](#traffic-history). A deleted
client's page still opens from its address and shows them; its note and marks are deleted with it.
Notes and marks are kept in the web part's database, so they are in its backups.

## People & places

*People & places* in the menu shows whom the connections of every server and node belong to:

- A **connection** is a client of any type: an OpenVPN profile, a WireGuard or an AmneziaWG config.
- A **device** is what the connections are on: a phone, a laptop, a router. It has a name and a comment, and usually
  one connection per node it uses.
- A **person** has devices and moves around.
- A **place** stays where it is: a home, an office, with its routers and media servers.
  *1 of 2 connected* names the one that is missing. *Offline places first* sorts the ones with nothing connected to the top.

*Offline* is grey here, and *Never online* only an outline; red is for what is *Blocked* (with a no-entry sign), ended or
deleted.

A device belongs to one person, one place, or nobody. A connection is on one device, or belongs to a person or place
directly (*Without a device* on their page), or to nobody.

<img src="screenshots/people.png" width="720">

The tabs *People*, *Places*, *Devices* and *Not assigned* share one search: it looks at names, emails, comments,
devices and connections, and each tab shows how many it found. Long lists come in pages and can be sorted by name,
traffic or status.

**To sort the clients you already have**: add people and places, then their devices, then tick connections under
*Not assigned* and choose where they belong. *Belongs to* on a client's page does the same for one client, and
*Move to a device* on a person's or place's page for one that has no device yet.

**A device shows its connections**, each with its server and node, and below them a **+** button for every server it has
none on: it opens that server's *New client* form with the name filled in, and the new client is put on the device.

It only groups connections. Certificates, keys, addresses and rules do not change, and clients that belong to nobody
work as before. *Unassign* never disconnects or deletes a client. When a person or place is deleted, their devices stay
and belong to nobody; when a device is deleted, its connections stay with its person or place. A deleted client, or a
removed server, is forgotten here too, with its email address, note, messages and limits: a new client with the same
name starts clean. The history of traffic and connections stays.

### Block a lost device

*Block* on a device's page cuts off every connection on it at once, on every node: OpenVPN certificates are revoked,
WireGuard and AmneziaWG clients are taken off their server, and live sessions are dropped. Afterwards it lists how it went for
each. When a node does not answer, its connection is **not** blocked: the device then shows *Partly blocked, 2 of 3* with
the ones still open, and *Try again* (or *Block* again later) does the rest. If another device uses the same profile, it is
cut off too.

<img src="screenshots/devices.png" width="720">

A device is *Blocked* while all its connections are, wherever they were blocked. *Unblock* is on each client's own
page, one by one. Do that only when nobody else could have copied the profiles; otherwise delete the clients and add new
ones, which have new keys. *Block* on a client's page blocks just that one.

**When a blocked device tries to connect** with OpenVPN, somebody has it switched on, and trapdoor says so for 24 hours: on
the device's and the client's page, in *Needs attention* on Home and Overview, on [the map](#the-map) at the place it tried
from, and by email or Telegram once a day per client (*a blocked OpenVPN client tries to connect*, can be turned off).
WireGuard and AmneziaWG ignore unknown keys without a word, so their attempts cannot be seen.

It blocks the VPN only: passwords and accounts on the device need their own care.

### Their pages

The page of a person, a place or a device has [the map](#the-map) of where they connected from on top, the connections
below it, and beside them what the nodes are for and which of them are used. It also has:

- whether they are online and this month's traffic, in total, per device and per connection,
- a note, e.g. a place's local network, who can restart the router, or what else runs there (*Also has: Tailscale*),
- *Email the profiles*: the ticked profiles and configs in **one email**, with what each is for and how to set it up.
  It goes to the person's email, or to the place's contact: whoever looks after it. Nothing else is sent to these
  addresses. A device's page can send just its own. The files are private keys, so untick what is not needed. A client
  with its own key, or one that is blocked or ended, cannot be sent. Needs [email](#email).

Connections of a place can be marked [*Always on*](#clients-and-a-clients-page) when they are assigned, so Home says
when one is offline. A click on a connection opens its client page with every action, such as *Check*, *Set up on
Linux* and emergency access. The client lists show the person or place and the device next to the name, and their
search finds both.

**What a node or server is for**: *What is it for?* in *Admin → Nodes* and *Admin → Servers* takes a few words, e.g.
*Reach home* or *Private internet abroad*. They show on Home and next to the connections here; a server's also in
the emails.

People, places, devices and descriptions are kept in the web part's database, so they are in its backups. Read-only
accounts see them.

## Display names

A client's certificate name (`anna`) is its login and cannot change, but it can have a
display name ("Anna's phone"): set it in *New client* or later on its page: More →
*Display name*. Every page shows it instead of the login: the client list (with the login
next to it; search finds both), the Overview, Connected, Traffic, Network and Access (the
login in the tooltip). Clients without one show their login. CSV exports and the API keep
the login. It is a `#TD_NOTE:` line in the client's `ccd` file, next to the
network and two-factor lines, so it moves with the server, its backups and copies;
OpenVPN and openvpn-ui ignore it. One line, at most 200 characters.

WireGuard and AmneziaWG clients work the same way: the client's name (`alice-phone`) is
its config name, and *Display name* in *Add client* or *Edit* is shown on every page
instead (online / offline and limit messages too). It is kept with the client in the
server's state file. Clients added several at once get none; give them one with *Edit*.

## Client profiles

`.ovpn` files are built like openvpn-ui did, so existing servers produce the same files:
`<TD_OPENVPN_DIR>/client-template.txt` + inline `<ca>`, `<cert>`, `<key>` + the
control-channel key matching `server.conf` (`tls-crypt`, `tls-auth` with `key-direction 1`,
or a per-client `tls-crypt-v2` key). tls-crypt-v2 client keys live in `keys-v2/<name>.key`;
existing ones are reused, new ones are created with `openvpn --genkey` (`TD_OPENVPN_BIN`).

The template is read at every download, so a change is in the next profile downloaded or
emailed, for new and existing clients alike, without restarting OpenVPN. Devices keep the
profile they have until they get the new one.

**Server → Client profile template** (or `/api/v1/servers/{id}/client-template`) edits it: the
`remote` address and port clients connect to (e.g. after a new public IP, a DNS name or a port
forward), `proto` and other client options. The header shows the current `remote`s. Like
`server.conf`, every save is checked first, the preview shows the changed lines, the previous
file is kept in `trapdoor-backups/` (last 10) and a save is refused if the file changed in the
meantime. The check refuses a template without a `remote` line (or `<connection>` block), a
`remote` with a bad port, and `ca` / `cert` / `key` / `tls-crypt` / `tls-auth` / `tls-crypt-v2`
lines or blocks, which trapdoor adds itself. A `remote` port or a protocol that does not match
`server.conf` is only a note, since a port forward can change it.

### A Linux machine as a client

A server, a mini PC or a Raspberry Pi connects as a service, at every start. On the client's page, *Set
up, step by step* (or More → *Set up on Linux*) shows every command with this client's name, ready to
copy: the first time, and for a new profile or config later.

#### OpenVPN

The service is `openvpn-client@<name>`, which comes with OpenVPN. Nobody is there to type a password.

<img src="screenshots/linux-client.png" width="720">

The important part is the file: **Download `<name>.conf`** there, not the normal profile. The normal
one says just `auth-user-pass`, so OpenVPN asks for the username and password; a service then waits
forever, even with a password file next to it. The Linux one names the file:

```
auth-user-pass /etc/openvpn/client/<name>.pass
```

That file has the client's name on the first line and its static password on the second, readable by
root only. The steps create it. A new profile later (renewed, or the server changed) replaces only
`<name>.conf`; the password file stays.

- The client needs a **static password** and no authenticator: a code changes every 30 seconds, so the
  machine could not log in by itself. The dialog says so.
- Where profiles ask for no login, there is no password file.
- Keep both files in `/etc/openvpn/client/`: the service cannot read `/home`.
- **It asks for a username**: the installed profile is the normal one. Stop the service and clear the
  question, which systemd keeps otherwise, then install the Linux profile:
  `sudo systemctl kill -s KILL openvpn-client@<name>; sudo rm -f /run/systemd/ask-password/ask.*`

#### WireGuard and AmneziaWG

The service is `wg-quick@<name>` with `/etc/wireguard/<name>.conf`, or `awg-quick@<name>` with
`/etc/amnezia/amneziawg/<name>.conf`. The config is the normal download; it holds its key, so there is
no password.

- **The name**: it is also the network interface, so at most 15 characters and no `@`. The steps shorten
  a longer client name.
- **Packages**: `wireguard-tools` and `iptables` are enough, since Linux 5.6 and newer has WireGuard. What
  they recommend, and the package `wireguard`, can bring another kernel on Debian.
  AmneziaWG has packages for Ubuntu and Fedora; see
  [its own steps](https://github.com/amnezia-vpn/amneziawg-linux-kernel-module#readme).
- **DNS**: a config with a `DNS` line needs `resolvconf`. Ubuntu has it (systemd-resolved); elsewhere the
  steps install `openresolv`, only when nothing provides it, since it would replace systemd-resolved.
- **All internet traffic through the VPN** (any VPN type): a login to that machine over the internet can
  freeze when it connects. Do it from its local network.

## Client two-factor login

Per client, in the UI (the client's page → More → Two-factor login) or `PUT /api/v1/servers/openvpn/certs/{name}/auth`:
an authenticator code (TOTP, HMAC-SHA256, 6 digits, 30 s) and/or a static password. The
device logs in with username = its certificate name and password = static password followed
by the code. OpenVPN checks it with trapdoor:

```
# server.conf
script-security 2
auth-user-pass-verify "/usr/local/bin/trapdoor auth-verify" via-file
# client-template.txt
auth-user-pass
```

The settings live in `ccd/<name>` exactly as openvpn-ui wrote them (`#2FA_KEY:` hex secret,
`#2FA_USER:`, `#STATIC_PASS:`), so existing enrolments keep working without `oathtool` or
`auth_client.sh`. Differences from openvpn-ui's script:

- the username must match the certificate: one client's password and code cannot be used with
  another client's certificate (the old script allowed that)
- new static passwords are stored hashed (`#STATIC_PASS_HASH:`); old plain ones still work
- codes from the previous and next 30-second step are accepted (clock drift)
- other lines in `ccd/<name>` (routes, `ifconfig-push`) are never touched; deleting the client
  deletes its `ccd` file

Use an authenticator app that supports SHA-256 codes (some apps only do SHA-1).

## Server configuration

The Server page is in sections, each with its own settings and its own Save: the server's
settings, scripts and extra rules, backup, removing it (WireGuard / AmneziaWG: connection, hiding,
client defaults too). They are folded, with what is set now in the header; the browser remembers
which ones were left open. The Account page works the same way (password, backup, scheduled
backups, email, Telegram, online / offline messages), with the theme and *Log out* at the top.

**Server** page (or `/api/v1/servers/openvpn/server/config`): a form for the common options (port, protocol — also [UDP and TCP at once](#udp-and-tcp-on-one-port) —
VPN subnet, topology, DNS and search domain for clients, duplicate-cn, max clients) and a raw
editor for the whole `server.conf`. Every other line and comment in the file is kept. Routing
(full tunnel, client-to-client, server routes, routes pushed to everyone) is on the
[Network](#the-network-page) page.

- Before saving, the config is checked: OpenVPN itself parses it, plus trapdoor's checks
  (values OpenVPN only checks at startup, referenced key/cert files and directories exist,
  missing `management` / `crl-verify` / `client-config-dir` are pointed out)
- A preview shows exactly which lines change; saving keeps a backup (last 10, in
  `trapdoor-backups/`) and is refused if the file changed in the meantime
- "Networks behind clients" offers the LANs set on clients that still lack a `route` line
- **Apply and restart** restarts OpenVPN through the management interface and waits for it;
  if it does not come back within 30 s, the config it ran with before is restored and it is
  started again
- Restart method `TD_OPENVPN_RESTART`: `SIGHUP` (default; OpenVPN re-reads its config) or
  `SIGTERM` when a supervisor starts it again — the Docker image's `vpn` service does
  that inside the same container, so the agent keeps its shared network

### UDP and TCP on one port

With OpenVPN 2.7 or newer, Protocol offers **UDP + TCP**: one server listens on both, on the
same port, with the same certificates and keys. Use it where some networks block UDP (hotels,
guest Wi-Fi): a client tries UDP and switches to TCP after 10 seconds.

- `server.conf` gets OpenVPN 2.7's multi-socket lines next to `port` and `proto udp` (which
  OpenVPN then ignores; they stay for older tools):

  ```
  local * 443 udp
  local * 443 tcp-server
  ```

- Profiles downloaded from then on have a UDP and a TCP `remote` for each `remote` of
  `client-template.txt`, UDP first, and `server-poll-timeout 10`; the template itself is not
  changed. A template that already has TCP remotes or `<connection>` blocks is used as it is.
  Devices need their new profile.
- In Docker, publish the port for TCP as well; for the first server uncomment
  `"${VPN_PORT:-1194}:1194/tcp"` in `docker-compose.yml`. A server added in trapdoor listens on
  the same port inside and outside: publish `<port>:<port>/tcp` next to its UDP line.
- Going back to UDP or TCP removes the two lines. Other `local` lines written by hand (e.g. two
  addresses) are shown on the Settings tab and left alone: port and protocol are then edited on
  the server.conf tab.

### Split DNS

By default clients ask the *DNS for clients* servers for every name, and Windows also asks the
DNS of its other networks and takes the first answer. A name that exists both inside and on
the internet (e.g. `mail.example.com`) can then resolve to the public address, past the VPN.

**Split DNS domains** (Server → DNS for clients) lists domains that clients look up only on
the VPN's DNS servers, with their subdomains; everything else uses the device's own DNS.
Empty (the default) changes nothing. With `example.com` in the list, trapdoor adds:

```
push "dns server 0 address 10.8.0.1"
push "dns server 0 resolve-domains example.com"
push "dns search-domains corp.example.com"
```

- The addresses are the DNS servers of the form (up to 8), the search domain is the form's.
  The `dhcp-option` lines stay for older clients.
- It applies to every client of the server that knows OpenVPN's `--dns` option (2.6 or newer);
  those use it instead of `dhcp-option`. Older ones log the unknown option and use the DNS
  servers for everything, as before. Other apps and systems may support only a part of it.
- **Windows:** with OpenVPN 2.6 or newer and the DCO driver, the client makes name resolution
  policy (NRPT) rules for the domains. With the old tap-windows6 driver the list is ignored.
- `push "dns …"` lines written by hand that say something else (DNSSEC, DNS-over-TLS, a second
  server, other addresses) are shown on the Settings tab and left alone; edit them on the
  server.conf tab.
- Clients get it at their next connection; their profiles do not change.

## OpenVPN 2.7

The Docker image runs OpenVPN 2.7 (from Alpine). Configs written for 2.6 keep working,
with one change to look at before updating an existing server:

- **Topology:** a `server.conf` without a `topology` line used `net30` up to 2.6 and uses
  `subnet` from 2.7 on. Clients then get addresses from a different scheme, and fixed
  addresses in `ccd/` written for `net30` stop matching. The Server page warns about a
  missing `topology` line: before updating, add `topology net30` to keep the old
  behaviour (or move to `topology subnet` on purpose). Configs made by trapdoor's setup
  always have `topology subnet`. trapdoor follows the installed OpenVPN for the default.
- **Compression:** OpenVPN 2.7 no longer compresses what it sends; `comp-lzo` / `compress`
  only keep receiving compressed packets working, with a warning. Old clients still
  connect.
- `persist-key` is always on now (the option prints a notice); `ncp-disable` was already
  removed in 2.6.

Updating the image on your server: `docker compose pull && docker compose up -d`. The
Overview shows the running OpenVPN version.

## Expiring certificates

A client certificate is valid for 825 days unless chosen otherwise. *New client* offers 30
days to 10 years or *Until a date…* (e.g. a guest until Sunday: the certificate's end is the
client's end date). Each OpenVPN server can have its own lifetime for new and renewed
certificates (*Use this for new clients and renewals on this server* in *New client*, Server
→ *Certificate settings*, or `PUT /api/v1/servers/{server}/cert-defaults {"validity_days": 3650}`);
the renew dialogs start with it. It is kept as `EASYRSA_CERT_EXPIRE` in the PKI's
[vars file](#certificate-settings-easyrsa-vars). No certificate outlives the CA: a longer
lifetime ends with the CA.

- Client certificates expiring within `TD_EXPIRY_WARN_DAYS` (default 30) are flagged in the UI
  and logged by the web process at start and once a day; the CA is flagged 90 days ahead
  (when it expires, every client stops working at once).
- **CRLs.** When the CRL that `crl-verify` points to ends, OpenVPN rejects *every* client
  ("CRL has expired"), not only revoked ones. trapdoor renews its own CRL 30 days before
  its end (checked when the agent starts and every hour): its CRLs last ten years, but one
  taken over from easyrsa / openvpn-ui lasts 180 days. A CRL from elsewhere (e.g. a company
  CA's, fetched by a cron job) is only read: the dashboard's *Needs attention*, the log and
  the expiry email / Telegram message flag it when less than a quarter of its lifetime is
  left, at most 14 days ahead, so a weekly CRL fetched every day is never flagged and one
  whose download stopped is, a day or two before it ends. A bundle (several CRLs in one
  file, PEM or DER, version 1 or 2) is read CRL by CRL; an unreadable one is flagged too. `GET /v1/info` lists them per server (`crls`).
- Clients → *Select*, tick several (or "Select them" on the banner) → **Renew selected**, or
  `POST /api/v1/servers/openvpn/certs/renew {"names":[…],"validity_days":…}` with a result per name.
- Renewing keeps each key; a client's old certificate is revoked, so every renewed device
  needs its new profile.
- Renewing the **server** certificate keeps the old one valid (moved to `renewed/issued/`, as
  easyrsa does): OpenVPN uses it until it is restarted with the new one.

Long tables (Clients, Connected → recently disconnected, Traffic → by client, Limits, the
Network page's clients) show 15 rows per page; *Rows* under a table switches to 25, 50 or 100,
and the browser remembers it for every table.

## Certificate settings (easyrsa vars)

How long certificates are valid and what names they carry, per OpenVPN server: in the setup
("Certificates and encryption") and later on Server → **Certificate settings**.

| Setting | Default | vars line | Can change later |
|---|---|---|---|
| CA valid for | 3650 days (max. 30 years) | `EASYRSA_CA_EXPIRE` | no: only when the CA is created |
| Server certificate valid for | as client certificates | (setup only) | renew it with another lifetime |
| Client certificates valid for | 825 days (max. 3650) | `EASYRSA_CERT_EXPIRE` | yes, for new and renewed ones |
| CRL valid for | 3650 days (40 to 3650) | `EASYRSA_CRL_DAYS` | yes, the CRL is renewed right away |
| Names in certificates | client name only | `EASYRSA_DN` (`cn_only` / `org`) | yes, for new certificates |
| Country, state or province, city, organization, unit, email | empty | `EASYRSA_REQ_COUNTRY`, `_PROVINCE`, `_CITY`, `_ORG`, `_OU`, `_EMAIL` | yes |

The CA lifetime matters most: it cannot change without a new CA, which means a new profile
for every device. With "Client name and organization" a certificate's subject is
`/C=US/O=Example Ltd/CN=alice/emailAddress=…`, in easyrsa's order; OpenVPN still only uses
the client name, so 2FA, the ccd files and the access rules do not change.

**Where it is kept.** trapdoor does not need easyrsa: its own PKI signs certificates. The
settings are kept in the PKI folder as `vars` (e.g. `easy-rsa/pki/vars`), the file easyrsa
reads, so trapdoor and easyrsa on the same folder make the same certificates. CI checks that
against easyrsa 3.2. The file is read as data, never run: only plain
`set_var EASYRSA_X value` lines count, the first one of a key wins (as in easyrsa), and
anything else (shell code, `if` blocks, keys trapdoor does not use such as `EASYRSA_ALGO`) is
kept as it is. The Server page lists values that are not used (e.g. `$DAYS` or a country
that is not two letters) and the keys only easyrsa uses. Saving changes only trapdoor's lines
and keeps the previous file as `vars.bak`; it is in every backup with the PKI.

- No `vars` file (the PKI from an older trapdoor or from openvpn-ui without one): the
  defaults apply, the same as before. The first save creates it.
- A `vars` file from easyrsa or openvpn-ui is used as it is: new certificates get its
  lifetime and names, as easyrsa would make them. A lifetime set in the web UI before 0.13
  (kept in the database) moves into the file the first time the server is used.
- Changes apply to certificates issued or renewed from then on, without a restart; existing
  certificates keep their dates and names.
- `GET` / `PUT /api/v1/servers/{server}/pki/settings` ([api.md](api.md)).

## Client files changed outside trapdoor

The agent keeps no copy of the clients: it reads the PKI (`index.txt`, the certificates) and
the `ccd` files from disk for every request. So they can be changed by something else, such as
easyrsa on the same folder or a script that copies them from another node, and the web UI shows
it without a restart. OpenVPN reads the CRL and the `ccd` files when a client connects.

Every 20 seconds the agent also looks for such changes to its OpenVPN servers and acts on them:

- **A new CRL** in the PKI (`pki/crl.pem`) is copied to where OpenVPN reads it
  (`TD_CRL_COPIES`, by default `crl.pem` next to `server.conf`). Only a complete CRL of
  trapdoor's own CA is copied, and only over another one of that CA: a company CA's CRL or a
  bundle is never replaced.
- **A client that was revoked** is disconnected, once its certificate is in the CRL. One that
  was revoked while the agent was not running is refused at its next key renegotiation (after an
  hour by default).
- **Access rules and speed limits** follow a changed fixed address, when two looks in a row see
  the same (up to 40 seconds), so files still being copied do no harm.

To have the same clients on several nodes, use a [server group](#server-groups) instead of copying
files.

## Server groups

<img src="screenshots/group.png" width="800">

A server group is several OpenVPN servers on different nodes with the same clients. Each client has
one profile with the addresses of all of them. It connects to one; when that one stops, it
connects to the next. In the web UI the group is one server with one list of clients.

### Make one

1. The second machine must be a [node](#nodes) of this web UI.
2. On the **Server** page of the server that has the clients: *Server group* → **Make a group**.
3. **Add a server**: the node, and the public address and port where clients reach it. trapdoor sets
   OpenVPN up there. It is always a new server: one that has clients of its own cannot join.
4. Open the port: published by the node's VPN container in its compose file, and allowed by the
   firewall or router. A group has one protocol setting, the main server's: with
   [UDP + TCP](#udp-and-tcp-on-one-port), every server listens on both, so open and publish both.
5. Give the clients their new profile. The **Clients** page says who still has the old one. Old
   profiles keep working, with the servers they know.

### What is shared

| | |
|---|---|
| Clients, certificates, two-factor login, access rules, speed limits | the same everywhere; changed in one place |
| Settings (DNS, routes, encryption, protocol) | the main server's; the others take them over and use them after a restart. *Restart OpenVPN* on the Server page restarts the main server, then the others that have new settings, one at a time |
| Port, VPN network | each server its own; to change them on one that was added, remove it and add it again |
| Fixed addresses | keep their last number: `10.8.0.11` on the main server is `10.9.0.11` on the second |
| Start and stop scripts, client scripts, NAT, backup, emergency access | the main server only, or each node by itself |

The **main server** is the one the group was made from. Only it has the key that signs certificates.
When it is down, clients connect to the others as usual, but clients cannot be created or revoked
until it is back.

### Own scripts and plugins in a group

A `server.conf` can have lines that run or load something of your own, such as
`auth-user-pass-verify`, `client-connect`, `tls-verify`, `plugin` or `config`. Without the script, a
second server could let in clients that the main server refuses. So a server with such lines can only
be copied to a node that allows it:

1. Put every file the lines name on the node, at the same path, and make scripts executable
   (`chmod 755`). Use OpenVPN's folder (`./openvpn/…` on the host is `/etc/openvpn/…` in the
   containers), or mount the files into both the vpn and the agent container.
2. Set `TD_GROUP_CUSTOM_CONFIG=on` in the node's `.env`, then `docker compose up -d`. The web UI
   cannot change this setting. In the [configurator](https://shuricksumy.github.io/trapdoor/) it is
   *The first machine's server uses files of my own*.
3. Add the server to the group.

*Add a server* shows both steps for the node you choose: which files are found, missing or not
executable, and the line for `.env`. *Check again* looks once more, and the server can be added when
everything is there. Later, *Check the files* on the group does the same for all its nodes. Groups
without own files do not see any of this.

![What a node needs before it can join: two files are found, a script is not executable, and the setting is missing](screenshots/group-files.png)

On a node that already has an OpenVPN server the new one gets its own folder, which does not exist
before. Write full paths (`/etc/openvpn/…`) in the main server's `server.conf` for that.

Scripts also need the line `script-security 2` in `server.conf`; without it OpenVPN runs none of them.

- **trapdoor sends no files.** Keeping them up to date on every node is up to you, for example with a
  cron job.
- **If a file is missing or not executable**, the node does not take the settings over and says which
  file it is. It keeps the settings it had, and tries again every 30 seconds.
- trapdoor checks that the files are there, not what they do. If a script calls other programs or reads
  other files, those must be on the node too. What the lines do is your own responsibility.
- **All other lines are copied as they are**, also options trapdoor does not know. Left out are `status`, `log`,
  `log-append`, `cd`, `daemon`, `writepid` and `local`, because trapdoor runs OpenVPN itself; *Add a server*
  names the ones your server has.
- trapdoor puts its own file names into the lines for keys and certificates. What follows the file, such
  as `force-cookie` on `tls-crypt-v2` or the direction of `tls-auth`, stays.
- `ifconfig-pool-persist` is copied with this setting on. Each node writes its own file: do not copy it
  from the main server, whose addresses are in another network. With `off` the line is left out.
- Addresses of the main server's VPN network in these lines are changed to the node's, as everywhere
  in `server.conf`.
- **With `on`, whoever controls the main server decides what runs on this node**, some of it as root.
  Leave it `off` if you do not need it.
- Not possible: `pkcs12`, blocks such as `<ca>` inside `server.conf`, and own scripts together with
  `chroot`.

### A group with an outside CA

The clients' certificates can come from another CA, such as a company's: `ca` in `server.conf` names its
certificates, and `crl-verify` its list of revoked clients (CRL). A group with such a server works like
this:

1. Put both files on every node, at the same path and readable for everyone (`chmod 644`), then set
   `TD_GROUP_CUSTOM_CONFIG=on` there, as above. trapdoor leaves these two lines as they are.
2. Add the server to the group. The node checks that its `ca` file has the same certificates as the main
   server's, and that OpenVPN can read the CRL.
3. Give the clients a profile with the addresses of all servers. trapdoor only makes profiles for its own
   certificates; the addresses are in the client profile template on the **Server** page.

| | |
|---|---|
| Creating and revoking clients | in the outside CA. What is created or revoked in trapdoor has no effect on who can connect |
| The CRL | up to you, **on every node**: a revoked client is refused on a node once its new CRL is there. Somebody who is connected stays until the next reconnect or *Disconnect* |
| Fixed addresses, routes, two-factor login, access rules | trapdoor gives them to every server, as in any group |
| The server certificate and its key | trapdoor copies the main server's |

- The web UI warns when the CRL on a node ends soon, cannot be read, or has been older than the main
  server's for more than a day. Without a valid CRL OpenVPN refuses every client.
- **To block a client at once**, without a new CRL: create a file with the client's name and the line
  `disable` in the main server's `ccd` folder (`chmod 644`), then *Disconnect* the client. Every node of the
  group gets the file within a minute.
- Replace a CRL in one step (write a new file, then `mv`), or OpenVPN may read half of it.
- To renew the CA, put the new `ca` file on all nodes first. While they differ, a node keeps the settings
  it has.
- Use another file name than `crl.pem` in OpenVPN's folder: that one is trapdoor's own list.
- The `ca` file must have only the outside CA's certificates, not trapdoor's as well. `capath` does not
  work in a group.

### When a server is away

Changes reach every server within seconds. One that does not answer gets them as soon as it is back. If
a client was revoked meanwhile, the web UI says so in red: *old-laptop is blocked but can still connect
to office*. A server that only the web UI cannot reach may still be open to clients: stop it on its
machine if that matters.

### How fast a client moves

About 15 seconds after its server was stopped or restarted: the server says goodbye, and the client
tries each address for 10 seconds (`server-poll-timeout` in the client profile template, added with the
second server). About 70 seconds after its machine lost power or its network: the client first has to notice
(`keepalive`; the setup's settings give it a minute). A client stays where it is when its first server
comes back.

### What to know

- A client can have another VPN address on each server, so reach it by a fixed address and know
  both, or let it reach you.
- A network behind a client is reachable through the server the client is on. Networks behind
  a *server* (its home network) are only reachable on that server, unless the nodes have a route.
- RouterOS's OpenVPN client takes one address only: use a DNS name that you can change, or a second client.
- *Remove* takes a server out: OpenVPN stops there and its copy of the clients is deleted. If its
  node does not answer, it can be removed anyway, but its OpenVPN then goes on with the clients it
  knows until you stop it there.
- A server that was added cannot be a main server. If the main server is lost, restore it from its
  [backup](#backup-and-restore), on any node.

## Client network settings

Per client, in the UI (the client's page → More → Network) or `PUT /api/v1/servers/openvpn/certs/{name}/network`:

| Setting | Written to `ccd/<name>` |
|---|---|
| static VPN address | `ifconfig-push 10.8.0.50 255.255.255.0` (net30: the /30 peer address) |
| networks the client can reach | `push "route 192.168.1.0 255.255.255.0"` |
| networks behind the client (site-to-site) | `iroute 192.168.50.0 255.255.255.0` |
| all traffic through the VPN | `push "redirect-gateway def1"` |

Addresses are checked against `server` / `topology` in `server.conf` and against the other
clients' static addresses. A LAN behind a client also needs `route <net> <mask>` in
`server.conf`: the Network page offers to add it. Not with DCO (data channel offload, the
`ovpn-dco` kernel module, on by default since OpenVPN 2.6 where the module is loaded): OpenVPN
then adds a kernel route for each client's `iroute` itself, and trapdoor sees that in
OpenVPN's status (`dco_enabled`) and does not ask for one. `server.conf` needs
`client-config-dir ccd`. Changes apply when the client reconnects (the UI offers to reconnect
it). The 2FA lines and any other lines in the file are kept; openvpn-ui's files are read as they are.

### Named networks

A named network is a set of networks with a name, like openvpn-ui's routes: e.g.
"Office LAN" = `192.168.50.0/24`, behind the client `office-gw`, reachable for `laptop`
and `phone`. Manage them under Clients → Named networks, or with
`PUT /api/v1/servers/{server}/named-networks/{name}`.

- They are kept in `trapdoor-networks.json` next to `server.conf`. Their routes are
  written into the ccd files like the client's own: `push "route …"` for the clients that
  reach them, `iroute …` for the client they are behind. Nothing changes for OpenVPN.
- Changing or removing a network updates every client that has it; each client's own
  routes stay. A change that would make any client's file invalid (e.g. a network inside the
  VPN subnet behind a client) is refused as a whole.
- A client's Network dialog shows its named networks as chips next to its own routes:
  remove one, or pick *Add a named network…* (reach it) / *…behind this client*; that
  changes the named network right away, for this client.
- Behind a client, the server needs a `route` line for the networks, as for a LAN set on
  the client: the Network page offers to add it.

### The Network page

Everything about routing is on one page (menu → Network), the same for every server type:

<img src="screenshots/network.png" width="720">

- **Map**: clients on the left (routers first, online ones with a green line), the server in
  the middle, the networks on the right: each one through the server or behind a client,
  with who reaches it ("every client", names, or "nobody yet"), and the internet (which
  clients send all traffic through the VPN). A LAN behind a client without a server `route`
  is orange with *needs route* (not with `client-to-client`: OpenVPN then carries client
  traffic to it without one; not with DCO, where OpenVPN adds the route itself). Click a client or a network to edit it. On phones the
  networks are a list.
- **Needs attention**, each with a button: a LAN behind a client without a server route
  (*Add the route* writes `route <net> <mask>` into `server.conf`, checked and backed up like
  the Server page), a LAN nobody reaches (*Give it to clients*; WireGuard: *Give it to every
  client* adds it to the default allowed IPs), LANs behind two clients that overlap, a server
  route no client has behind it. Saved `server.conf` changes show *Apply and restart*: every
  client reconnects, and the previous config comes back if OpenVPN does not start.
- Tabs (also as `?tab=` in the address):
  - **Clients**: routers first, then the connected ones (green dot). Every client's VPN
    address (OpenVPN: an automatic one shows its current address and *Make fixed*), whether
    all its traffic goes through the VPN, what it reaches (own routes, named networks, routes
    for everyone; WireGuard: its allowed IPs or the defaults), what is behind it, its own
    access rules, and *Reconnect* (OpenVPN) to apply changes now. A search box shows up with
    more than six clients; on phones every client is a card.
  - **Routing**: all traffic through the VPN for every client, client-to-client, the networks
    every client reaches (`push "route …"`) and the networks the server sends into the VPN
    (`route …`), each with where it is (behind which client, or through the server).
    Addresses are normalised (`192.168.1.5/24` → `192.168.1.0/24`); networks inside the VPN
    subnet are refused. Saved to `server.conf`; OpenVPN uses it after a restart.
  - **Named networks** (OpenVPN): the list, and *Manage*.

For WireGuard / AmneziaWG the map is built from the clients' allowed IPs: a LAN behind a client
is reached by the clients whose allowed IPs (their own, or the server's defaults) cover it,
other networks in them are "through the server", and `0.0.0.0/0` is the internet. Its
**Routing** tab edits the default allowed IPs (with a switch for all traffic) and shows
whether clients reach each other (the *Clients cannot reach each other* script preset).
Devices get changes with their new config. Clicking a client (on the map or *Edit*) opens its
network right there: address, allowed IPs (own or the defaults), DNS and the networks behind
it; its other settings stay as they are. `/clients?edit=<name>` opens the full editor.

## Access rules

The Access page decides which networks VPN clients can reach: rules from a client (or all
clients) to a network or address, optionally limited to TCP/UDP ports or ping, checked from
the top; the first match decides, then the default (allow or block). Replies to allowed
traffic always pass.

A diagram at the top shows what that means for a client: this server, other VPN clients, the
networks the server routes, and the internet (everything else), each allowed or blocked. It
follows unsaved changes and doubles as a switch board: clicking a destination allows or blocks
it for every client by writing a plain rule (all clients, any protocol, to that network) into
the list, after the rules for single clients so those still win. The internet's switch is the
default; flipping it keeps the other destinations as they were. Editing such a rule in the list
(one client, ports) makes it an ordinary rule again; the destination then shows "1 more rule".
With `client-to-client` on, *Other VPN clients* shows "not filtered". A *Good to know* box lists
what the rules need: routes (rules only limit), fixed addresses for rules about one client,
`client-to-client` off for OpenVPN, and `TD_FIREWALL` other than `off`.

The agent renders them into the iptables chain `TD-FWD`, jumped to from `INPUT` and
`FORWARD` for traffic from `tun` devices, so they cover the server itself and everything
behind it. Rules match a client by its fixed VPN address; the page assigns free addresses
(from the top of the subnet) to clients that have none. With `client-to-client` OpenVPN
forwards traffic between clients itself, so the rules cannot see it.

Each WireGuard server has its own rules on the same page (pick the server first): chain
`TD-<id>` (e.g. `TD-wg0`), jumped to from `INPUT` and `FORWARD` for its interface. Every
WireGuard client has a fixed address, so rules always match; traffic between WireGuard
clients goes through the kernel and is filtered too. The rules are re-applied when clients
are added or removed.

| `TD_FIREWALL` | |
|---|---|
| `direct` (default) | the agent runs `iptables-restore` itself (host install as root) |
| `file` | the agent writes `trapdoor-firewall.rules` (WireGuard: `<id>.rules` in `TD_WIREGUARD_DIR`); the VPN container (the one with `NET_ADMIN`) applies it and reports back — the compose default. A server starts when its rules are in place, and they stay until its interface is gone |
| `off` | the agent never touches the firewall |

Nothing is changed until rules are saved for the first time. In direct mode the agent
restores them when it starts.

## Scripts and extra rules

Each server's Server page has *Scripts
and extra rules*. They run in the server's `vpn` container, as root, while its interface is
up, and are undone when it goes down, the server is stopped or removed, or the container
stops. A change, also of the server's own address, runs the old stop scripts, then the new
start scripts, without restarting the server. NAT for the VPN network is on unless turned off (see [NAT off](#nat-off-a-routed-network)); who may reach what is the Access page.

**Presets** (rules trapdoor writes, in their own chain `TDH-<id>`):

- *Send the clients' DNS to …*: plain DNS (port 53) to any server goes to this address
  instead (e.g. AdGuard or Pi-hole);
- *Block DNS-over-TLS and DNS-over-QUIC* (port 853): apps fall back to plain DNS;
- *Clients cannot reach each other*. For OpenVPN this needs `client-to-client` out of
  `server.conf` (OpenVPN passes that traffic itself, past iptables).

**Own scripts**: *On start* and *On stop*, `sh` scripts (busybox, not bash), 30 s at most,
with `$IFACE` (`tun+` for the first OpenVPN server), `$SUBNET`, `$SERVER_ID`, `$TYPE` and
`$NAT_IFACE`. They are files in the server's folder: `trapdoor-up.sh` / `trapdoor-down.sh`
for OpenVPN, `<id>.up.sh` / `<id>.down.sh` for WireGuard and AmneziaWG. Since they run as
root, the web UI may change them only on nodes whose agent has `TD_SCRIPTS=on`; otherwise
they are shown read-only and edited on the host (picked up within a second). The page
shows *Running*, *Failed* (with the error), *Being applied…* or *Server not running*.

This replaces `PostUp` / `PostDown` of `wg-quick` and `up` / `down` in `server.conf`: those
would run as `nobody` after OpenVPN drops its privileges, and not at all for WireGuard (the
agent writes its config). They need a `vpn` container (`TD_FIREWALL=file` /
`TD_WIREGUARD=file`, the Docker setups).

## Traffic history

The web process asks the agent for the connected clients every `TD_POLL_INTERVAL` (default
30 s) and stores sessions and traffic per client per hour in its SQLite database. If polls
were missed (web down, agent unreachable) the traffic of the gap is spread over its hours and
marked *estimated* instead of showing up as one spike.

The Traffic page shows any date range by day, month or year, for the whole server or one
client, with each client's share, session count and online time, the total of both directions, and exports CSV. Days,
months and years follow `TD_TZ`. Upload and download are from the client's point of view.

**How long it is kept** (Admin → Backups → *Keep connection history*): forever by default,
or 30 days to 2 years. Sessions (with the clients' addresses), traffic per client and hour and
failed attempts older than that are deleted once a day and right when a shorter period is
saved; the page says how much that deletes before you confirm. Sessions still open stay. The
change is in the audit log. After a restore the next start of the web process applies the
limit to the restored history. Privacy rules such as the GDPR ask to keep personal data like
this only as long as it is needed. The audit log keeps its two years.

API report parameters: `preset=today|this_month|last_month|last_30_days|this_year|last_year`
**or** `from=YYYY-MM-DD&to=YYYY-MM-DD` (inclusive; default this month), `group=day|month|year`,
`name=<user>` (omit for the whole server). Days/months/years follow `TD_TZ` (IANA name).
The report has totals, a gap-free series per period, and per-user totals with share,
session count and online time. Upload/download are from the user's point of view.

Traffic is stored per user per hour. If polls were missed (web down, agent unreachable) the
traffic of the gap is spread over its hours and flagged `estimated` instead of one spike.

## Home and switching servers

With more than one server (on any node), **Home** is the start page: every server at a
glance and what needs attention anywhere.

<img src="screenshots/home.png" width="720">

- **Totals** over all servers on every node: connected now, clients, and the traffic: downloaded,
  uploaded and both together. *Today*, *This month* (shown first) or *Last month* sets the period,
  also for the numbers and bars on the server cards (per hour for today, per day for a month).
  The traffic comes from the recorded history, so a node that does not answer still counts, and
  so does a removed server for the time it ran.
- **Needs attention**, worst first, each with *Open* to the page that fixes it: a node that
  does not answer, a VPN container that stopped applying changes, a failed backup, a server that is not running or not set up, a CA, CRL or
  server certificate that ends soon, [emergency access](#emergency-access-for-an-old-device) that is
  on, [always-on](#clients-and-a-clients-page) clients that are offline, devices that are back but cannot connect, clients that kept reconnecting, clients that end within
  `TD_EXPIRY_WARN_DAYS`.
- **A VPN container that stopped**: in Docker the `vpn` container applies what you change here
  (clients, access rules, scripts, speed limits). It gives a sign of life every 10 seconds;
  after 2 minutes without one, Home, the server's pages and Admin → Nodes say since when.
  `docker compose up -d --force-recreate` on that machine starts it again, whether it is down or
  stuck (VPN clients reconnect); `docker compose logs vpn` may say why it stopped.
  Update the `vpn` container together with the others: one from before this version gives no
  sign of life, and is not watched.
- **A card per server**, grouped by machine › node: its state, who is online, its traffic in
  the chosen period, and a badge with its own issues. A card opens the server's *Overview*.
- The menu has *Home* on top and the selected server's pages below it, under its name. The
  logo leads to Home as well. A server's Overview is at `/overview`.
- **Switching servers**: above every server page a chip per server shows its state and who is
  online; hovering one shows where it runs and today's traffic, a click opens its Overview. On
  a phone, or with more than five servers, one button opens the list grouped by node instead.
- With a single server nothing changes: `/` is its Overview and there is no Home.

### The map

Home shows the nodes and clients of every server on a world map, with lines from the clients to their node. A server's
*Overview* has the same map with only its own clients and node:

- green: online; red: offline and should not be (marked *Always on*, or in a place); grey: offline, which is normal.
- Pink with a cross: a [blocked](#block-a-lost-device) OpenVPN client that tried to connect in the last 24 hours, where it
  tried from by its IP address, whatever location is set for it.
- Clients near each other share a dot; its number is how many have its colour. Click a dot to see them, with links to their pages.
- Drag to move, + and − (two fingers on a phone, Ctrl + wheel) to zoom. *Full screen* is for a screen on the wall.
  *Hide* removes the map in this browser. Its colours follow the light or dark theme.

<img src="screenshots/map.png" width="720">

**Where a client is** comes from the first of these that is set:

1. the location of its device (*Location* on the device's page),
2. the location of its person or place,
3. its IP address, for an offline client the last one.

A location is *Fixed* (click on the map or paste coordinates), *Hidden*, or *By IP address*. Nodes have one too:
*Admin → Nodes → Location on the map*. By IP address a node is where the name its WireGuard clients connect to, or its
agent's address, leads; nodes on the same machine share it.

**By IP address** is off until you turn it on, on the map or at the bottom of *Admin → Nodes*. Trapdoor then downloads
the free city file of [DB-IP](https://db-ip.com) once a month: about 60 MB, 125 MB on the disk, in `geo/` next to the
database (not in backups). Addresses are looked up in it on this server, so no client's address is sent to anyone.
Turning it off deletes the file.

The country is mostly right, the city often not: a phone is where its operator's network is, a client behind another
VPN where that ends. *Not on the map* lists the clients that are online but cannot be placed, e.g. because they connect
from a local network. Set a fixed location for those.

A client whose certificate was issued by another CA (or whose name comes from `x509-username-field`) is on the map while it
is connected. Trapdoor does not manage such clients, so *People & places* does not list them.

**Where it connected from over time** is *Connected from* on the page of a client, a device and a person or place: a map
and a list for the last 30 days, 3 months, year or everything recorded.

- Each place has its addresses, the number of connections, the time connected and the last time. Click one to find it on
  the map, or a dot to find it in the list. Green: connected from there now; yellow: earlier.
- It goes by IP address only: fixed and hidden locations do not change it. So it needs the location file, also for the
  connections that were recorded before the file was there.
- A client that changes networks without reconnecting (WireGuard does) counts for each of them. Trapdoor records these
  changes since 0.22; before, only the address a connection began with.

## Servers page: start, stop, autostart

*Servers* (link above every page) lists every server on this machine and the other hosts,
grouped by machine: type, port, subnet, state, clients, connected now and today's traffic.
From there a server is opened, started or stopped, backed up or removed.

**Where a server runs** is shown everywhere: the Servers page has the container under each
server's type, every server page has a chip next to the server chips ("WireGuard ·
vps · container vpn"), *Add a server* says before you press the button what will be created
where ("Adds WireGuard wg1 on vps, in container vpn, UDP port 51821"), and the stop and remove
dialogs name the server, its machine and its container. The container names come from the
agent's `TD_CONTAINER_OPENVPN`, `TD_CONTAINER_WIREGUARD` and `TD_CONTAINER_AMNEZIAWG` (the
compose files set them); a type a machine does not run (e.g. `TD_WIREGUARD=off`) cannot be
picked for it.

- **Stop**: the server stops until it is started again; its clients cannot connect, its
  settings and clients stay. A stopped server's pages show a banner with *Start*.
- **Autostart** off: the server stays stopped when the VPN container (or the machine)
  starts again, until it is started in trapdoor. On (default): it runs after a restart even
  if it was stopped.
- The state is two marker files next to the server: `trapdoor.stopped` /
  `trapdoor.noautostart` in an OpenVPN server's directory, `<id>.stopped` /
  `<id>.noautostart` next to a WireGuard server's `<id>.conf`. In Docker the `vpn` container
  follows them (stops OpenVPN, takes the interface down; at its start it marks servers with
  autostart off as stopped). Without Docker the agent stops OpenVPN through the management
  interface and runs `wg-quick` itself; starting OpenVPN again is then up to systemd.
- While stopped, changes (new clients, rules) are saved and apply when it starts; a restart
  of a stopped OpenVPN server is refused. The traffic history has a gap, not estimates.

## More OpenVPN servers

The first OpenVPN server is the one in `TD_OPENVPN_DIR` (an existing openvpn-ui
directory, or the one the setup creates). More can be added next to it, for example a
second one on TCP 443 for networks that block everything else: "Add a server" → OpenVPN,
with an id (also its network device, e.g. `ovpn-tcp`), a port and UDP or TCP. The setup
wizard then runs for it, with that port and protocol fixed.

- Each added server is independent: its own directory `TD_OPENVPN_SERVERS_DIR/<id>/`
  (default `<openvpn dir>/servers/<id>/`) with `server.conf`, its own certificate
  authority in `pki/`, `ccd/`, clients, two-factor logins, access rules and traffic
  history. A client of one server cannot connect to another.
- trapdoor keeps the id, port, protocol and management port in `trapdoor.json` there.
  Management ports follow the first one: 2081, 2082, … on 127.0.0.1.
- Its tun device is named after the id (`dev ovpn-tcp` + `dev-type tun`), so its access
  rules have their own chain `TD-<id>`. Ids starting with `tun` are not allowed: the first
  server's rules cover `tun+`.
- The setup suggests a subnet no other server uses and refuses one that overlaps.
- Removing a server stops OpenVPN and moves its directory to `servers/.removed/<id>-<time>`:
  the certificates are kept until you delete that folder. The first server cannot be
  removed.

In Docker, the `vpn` service runs every server: it starts OpenVPN for each
`servers/<id>/server.conf` as soon as the setup writes it, restarts it like the first
one, adds NAT for its subnet (`VPN_NAT_SUBNET=auto` or empty for none; a fixed CIDR
applies to the first server only), applies its access rules and stops it when the server is
removed. The compose file publishes one more port for it, `VPN2_PORT` / `VPN2_PROTO`
(default TCP 1195), the same inside and outside: add the server with that port. For TCP
443, set `VPN2_PORT=443` if nothing else on the host uses it.

Without Docker, start each added server yourself, for example with a systemd unit running
`openvpn --cd /etc/openvpn/servers/<id> --config server.conf`. With
`TD_OPENVPN_RESTART=SIGHUP` (the default outside Docker) trapdoor restarts it through its
management interface.

## WireGuard servers

Every server type has the same pages. *Overview* shows today (connected now, traffic,
sessions and a timeline), who is connected and what needs attention: certificates that
expire soon for OpenVPN, clients whose end date is near for WireGuard and AmneziaWG.
*Server* holds the server's own settings: address and key, client defaults, obfuscation,
scripts, backup and removal. Picking another server in the server bar opens its Overview.

Next to OpenVPN, the agent can run WireGuard servers (so far through the
[agent API](api.md#wireguard)). In the web UI, use "Add a server" to create one; its Clients page adds devices, shows the config with a QR code and blocks or deletes them. Each server is a network
interface with its own port and subnet, e.g. `wg0` on UDP 51820 with `10.9.0.0/24`:

- The agent keeps each server in `TD_WIREGUARD_DIR` (default `/etc/wireguard`):
  `<id>.json` with its keys and clients, and the `<id>.conf` it renders from it. Edits to
  the `.conf` are overwritten.
- Clients get a key pair, a preshared key (unless turned off) and the next free address.
  Their configuration file is for the WireGuard apps; it sends `0.0.0.0/0, ::/0` through
  the tunnel unless the server was created with other `allowed_ips`.
- Adding, disabling and removing clients is applied with `wg syncconf`: nobody else is
  disconnected. Disabling keeps the client but takes it off the interface; removing
  deletes its keys.
- **Adding clients**: one, or several at once (`<prefix>-1`, `-2`, … on the next free
  addresses). Per client: a [display name](#display-names), the VPN address (a free one is suggested), keys made here
  or the device's own public key (then trapdoor never has its private key and the config
  has a placeholder for it), a preshared key on or off, networks behind it, and its own
  DNS, allowed IPs, MTU and keepalive. All of it can be changed later (the client's page → *Edit*).
- **End date** (*Works until*, also for several at once): after that day the client is taken
  off the interface (the agent checks every minute, also when the web UI is down) and shown
  as *Expired*. A later date, or none, brings it back at once; nothing else changes. With
  email set up, the admins hear about it three days before.
- **Settings and client defaults** (Server page): name, the public address and port clients
  connect to, and the defaults for every client's config: DNS, MTU, keepalive, preshared key
  for new clients. The default allowed IPs (routing) are on the Network page. A client's own settings win. Devices need the
  new config (QR code) after a change.
- WireGuard has no logins or sessions. A client counts as connected while its last
  handshake is less than 3 minutes old; traffic history works as for OpenVPN.

| `TD_WIREGUARD` | |
|---|---|
| `direct` (default) | the agent runs `wg-quick` / `wg` itself (host install as root, `wireguard-tools` installed) and turns on IP forwarding with FORWARD and NAT rules for the subnet (NAT unless turned off) |
| `file` | the agent writes the files; the VPN container (the one with `NET_ADMIN`) brings the interfaces up, applies changes with `wg syncconf`, adds NAT for the subnet (unless turned off, or `VPN_NAT_SUBNET` is empty) and writes `wg show` to `<id>.dump` (keys hidden) — the compose default |
| `off` | no WireGuard servers |

In Docker, the compose file publishes one WireGuard port, `WG_PORT` (default 51820), the
same inside and outside: create the first WireGuard server with that port. Each more
server needs its own port added to the `vpn` service. The host kernel needs the
WireGuard module (Linux 5.6 or newer has it).

### NAT off: a routed network

By default clients reach the server's LAN and the internet through NAT: their traffic
leaves with the server's address. When a router in that network has a route to the VPN
subnet (for example `10.8.0.0/24 via 192.168.1.10`, the host running trapdoor), NAT can be
turned off so devices in the LAN see the clients' own VPN addresses:

- WireGuard / AmneziaWG: Network page → *NAT for the VPN network*, per server, applied at
  once without restarting the interface. Without the route, clients only reach the server
  itself.
- In Docker, `VPN_NAT_SUBNET=` (empty) turns NAT off for every server of that vpn
  container, OpenVPN included. The compose files keep an empty value (`${VPN_NAT_SUBNET-auto}`).

The FORWARD rules and the access rules stay either way.

On Ubuntu, AppArmor lets `wg-quick` read configurations only from `/etc/wireguard`, so keep
the default `TD_WIREGUARD_DIR` there.

## AmneziaWG servers

[AmneziaWG](https://docs.amnezia.org/documentation/amnezia-wg/) is WireGuard with traffic
that is hard to recognise and block: junk packets before the handshake, random bytes in
front of every packet, other message type values and, optionally, packets that imitate
another protocol. Clients use the AmneziaWG apps. In trapdoor an AmneziaWG server works
like a WireGuard server (clients, QR codes, live state, traffic, access rules); pick
AmneziaWG in *Add a server*.

- Each server gets random obfuscation values, inside the limits the AmneziaWG
  documentation gives (`Jc` 4–12, `Jmin` < `Jmax`, `S1`/`S2` 15–150 with S1 + 56 ≠ S2,
  four distinct `H1`–`H4`). Every client config carries the same values; the Server
  page shows them.
- **Strongest** (AmneziaWG 2.0, the default) adds `S3`/`S4` and `H1`–`H4` ranges; every
  device needs a current AmneziaWG app. **Most compatible** (1.5) leaves those out and
  also works with older apps and the kernel module.
- **Newest** (AmneziaWG 3.1) is 2.0 plus:
  - header protection: a random `HeaderProtectionKey` encrypts the header fields
    (needs `S1`–`S4` of at least 12, so `S4` is 12–32);
  - `RandomTrailers = on`: random bytes after every packet;
  - `DisableCookies = on` on the server: no cookie replies, which active probing can
    recognise (it also drops WireGuard's protection against handshake floods);
  - random client timings around WireGuard's own: `RekeyAfterTime` 100–140 s,
    `RejectAfterTime` 180–200 s, `RekeyTimeout` 4–6 s, `KeepaliveTimeout` 8–12 s.

  Header key, trailers and the optional `ContentPaddingAddition` (API only, up to 256
  bytes, taken off the MTU) must match on both sides and are in every client config.
  Every device needs an AmneziaWG app that supports 3.1.
- *Imitation packets* `I1`–`I5` are optional: packets the client sends before connecting
  (tags `<b 0xHEX>`, `<r N>`, `<rc N>`, `<rd N>`, `<t>`). With `S4`, the MTU is lowered
  by `S4` bytes unless one is set.
- Files live in `TD_AMNEZIAWG_DIR` (default `/etc/amnezia/amneziawg`), run with `awg` /
  `awg-quick`; `TD_WIREGUARD` (direct / file / off) applies to both.
- The Docker image ships `amneziawg-go` (userspace), so the host needs no kernel module.
  The compose file publishes `AWG_PORT` (default 51830), the same inside and outside:
  create the first AmneziaWG server with that port.

## Nodes

A **node** is an agent with its `vpn` container: it runs VPN servers of any type. A
**machine** can have several nodes (e.g. one per network, each with its own network stack,
NAT and firewall), and one web UI manages the nodes on every machine. The UI shows it as
*machine › node › VPN server*: the **Nodes** page lists the machines with their nodes and
each node's servers, *Add a server* asks for the node first, and every page shows where the
selected server runs (e.g. *vps › node vps · container vpn*).

The node next to the web UI is the one in `docker-compose.yml` (unix socket). Its name and
machine come from `TD_NODE_NAME` and `TD_MACHINE` (default *main* on *This machine*).
Other nodes join the web UI by themselves:

**A node on another machine** (`docker-compose.remote.yml`: the `vpn` container and the
agent, no web UI):

1. In the web UI: **Nodes → Add a node**: how it is connected (below), a name (e.g. `vps`), the
   machine, this web UI's address as the node
   reaches it, the VPN servers on the node (OpenVPN port and protocol, WireGuard, AmneziaWG,
   NAT) and how long the token is valid. **Make the join token and files** gives the node's
   `docker-compose.yml` (the repository's `docker-compose.remote.yml`) and `.env` with
   everything filled in: a fresh `TD_AGENT_TOKEN` made in the browser, `TD_JOIN_URL`,
   `TD_JOIN_TOKEN` (one-time, `tdj_…`), `TD_JOIN_FINGERPRINT` ([this web UI's key](#the-web-uis-key)), `TD_NODE_NAME`, `TD_MACHINE`, the
   ports and the image of this web UI's release; plus the next steps with the firewall ports.
   The same code writes the files as the [configurator](https://shuricksumy.github.io/trapdoor/).
2. On the other machine: save both files in a folder, `chmod 600 .env`, `docker compose up -d`.

The token is used up when the node has joined; later starts of the same node (same certificate and
same `TD_AGENT_TOKEN`) join without one.

There are two ways to connect it:

| | The node connects to the web UI (recommended) | The web UI connects to the node |
|---|---|---|
| Open on the node, besides its VPN ports | nothing | the agent's port (`AGENT_PORT`, TCP 9443), for the web UI's machine only |
| The web UI needs | an HTTPS address that the node can reach | nothing |
| Node behind NAT, or with a changing address | works | needs a fixed address or a private network |
| In the node's `.env` | `TD_JOIN_URL`, no `TD_NODE_URL` | `TD_NODE_URL`, e.g. `https://203.0.113.5:9443` |
| Needs | 0.25 or newer on both | any version |

**The node connects to the web UI.** The agent opens a WebSocket to
`TD_JOIN_URL/api/v1/nodes/connect` and keeps it open; the web UI's requests come back through it.
Inside is the same protection as for the other way: TLS 1.3 from the web UI to the agent with the
agent's pinned certificate, and the agent's token with every request. With [this web UI's
key](#the-web-uis-key) a proxy in between cannot read or change anything; without it, the proxy can read
the first message, which has the node's tokens. It carries only requests to this agent: it is not a network, and neither
the web UI's other nodes nor the node's own network can be reached through it.

- A lost connection is noticed within about 35 seconds and comes back by itself, after 2 seconds at
  first and at most about a minute later. VPN clients do not notice. Meanwhile the node is shown as *Not connected*.
- A login page in front of the web UI (Authelia, Cloudflare Access) must let
  `/api/v1/nodes/connect` through: the node proves itself with its token. Traefik, Caddy and
  Cloudflare pass WebSockets on by default; nginx needs the `Upgrade` and `Connection` headers set.
- Removing the node in the web UI ends the connection, and the agent does not try again until it is
  restarted. A node that is refused, e.g. for an expired token, tries again every 5 minutes.

To change a node that is there already: update both sides to 0.25, then on the node remove
`TD_NODE_URL` from `.env` and the agent's line (`…:9443/tcp`) under `ports` in its compose file, and
run `docker compose up -d`. It keeps its name, servers and history and needs no new token. In a
compose file from before 0.25, `TD_AGENT_LISTEN` in `.env` has no effect: only removing that line
closes the port.

#### The web UI's key

<img src="screenshots/nodes-key.png" width="800">

The web UI has a key of its own, made once and shown under **Nodes → This web UI's key**. *Add a node* puts
its fingerprint into the node's `.env` as `TD_JOIN_FINGERPRINT`. The node checks the key **before** it
sends its token, in both ways of connecting. Someone with a false certificate, or a service that opens
the HTTPS in between (Cloudflare does), gets nothing that lets them control the node.

- The HTTPS certificate in front of the web UI does not matter to such a node: a self-signed one, or
  one that only Cloudflare trusts, will do. Browsers still need a valid one.
- The key does not expire: nodes compare the key itself. The page shows when it was made, and for each node
  whether it checks the key.
- **Turn the check on** is for a node that connects without it, e.g. one made with 0.25. No file has to be changed
  there; it counts from the next connection on. The node needs 0.26.
- **Replace the key** is for when someone may have had the database or an unencrypted backup. Connected
  nodes get the new key by themselves. The old one works until you press **End the old key**, so nodes that
  were away are not locked out.
- A node that expects another key does not connect, and its log says so. Put the fingerprint from the
  page into its `.env` and run `docker compose up -d`.
- The key is in the web UI's database, and so in its backups: a restored web UI has the key from then.
  Nodes that got a newer one since need the fingerprint in their `.env` again.
- With the key, a login page in front must let `/api/v1/nodes/connect` through in both ways of connecting.

**The web UI connects to the node.** At start the agent sends the token, its address, its
certificate fingerprint and its agent token to `TD_JOIN_URL/api/v1/nodes/join`. The web UI
connects back with that certificate pinned and adds the node (it retries every 10 seconds until
the web UI answers).

**Nodes in the web UI's own compose file** join with `TD_JOIN_SECRET` (set on the web
service, at least 24 characters) as their `TD_JOIN_TOKEN`: see
[examples/nodes](../examples/nodes/).

**By hand** (an agent without join settings): `docker compose -f docker-compose.remote.yml
exec agent trapdoor agent-cert` prints the fingerprint; then *Nodes → Add a node → This web UI
connects to the node → By hand* with a name, `https://<address>:9443` (`AGENT_PORT`), its `TD_AGENT_TOKEN` and the
fingerprint. trapdoor connects once before saving.

A node's servers work like local ones: clients, sessions, traffic history, access rules,
setup.

- A server on another node has the id `<node>.<id>` in the web API and in the traffic
  history (e.g. `vps.wg0`); the own node's servers keep their ids.
- The agent uses TLS 1.3 with a self-signed
  certificate it creates on first start (`trapdoor-agent.crt` / `.key` in its OpenVPN
  directory). The web UI trusts exactly that certificate (its SHA-256 fingerprint, like an SSH
  host key) and sends the token with every request. Still, when the web UI connects to the node,
  allow the agent port only from the machine with the web UI: with `AGENT_BIND` set to a Tailscale or WireGuard address, or in the
  cloud provider's firewall. `ufw` is not enough, because ports published by Docker usually bypass it.
- Nodes never connect to each other. Nodes at different
  hosting providers need only their VPN ports open to everyone. While the web UI's machine is down,
  the VPN servers on other nodes keep working; they just cannot be managed.
- A join token is shown once; only its hash is kept. A join with a different certificate
  or a changed `TD_AGENT_TOKEN` for an existing node name needs a new token (or the secret).
- `TD_JOIN_URL` should be `https://` when the node is on another machine: the join request
  and a connecting node's first message carry the node's agent token.
- The node list (with tokens) is kept in the web database. Removing a node only forgets it:
  its servers keep running there, and their history stays. A node with join settings joins
  again at its next start; remove them from its `.env`.
- A node that does not answer is shown on the Nodes and Servers pages with the error; the
  other servers keep working.
- An agent that should run no OpenVPN server (e.g. one only for WireGuard) gets
  `TD_OPENVPN=off`: then it has no "openvpn" server at all. More layouts (several nodes in
  one compose file, the host's network, private networks between machines):
  [examples](../examples/).

## Backup and restore

There are two kinds of backup: one server, and everything (every node). Both can also run
on a schedule.

### One server

Every server's Server page has
*Backup*: a file with that server only, its keys and certificates, clients, settings,
access rules and traffic history (`POST /api/v1/servers/{server}/backup` with
`{"passphrase": "…"}`; the passphrase works as for the full backup below).

*Add a server → From a backup* brings it back (`POST /api/v1/servers/restore`, a form upload
with `file`, `passphrase`, `host` and `replace`), on this machine or another host, with the
same id: so a server can also be moved to another machine.

- The id, the port and (WireGuard) the subnet must be free there; *replace* swaps a server
  with the same id (an added OpenVPN server's old files go to `.removed/`).
- An added OpenVPN server whose management port is taken on the new machine gets the next
  free one (written into its `server.conf`).
- The first OpenVPN server comes back into `TD_OPENVPN_DIR` where it is not set up yet,
  or over the current one with *replace* (then OpenVPN restarts). Its backup leaves out the
  other servers and the agent's TLS certificate.
- Traffic history is added under the server's new id (`<host>.<id>` on another host);
  rows that exist already are kept.
- Clients keep working with their old profiles and configs; for a server on another machine
  they need its address, so check the public address in its settings.

### Everything

Admin → Backups → *Download a backup* (or `POST /api/v1/backup` with `{"passphrase": "…"}`) makes one
file:

| In the file | From |
|---|---|
| `agent/openvpn/…` | this machine's OpenVPN directory: PKI, `server.conf`, `ccd/`, keys, added servers, access rules, named networks |
| `agent/wireguard/…`, `agent/amneziawg/…` | WireGuard and AmneziaWG servers (`<id>.json` with keys and clients, `<id>.conf`) |
| `web/trapdoor.db` | admins, traffic history, other hosts (a consistent copy, made while running) |
| `hosts/<name>/…` | every other host's directories, like `agent/` (an unreachable host is left out with a note) |

With a passphrase the file (`.tdbackup`) is encrypted: AES-256-GCM in 64 KiB chunks, the key
from PBKDF2-SHA256 with 600 000 iterations. Changed, reordered or cut files are refused.
Without one it is a plain `.tar.gz`; keep that one private, it holds the CA keys and the
hosts' tokens. Runtime state (status files, `wg show` dumps) is left out.

Restore with trapdoor stopped, on the machine and with the same settings (`TD_OPENVPN_DIR`
and the others) the files go to:

```bash
trapdoor restore agent backup.tdbackup                 # VPN servers into TD_OPENVPN_DIR, TD_WIREGUARD_DIR, …
trapdoor restore agent --host vps backup.tdbackup      # another host's part, on that host
trapdoor restore web backup.tdbackup                   # the web database into TD_DB_PATH
```

In Docker the agent part goes through the `vpn` service (it has the directories mounted)
and the web part through `web`; the backup file must be readable for the web container's
user (`chmod 644`):

```bash
docker compose run --rm --no-deps -v ./backup.tdbackup:/b:ro --entrypoint trapdoor vpn restore agent /b
docker compose run --rm --no-deps -v ./backup.tdbackup:/b:ro web restore web /b
```

The passphrase is asked for, or taken from `TD_BACKUP_PASSPHRASE`. Restore refuses to
overwrite a machine that is set up already (`server.conf` or a CA) or an existing database;
`--force` replaces the files that are in the backup (other files stay) and keeps the old
database as `trapdoor.db.before-restore-<time>`. A restored agent keeps its TLS certificate,
so the hosts' fingerprints stay valid.

### Check a backup

A backup is only worth something if it opens. Admin → Backups checks one without restoring
anything: *Check* next to a scheduled file, or *Check a backup* for a file on your device (up
to 2 GB; `POST /api/v1/backups/check`). The file is read to its end, so the passphrase and
every byte are verified, and you see what is inside: when and where it was made, which nodes
and servers it holds, and what is missing (e.g. a node that did not answer that night).

- A scheduled file is opened with the current `TD_BACKUP_PASSPHRASE`; if that was changed
  since, the page asks for the old one.
- An uploaded file is read as it arrives and not kept.
- A good check means the file is complete, not that the servers in it will start: for that,
  restore it on a spare machine now and then.

### Scheduled

Admin → Backups → *Scheduled backups*: every day or every week at a set hour (in `TD_TZ`), into
`TD_BACKUP_DIR` on the web UI's machine (default `backups/` next to the database: `/data/backups`
in Docker, in the `web-data` volume).

- Each run writes `trapdoor-all-<time>` (everything, as *Download a backup*, every node
  included) and, with *Also one file per server*, `trapdoor-server-<id>-<time>` for every
  server (restore with *Add a server → From a backup*).
- *Keep* is how many files of each kind stay; older ones are deleted. Other files in the
  folder are never touched.
- `TD_BACKUP_PASSPHRASE` on the web service encrypts them (`.tdbackup`); without it they are
  plain `.tar.gz` and the page warns. The passphrase is not stored in the database, so a copy
  of the folder alone cannot be opened. `trapdoor restore` reads the same variable.
- The page shows the last run (and its error), the next one, *Back up now*, and the files to
  download or delete; the Servers page shows a line, or the error when the last one failed.
- A run that was due while the web UI was down runs when it is back; a failed one is not
  retried before the next slot. Files are written to a temporary name first, so a failed run
  leaves no half file.
- Keep a copy somewhere else: mount the folder from a NAS, or copy it off the machine (e.g.
  `rsync` in cron). In Docker, a host folder instead of the volume:
  `- ./backups:/data/backups` under `web`'s volumes, owned by the web user
  (`sudo chown 10001 ./backups`).
- `TD_BACKUP_DIR=-` turns scheduled backups off.

## Email

Account → *Email*: an SMTP server (STARTTLS on 587, TLS on 465, or none for a relay on the
same machine or network), a sender and the admins' addresses. *Save and send a test* checks
it. The password is kept in the web database and never shown again; *Send emails* off keeps
the settings.

**Notifications to the admins**, each one can be turned off:

- a scheduled backup failed (with the error);
- a node has not answered for 5 minutes, and again when it is back;
- certificates (client, server, and a CA within 90 days) enter the expiry warning window
  (`TD_EXPIRY_WARN_DAYS`): one email per certificate, checked at start and once a day;
- an OpenVPN client [keeps reconnecting](#failed-attempts), once a day per client;
- a [blocked](#block-a-lost-device) OpenVPN client tries to connect, once a day per client.

**Clients**: *Email* on a WireGuard / AmneziaWG client (also in *Show config*) and *Email the
profile* in an OpenVPN client's *More* menu send the client its `.conf` (with its QR code as
an image, to scan from another screen) or `.ovpn`, the app to install and how to connect,
plus your note. The address is kept for the client (shown under its name) and forgotten when
the client is deleted. The file is the client's private key: anyone who can read the email can
connect as that client, so send it only to the person's own mailbox. A WireGuard client with
its own key has nothing to send.

`TD_PUBLIC_URL` (e.g. `https://vpn-admin.example.com`) adds a link to the web UI under the
notifications. The last email's error is shown on the Account page and in the web log.

## Telegram

Account → *Telegram*: the same admin notifications as email, from your own bot. Create the bot
with `@BotFather`, send it a message (a bot cannot start a chat), and put your chat id in
*Chat ids* (e.g. from `@userinfobot`); a group: add the bot and use the group's id (it starts
with `-100`); a channel: `@name`, with the bot as an admin there. Each kind of notification
can be turned on or off separately from email. *Save and send a test* checks it. The token is
kept in the web database, never shown again, and never written to the log (errors leave it
out). The web process needs to reach `api.telegram.org`.

## Check this client

*Check* on the client's page, or *Check* next to a client on the Connected page
(every server type), answers "why can't this device
connect?" or "why can't it reach that address?" in one sentence, followed by every step checked:

- **Client**: the certificate is valid, blocked (revoked) or expiring, and how it logs in (WireGuard: on,
  off or past its end date). A name with sessions or attempts but no certificate in trapdoor
  (certificates from another CA, names from `x509-username-field`) skips this step; the rest is
  checked as usual.
- **Server**: running, OpenVPN answering, and no expired CA or revocation list (either one
  rejects every client).
- **Connection**: online since when and from where; if not, its last refused attempt and why
  (from the [failed attempts](#failed-attempts)), when it was last online, or that no attempt
  reached the server at all. A client that [keeps reconnecting](#failed-attempts) is flagged.
- OpenVPN also adds what its log told in the last day (or week):
  - **Shared profile**: a second device connected with the same profile and pushed the first
    one out;
  - **Dropped**: how often the server dropped it because the device stopped answering
    (keepalive); a few times is a phone sleeping or changing networks, 10 or more is a warning;
  - **Packets**: it sent packets from an address that is neither its VPN address nor a network
    behind it (OpenVPN 2.7 logs these; 2.6 only at `verb 4`, and with DCO the kernel drops them
    silently);
  - **Device**: the OpenVPN version, platform and app it reported at its last connect, e.g.
    "OpenVPN 3.10.4 on ios, net.openvpn.connect.ios 3.4.2".
- With **an address it should reach** (and optionally a TCP port):
  - **On the device**: whether the client sends it through the VPN (VPN network, full tunnel,
    its own routes, a named network, routes for every client; WireGuard: its allowed IPs);
  - **On the server**: the VPN server, another client's VPN address, a network behind a client
    (which must be connected, and the server needs its `route`), or the server's own network;
  - **Access rules**: which rule allows or blocks it, first match wins, as on the node;
  - **Answer**: the server pings it, or opens the port. Some devices do not answer ping.
- Each problem links to the page that fixes it. What happens on the device itself (its own
  network, firewall or settings) cannot be seen from the server.

## Failed attempts

Menu → *Connected* → *Failed attempts* (OpenVPN): who tried to connect and was turned away, why,
from which address, how often and when. It answers "why can't this device connect?" without
reading the container's log:

| Shown | Meaning |
| --- | --- |
| Wrong password or code | the certificate is right, the password or authenticator code is not, or the profile sends none (it is from before the server asked for one) |
| Certificate revoked / expired | unblock or renew the client and send the new profile |
| Certificate not accepted | a profile of another server or an earlier CA. With `x509-username-field`, refused certificates are listed under their CN, not the username |
| Revocation list expired | the CRL ended, so OpenVPN rejects everybody |
| Wrong TLS key | an old profile, one of another server, or a scanner |
| Connection not finished | the device started, but the answers did not get through |
| Not OpenVPN | something else knocked on the port, usually a scanner |
| No cipher in common | the device offers only data ciphers the server does not allow (e.g. `AES-128-CBC` from an old app); shown with what it offers |
| TLS handshake failed | an old app, or `tls-cipher` / `tls-version` settings the server does not have; shown with OpenSSL's reason |
| Profile used twice | a second device connected with the same profile and pushed the first one out |
| Packets from an unknown address | the client sent from an address that is not its own nor a network behind it: add the network to the client, or set up NAT on the device |
| Turned away by the server | the certificate is valid, but the server's own settings refused the client: `disable` in its ccd file, a failing `client-connect` or `tls-verify` script or plugin, `remote-cert-eku` / `remote-cert-ku` / `remote-cert-tls`, `verify-x509-name`, or DCO / compression options; the line says which when the log does |

- Attempts with a client's name are listed; *Show unknown devices too* adds the rest, which on
  a public address are mostly scanners.
- A device that is neither here nor under *Connected* never reached the server: check the
  address, port and network on its side.
- **Keeps reconnecting**: a client that connects 20 times or more within an hour is flagged here,
  on the Overview's *Needs attention*, and by email / Telegram (once a day per client). Usually
  its profile is used on two devices, which push each other out: give each its own client.
- Nothing to set up: every 15 seconds trapdoor reads the last 250 log lines OpenVPN keeps for its
  management interface. In a burst of attempts some can be missed. They are counted per hour and
  kept for 90 days (or less, see [Traffic history](#traffic-history)), at most 5,000 rows of refused attempts per server. Repeats of the same
  failed handshake or dropped packets within a minute count once.
- With `mute` in `server.conf` OpenVPN leaves out repeated lines, so some attempts may be missing.
- WireGuard and AmneziaWG do not answer or log unknown devices, so there is nothing to list.

## Emergency access for an old device

A router or a mini PC that was off for years comes back online, but its profile no longer gets in:
it sends no password, its certificate has expired, or it only knows an old cipher. Nobody there can
install a new profile. **Emergency access** lets this one device in with the profile it has, for a
limited time, so that you can open it at its VPN address (web page, SSH) and replace the profile.

OpenVPN servers only, in trapdoor's Docker setup.

<img src="screenshots/emergency.png" width="720">

**See it.** A client whose attempts in the last 24 hours were all refused (at least two) is shown as
*Back, but cannot connect*, with the reason, on the Clients page, the server's Overview and Home. A
blocked client is listed on the Clients page only, since it is probably refused on purpose.

**Use it:**

1. Clients → *Emergency access* next to the device (or *More* → *Emergency access* on any client's page,
   also before the device is back: it then waits for it). Pick how long, 1 hour to 7 days.
2. A red banner on every page says for whom it is on, how long it lasts, and when the device is
   connected, with its address. The client is also marked in the client list, under *Connected*, on
   Home and in the server list at the top.
3. Connect to the VPN yourself, open the device at that address and install its new profile
   (*Download profile* on its page; renew the certificate first if it has expired).
4. *End now* in the banner. The device connects again, now with the new profile. If you forget,
   it ends by itself.

**What it allows, and what not:**

- Only the client you picked: its certificate must be from this server's CA and carry its name.
  Password, authenticator code, the end date of the certificate and old ciphers and TLS versions are
  let through.
- Only from the internet addresses the device was seen at. trapdoor follows it when the address
  changes. Other clients behind the same address keep working; a reconnect there may take a second try.
- The device can answer, but not open connections: not to the server, its network or other clients.
- It has its fixed VPN address, or a free one from the top of the subnet if it has none. The
  [access rules](#access-rules) for that address apply to those who want to reach it. Networks
  behind the device are not reachable, only the device.
- A **blocked** client needs one more confirmation: if the device was lost or stolen, whoever has it
  gets in as well. Certificates replaced by a renewal are let in without it.
- One device at a time per server. Only admins can turn it on or end it; the audit log has who, when,
  for how long, and when the device got in. It survives a restart of the containers, is never part of
  a backup, and ends when the client is blocked or deleted.

The server itself is not changed or restarted: a second OpenVPN runs next to it in the `vpn`
container, and connections from the device's address to the server's port are passed on to it. For an
expired certificate its clock is set back to a day when the certificate was valid.

**When it cannot help:**

- The device does not reach the server: it has another address, port or protocol in its profile
  (it is missing under [Failed attempts](#failed-attempts), too). Keep the old name or address and
  port of the server for such devices.
- It has another TLS key (`tls-auth` / `tls-crypt`) or a certificate from another CA: it is listed
  as *Wrong TLS key* or *Certificate not accepted*.
- The device itself refuses the server: the server's own certificate or the CA has expired, or the
  device's clock is wrong (a mini PC without a battery starts in the past until it gets the time).
- It connects over IPv6.

Every container must run trapdoor 0.19.0 or newer (`docker compose pull && docker compose up -d`).

## Uptime

Menu → *Uptime*: when each client of the selected server was online, for any period back to
the first record (trapdoor never deletes the session history).

<img src="screenshots/uptime.png" width="720">

- **Filters**, kept in the address so a view can be bookmarked: *Today*, *7 days*, *30 days*,
  *This month*, *Last month*, *This year*, or any *From* / *To* dates (up to 4 years); one
  client or all; *Hide quick reconnects* folds a disconnect followed by a reconnect within the
  quiet time of the online / offline messages into one session. *Only always on* (on by
  default) leaves just the clients marked [*Always on*](#clients-and-a-clients-page), in the
  list, the totals, *Ups and downs* and the CSV; while no client is marked, all are shown.
- **Summary**: clients online now, average uptime, time online, sessions, ups and downs.
- **Status**: a bar per client, by hour up to 3 days and by day beyond. Each hour or day is a
  small stacked column split by time: **green** (bottom): online; **grey**: not connected while
  the server was up, **red** for a client marked [*Always on*](#clients-and-a-clients-page);
  **empty**: the server was down (an outage); light grey: not connected, before
  the server's own record began. Every part that is not zero is at least a few pixels tall, so a
  one-minute connection in a grey hour, or a short drop in a green one, still shows as a line.
  Hover for the details. The share of the period it was online and when it was
  last seen; clients never seen are listed too, connected ones first.
- **Server** row on top: when the server itself was up, and its uptime over the recorded time.
  The history poll records it: every answer (every 30 seconds) extends a span, a server that
  does not answer (OpenVPN's management interface, a WireGuard interface the container does not
  report) leaves a gap. While the web process itself is stopped nothing is recorded, so that
  time shows as an outage too.
- **Calendar**: click a client for a month, each day shaded by its time online (relative to its
  busiest day), earlier months with ←; a day lists its ups and downs.
- **Ups and downs**: every connect and disconnect in the period, newest first, in pages of 25,
  50 or 100 (the size is remembered in the browser, the page is in the address): when, who,
  from which address, how long it was up, how many quick reconnects were folded in. Changing
  a filter goes back to the first page. Click a client to show only it. *Export CSV* downloads the whole list.
- Days are days in `TD_TZ`. WireGuard / AmneziaWG count a client as gone 3 minutes after its
  last handshake, so their downs come a little after the device went away.

## Limits

Menu → *Limits*, for every server type: how fast each client may go and how much it may use.

<img src="screenshots/limits.png" width="720">

- **One list**: the first row is the **Default** for every client, then each client with its
  speed, usage limit, usage this period (bar and %), what happens when reached, its state now
  and when the period resets. Grey values come from the default, black ones are the client's
  own. A click on a row (or *Edit*) opens its dialog; on a phone each client is one line.
- **Default for every client**: a speed (download and upload, Mbit/s; empty = unlimited), a
  usage limit (GB per day, week from Monday or month, in `TD_TZ`; empty = none) and what
  happens when it is reached: **slowed down** to a speed (1 Mbit/s by default) or **blocked**
  (still connected, nothing gets through) until the period ends.
- **A client's own values**: in its dialog, for each of speed, usage limit and "when
  reached", the default or its own. *Reset* counts its usage from zero for the rest of the
  period and gives it its speed back (in the audit log as `limits.reset`).
- **Usage** is both directions together, from the traffic history. Over 80% the bar turns
  orange, over the limit red.
- **Priority** per client: high, normal or low. When the server's link is busy, high goes
  first and low gets what is left; every client keeps a guaranteed share (high 4 : normal 2 :
  low 1). It needs the server's **link speed** (Server settings): priorities only work where a
  queue forms, and the VPN device itself never fills up, so trapdoor keeps traffic just under
  the speed you give (set it a little below the real bottleneck, e.g. 90 for a 100 Mbit/s line).
- **How fast can it go**: OpenVPN runs as one process per server (usually 100–500 Mbit/s in
  total, depending on the CPU and cipher); WireGuard runs in the kernel (1 Gbit/s and more);
  AmneziaWG in userspace (a few hundred Mbit/s). The server's network and its cloud plan set a
  limit too; a speed above what the server can do changes nothing.
- **Server settings** (per server, so nodes in different places each have their own):
  - **Traffic alarms**: GB per hour, per day and / or per month for the whole server (both
    directions); a message at 80% and 100%, once per period. Nothing is slowed: they are there
    to notice, e.g., a forgotten camera stream before it costs money.
  - **Price per GB** in and out, and the currency: the month's cost so far and where it will end
    up at this rate, on the Limits page and the server's **Overview**, and each client's on its
    row. In: what clients send (their upload); out: what they get. On a cloud server both usually
    cost (a download leaves the server to the client, an upload leaves it to the internet).
- **Messages**: a client at 80% and at 100% of its limit and the server's alarms (once per
  period) go to the admins by email and Telegram; *a client reaches 80% or 100% of its usage
  limit* in their settings.

How it works:

- Every minute the web part works out each client's speed from its limits and usage, and sends
  the result to the agent (`PUT …/shaping`: a default speed and the clients that differ). The
  agent only knows speeds.
- The agent renders `tc` commands for the server's device (`trapdoor-shaping.sh` next to
  `server.conf`, `<id>.shaping.sh` for WireGuard / AmneziaWG): an HTB class per limited client,
  matched by its VPN address, for downloads; uploads go through an IFB device (`tq-<id>`) and
  are shaped the same way. Unlimited clients get no class at all. Blocked: their packets are
  dropped both ways. With a link speed, everything goes through one class at that speed and
  every client has its own under it (rate: its share, ceil: its limit or the link, prio: 0 / 1 /
  2), so spare bandwidth goes to high-priority clients first.
- With `TD_FIREWALL=file` (Docker) the vpn container (`trapdoor vpn` in it) runs it while the interface is up, again
  when it changes or the interface was recreated (a restart), and reports back; *Rules* on the
  page shows it. `direct`: the agent runs it. `off`: speeds are not managed.
- OpenVPN clients are matched by their fixed address, or the address they have while
  connected (picked up within a minute). WireGuard clients always have one. IPv4 only.
- The kernel needs `sch_htb`, `cls_u32`, `act_mirred`, `sch_ingress` and `ifb` (usual
  distribution kernels load them by themselves).

## Tools

Menu → *Tools*: network checks run from the selected server's network.

<img src="screenshots/tools-dark.png" width="720">
 In Docker the agent
shares the vpn container's network, so a check reaches what the VPN server reaches: its
clients' VPN addresses, the LANs behind them, the internet.

| Tool | What it shows |
|---|---|
| Ping | replies, packet loss, min / avg / max time (1, 4 or 10 packets) |
| Traceroute | the path hop by hop, up to 20 (one probe each) |
| DNS | A / AAAA, CNAME, MX, TXT, NS or reverse (PTR), from the system's resolver or a chosen DNS server, e.g. your AdGuard |
| TCP port | open, closed (refused) or no answer, with the connect time; several ports at once (`22, 80,443`, `8000-8005`) |
| HTTP(S) | status, timing (DNS, connect, TLS, first byte), the certificate and whether it is trusted, the redirect target (not followed) |
| Route | which interface and gateway a destination takes (`ip route get`); empty: the addresses and the routing table |

- Suggestions under the target, grouped: this server, connected clients' VPN addresses, a
  gateway in each LAN behind a client (named after its named network, if it has one), the DNS
  servers clients get, and the internet.
- Each result shows a summary line and the full output; the last 20 stay on the page while it
  is open.
- Safety: no shell; ping, traceroute and ip get their arguments as a list, and a target must be
  an IP address or a host name (nothing that could be an option or a command). One tool runs at
  a time per node, for at most 30 seconds; the output is cut at 32 kB. Every run is in the audit
  log (`tool.ping` and so on, with the target).
- Traceroute needs raw sockets: the agent runs as root with NET_RAW, as in the compose files.

## Client online / offline

A message when a client connects or disconnects, by email and / or Telegram:

- **Per client**: the *Online / offline messages* switch on the client's page
  (OpenVPN and WireGuard / AmneziaWG). A 🔔 next to the name shows it is on.
- **Where they go** (Account → *Client online / offline*): one email address and / or one
  Telegram chat, the same for every client; empty means none. They are sent through the
  Email and Telegram settings, which must be on.
- **Offline after** (default 2 minutes): a client is reported offline once it has stayed away
  this long, so a quick reconnect (a new IP, a phone waking up) stays quiet, and so does its
  "online" afterwards. A client that comes back after its "offline" was sent is reported
  online, with where it connects from; an "offline" says how long it was online.
- It follows the session history, checked every 15 seconds: OpenVPN reports a disconnect
  within seconds; WireGuard counts a client as gone 3 minutes after its last handshake, so its
  "offline" comes later. The first check after the web process starts only learns who is
  connected.
- Messages use the client's display name and the server's name, e.g. *🟢 Anna's phone (anna) is
  online on OpenVPN since Nov 20 14:02 from 203.0.113.45.*

## Client scripts

<img src="screenshots/scripts-list.png" width="720">

<img src="screenshots/scripts.png" width="720">

**Admin → Scripts**: your own bash script runs when a client goes online or offline, on OpenVPN,
WireGuard and AmneziaWG servers alike. For example: switch on the lights when a phone connects,
send a push message, open and close a ticket.

- **Writing them**: on a node with `TD_SCRIPTS=on` in its `.env` (then `docker compose up -d`) in
  the web UI, starting from an example. On other nodes they are shown read-only: put them into the
  folder `client-scripts` of the node's OpenVPN directory (`./openvpn/client-scripts/` in the compose
  setup; `TD_CLIENT_SCRIPTS_DIR` changes it). A new file does nothing until it is switched on.
- **Only files ending in `.sh` are scripts.** Helper files and tokens can be next to them: the script
  starts in that folder, so `$(cat token)` works. They must be readable for everyone (`chmod 644`).
- **When it runs**: online, offline or both; for every client, all clients of some servers, or
  chosen clients. A script runs on the node it is on, for clients of any node.
- **Test** really runs it, with an example client or a real one, also while it is switched off.
- The last 50 runs of each script are kept, with what it printed. They name clients, so they also
  follow [how long the connection history is kept](#traffic-history).

A script gets its values as variables. All of them are always set; what is not known is empty:

| Variable | |
|---|---|
| `$TD_EVENT` | `online` or `offline` |
| `$TD_CLIENT`, `$TD_DISPLAY_NAME`, `$TD_CLIENT_EMAIL` | the client's name, its display name (else its name), its email address |
| `$TD_OWNER`, `$TD_DEVICE` | the person or place, and the device, it belongs to |
| `$TD_SERVER_ID`, `$TD_SERVER_NAME`, `$TD_SERVER_TYPE` | the server; the type is `openvpn`, `wireguard` or `amneziawg` |
| `$TD_VPN_ADDRESS`, `$TD_REAL_ADDRESS` | its address in the VPN, and the one it connects from |
| `$TD_CONNECTED_AT` | when it came online, like `2027-01-15T08:00:00Z` |
| `$TD_SESSION` | the same text for "online" and the "offline" after it, e.g. to close the right ticket |
| `$TD_DISCONNECTED_AT`, `$TD_DURATION_SECONDS`, `$TD_BYTES_UPLOADED`, `$TD_BYTES_DOWNLOADED` | offline only; upload and download as the client sees them |
| `$TD_TEST` | `1` when it was started with *Test* |

```bash
#!/bin/bash
if [ "$TD_CLIENT" = "my-phone" ] && [ "$TD_EVENT" = "online" ]; then
  curl -fsS -m 10 -X POST http://192.168.1.10:8123/api/webhook/vpn-client
fi
```

Put variables in double quotes: a display name can have spaces and other characters in it.

**Good to know**

- Online and offline mean the same as for the [messages](#client-online--offline): a quick reconnect
  stays quiet (*Offline after*), WireGuard's "offline" comes some minutes late, and the first check
  after the web process starts only learns who is connected.
- A script informs; it cannot refuse a client. When it fails, the client stays connected, and the
  Scripts page shows the error.
- Its runs come one after the other, so "offline" cannot overtake "online". It is stopped after 30 seconds.
- **What it may do**: it runs in the agent's container as `nobody`, without root rights and without
  the agent's settings, so it cannot read the keys or change the VPN. It does share the VPN's network:
  it reaches what the vpn container reaches.
- **Who may write it**: with `TD_SCRIPTS=on`, whoever gets into an admin account can run commands as
  that user. Leave it `off` if you do not need it; switching scripts on and off works without it.
  Viewers do not see scripts. Every change is in the audit log.
- Do not mount the Docker socket or the host's root folder into these containers.
- The scripts are in the node's part of a [backup](#backup-and-restore) when they are in the default folder.

## Admin area

**Admin** at the bottom of the menu (or at the top of a server's pages; under *More* on a phone)
opens the Admin area: **Admins**, **Servers** (*Add a server*), **Nodes**, **Backups**,
**Notifications** (email, Telegram, online / offline messages), **[Scripts](#client-scripts)** and the **Audit log**. Your name
just below it opens **My account** (password, theme, log out).

### New releases

Once a day trapdoor asks GitHub for its latest release. When that is newer than what runs, the
Admin pages show it with a link to the release notes, and a dot marks *Admin* in the menu. *Hide*
puts the notice away until the next release; read-only accounts do not see it.

- The request (`https://api.github.com/repos/shuricksumy/trapdoor/releases/latest`) carries no
  version, address or other detail of your setup. Nothing is downloaded or installed: you
  update when you want to, with `docker compose pull && docker compose up -d`. If `TD_IMAGE` in
  `.env` names a version (e.g. `:0.17.1`), change it first. Other machines' nodes are updated there.
- Off: Admin → Notifications → *New releases*, or `TD_UPDATE_CHECK=off` for the web service, which
  also prevents the first request.
- An image of the main branch (`:latest` between two releases) compares by date: a release counts
  as newer when it came out after the image's code.

### Accounts and the audit log

**Audit log** (admins only): every change, sign-in and failed sign-in, with who, how they signed
in (password, single sign-on, API token), from which address, on which server and what. Filter by
period, person, kind (sign-ins, clients, access rules, limits, servers, backups, accounts, tools…)
and text; pages of 15 / 25 / 50 / 100; *Export CSV*. Kept for two years in the database, and
written to the log as before (`audit action=… target=… by=…`).

**Admins** lists every account: its role (admin or read-only), how it signs in (password or
single sign-on), its last sign-in (when, from where, how) and its open sessions. From there:
add a local account, change a role, turn an account off or on (turning off ends its sessions),
set a new password (also a local one for a single sign-on account, for when the sign-on is
down), log it out everywhere, delete it. You cannot turn off or delete your own account, and the
last admin that is turned on cannot be made read-only, turned off or deleted. A read-only account
sees My account, Servers, Nodes and Notifications.

**What a read-only account sees.** Every page except Tools (they run on the server's network), with
a banner at the top. Buttons that change something (New client, Edit, Save, Restart, Add rule,
the access switches and so on) are hidden, and settings forms are shown but cannot be changed.
Profiles, WireGuard configs and backup files cannot be downloaded; CSV exports still work. The
API enforces the same: a read-only account may only read (`GET`), apart from signing out and
changing its own password, and gets 403 for the downloads above.

## Admin login and security

Create admins with the CLI (`trapdoor user add <name>`, also `passwd`, `del`, `list`); the
password comes from stdin or `TD_ADMIN_PASSWORD`.

- Passwords: PBKDF2-SHA256, 600 000 iterations, at least 10 characters
- Session cookie `td_session`: random 256-bit token, stored only as a SHA-256 hash; `HttpOnly`,
  `SameSite=Strict`, `Secure` (set `TD_COOKIE_SECURE=false` only for plain-HTTP testing)
- Logged out after `TD_SESSION_IDLE` (default 12h) of inactivity, and after 7 days at most;
  changing a password logs out all sessions of that user
- Failed logins throttled: 10 per IP and 30 per username per 15 minutes; unknown usernames take
  as long as wrong passwords
- Requests that change something are refused when they come from another site (CSRF)
- The web UI refuses to be shown in an iframe (`X-Frame-Options: DENY`, CSP
  `frame-ancestors 'none'`). To show it in a dashboard, name that dashboard's origin in
  `TD_FRAME_ANCESTORS` (comma-separated, e.g. `https://admin.example.com`): only those sites
  may frame it, and `X-Frame-Options` is left out. With both on one domain
  (`admin.example.com`, `vpn.example.com`) the login works inside the frame.
- Behind a reverse proxy set `TD_TRUSTED_PROXIES` so the real client IP is used
- `TD_PASSWORD_LOGIN_FROM` (comma-separated networks or addresses, e.g.
  `10.8.0.0/24,192.168.1.0/24`): the password login works only from there; from anywhere else
  it is refused and the login page shows only *Sign in with Authelia*. Sign-in with OIDC, the
  API token and the `trapdoor user` commands are not affected. The address is the client's
  as trapdoor sees it after `TD_TRUSTED_PROXIES`: behind Cloudflare that is a Cloudflare
  address (so the password is refused from the internet), and a VPN client reaches the
  password only when it gets to trapdoor directly (e.g. the VPN's DNS points the name at the
  proxy's internal address)
- Accounts are **admins** or **viewers**. A viewer sees every page but changes nothing (the API
  refuses it), runs no tools and downloads no keys (client profiles and configs, backups). The
  texts a key or password may be in (server.conf, the client template, own scripts, their earlier
  versions) are for admins only; the settings read from them are shown. A viewer can log out and
  change its own password. People signing in with Authelia get their own
  account, its role from their groups (`TD_OIDC_GROUPS`, `TD_OIDC_VIEWER_GROUPS`). There is always
  at least one enabled admin: the last one cannot be demoted, disabled or deleted.
- `trapdoor user list` shows every account with its role and where it comes from (`local` or
  `oidc`).
- Every change is logged as `audit action=... target=... by=<user>`
- Strict Content-Security-Policy, no CDN: the UI and its fonts are served by trapdoor itself

### Sign in with Authelia (OIDC)

Admins can sign in with Authelia (or another OpenID Connect provider) next to the password, as
the local admin, when they are in an allowed group (`TD_OIDC_GROUPS`, default `admin`). The
password stays for when Authelia is down and can be limited to your networks
(`TD_PASSWORD_LOGIN_FROM`). Step by step, with Authelia behind Cloudflare and what to do when
it does not work: [oidc.md](oidc.md).

The pieces are separated so that the part facing the browser has no privileges:

```
[ Browser ] → [ web ] ──unix socket / HTTP──▶ [ agent ] → OpenVPN, PKI, firewall
              users, history, UI              privileged, runs next to OpenVPN
```

| Docker service | Runs as | Privileges | Purpose |
|---|---|---|---|
| `openvpn` | root | `NET_ADMIN`, `/dev/net/tun` | the OpenVPN server, NAT, access rules |
| `agent` | root | none; shares `openvpn`'s network | PKI, profiles, config, sessions via the management interface on 127.0.0.1 |
| `web` | uid 10001 | none, read-only filesystem | UI + API, database in a volume |

Web and agent talk over a unix socket on a shared volume, so the agent has no network port,
and OpenVPN's management interface is never published.
