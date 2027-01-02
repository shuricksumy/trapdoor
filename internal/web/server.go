// Package web implements the unprivileged web/API process.
package web

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/netip"
	"sync"
	"time"

	"github.com/shuricksumy/trapdoor/internal/agent"
	"github.com/shuricksumy/trapdoor/internal/api"
	"github.com/shuricksumy/trapdoor/internal/auth"
	"github.com/shuricksumy/trapdoor/internal/history"
	"github.com/shuricksumy/trapdoor/internal/httpx"
	"github.com/shuricksumy/trapdoor/internal/mail"
	"github.com/shuricksumy/trapdoor/internal/version"
	"github.com/shuricksumy/trapdoor/internal/webui"
)

// Agent is the agent host: its servers, and a client for each.
// Defined here so tests can supply a fake.
type Agent interface {
	Info(ctx context.Context) (api.AgentInfo, error)
	CreateServer(ctx context.Context, req api.CreateServer) (api.ServerInfo, error)
	// CheckGroup asks the node req.Host what it needs to follow a group's
	// main server.
	CheckGroup(ctx context.Context, req api.GroupCheck) (api.GroupNeeds, error)
	Server(id string) AgentClient
}

// ClientAgent adapts *agent.Client to Agent.
func ClientAgent(c *agent.Client) Agent { return clientAgent{c} }

type clientAgent struct{ *agent.Client }

func (a clientAgent) Server(id string) AgentClient { return a.Client.Server(id) }

