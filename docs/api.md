# HTTP API

Everything the web UI does goes through the web API, so it can be scripted too.

## Web API

Log in like the browser does (`POST /api/v1/auth/login` sets the session cookie), or set
`TD_WEB_API_TOKEN` and send `Authorization: Bearer <token>`. Errors are JSON
`{"error": "..."}`.

Everything that belongs to one VPN server is under `/api/v1/servers/{server}/`, where
`{server}` is the server's id from `/api/v1/status` (`openvpn` for the first OpenVPN
server). Below, `…` stands for that prefix.

| Method | Path | Result |
|---|---|---|
| POST | `/api/v1/auth/login` | `{"username","password"}` → sets the session cookie |
| POST | `/api/v1/auth/logout` | 204 |
| GET | `/api/v1/auth/me` | `{"username","method":"session\|token","role":"admin\|viewer","via":"password\|oidc","source":"local\|oidc"}`; a viewer gets 403 for every change, for client profiles / configs and backup files, and for the client template and earlier versions of files; `raw` of `…/server/config` and `up` / `down` of `…/scripts` are empty for it |
| POST | `/api/v1/auth/password` | `{"current_password","new_password"}` → 204, logs out everywhere |
| GET | `/api/v1/status` | web version, agent reachability, `agent.servers` (id, type, name, PKI and OpenVPN state); `agent.vpn_silent_since` (also per node in `agent.hosts`) only when the VPN container stopped applying changes: its last sign of life |
| GET | `…/sessions` | live sessions (from the agent) |
| GET | `…/attempts` | OpenVPN: refused connection attempts and reconnect loops: `?days=` (1 to 90, default 7) → `{"failed":[{"kind","name","ip","detail","count","first","last"}],"loops":[{"name","count","ips","first","last"}],"refused":[{"name","label","kind","detail","ip","count","last","revoked"}],"agent_old"}`. `refused`: clients whose attempts in the last 24 hours were all refused (at least two since they last connected). `kind`: `login` has the detail `missing` when the profile sent no password. `kind`: `login`, `revoked`, `expired`, `cert`, `key`, `timeout`, `junk`, `cipher` (detail: the client's ciphers), `tls` (detail: OpenSSL's reason), `duplicate` (a second device with the same profile), `source` (detail: the address it sent from), `rejected` (the server's own settings; detail: `disable`, `client-connect`, `tls-verify`, `remote-cert-eku`, `remote-cert-ku`, `remote-cert-tls`, `verify-x509-name`, `options`, or empty); `loops` covers the last 24 hours; `agent_old`: the node's version does not report attempts |
| GET, POST, DELETE | `…/emergency` | OpenVPN: [emergency access](guide.md#emergency-access-for-an-old-device). GET → `{"available","reason","active":{"client","since","until","state":"starting\|waiting\|connected\|error","error","address","fixed","allow_revoked","from":[…],"clock","refused","connected_since","real_address"}}` (`active` null = off; `clock`: the date an expired certificate is checked against; `refused`: why the last attempt failed even so). POST (admins) `{"client","minutes" (5 to 10080),"address" (optional, IPv4),"allow_revoked"}`: turns it on, or sets the time anew for the same client; 409 when it is on for another client, the client is connected, or it is revoked and `allow_revoked` is not set. DELETE (admins) ends it. The servers in `/api/v1/status` and `/api/v1/servers` have the same object as `emergency` while it is on, and its sessions have `"emergency":true` |
| GET | `…/check/{name}` | Check this client: `?target=` (an IPv4 address it should reach, optional) and `port=` (TCP; needs `target`) → `{"name","target","status":"ok\|warn\|bad","answer","steps":[{"title","status":"ok\|warn\|bad\|info","text","fix":{"label","path"}}]}`. With a target the server pings it (or opens the port) |
| GET | `…/stats` | traffic report (below) |
| GET | `…/stats.csv` | same, as CSV: period, name, upload, download, estimated |
| GET | `…/history/sessions` | recorded sessions, newest first (`limit`, default 100) |
| GET, POST | `…/certs` | list / issue certificates (same bodies as the agent API) |
| POST | `…/certs/renew` | bulk renew: `{"names":[…],"validity_days":…}` → result per name |
| GET, DELETE | `…/certs/{name}` | get / delete |
| POST | `…/certs/{name}/revoke`, `/unrevoke`, `/renew` | |
| GET | `…/certs/{name}/ovpn` | download the `.ovpn` profile; `?for=linux`: as `<name>.conf` for `openvpn-client@<name>`, with the password file's path in the `auth-user-pass` line |
| PUT | `…/certs/{name}/notes` | display name: `{"notes"}` (empty removes it) |
| DELETE | `…/certs/{name}/sessions`, `…/sessions/{client_id}` | disconnect |
| GET | `…/network` | VPN subnet, topology, server routes, `dco` (OpenVPN runs with data channel offload and routes each client's LAN itself), static addresses in use |
| GET, PUT | `…/certs/{name}/network` | `{"static_ip","full_tunnel","routes":[cidr],"lan":[cidr]}`: the client's own settings; response adds `warnings` and `named` (`[{"name","as":"route"\|"lan"}]`, the named networks it is part of) |
| GET | `…/network/clients` | every client's network: `[{"name", …client network}]` (own routes, `named`, `warnings`) |
| GET | `…/named-networks` | `{"networks":[{"name","description","networks":[cidr],"via","clients":[name]}],"warnings"}` |
| PUT, DELETE | `…/named-networks/{name}` | save (body: a network; `name` in the body renames it) or remove a named network; rewrites the ccd files of its clients; answers like GET (409 for a used name, 404 for an unknown one) |
| GET, PUT | `…/certs/{name}/auth` | 2FA status / change: `{"totp":"enable\|reset\|disable","static_password":"…","remove_static":true}`; a new key's secret and `otpauth://` URI are returned once |
| GET, PUT | `…/server/config` | server.conf as `raw` + `settings`; save with `{"base_version", "raw"\|"settings"}` (422 with `problems`, 409 if changed). `settings.proto` is `udp`, `tcp`, `udp6`, `tcp6` or `udp+tcp` (both on one port; only when `udp_tcp_supported`, OpenVPN 2.7+); `settings.sockets`: hand-written `local` lines, which the form leaves alone; `settings.split_dns`: domains clients resolve only through `settings.dns` (`push "dns …"`), `settings.dns_lines`: hand-written `dns` lines, left alone |
| POST | `…/server/config/check` | dry run: resulting `raw` + `problems` |
| POST | `…/server/restart` | `{"rollback":true}` → `{"ok","seconds","rolled_back","error"}` |
| GET | `…/server/backups`, `…/server/backups/{name}` | earlier versions |
| GET, PUT | `…/client-template` | `client-template.txt` (start of every `.ovpn`) as `raw`, `version`, `problems`; save with `{"base_version", "raw"}` (422 with `problems`, 409 if changed). Used by the next profile download, no restart |
| POST | `…/client-template/check` | dry run: `raw` + `problems` |
| GET | `…/client-template/backups`, `…/client-template/backups/{name}` | earlier versions |
| GET, POST | `…/setup` | setup status / run the setup (see the agent API) |
| GET, PUT | `…/firewall` | access rules |
| POST | `…/firewall/addresses` | `{"names":[…]}` → fixed VPN addresses for these clients |
| GET, POST | `…/peers` | WireGuard clients: list / add (body as the agent's) |
| POST | `…/peers/bulk` | add several clients |
| GET, PUT | `…/settings` | WireGuard server settings and client defaults |
| GET, PUT, DELETE | `…/peers/{name}` | get / `{"disabled"?,"lan"?,"address"?,"psk"?,"settings"?:{notes,dns,allowed_ips,mtu,keepalive,expires_at}}` / delete |
| GET, PUT | `…/scripts` | presets and own scripts: `{"dns_redirect","block_dot","isolate","up","down"}`; GET adds `editable` (`TD_SCRIPTS=on`), `supported`, `iface`, `files`, `state` (`ok`, `error` + `message`, `pending`, `inactive`); PUT 403 when `up` / `down` change on a node without `TD_SCRIPTS=on` |
| GET, PUT | `…/cert-defaults` | OpenVPN: `{"validity_days"}` for new and renewed client certificates when a request has none (0 = 825 days); kept as `EASYRSA_CERT_EXPIRE` in `<pki>/vars` |
| GET | `…/pki/settings` | OpenVPN certificate settings from `<pki>/vars`: `{"settings","defaults","in_file","file","exists","problems","unused","has_ca","ca_name","ca_not_after"}`; `settings` and the others are `{"ca_days","cert_days","crl_days","dn":"cn_only"\|"org","country","province","city","org","ou","email"}` |
| PUT | `…/pki/settings` | the same object as `settings`; 0 / empty = the default. `ca_days` is kept once the CA exists. Renews the CRL with the new lifetime; returns as GET |
| GET | `…/peers/{name}/conf` | download the client's WireGuard configuration |

### Servers, settings and the rest

Adding and removing servers, backups, sign-in, limits, notifications and nodes. Paths are
given in full.

| Method | Path | Result |
|---|---|---|
| POST | `/api/v1/servers` | add an OpenVPN, WireGuard or AmneziaWG server (body as the agent's `POST /v1/servers`, plus `"host"`: the machine, empty for this one) |
| DELETE | `/api/v1/servers/{server}` | remove a WireGuard / AmneziaWG server and its interface, or an added OpenVPN server; what was set for its clients (email addresses, notes, messages, limits, owners) is forgotten, the history stays |
| POST | `/api/v1/servers/{server}/backup` | `{"passphrase"}` → one server's backup (its files and traffic history) |
| POST | `/api/v1/servers/restore` | form upload: `file`, `passphrase`, `host` (empty: this machine), `replace` (`1`) → 201 the restored server; 409 when its id or port is taken |
| POST | `/api/v1/backup` | `{"passphrase"}` → a backup file (`.tdbackup` encrypted, or `.tar.gz` without a passphrase); see the guide |
| GET, PUT | `/api/v1/email` | email settings: `{"enabled","host","port","security":"starttls\|tls\|none","username","password","from","insecure_skip_verify","admins":[…],"notify":{"backup_failed","node_down","cert_expiry","usage_limit","reconnects","blocked"}}`; GET never returns the password (`password_set`) and adds `last` (the last email's outcome); PUT with an empty password keeps it, `clear_password` removes it |
| POST | `/api/v1/email/test` | `{"to"}` (optional, default: the admins) → a test email; 502 with the SMTP error |
| GET | `/api/v1/servers/{server}/history/uptime` | `?from=YYYY-MM-DD&to=YYYY-MM-DD` (both days included; by hour up to 3 days, by day beyond, at most 4 years), `?range=24h\|7d` (by hour), `?range=30d` (by day) or `?month=YYYY-MM` (a calendar month by day) → `{"from","to","step","starts":[…],"clients":[{"name","online","last_seen","sessions","online_seconds","buckets":[seconds per step]}],"server":[seconds the server was up per step],"server_seconds","tracked"}` (`tracked`: when the server's record begins; before it, unknown) |
| GET | `/api/v1/servers/{server}/history/client/{name}` | what is recorded about one client → `{"first_seen","last_seen","sessions","total":{"upload","download"},"addresses":[{"ip","sessions","last"}],"device","refused":[…]}`: the internet addresses it used (at most 10, latest first), the app and platform at its last connect and its failed attempts of the last 30 days (both OpenVPN) |
| GET | `/api/v1/servers/{server}/client-info` | clients with a note or marked always on → `{"<name>":{"note","always_on"}}` |
| PUT | `/api/v1/servers/{server}/client-info/{name}` | `{"note":"…"}` (at most 2000 characters, `""` removes it) and / or `{"always_on":true}`; what is left out stays → `{"note","always_on"}`; audited |
| GET | `/api/v1/owners` | people, places and devices with the connections of every server → `{"nodes":[{"host","name","machine","description","error"}],"servers":[{"id","name","type","host","purpose","stopped","error"}],"owners":[{"id","kind","name","email","note","created_at","clients":[…]}],"devices":[{"id","name","comment","owner_id","created_at","clients":[…]}],"free":[…]}` (`host` `""`: the web UI's own node; an owner's `clients` include those on their devices); a connection: `{"server","name","label","state","device","online","since","last_seen","always_on","own_key","email","upload","download","tried":{"ip","count","last"}}` (`tried`: a blocked OpenVPN client that tried to connect in the last 24 hours) (bytes this month; `state`: `ok`, `ended`, `off` (revoked or disabled), `missing` (its server does not have it) or `unknown` (its server does not answer)); `free` are on no device and belong to nobody |
| POST | `/api/v1/owners` | `{"kind":"person\|place","name","email","note"}` → 201; 409 when the name is taken |
| PUT, DELETE | `/api/v1/owners/{id}` | change what the body has; deleting keeps the clients, and the devices, which then belong to nobody |
| POST | `/api/v1/owners/{id}/clients` | `{"add":[{"server","name"}],"remove":[…],"always_on":true}` → 204; adding takes a client from its former owner or device, `always_on` marks the added ones |
| POST | `/api/v1/owners/{id}/send` | `{"email","clients":[{"server","name"}],"note"}` → one email with these profiles and configs (at most 20, all its own); `email` is kept, empty: the stored one |
| POST | `/api/v1/devices` | `{"name","comment","owner_id"}` → 201; `owner_id` 0 or left out: nobody's |
| PUT, DELETE | `/api/v1/devices/{id}` | change what the body has; deleting leaves the clients with the device's owner |
| POST | `/api/v1/devices/{id}/clients` | like `/owners/{id}/clients`, for the clients on this device |
| POST | `/api/v1/devices/{id}/block` | revokes (OpenVPN) or disables (WireGuard, AmneziaWG) every connection on it and disconnects them → `{"results":[{"server","name","label","blocked","already","error"}]}`; `already`: it was blocked before; `error` with `blocked` false: why it still works, with `blocked` true: why it may still be connected. 409 without connections. Repeat it for what failed; unblock with `…/certs/{name}/unrevoke` or `PUT …/peers/{name}` `{"disabled":false}` |
| GET, PUT | `/api/v1/node-descriptions` | what the nodes are for; PUT `{"node","description"}` (`node` `""`: the web UI's own; one line, at most 80 characters, `""` removes it) |
| GET | `/api/v1/map` | nodes and clients on the map → `{"geo":{…},"nodes":[{"host","name","description","error","hidden","spot"}],"clients":[{"server","name","label","host","device":{"id","name"},"owner":{"id","kind","name"},"online","expected","since","last_seen","spot"}],"unplaced":[…]}`; `spot`: `{"lat","lon","place","source":"ip\|set"}`; `expected`: offline is a problem; `tried` as in `/owners`: then `spot` is where it tried from; `unplaced`: online but not on the map, `why`: `local`, `unknown` or `off` |
| GET | `/api/v1/places?days=30&…` | where clients were connected from, by IP address: `&server=ID&name=NAME`, `&device=ID` or `&owner=ID`; `days` 0: ever → `{"geo":{…},"nodes":[…],"places":[{"spot","hosts":["",…],"clients":[{"server","name"}],"addresses":[…],"more_addresses","sessions","seconds","first","last","online","online_hosts"}],"unplaced":{"local":2,"unknown":1}}`, the latest first; at most 5 addresses each; `unplaced`: connections. No places until the location file is ready |
| GET, PUT | `/api/v1/geo` | locations by IP address: `{"enabled","ready","downloading","month","error"}`; PUT `{"enabled"}`: `true` downloads the file in the background (again after an error), `false` deletes it |
| GET, PUT | `/api/v1/locations` | what was set: `[{"kind":"node\|owner\|device","item","mode":"set\|hidden","lat","lon","name"}]` (`item`: a node's name, `""` the web UI's own, or an id); PUT one → 204, `"mode":"ip"` removes it |
| GET | `/api/v1/servers/{server}/owners` | whom this server's clients belong to → `{"<name>":{"id","kind","name","device":{"id","name"}}}` (`device` only when it is on one; `id` 0: the device belongs to nobody) |
| PUT | `/api/v1/servers/{server}/purpose` | `{"purpose"}` (one line, at most 80 characters, `""` removes it); also `purpose` in `GET /api/v1/servers` |
| GET | `/api/v1/servers/{server}/down` | always-on clients that have been offline for 5 minutes → `[{"name","label","since"}]` (no `since`: never connected); also `down` per server in `GET /api/v1/servers` |
| GET | `/api/v1/servers/{server}/history/events` | `?from&to` (dates), `name`, `always=1` (only clients marked always on), `quiet=1` (fold reconnects within the online / offline quiet time), `offset`, `limit` (≤ 1000) → `{"total","events":[{"time","name","up","from","lasted","merged"}]}`, newest first |
| GET | `/api/v1/servers/{server}/history/events.csv` | the same, all of it, oldest first: `time,client,event,from,was_up_seconds,quick_reconnects` |
| GET | `/api/v1/admins` | admins only → every account: `[{"id","username","role","source","has_password","disabled","last_login_at","last_login_ip","last_login_via","sessions","you"}]` |
| POST | `/api/v1/admins` | `{"username","password","role"}` → 201 a local account; 409 when the name is taken |
| PUT | `/api/v1/admins/{name}` | `{"role"?,"disabled"?}` → the list; 409 for your own account (turning off) or when no admin would be left |
| POST | `/api/v1/admins/{name}/password` | `{"password"}` → 204; the account is logged out everywhere |
| POST | `/api/v1/admins/{name}/logout` | → `{"ended"}` sessions |
| DELETE | `/api/v1/admins/{name}` | 204; not your own account, not the last admin |
| GET | `/api/v1/audit` | admins only; `?from&to` (YYYY-MM-DD, both included), `user`, `action` (an action or its group, e.g. `cert`, `login`), `q` (search), `offset`, `limit` (≤ 1000) → `{"total","entries":[{"id","time","username","via","ip","action","server","target"}],"users"}`, newest first |
| GET | `/api/v1/audit.csv` | the same, all of it, oldest first: `time,user,via,address,action,server,target` |
| GET | `/api/v1/auth/methods` | no login needed → `{"password":true,"oidc":"<button name>"}` (`oidc` only when set up) |
| GET | `/api/v1/auth/oidc` | no login needed: to the OIDC provider (sets the one-time state cookie) |
| GET | `/api/v1/auth/oidc/callback` | the provider's answer (`code`, `state`) → session cookie and `/`, or `/login?error=…` |
| GET | `/api/v1/servers/{server}/limits` | → `{"default":{limit},"own_default":{set},"clients":[{"name","own":{set},"limit":{limit},"used","period_start","period_end","reset_at","state":"full\|capped\|slowed\|blocked","speed":{"down","up","block"}}],"shaping":{agent state},"shaping_error"}`; a limit is `{"down","up"` (kbit/s, 0 = unlimited)`,"quota_mb"` (0 = none)`,"period":"day\|week\|month","slow_down","slow_up","block","priority":"high\|normal\|low"}`; in a set, `null` follows the default; also `"server"` (its settings) and `"traffic":{"hour","day","month","month_in_out","cost","projected"}`, and per client `"cost"` and `"month":{"in","out"}` |
| PUT | `/api/v1/servers/{server}/limits/default` | the server's defaults (a set) → as GET, applied |
| PUT | `/api/v1/servers/{server}/limits/clients/{name}` | a client's own values (a set; all `null`: the defaults) → as GET, applied |
| PUT | `/api/v1/servers/{server}/limits/server` | `{"link_down","link_up"` (kbit/s, 0 = no priorities)`,"alarm_hour_mb","alarm_day_mb","alarm_month_mb"` (0 = none)`,"price_in","price_out"` (per GB)`,"currency"}` → as GET, applied |
| GET | `/api/v1/servers/{server}/cost` | → `{"priced","currency","price_in","price_out","month":{"in","out"},"cost","projected"}` (this month; the Overview page) |
| POST | `/api/v1/servers/{server}/limits/clients/{name}/reset` | usage counts from zero for the rest of the period → as GET, applied |
| POST | `/api/v1/servers/{server}/tools/{tool}` | `ping`, `traceroute`, `route`, `dns`, `tcp` or `http`, run in the server's network: `{"target","count","ports","kind","server","url"}` (as the tool needs) → `{"tool","ok","summary","output","truncated","duration_ms"}`; 400 for a bad target, 409 while another tool runs on the node |
| GET, PUT | `/api/v1/telegram` | Telegram settings: `{"enabled","token","chats":[…],"notify":{"backup_failed","node_down","cert_expiry","usage_limit","reconnects","blocked"}}`; GET never returns the token (`token_set`) and adds `last`; PUT with an empty token keeps it, `clear_token` removes it |
| POST | `/api/v1/telegram/test` | `{"chat"}` (optional, default: the chats) → a test message; 502 with Telegram's error |
| GET | `/api/v1/client-scripts` | [client scripts](guide.md#client-scripts) of every node (admins only): `[{"node" ("" = the web UI's own),"error","dir","editable","user","scripts":[{"name","content","version","modified","problem","missing","rule","runs"}]}]` |
| PUT, DELETE | `/api/v1/client-scripts/{node}/{name}` | `{"content","version"}` (the version that was edited, `""` for a new one; 409 when it changed, 422 for a syntax error, 403 without `TD_SCRIPTS=on`); `{node}` is `-` for the web UI's own |
| PUT | `/api/v1/client-scripts/{node}/{name}/rule` | `{"on","online","offline","servers":["wg0"],"clients":["wg0/anna"]}`; both lists empty: every client |
| POST | `/api/v1/client-scripts/{node}/{name}/test` | `{"event":"online\|offline\|test","server","client"}` (all optional) → `{"ok","exit_code","error","output","truncated","millis"}` |
| GET, PUT | `/api/v1/presence` | where clients' online / offline messages go: `{"email","chat","grace_minutes"}` (one address, one chat; empty: none) |
| GET | `/api/v1/servers/{server}/notify` | clients with online / offline messages on: `{"<client>": true}` |
| PUT | `/api/v1/servers/{server}/notify/{name}` | `{"on"}` |
| GET | `/api/v1/servers/{server}/emails` | the clients' addresses: `{"<client>": "<email>"}` |
| PUT | `/api/v1/servers/{server}/emails/{name}` | `{"email"}` (empty: forget it) |
| POST | `/api/v1/servers/{server}/emails/{name}/send` | `{"email","note","qr_gif"}` (all optional; email: another address, stored; qr_gif: base64 GIF attached) → emails the client's `.ovpn` / `.conf` with instructions |
| GET | `/api/v1/backups` | scheduled backups: `{"schedule","last","next","dir","encrypted","files":[{"name","size","time"}],"running"}`; 501 with `TD_BACKUP_DIR=-` |
| PUT | `/api/v1/backups/schedule` | `{"every":"off\|daily\|weekly","weekday":0-6,"hour":0-23,"keep":1-365,"servers":true}` |
| GET, PUT | `/api/v1/updates` | the daily look for a newer release: `{"enabled","available","current","checked","error","latest","update":{"version","url","published"}}`; PUT `{"enabled"}`, 409 with `TD_UPDATE_CHECK=off`. `/api/v1/status` has the same `update` when one is out |
| GET | `/api/v1/history/retention` | how long the connection history is kept: `{"days","oldest","older"}` (`days` 0 = forever; `older`: what `?days=N` would delete now, `{"sessions","hours","attempts"}`; without `days` the saved limit) |
| PUT | `/api/v1/history/retention` | `{"days":0-3650}`: saves and deletes what is older now → `{"days","deleted"}`; audited |
| POST | `/api/v1/backups/run` | back up now (answer: the run's `{"time","ok","error","files"}`); 409 while one runs |
| POST | `/api/v1/backups/files/{name}/check` | reads the file to its end, restores nothing: `{"passphrase"}` (empty: `TD_BACKUP_PASSPHRASE`) → `{"kind","created","hostname","version","encrypted","contents":[{"name","files","bytes","servers"}],"problems"}`; 400 for a wrong passphrase or a damaged file |
| POST | `/api/v1/backups/check` | the same for an uploaded file: a form with `passphrase`, then `file` (2 GB at most) |
| GET, DELETE | `/api/v1/backups/files/{name}` | download / delete a file of the backup folder (only `trapdoor-all-…` / `trapdoor-server-…` names) |
| GET | `/api/v1/servers` | every server (with `container`, `host`) with `clients`, `connected`, `today_in`, `today_out` (bytes since midnight in `TD_TZ`), `hours` (bytes per hour since midnight, the current hour last), `expiring` (clients that end within `TD_EXPIRY_WARN_DAYS`), `server_cert_end` (OpenVPN: when the server certificate ends, if within 90 days), `loops` (OpenVPN: clients that kept reconnecting in the last 24 hours), `refused` (OpenVPN: clients that try to connect and are refused, as in `…/attempts`), `emergency` (while emergency access is on), `stopped`, `autostart` |
| GET | `/api/v1/traffic` | traffic of every server on every node: `?preset=today\|this_month\|last_month\|last_30_days\|this_year\|last_year` (default `this_month`) → `{"from","to","time_zone","step":"hour\|day","slots","total":{"upload","download"},"servers":{"<id>":{"upload","download","series":[bytes both ways per step]}}}` (`step`: hours for a single day; `slots`: steps in the whole day or month) |
| POST | `/api/v1/servers/{server}/start`, `…/stop` | start / stop a server (answer: its info, `note` when there is something to do, e.g. start OpenVPN with systemd) |
| PUT | `/api/v1/servers/{server}/autostart` | `{"autostart": true\|false}` |
| POST | `/api/v1/groups` | `{"name","main":"<server id>"}` makes a server group of an OpenVPN server → 201 `{"id"}`. In `GET /api/v1/servers` and `/status` the group is its main server, with `"group":{"id","name","servers":[{…server info,"main","remote","synced","synced_at","sync_error","still_accepts":["<revoked client>"],"config_error","restart_pending","restart_error","connected"}],"old_profiles":["<client>"],"own_files","outside_ca"}`; the other servers are only listed there, and its sessions (each with `"server"`), attempts and history are those of all of them |
| PUT, DELETE | `/api/v1/groups/{id}` | `{"name"}` renames it; DELETE undoes a group that has no other servers |
| POST | `/api/v1/groups/{id}/servers` | `{"server"` (an OpenVPN server that is not set up yet) or `"host","id","name"` (a new one)`,"public_host","public_port","port","subnet"}` → 201, as the setup's answer |
| GET | `/api/v1/groups/{id}/needs` | `?server=<id>`, or `?host=<node>&id=<id>` for a server that is still to be added: what the admin has to put on that node first → `{"custom","outside_ca","allowed","files":[{"directive","path","problem"}],"left_out":["<directive>"],"problem","outdated","ready"}`. `custom` and `outside_ca` are false for a group without own files; `allowed` is `TD_GROUP_CUSTOM_CONFIG=on` there. Nothing is changed |
| DELETE | `/api/v1/groups/{id}/servers/{server}` | stop it, delete its copy of the clients, and take its address out of the client template; `?force=1`: also when its node does not answer |
| POST | `/api/v1/groups/{id}/sync` | give every server the current clients now (it happens by itself) |
| GET | `/api/v1/nodes` | the other nodes: `[{"name","machine","url","version","hostname","containers","vpn_silent_since","error"}]` (asks each one); a node that connects by itself has `"connects":true`, no `url`, and `connected_since` or `last_seen`; `web_key`: the fingerprint of the web UI's key that the node checks (missing: it does not) |
| POST | `/api/v1/nodes` | add a node by hand: `{"name":"vps","url":"https://203.0.113.5:9443","token","fingerprint":"sha256:…"}`: connects once, then saves (same name: replaced); 400 when the agent does not answer, the token or the certificate is wrong |
| DELETE | `/api/v1/nodes/{name}` | forget a node (its servers keep running there) |
| POST | `/api/v1/nodes/tokens` | `{"name":"vps","hours":24}` (both optional; name empty: any) → 201 `{"token":"tdj_…","name","expires_at"}`, a one-time join token (shown once; at most 30 days) |
| GET | `/api/v1/nodes/key` | this web UI's own key: `{"fingerprint","created_at","previous":{"fingerprint","created_at"}}` (`previous` only while the key before is still accepted). The private key is never in an answer |
| POST | `/api/v1/nodes/key/replace` | make a new key and give it to the nodes that check the key → as above, with `"updated":["<node>"]` and `"failed":{"<node>":"<why>"}`; the key before stays valid; 409 while there is one before it already |
| DELETE | `/api/v1/nodes/key/previous` | stop accepting the key before; 404 when there is none |
| POST | `/api/v1/nodes/{name}/key` | make this node check the current key from its next connection on; 409 for a node before 0.26 |
| POST | `/api/v1/nodes/join` | **no login**: a node joins, `{"token","name","url","fingerprint","agent_token"}`; allowed with an unused join token (for that name), `TD_JOIN_SECRET`, or the fingerprint the node already has; the web UI connects back before it answers 201 (like `POST /api/v1/nodes`); 401 for an invalid, used or expired token |
| GET | `/api/v1/nodes/connect` | **no login**: a WebSocket from a node that connects by itself; its first message is the same as for `join`, without `url`, and the same proofs are allowed. With the header `X-Trapdoor-Web-Key: sha256:…` (the key the node expects) the web UI proves its key first, inside TLS, and `url` is allowed: the node then only joins. Only for agents |

`/api/v1/hosts` (GET, POST, DELETE) is the same as `/api/v1/nodes`, kept for scripts.

Servers on another node have the id `<node>.<id>` (e.g. `vps.wg0`) in every
`/api/v1/servers/{server}/…` path and in `agent.servers` of `/api/v1/status`, with `"host"`
set; `agent.hosts` lists the other nodes and whether they answer, `agent.machine` and
`agent.node` name the own node (`TD_MACHINE`, `TD_NODE_NAME`).

Calls are passed to the agent (404 for an unknown server); every change is logged as
`audit server=... action=... target=... by=<user>`.

Report parameters (`…/stats`, `…/stats.csv`): see [the guide](guide.md#traffic-history).

Example:

```
curl -H "Authorization: Bearer $TD_WEB_API_TOKEN" -H "Content-Type: application/json" \
  -d '{"name":"alice-phone"}' https://vpn-admin.example.com/api/v1/servers/openvpn/certs
curl -H "Authorization: Bearer $TD_WEB_API_TOKEN" -o alice-phone.ovpn \
  https://vpn-admin.example.com/api/v1/servers/openvpn/certs/alice-phone/ovpn
```

## Agent API (web → agent)

All `/v1/*` requests need the header `X-Trapdoor-Token: <TD_AGENT_TOKEN>`.
Errors are JSON `{"error": "..."}` with 400 / 401 / 404 / 409 / 503. Per-server calls are
under `/v1/servers/{server}/` (`…` below); an unknown server is 404.

| Method | Path | Body | Result |
|---|---|---|---|
| GET | `/healthz` | – | `{"status":"ok"}` (no token) |
| GET | `/v1/info` | – | version, hostname, `servers` (as `…/info`), `vpn_silent_since` (the VPN container stopped applying changes) |
| POST | `/v1/servers/{id}/start`, `/v1/servers/{id}/stop` | – | server info with `stopped`; restart of a stopped OpenVPN server: 409 |
| PUT | `/v1/servers/{id}/autostart` | `{"autostart"}` | server info |
| GET | `/v1/servers/{id}/backup` | – | tar of one server: `server.json`, then `state.json` (WireGuard) or `files/…` (OpenVPN; `pki/`, `ccd/` when elsewhere) |
| POST | `/v1/servers/restore[?replace=1]` | that tar | 201 server info; 409 for a used id or port |
| GET | `/v1/backup` | – | tar of the agent's directories (`openvpn/`, `wireguard/`, `amneziawg/`, and `pki/`, `ccd/`, `openvpn-servers/` when they are elsewhere) |
| GET | `…/info` | – | id, type, name, dirs, `pki_ready`, CA, OpenVPN version; `crls`: each CRL of `crl-verify` (`path`, `issuer`, `this_update`, `next_update`, `own`, `error`) |
| GET | `…/setup` | – | `needed`, `has_pki`, defaults (with `pki`: the settings from `<pki>/vars` or the built-in ones), container-fixed port/proto |
| GET / PUT | `…/firewall` | access rules `{enabled, default, rules[]}` | rules, generated iptables text, `applied`, warnings, `client_to_client` (OpenVPN passes traffic between clients itself) |
| POST | `…/firewall/addresses` | `{"names":[...]}` | gives clients fixed VPN addresses |
| GET / PUT | `…/shaping` | speeds now `{"default":{"down","up","prio"},"clients":{"name":{"down","up","block","prio"}},"link_down","link_up"}` (kbit/s, 0 = unlimited; `prio` `high` / `low` / empty, with a link speed) | the speeds, generated `tc` script, `addresses` matched, `applied`, `waiting` (interface down), `error`; 409 with `TD_FIREWALL=off` |
| POST | `…/setup` | wizard answers (`public_host`, `port`, `proto`, `subnet`, `dns`, `tls`, …, `pki` (certificate settings, written to `<pki>/vars`), `server_cert_days`) | creates PKI, keys, `server.conf`; 409 when it exists; 400 when a certificate would outlive a new CA |
| GET, PUT | `…/pki/settings` | PUT: certificate settings | `<pki>/vars` as the web API's `…/pki/settings`; PUT: 409 without a CA, 400 for invalid values |
| GET | `…/certs` | – | all entries (history included; `current` marks the newest per name) |
| POST | `…/certs` | `{"name","kind"?,"passphrase"?,"validity_days"?,"notes"?}` | 201 cert (`notes`: display name) |
| GET | `…/certs/{name}` | – | current cert |
| POST | `…/certs/{name}/revoke` | – | cert |
| POST | `…/certs/{name}/unrevoke` | – | cert |
| POST | `…/certs/{name}/renew` | `{"validity_days"?}` | new cert (same key; old one revoked as superseded) |
| DELETE | `…/certs/{name}` | – | 204; revokes and deletes key material, stays in CRL |
| GET | `…/certs/{name}/ovpn` | – | `.ovpn` profile (409 unless the cert is valid) |
| PUT | `…/certs/{name}/notes` | `{"notes"}` | cert; sets the display name (`#TD_NOTE:` in the ccd file, empty removes it) |
| POST | `…/crl` | – | 204; regenerates `crl.pem` |
| GET | `…/sessions` | – | connected clients + server traffic counters |
| GET, POST, DELETE | `…/emergency` | as in the web API | emergency access; the agent writes `trapdoor-emergency/` in the server's directory, the vpn container runs it |
| GET | `…/connlog` | – | connection attempts in the log lines OpenVPN still remembers: `{"events":[{"time","kind","name","address","detail"}]}`; `kind` as in the web API's `…/attempts`, or `connect` (detail: the device's OpenVPN, platform and app) or `lost` (the server dropped it: no keepalive answer) |
| DELETE | `…/sessions/{client_id}` | – | 204; disconnects one session |
| DELETE | `…/certs/{name}/sessions` | – | `{"killed":n}`; disconnects all sessions of a name |

### WireGuard

| Method | Path | Body | Result |
|---|---|---|---|
| POST | `/v1/servers` | `{"type":"wireguard"\|"amneziawg","id":"wg0","name","port","public_host","public_port","subnet","dns":[…],"mtu","allowed_ips":[…],"keepalive"}`; AmneziaWG also `"awg_level":"2.0"\|"1.5"\|"3.1"` and optional `"obfuscation":{jc,jmin,jmax,s1…s4,h1…h4,i1…i5}` plus at 3.1 `header_protection_key,random_trailers,content_padding,disable_cookies,rekey_after_time,reject_after_time,rekey_timeout,keepalive_timeout` (only `i1`–`i5`: the rest is generated) | 201 server info (with `obfuscation`); 409 for a used id, port or overlapping subnet |
| POST | `/v1/servers` | `{"type":"openvpn","id":"ovpn-tcp","name","port":443,"proto":"udp"\|"tcp"}`: an OpenVPN server in `TD_OPENVPN_SERVERS_DIR/<id>/`, then set up with `…/setup` | 201 server info; 409 for a used id or port |
| POST | `/v1/servers/{id}/peers/bulk` | `{"prefix","count","psk",` + client settings`}` | 201 the new clients (`<prefix>-N`) |
| GET, PUT | `/v1/servers/{id}/settings` | `{"name","public_host","public_port","dns":[…],"allowed_ips":[…],"mtu","keepalive","psk","nat","subnet"}` | a WireGuard server's settings and client defaults; `nat` (default true) turns NAT for the subnet on or off, a PUT without it keeps it; `subnet` is read-only |
| DELETE | `/v1/servers/{id}` | – | 204; WireGuard: takes the interface down and deletes its files; added OpenVPN server: stops it and moves its directory to `.removed/` (the first server: 409) |
| GET | `…/peers` | – | clients with live state (`connected`, `endpoint`, `last_handshake`, bytes) |
| POST | `…/peers` | `{"name","address"?,"lan"?:[cidr],"public_key"?,"psk"?,"notes"?,"dns"?:[…],"allowed_ips"?:[…],"mtu"?,"keepalive"?,"expires_at"?}` (`notes`: display name; `expires_at`: RFC 3339; after it the client is off the interface and `"expired": true`) | 201 client (keys generated unless `public_key`, next free address; empty settings = the server's defaults) |
| GET, PUT, DELETE | `…/peers/{name}` | PUT: `{"disabled"?,"lan"?,"address"?,"psk"?,"settings"?}` (settings replace the client's own, empty = server defaults) | client / updated client / 204 |
| GET | `…/peers/{name}/conf` | – | the client's configuration file (409 while disabled) |
| GET | `…/sessions` | – | connected clients, as for OpenVPN (`DELETE …/sessions/{id}` is 409) |

Revoke and delete also disconnect the client right away (otherwise OpenVPN would only
notice at the next renegotiation, up to an hour later). Sessions need OpenVPN's management
interface: `management 127.0.0.1 2080` in `server.conf` (`TD_OPENVPN_MGMT`, optional
`TD_OPENVPN_MGMT_PASSWORD` for `pw-file` setups); 502 when it is unreachable.

Try it with a throw-away PKI:

```
export TD_AGENT_TOKEN=dev TD_PKI_DIR=/tmp/td/pki TD_CRL_COPIES=-
./bin/trapdoor init-pki
./bin/trapdoor agent &
curl -H "X-Trapdoor-Token: dev" -d '{"name":"alice"}' localhost:9090/v1/servers/openvpn/certs
```
