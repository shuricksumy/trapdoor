# CLAUDE.md

This file provides guidance to Claude Code (claude.ai/code) when working with code in this repository.

## What this is

trapdoor (formerly tunnelward) is a web UI for OpenVPN, WireGuard and AmneziaWG servers and the successor to openvpn-ui. It is one Go binary with two main parts:

- `agent`: privileged. It owns the PKI (native Go, easyrsa-3 compatible layout), `server.conf`, `ccd/`, OpenVPN control through the management interface, and the firewall rules.
- `web`: unprivileged. It handles admin users, the SQLite database (sessions and traffic history), the REST API, and the embedded Svelte UI.

Web talks to agent over HTTP with a shared token (`X-Trapdoor-Token`). In Docker that goes over a unix socket. The web part never touches OpenVPN files.

## Commands

```bash
make ui            # web/ (Svelte 5 + Vite) → internal/webui/dist, embedded by the next build
make build         # bin/trapdoor
make test          # go test ./...
make lint          # golangci-lint
cd web && npm run check   # svelte-check
cd web && npm test        # node --test: UI logic in src/**/*.test.js (also run by make ui)
sudo test/e2e/run.sh bin/trapdoor         # real OpenVPN server + clients, network namespace, iptables (needs openvpn, oathtool, iproute2)
test/docker/smoke.sh <image>                # the compose setup with a real VPN client
```

Run locally: `TD_AGENT_TOKEN=dev TD_OPENVPN_DIR=/tmp/td TD_CRL_COPIES=- TD_FIREWALL=off bin/trapdoor agent`, then in a second terminal `bin/trapdoor web` and `bin/trapdoor user add admin`.

## Layout