// AgentClient is the per-server part of the agent API the web process uses.
type AgentClient interface {
	ServerInfo(ctx context.Context) (api.ServerInfo, error)
	Sessions(ctx context.Context) (api.Sessions, error)
	ConnLog(ctx context.Context) (api.ConnLog, error)
	Emergency(ctx context.Context) (api.EmergencyState, error)
	StartEmergency(ctx context.Context, req api.EmergencyRequest) (api.EmergencyState, error)
	EndEmergency(ctx context.Context) error
	ListCerts(ctx context.Context) ([]api.Cert, error)
	GetCert(ctx context.Context, name string) (api.Cert, error)
	IssueCert(ctx context.Context, req api.IssueCertRequest) (api.Cert, error)
	RevokeCert(ctx context.Context, name string) (api.Cert, error)
	UnrevokeCert(ctx context.Context, name string) (api.Cert, error)
	RenewCert(ctx context.Context, name string, validityDays int) (api.Cert, error)
	RemoveCert(ctx context.Context, name string) error
	SetCertNotes(ctx context.Context, name, notes string) (api.Cert, error)
	RunTool(ctx context.Context, tool string, req api.ToolRequest) (api.ToolResult, error)
	Profile(ctx context.Context, name string) ([]byte, error)
	KillSession(ctx context.Context, clientID int64) error
	KillName(ctx context.Context, name string) (int, error)
	ClientAuth(ctx context.Context, name string) (api.ClientAuth, error)
	UpdateClientAuth(ctx context.Context, name string, req api.ClientAuthUpdate) (api.ClientAuth, error)
	ServerNetwork(ctx context.Context) (api.ServerNetwork, error)
	ClientNetwork(ctx context.Context, name string) (api.ClientNetwork, error)
	SetClientNetwork(ctx context.Context, name string, n api.ClientNetwork) (api.ClientNetwork, error)
	ServerBackup(ctx context.Context) (io.ReadCloser, error)
	StartServer(ctx context.Context) (api.ServerInfo, error)
	StopServer(ctx context.Context) (api.ServerInfo, error)
	SetAutostart(ctx context.Context, on bool) (api.ServerInfo, error)
	NamedNetworks(ctx context.Context) (api.NamedNetworks, error)
	ClientsNetwork(ctx context.Context) ([]api.ClientRoutes, error)
	SetNamedNetwork(ctx context.Context, name string, n api.NamedNetwork) (api.NamedNetworks, error)
	RemoveNamedNetwork(ctx context.Context, name string) (api.NamedNetworks, error)
	ServerConfig(ctx context.Context) (api.ServerConfig, error)
	CheckServerConfig(ctx context.Context, u api.ServerConfigUpdate) (api.ConfigCheck, error)
	SaveServerConfig(ctx context.Context, u api.ServerConfigUpdate) (api.ServerConfig, error)
	RestartServer(ctx context.Context, req api.RestartRequest) (api.RestartResult, error)
	ConfigBackups(ctx context.Context) ([]api.ConfigBackup, error)
	ConfigBackup(ctx context.Context, name string) (string, error)
	ClientTemplate(ctx context.Context) (api.ClientTemplate, error)
	CheckClientTemplate(ctx context.Context, u api.ClientTemplateUpdate) (api.ConfigCheck, error)
	SaveClientTemplate(ctx context.Context, u api.ClientTemplateUpdate) (api.ClientTemplate, error)
	PKISettings(ctx context.Context) (api.PKISettingsInfo, error)
	SetPKISettings(ctx context.Context, p api.PKISettings) (api.PKISettingsInfo, error)
	ClientTemplateBackups(ctx context.Context) ([]api.ConfigBackup, error)
	ClientTemplateBackup(ctx context.Context, name string) (string, error)
	SetupStatus(ctx context.Context) (api.SetupStatus, error)
	Setup(ctx context.Context, req api.SetupRequest) (api.SetupResult, error)
	Firewall(ctx context.Context) (api.Firewall, error)
	SetFirewall(ctx context.Context, p api.FirewallPolicy) (api.Firewall, error)
	Scripts(ctx context.Context) (api.Scripts, error)
	SetScripts(ctx context.Context, in api.Scripts) (api.Scripts, error)
	AssignAddresses(ctx context.Context, names []string) (api.Firewall, error)
	Shaping(ctx context.Context) (api.ShapingState, error)
	SetShaping(ctx context.Context, in api.Shaping) (api.ShapingState, error)

	// WireGuard servers.
	RemoveServer(ctx context.Context) error

	// Server groups.
	Group(ctx context.Context) (api.GroupInfo, error)
	GroupState(ctx context.Context) (api.GroupState, error)
	SetGroupState(ctx context.Context, st api.GroupState) (api.GroupInfo, error)
	JoinGroup(ctx context.Context, req api.GroupJoin) (api.SetupResult, error)
	LeaveGroup(ctx context.Context) error
	Peers(ctx context.Context) ([]api.Peer, error)
	Peer(ctx context.Context, name string) (api.Peer, error)
	AddPeer(ctx context.Context, req api.NewPeer) (api.Peer, error)
	UpdatePeer(ctx context.Context, name string, u api.PeerUpdate) (api.Peer, error)
	RemovePeer(ctx context.Context, name string) error
	PeerConf(ctx context.Context, name string) ([]byte, error)
	AddPeers(ctx context.Context, req api.NewPeers) ([]api.Peer, error)
	WGSettings(ctx context.Context) (api.WGSettings, error)
	SetWGSettings(ctx context.Context, set api.WGSettings) (api.WGSettings, error)
}

