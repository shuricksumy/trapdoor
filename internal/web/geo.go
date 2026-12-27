package web

import (
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/shuricksumy/trapdoor/internal/geoip"
	"github.com/shuricksumy/trapdoor/internal/httpx"
)

// Locations by IP address, for the map: DB-IP's free city database, which is
// downloaded once a month and read here. No client's address is sent to
// anyone. Off until an admin turns it on.

const (
	settingGeo = "geo"
	// GeoURL is the database of a month (2026-12).
	GeoURL       = "https://download.db-ip.com/free/dbip-city-lite-%s.mmdb.gz"
	geoFile      = "city.mmdb"
	geoMaxSize   = 1 << 30
	geoTimeout   = 30 * time.Minute
	geoRetry     = 6 * time.Hour
	geoMonthForm = "2006-01"
)

type geoState struct {
	On      bool      `json:"on"`
	Month   string    `json:"month,omitempty"`  // of the file in GeoDir
	Checked time.Time `json:"checked,omitzero"` // the last download, successful or not
	Error   string    `json:"error,omitempty"`
}

// GeoInfo is GET / PUT /api/v1/geo.
type GeoInfo struct {
	Enabled     bool   `json:"enabled"`
	Ready       bool   `json:"ready"` // there is a database to look in
	Downloading bool   `json:"downloading,omitempty"`
	Month       string `json:"month,omitempty"` // of the database
	Error       string `json:"error,omitempty"` // of the last download
}

type geoWatch struct {
	setting sync.Mutex // guards the setting and the file
	mu      sync.RWMutex
	db      *geoip.DB // nil: none
	busy    bool      // downloading
	kick    chan struct{}
	once    sync.Once
	names   nameCache // of the nodes
}

func (g *geoWatch) wake() chan struct{} {
	g.once.Do(func() { g.kick = make(chan struct{}, 1) })
	return g.kick
}

func (g *geoWatch) use(db *geoip.DB) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.db != nil {
		_ = g.db.Close()
	}
	g.db = db
}

func (g *geoWatch) setBusy(on bool) {
	g.mu.Lock()
	g.busy = on
	g.mu.Unlock()
}

// find looks an address up; ok is false without a database too.
func (g *geoWatch) find(ip netip.Addr) (geoip.Place, bool) {
	g.mu.RLock()
	defer g.mu.RUnlock()
	if g.db == nil {
		return geoip.Place{}, false
	}
	p, ok, err := g.db.Lookup(ip)
	return p, ok && err == nil
}

func (s *Server) geoState(ctx context.Context) (geoState, error) {
	var st geoState
	_, err := s.Stats.DB.Setting(ctx, settingGeo, &st)
	return st, err
}

func (s *Server) geoInfo(ctx context.Context) (GeoInfo, error) {
	st, err := s.geoState(ctx)
	if err != nil || !st.On {
		return GeoInfo{}, err
	}
	s.geo.mu.RLock()
	defer s.geo.mu.RUnlock()
	return GeoInfo{Enabled: true, Ready: s.geo.db != nil, Downloading: s.geo.busy, Month: st.Month, Error: st.Error}, nil
}

// WatchGeo opens the database and keeps it up to date.
func (s *Server) WatchGeo(ctx context.Context) {
	t := time.NewTimer(0)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		case <-s.geo.wake():
		}
		if err := s.updateGeo(ctx); err != nil && ctx.Err() == nil {
			s.Log.Warn("location database", "err", err)
		}
		t.Reset(time.Hour)
	}
}

