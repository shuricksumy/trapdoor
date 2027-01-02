# Settings

Every setting trapdoor reads from its environment. In Docker most of them are already set in the
compose files; the ones meant to be changed go into `.env` ([README](../README.md#settings)).
Without Docker, set them for `trapdoor agent` and `trapdoor web` (e.g. in a systemd unit). A test
fails when a setting is missing here.

## Agent

| Variable | Default | Meaning |
| --- | --- | --- |
| `TD_AGENT_TOKEN` | — | Shared secret with the web process; required, long and random |
| `TD_AGENT_LISTEN` | `127.0.0.1:9090` | Where the agent listens: `host:port`, or `unix:/path/to/socket` |
| `TD_AGENT_SOCKET_GID` | — | Group (a number) of the unix socket, so that a web process that is not root can connect |
| `TD_AGENT_TLS` | `off` | `auto`: TLS with a certificate of its own, for a web UI on another machine (needs a TCP `TD_AGENT_LISTEN`) |
| `TD_AGENT_TLS_CERT`, `TD_AGENT_TLS_KEY` | `<openvpn dir>/trapdoor-agent.crt`, `.key` | The files of that certificate, created when missing |
| `TD_TOTP_ISSUER` | `trapdoor` | Name shown in authenticator apps |
| `TD_SCRIPTS` | `off` | `on`: servers' own start / stop scripts can be edited in the web UI ([guide](guide.md#scripts-and-extra-rules)), and so can the [client scripts](guide.md#client-scripts) |
| `TD_CLIENT_SCRIPTS_DIR` | `<openvpn dir>/client-scripts` | Folder of the scripts that run when a client goes online or offline ([guide](guide.md#client-scripts)); with `TD_OPENVPN=off`: `<wireguard dir>/client-scripts` |
| `TD_GROUP_CUSTOM_CONFIG` | `off` | `on`: as a member of a server group, this node takes over the main server's own scripts, plugins and included files, and an outside CA, too ([guide](guide.md#own-scripts-and-plugins-in-a-group)) |
| `TD_FIREWALL` | `direct` | How access rules are applied: `direct`, `file`, `off` ([guide](guide.md#access-rules)) |
| `TD_IPTABLES_DIR` | — | Folder of `iptables` and `iptables-restore` when they are not in `PATH` |

### OpenVPN

| Variable | Default | Meaning |
| --- | --- | --- |
| `TD_OPENVPN` | `on` | `off`: no OpenVPN on this agent (e.g. only WireGuard) |
| `TD_OPENVPN_DIR` | `/etc/openvpn` | The first server's folder, with `server.conf` |
| `TD_OPENVPN_SERVERS_DIR` | `<openvpn dir>/servers` | Servers added in the web UI, a folder each |
| `TD_PKI_DIR` | `<openvpn dir>/easy-rsa/pki` | Certificates and keys (easyrsa 3 layout) |
| `TD_CCD_DIR` | `<openvpn dir>/ccd` | Files per client |
| `TD_CRL_COPIES` | `<openvpn dir>/crl.pem` | Where the revocation list is copied after each change, separated by commas; `-` = nowhere |
| `TD_CA_PASSPHRASE` | — | Passphrase of the CA key, when it has one |
| `TD_OPENVPN_MGMT` | `127.0.0.1:2080` | OpenVPN's management interface |
| `TD_OPENVPN_MGMT_PASSWORD` | — | Its password, when `server.conf` sets one |
| `TD_OPENVPN_RESTART` | `SIGHUP` | How OpenVPN is restarted; `SIGTERM` when something starts it again, like the VPN container |
| `TD_OPENVPN_BIN` | `openvpn` | The program, used for checks and tls-crypt-v2 keys |
| `TD_SETUP_PORT`, `TD_SETUP_PROTO` | — | Port and protocol (`udp`, `tcp`) the setup must keep, because the container publishes them |
| `TD_SETUP_PUBLIC_PORT` | — | The port clients connect to, when it differs |

### WireGuard and AmneziaWG

| Variable | Default | Meaning |
| --- | --- | --- |
| `TD_WIREGUARD` | `direct` | How these servers are run: `direct`, `file`, `off` ([guide](guide.md#wireguard-servers)) |
| `TD_WIREGUARD_DIR` | `/etc/wireguard` | WireGuard servers' files |
| `TD_AMNEZIAWG_DIR` | `/etc/amnezia/amneziawg` | AmneziaWG servers' files |
| `TD_WG_TOOLS_DIR` | — | Folder of `wg`, `wg-quick`, `awg` and `awg-quick` when they are not in `PATH` |

### Nodes

| Variable | Default | Meaning |
| --- | --- | --- |
| `TD_NODE_NAME` | — | This node's name in the web UI |
| `TD_MACHINE` | — | The computer it runs on, as shown in the web UI |
| `TD_CONTAINER_OPENVPN`, `TD_CONTAINER_WIREGUARD`, `TD_CONTAINER_AMNEZIAWG` | — | Containers the servers run in, as shown in the web UI |
| `TD_JOIN_URL` | — | Web UI this node adds itself to at start; needs `TD_JOIN_TOKEN` and `TD_NODE_NAME` |
| `TD_JOIN_TOKEN` | — | Token from *Nodes → Add a node*, or the web UI's `TD_JOIN_SECRET` |
| `TD_JOIN_FINGERPRINT` | — | The web UI's key (`sha256:…`, shown under *Nodes*). The node checks it before it sends its tokens, and then needs no valid HTTPS certificate in front of the web UI. Needs 0.26 on both sides. A key the web UI gives the node later is kept in `trapdoor-web.json` in `TD_OPENVPN_DIR`; changing this setting wins over it |
| `TD_NODE_URL` | — | Address at which the web UI reaches this node, e.g. `https://198.51.100.7:9443`; needs `TD_AGENT_TLS=auto`. Empty: the node connects to the web UI and keeps the connection open, so its agent needs no open port |

## Web UI

| Variable | Default | Meaning |
| --- | --- | --- |
| `TD_AGENT_TOKEN` | — | The same as the agent's; required |
| `TD_AGENT_URL` | `http://127.0.0.1:9090` | Where the agent is: `http://host:port`, or `unix:/path/to/socket` |
| `TD_AGENT_TIMEOUT` | `30s` | Longest wait for an answer of an agent |
| `TD_WEB_LISTEN` | `:8080` | Where the web UI listens |
| `TD_DB_PATH` | `./data/trapdoor.db` | The database file |
| `TD_TZ` | the system's (`UTC` in Docker) | Time zone for days, months and years in reports, e.g. `Europe/Berlin` |
| `TD_POLL_INTERVAL` | `30s` | How often connected clients and traffic are recorded (at least `5s`) |
| `TD_EXPIRY_WARN_DAYS` | `30` | Warn this many days before a client certificate expires |
| `TD_PUBLIC_URL` | — | The web UI's address, for links in messages; needed for OIDC sign-in |
| `TD_UPDATE_CHECK` | `on` | Ask GitHub once a day for a newer release; `off` = never |
| `TD_JOIN_SECRET` | — | Lets nodes join without a one-time token (at least 24 characters) |
| `TD_BACKUP_DIR` | `backups` next to the database | Scheduled backups; `-` turns them off |
| `TD_BACKUP_PASSPHRASE` | — | Encrypts them; also read by `trapdoor restore` |

### Login

| Variable | Default | Meaning |
| --- | --- | --- |
| `TD_COOKIE_SECURE` | `true` | `false` only for testing over plain HTTP |
| `TD_SESSION_IDLE` | `12h` | Log out after this much inactivity (at least `1m`) |
| `TD_TRUSTED_PROXIES` | — | Reverse proxies (CIDRs) that may pass the visitor's address |
| `TD_PASSWORD_LOGIN_FROM` | — | Networks (CIDRs) from which the password login works; empty = from anywhere |
| `TD_FRAME_ANCESTORS` | — | Sites that may show the web UI in an iframe |
| `TD_WEB_API_TOKEN` | — | Token for scripts: `Authorization: Bearer …` ([API](api.md)) |
| `TD_OIDC_ISSUER`, `TD_OIDC_CLIENT_ID`, `TD_OIDC_CLIENT_SECRET`, `TD_OIDC_CLIENT_SECRET_FILE`, `TD_OIDC_GROUPS`, `TD_OIDC_VIEWER_GROUPS`, `TD_OIDC_NAME`, `TD_OIDC_SCOPES`, `TD_OIDC_USER`, `TD_OIDC_AUTH_METHOD`, `TD_OIDC_CA_FILE` | — | Sign-in with Authelia and other OIDC providers ([oidc.md](oidc.md)) |

## Commands

| Variable | Meaning |
| --- | --- |
| `TD_CA_NAME` | Name of the CA that `trapdoor init-pki` creates |
| `TD_ADMIN_PASSWORD` | Password for `trapdoor user add` / `passwd`, instead of typing it |