// Deps are the web server's dependencies.
type Deps struct {
	Agent Agent
	// Groups are the server groups; New makes them from Agent and Stats.DB,
	// and Agent then shows each group as one server.
	Groups *Groups
	// Hosts manages other hosts (nil: none can be added).
	Hosts HostManager
	// Scripts reaches each node's client scripts (nil: none).
	Scripts ScriptNodes
	// Backup gives the agents' parts of a backup (nil: no backups).
	Backup BackupSource
	// JoinSecret lets nodes started with it join without a one-time token
	// (TD_JOIN_SECRET; empty = only tokens).
	JoinSecret string
	// FrameAncestors may show the web UI in an iframe, e.g. a dashboard
	// (TD_FRAME_ANCESTORS); empty = nobody.
	FrameAncestors []string
	// BackupDir holds scheduled backups (empty: none); BackupPassphrase
	// encrypts them (TD_BACKUP_DIR, TD_BACKUP_PASSPHRASE).
	BackupDir, BackupPassphrase string
	// PublicURL is this web UI's address, for links in emails (TD_PUBLIC_URL).
	PublicURL string
	// OIDC signs admins in with a provider such as Authelia (nil = off);
	// OIDCName is its button's name, OIDCUser the local admin it signs in
	// as (empty: the first admin).
	OIDC               OIDC
	OIDCName, OIDCUser string
	// OIDCAdminGroups: members sign in as admins; the other allowed groups
	// (TD_OIDC_VIEWER_GROUPS) as viewers. Empty: everyone allowed is an admin.
	OIDCAdminGroups []string
	// SendMail sends an email (nil = mail.Send; replaced in tests).
	SendMail func(context.Context, mail.Config, mail.Message) error
	// SendTelegram sends a Telegram message (nil = telegram.Send; replaced in tests).
	SendTelegram func(ctx context.Context, token, chat, text string) error
	// Stats is the history database; its Agent field is set per request to
	// the server in the URL.
	Stats   *history.Stats
	Auth    *auth.Service
	Limiter *auth.Limiter
	// APIToken optionally allows scripts with "Authorization: Bearer"; empty = off.
	APIToken string
	// CookieSecure marks the session cookie Secure (HTTPS only).
	CookieSecure bool
	// TrustedProxies may set X-Forwarded-For (for login throttling and logs).
	TrustedProxies []netip.Prefix
	// PasswordFrom: the password login works only from these networks
	// (TD_PASSWORD_LOGIN_FROM; empty = anywhere).
	PasswordFrom []netip.Prefix
	// ExpiryWarnDays flags certificates expiring within this many days.
	ExpiryWarnDays int
	// UpdateCheck: look for newer releases (TD_UPDATE_CHECK); ReleasesURL is
	// where (empty = GitHub; replaced in tests).
	UpdateCheck bool
	ReleasesURL string
	// GeoDir keeps the location database of the map (empty: no locations by
	// IP address); GeoURL is where it comes from (empty = DB-IP; for tests).
	GeoDir, GeoURL string
	Location       *time.Location
	Log            *slog.Logger
	Now            func() time.Time // nil = time.Now
}

// Server is the web HTTP server.
type Server struct {
	Deps
	backups  backupRunner
	nodes    nodeWatch
	mailWG   sync.WaitGroup // emails being sent (tests wait for them)
	presence presenceWatch
	scripts  scriptRunner
	attempts attemptWatch
	limitsMu sync.Mutex // the "limits" setting
	updates  updateWatch
	geo      geoWatch
	// connecting: nodes that have not proved who they are yet (connect.go)
	connecting chan struct{}
	keys       webKeys // this web UI's own key (webkey.go)
}

// New returns a web server.
func New(d Deps) *Server {
	if d.Location == nil {
		d.Location = time.Local
	}
	if d.Now == nil {
		d.Now = time.Now
	}
	if d.Limiter == nil {
		d.Limiter = &auth.Limiter{}
	}
	if d.ExpiryWarnDays == 0 {
		d.ExpiryWarnDays = 30
	}
	if d.Groups == nil && d.Agent != nil && d.Stats != nil && d.Stats.DB != nil {
		d.Groups = NewGroups(d.Agent, d.Stats.DB)
		d.Groups.Now = d.Now
		if d.Log != nil {
			d.Groups.Warn = d.Log.Warn
		}
		d.Agent = &GroupAgent{Agent: d.Agent, G: d.Groups}
	}
	return &Server{Deps: d, connecting: make(chan struct{}, maxConnecting)}
}