- `cmd/trapdoor`: subcommands `agent`, `web`, `user`, `init-pki`, `auth-verify` (OpenVPN 2FA hook), `health`, `version`.
- `internal/api`: request/response types shared by agent and web. It must not import other internal packages; other packages alias its types (e.g. `setup.Request = api.SetupRequest`).
- `internal/agent`: agent HTTP handlers. `Host` serves `/v1/info` and routes `/v1/servers/{id}/…` to each backend: OpenVPN `Server`s (the first, id `openvpn`, from the `TD_*` settings; more added at runtime in `TD_OPENVPN_SERVERS_DIR/<id>/` with their own PKI, management port and tun device `<id>`, `agent/ovpnservers.go`) and WireGuard servers; the web API mirrors it under `/api/v1/servers/{id}/…` and the UI prefixes per-server paths in `lib/api.js`. History rows are keyed by server id. `Server.PKI()` is nil until setup creates the PKI. `restartMu` serializes restarts and setup; `netMu` guards static address changes; `fwMu` guards firewall applies.
- `internal/pki`: CA, issue/revoke/renew, CRL, `index.txt`. `compat_test.go` runs against real easyrsa when `TD_EASYRSA_DIR` is set (CI does this). Certificate settings (lifetimes, `EASYRSA_DN` org fields) come from `<pki>/vars` (`vars.go`: parsed as data, never run; read at every issue / CRL); `agent/pkisettings.go` serves `…/pki/settings`, the setup writes it, `…/cert-defaults` is `EASYRSA_CERT_EXPIRE`.
- `internal/serverconf`: Parse/Apply keep every unrelated line of `server.conf`. Without a `topology` line the default follows the installed OpenVPN (`agent/ovpnversion.go`: net30 before 2.7, subnet from 2.7); the image runs OpenVPN 2.7 (Alpine 3.24). Check runs `openvpn --config X --version` plus value checks that OpenVPN itself only does at start. File writes keep backups and use a version for optimistic locking.
- `internal/setup`: wizard validation and rendering of `server.conf` / `client-template.txt`.
- `internal/ccd`, `internal/ccdnet`, `internal/clientauth`: per-client files. Network lines and 2FA lines (openvpn-ui format) share the same file and must not clobber each other.
- Scripts per server (`agent/scripts.go`, `GET/PUT …/scripts`): presets rendered to `<base>scripts-up.sh` / `-down.sh` (chain `TDH-<id>`), own scripts `<base>up.sh` / `down.sh` (UI-editable only with the agent's `TD_SCRIPTS=on`); `docker/vpn-entrypoint.sh` (`scripts_sync`) runs them while the interface in `<base>scripts.env` is up and answers in `<base>scripts.status`. `<base>` = `<dir>/trapdoor-` (OpenVPN) or `<dir>/<id>.` (WireGuard / AmneziaWG).
- `internal/firewall`: access rules rendered as an iptables-restore chain (`TD-FWD` for the first OpenVPN server on `tun+`, `TD-<id>` for every other server on its device `<id>`; applied through `agent/fwtarget.go`), jumped to from INPUT and FORWARD. `TD_FIREWALL=direct|file|off`; in file mode `docker/vpn-entrypoint.sh` (the `vpn` compose service) applies the rules and reports `ok|error <sha256>`.
- `internal/wg`: WireGuard keys (crypto/ecdh X25519), server/client config rendering, `wg show dump` parsing. `internal/agent/wireguard.go`: WireGuard servers (`<id>.json` state in `TD_WIREGUARD_DIR`, `.conf` rendered from it, applied with `wg syncconf`; `TD_WIREGUARD=direct|file|off`, file mode left to the VPN container like the firewall). Sessions are derived from handshakes; byte counters are per interface lifetime, so a session counts from its start. AmneziaWG servers are the same `WGServer` with `Type: amneziawg`: `awg`/`awg-quick`, `TD_AMNEZIAWG_DIR`, obfuscation from `internal/wg/awg.go` (generation and validation follow the limits in the AmneziaWG docs). The image builds `amneziawg-go` and `amneziawg-tools` at pinned tags (Dockerfile ARGs).
- `internal/backup`: backup files (tar.gz, optional chunked AES-GCM with a PBKDF2 key) and safe extraction; the agent streams `GET /v1/backup`, the web part adds the database and other hosts (`web/backup.go`), `cmd/trapdoor/restore.go` restores. Scheduled backups: `web/schedule.go` (schedule and last run in the `settings` table, files in `TD_BACKUP_DIR`, `TD_BACKUP_PASSPHRASE`). Email: `internal/mail` (stdlib net/smtp, MIME with attachments), `web/email.go` (settings in `settings`, clients' addresses in `client_emails`, notifications: backup failed, node down, certificate expiry).
- `internal/mgmt`: management interface client (`status 3`, `log all`, kill, signal).
- `internal/connlog`: connection attempts from OpenVPN's log lines (testdata: captured from real servers; `*-patterns.log` from a lab with 2.7.10 and 2.6.23); a few lines carry no address and belong to the last line that had one; the agent's `GET …/connlog` is stateless, `web/attempts.go` records them every 15 s (table `attempts`, counted per hour) and reports reconnect loops. `web/check.go`: *Check this client* (`GET …/check/{name}`) from those, the routes, `firewall.Decide` and a ping.
- Emergency access (`agent/emergency.go`, `GET/POST/DELETE …/emergency`): lets one refused old device in for a limited time. The agent writes `<server dir>/trapdoor-emergency/` (a second OpenVPN's `server.conf` built from an allowlist of the server's own lines, `rules` with chains `TDE-<tag>`, `stale` conntrack entries, `env` last: it is the switch) and follows the device's address in the log; `emergency_sync` in `docker/vpn-entrypoint.sh` runs it on the device `tde<tag>` and ends it at `UNTIL` even without the agent. Expired certificates: libfaketime. Refused devices: `store.RefusedNames`, `web/emergency.go`; UI in `web/src/lib/emergency.js` and `Emergency*.svelte`.
- `internal/ovpn`: builds `.ovpn` profiles (tls-crypt-v2 client keys in `keys-v2/`).
- `internal/web`, `internal/auth`, `internal/store`, `internal/history`: web side. `web/hosts.go`: `MultiAgent` spans the own agent and other hosts' (added in the UI, kept in the `hosts` table, `agent.NewPinnedClient`); their servers are `<host>.<id>`. Traffic is stored per client per hour; poll gaps are spread over the missing hours and marked estimated.
- `web/src`: `pages/*.svelte`, `lib/state.svelte.js` (route, session, settings, theme, `summaries` from `GET /api/v1/servers`), `lib/api.js`. With more than one server `/` is Home (`pages/Home.svelte`, `lib/home.js`) and a server's Overview is `/overview`; `lib/ServerChips.svelte` switches servers.
- Clients: `pages/Certificates.svelte` (OpenVPN) and `pages/WireGuardClients.svelte` share `lib/ClientTable.svelte` (rows from `clientRows` in `lib/client.js`); a client's page is `/client?name=…` (`pages/Client.svelte`, `web/client.go`: `GET …/history/client/{name}`). Its dialogs (`CertConfirm`, `DisplayName`, `PeerForm`, `PeerConfig`, `PeerConfirm`) and actions (`lib/clientActions.js`) are used by both. Notes and always-on marks: table `client_info`, `web/clientinfo.go` (`…/client-info`, `…/down`, `down` in `GET /api/v1/servers`).
- People & places: `web/owners.go`, `web/devices.go` + `store/owners.go` (tables `owners`, `owner_clients`, `devices`, `device_clients`, `server_purpose`, `node_info`), `pages/People.svelte`, `lib/Owner*.svelte`, `lib/Device*.svelte`, `lib/owners.js`; both pages use the `.columns` layout of the client page (map and connections; beside them `NodesPanel`, `TrafficShare`). `GET /api/v1/owners` spans every server; a client is on one device or belongs to one owner directly, or neither; a device has at most one owner. Only a layer in the web database: the agent knows nothing of it. Blocking a device: `web/block.go`, `BlockDevice.svelte`; nothing stored, it is blocked while all its connections are (`blockState` in `lib/owners.js`).
- Map on Home and, for one server, on its Overview: `web/map.go` (`GET /api/v1/map`, from `ownersPage`; `…/locations`, table `locations`), `web/geo.go` (`…/geo`: DB-IP City Lite in `<db dir>/geo/`, downloaded monthly, off by default), `internal/geoip` (MaxMind DB reader; `TD_GEOIP_FILE` tests a real file), `web/places.go` (`…/places`: where a client, device or owner connected from, from `history.Stays`: `sessions` and the earlier addresses in `session_moves`; `lib/PlacesPanel.svelte`), `lib/ConnectionsMap.svelte`, `lib/WorldMap.svelte`, `lib/worldMap.js`; `lib/worldData.js` and `lib/worldDetail.js` (loaded when zoomed in) are written by `web/tools/worldmap.mjs`. Pages that show results must link DB-IP (its licence).
- Where servers run: the agent's `TD_CONTAINER_OPENVPN|WIREGUARD|AMNEZIAWG` → `ServerInfo.Container` and `AgentInfo.Containers` (type → container, also per host); the UI shows them (`web/src/lib/location.js`) in the server bar, the Servers page, Add a server and confirmations.
- Nodes: a node is an agent with its vpn container; machine › node › server in the UI (`web/src/lib/location.js`, `pages/Nodes.svelte`). Other nodes are the `hosts` of `MultiAgent`; they join by themselves (`agent/join.go`: `TD_JOIN_URL`, `TD_JOIN_TOKEN`, `TD_NODE_URL`, `TD_NODE_NAME`, `TD_MACHINE`) at `POST /api/v1/nodes/join` (`web/join.go`: one-time tokens hashed in `join_tokens`, or the web's `TD_JOIN_SECRET`, or the same pinned fingerprint again). `/api/v1/hosts` is an alias of `/api/v1/nodes`.
- `configurator/`: static page on GitHub Pages (`pages.yml`) that writes `docker-compose.yml` and `.env` in the browser. It embeds the repository's compose files (`build.mjs`) and edits only exact lines (`configure.js`, `L`); a changed line fails `configure.test.js`, and CI's `compose` job runs the presets (`presets.mjs`, `check.mjs`) through `docker compose config`. No network, no storage, strict CSP. `readEnv` opens an existing `.env` (secrets and unknown settings must survive: every preset is round-tripped in the tests; a new option that only changes the compose file goes into the `# In the compose file` line of `.env`). `test/docker/smoke.sh` starts from its files (`render.mjs`). The web UI reuses it for *Nodes → Add a node* (`web/src/lib/nodeSetup.js`, `SetupFiles.svelte`; the Dockerfile's ui stage copies `configure.js` and `docker-compose.remote.yml`).
- `examples/`: deployment layouts (all in one; nodes: one compose file with the web UI and several nodes, each an agent + vpn container with its own folder; remote machines joining with a token), each with a README; CI's `compose` job validates their compose files.
- `docs/`: `guide.md` (how features work), `api.md`, `development.md`, `releases/`, `screenshots/`.

## Rules

- **Never put real server details in the repo** (hostnames, public IPs, paths, networks). Use `vpn.example.com`, `203.0.113.x`, `10.8.0.0/24` and similar. Screenshots use demo data only: admin `admin`, `TD_TZ=UTC`.
- Stay compatible with existing openvpn-ui directories: the PKI layout, `ccd` 2FA lines (`#2FA_KEY:` hex, `#STATIC_PASS:`) and the client profile format.
- Security posture: web has no privileges, agent has no network port in Docker (except `docker-compose.remote.yml`: TLS 1.3 with a self-signed certificate pinned by fingerprint, plus the token), the management interface stays on 127.0.0.1, strict CSP (any inline script needs its hash in `internal/webui`).
- Every feature gets unit tests, plus a step in `test/e2e/run.sh` (real OpenVPN) or `test/docker/smoke.sh` when it touches OpenVPN, the firewall or Docker. Fakes must behave like the real thing: e.g. a SIGTERMed OpenVPN keeps answering on management for a few seconds.
- Go: stdlib first (net/http routing, log/slog). SQLite via `ncruces/go-sqlite3` (pure Go, CGO off). Go 1.24: check that a dependency's go.mod does not require a newer Go.
- UI: plain sentence-case copy written for users, light and dark themes, phone layout. Logic worth testing goes in a plain `.js` module with a `*.test.js` next to it (`npm test`). Check with `npm run check` and look at screenshots (puppeteer with Chrome).

## Workflow

- Only `main` is long-lived. Work happens on a short-lived branch per step: push, open a PR, merge (squash) only when every check is green. The weekly Branch cleanup workflow deletes merged branches.
- Commits and PRs explain the why; keep README.md, docs/ and ROADMAP.md up to date in the same PR.
- CI: `ci.yml` (test, ui, compat, e2e, lint), `docker-publish.yml` (smoke on PRs; on `main` it publishes `ghcr.io/shuricksumy/trapdoor:latest` plus a short-sha tag for amd64 and arm64), `codeql.yml`, `upstream-rebuild.yml` (daily: rebuilds `:latest` without cache when Alpine has newer packages, e.g. OpenVPN), and cleanup workflows. AmneziaWG versions are Dockerfile ARGs tracked by Renovate (`# renovate:` comments, `renovate.json` custom manager). Actions are pinned to commit SHAs.
- Releases: put the notes in `docs/releases/vX.Y.Z.md`, then Actions → Release → version `X.Y.Z` on `main`. It creates the tag, a GitHub release with Linux binaries, and the `X.Y.Z` / `X.Y` / `latest` images.
- The owner prefers one step at a time for anything he has to do on his own server.
- Next up (ROADMAP.md): v4 (easyrsa vars: key type and digest, `TD_EASYRSA_VARS`). OIDC sign-in: `internal/oidc`, `web/oidc.go` (signs in as a local admin by group).