// updateGeo opens the database that is there and downloads this month's when
// it is another one (a failed download is tried again after some hours).
func (s *Server) updateGeo(ctx context.Context) error {
	st, err := s.geoState(ctx)
	if err != nil || !st.On || s.GeoDir == "" {
		return err
	}
	path := filepath.Join(s.GeoDir, geoFile)
	s.geo.mu.RLock()
	have := s.geo.db != nil
	s.geo.mu.RUnlock()
	if !have && st.Month != "" {
		if db, err := geoip.Open(path); err == nil {
			s.geo.use(db)
			have = true
		}
	}
	now := s.Now().UTC()
	month := now.Format(geoMonthForm)
	if have && st.Month == month {
		return nil
	}
	if since := now.Sub(st.Checked); (have || st.Error != "") && since >= 0 && since < geoRetry {
		return nil
	}

	s.geo.setBusy(true)
	defer s.geo.setBusy(false)
	tmp, got := s.downloadGeo(ctx, month)
	if errors.Is(got, errNoGeoFile) {
		if have {
			got = nil // not out yet: the old one is fine
			month = st.Month
		} else {
			first := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, time.UTC)
			month = first.AddDate(0, 0, -1).Format(geoMonthForm)
			tmp, got = s.downloadGeo(ctx, month)
		}
	}
	if tmp != "" {
		defer func() { _ = os.Remove(tmp) }() // gone when it was renamed
	}

	s.geo.setting.Lock()
	defer s.geo.setting.Unlock()
	st, err = s.geoState(ctx)
	if err != nil || !st.On { // turned off meanwhile
		return err
	}
	if got == nil && tmp != "" {
		if got = os.Rename(tmp, path); got == nil {
			var db *geoip.DB
			if db, got = geoip.Open(path); got == nil {
				s.geo.use(db)
				st.Month = month
			}
		}
	}
	st.Checked, st.Error = now, ""
	if got != nil {
		st.Error = got.Error()
	}
	return errors.Join(got, s.Stats.DB.SetSetting(ctx, settingGeo, st))
}

var errNoGeoFile = errors.New("DB-IP has no location database for this month")

// downloadGeo fetches a month's database into a temporary file in GeoDir and
// checks that it can be read.
func (s *Server) downloadGeo(ctx context.Context, month string) (path string, err error) {
	ctx, cancel := context.WithTimeout(ctx, geoTimeout)
	defer cancel()
	url := s.GeoURL
	if url == "" {
		url = GeoURL
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, fmt.Sprintf(url, month), nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", "trapdoor") // nothing about this installation
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return "", err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode == http.StatusNotFound {
		return "", errNoGeoFile
	}
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("DB-IP answered %s", resp.Status)
	}
	zr, err := gzip.NewReader(resp.Body)
	if err != nil {
		return "", fmt.Errorf("DB-IP's file: %w", err)
	}
	if err := os.MkdirAll(s.GeoDir, 0o700); err != nil {
		return "", err
	}
	// Left behind by a download that was cut off by a restart.
	if old, err := filepath.Glob(filepath.Join(s.GeoDir, "download-*")); err == nil {
		for _, f := range old {
			_ = os.Remove(f)
		}
	}
	f, err := os.CreateTemp(s.GeoDir, "download-*")
	if err != nil {
		return "", err
	}
	defer func() {
		if err = errors.Join(err, f.Close()); err != nil {
			_ = os.Remove(f.Name())
			path = ""
		}
	}()
	n, err := io.Copy(f, io.LimitReader(zr, geoMaxSize+1))
	if err != nil {
		return "", fmt.Errorf("downloading DB-IP's file: %w", err)
	}
	if n > geoMaxSize {
		return "", errors.New("DB-IP's file is too large")
	}
	if _, err := geoip.New(f, n); err != nil {
		return "", fmt.Errorf("DB-IP's file: %w", err)
	}
	return f.Name(), nil
}

func (s *Server) handleGeo(w http.ResponseWriter, r *http.Request) {
	info, err := s.geoInfo(r.Context())
	if err != nil {
		httpx.WriteError(w, http.StatusInternalServerError, err.Error())
		return
	}
	httpx.WriteJSON(w, http.StatusOK, info)
}

// handleSetGeo turns locations by IP address on (the download then runs in
// the background) or off (the file is deleted).
func (s *Server) handleSetGeo(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Enabled bool `json:"enabled"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	if req.Enabled && s.GeoDir == "" {
		httpx.WriteError(w, http.StatusConflict, "there is no folder for the location database")
		return
	}
	ctx := r.Context()
	s.geo.setting.Lock()
	st, err := s.geoState(ctx)
	if err == nil {
		if req.Enabled {
			st.On, st.Error, st.Checked = true, "", time.Time{} // also: try again now
		} else {
			s.geo.use(nil)
			st = geoState{}
			if s.GeoDir != "" {
				if err = os.Remove(filepath.Join(s.GeoDir, geoFile)); errors.Is(err, os.ErrNotExist) {
					err = nil
				}
			}
		}
		err = errors.Join(err, s.Stats.DB.SetSetting(ctx, settingGeo, st))
	}
	s.geo.setting.Unlock()
	if err != nil {
		httpx.WriteError(w, http.StatusInternalServerError, err.Error())
		return
	}
	target := "off"
	if req.Enabled {
		target = "on"
		select {
		case s.geo.wake() <- struct{}{}:
		default:
		}
	}
	s.audit(r, "geo.settings", target)
	s.handleGeo(w, r)
}