// Handler returns the web process HTTP handler.
func (s *Server) Handler() http.Handler {
	api := http.NewServeMux()
	api.HandleFunc("GET /api/v1/status", s.handleStatus)
	api.HandleFunc("GET /api/v1/servers/{server}/sessions", s.handleLiveSessions)
	api.HandleFunc("GET /api/v1/servers/{server}/stats", s.handleStats)
	api.HandleFunc("GET /api/v1/servers/{server}/stats.csv", s.handleStatsCSV)
	api.HandleFunc("GET /api/v1/servers/{server}/history/sessions", s.handleHistorySessions)
	api.HandleFunc("GET /api/v1/servers/{server}/history/uptime", s.handleUptime)
	api.HandleFunc("GET /api/v1/servers/{server}/history/client/{name}", s.handleClientHistory)
	s.registerClientInfoRoutes(api)
	s.registerOwnerRoutes(api)
	api.HandleFunc("POST /api/v1/servers/{server}/tools/{tool}", s.handleTool)
	api.HandleFunc("GET /api/v1/servers/{server}/history/events", s.handleEvents)
	api.HandleFunc("GET /api/v1/servers/{server}/history/events.csv", s.handleEventsCSV)
	s.registerCertRoutes(api)
	s.registerServerRoutes(api)
	s.registerWireGuardRoutes(api)
	s.registerHostRoutes(api)
	s.registerBackupRoutes(api)
	s.registerScheduleRoutes(api)
	s.registerEmailRoutes(api)
	s.registerTelegramRoutes(api)
	s.registerPresenceRoutes(api)
	s.registerClientScriptRoutes(api)
	s.registerAttemptRoutes(api)
	s.registerEmergencyRoutes(api)
	s.registerCheckRoutes(api)
	s.registerLimitRoutes(api)
	s.registerUpdateRoutes(api)
	s.registerMapRoutes(api)
	s.registerAdminRoutes(api)
	s.registerAuditRoutes(api)
	s.registerRetentionRoutes(api)
	s.registerServerControlRoutes(api)
	s.registerGroupRoutes(api)

	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		httpx.WriteJSON(w, http.StatusOK, apiHealth())
	})
	s.registerAuthRoutes(mux, api)
	s.registerOIDCRoutes(mux)
	mux.HandleFunc("POST /api/v1/nodes/join", s.handleJoin)      // a node, with its join token
	mux.HandleFunc("GET /api/v1/nodes/connect", s.handleConnect) // a node that connects by itself
	mux.Handle("/api/", s.requireAuth(s.kickGroups(api)))
	ui := webui.Handler(s.FrameAncestors...)
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			httpx.WriteError(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		ui.ServeHTTP(w, r)
	})
	return httpx.LogRequests(s.Log, securityHeaders(mux, len(s.FrameAncestors) > 0))
}

// agent returns the client for the server named in the request's URL.
// An unknown id is answered by the agent with 404.
func (s *Server) agent(r *http.Request) AgentClient { return s.Agent.Server(r.PathValue("server")) }

// stats returns the history of the server named in the request's URL.
func (s *Server) stats(r *http.Request) *history.Stats {
	return &history.Stats{DB: s.Stats.DB, Agent: r.PathValue("server")}
}

func apiHealth() api.Health { return api.Health{Status: "ok"} }

func (s *Server) handleStatus(w http.ResponseWriter, r *http.Request) {
	st := api.Status{WebVersion: version.Version, ExpiryWarnDays: s.ExpiryWarnDays}
	info, err := s.Agent.Info(r.Context())
	if err != nil {
		s.Log.Warn("agent unreachable", "err", err)
		st.AgentError = err.Error()
	} else {
		st.AgentOK = true
		st.Agent = &info
	}
	if us, err := s.updateState(r.Context()); err == nil {
		st.Update = s.updatesInfo(us).Update
	}
	httpx.WriteJSON(w, http.StatusOK, st)
}

func (s *Server) handleLiveSessions(w http.ResponseWriter, r *http.Request) {
	live, err := s.agent(r).Sessions(r.Context())
	if err != nil {
		httpx.WriteError(w, http.StatusBadGateway, err.Error())
		return
	}
	httpx.WriteJSON(w, http.StatusOK, live)
}
