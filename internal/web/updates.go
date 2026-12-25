package web

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/shuricksumy/trapdoor/internal/api"
	"github.com/shuricksumy/trapdoor/internal/httpx"
	"github.com/shuricksumy/trapdoor/internal/version"
)

// A newer release: asks GitHub for the latest one at most once a day and
// keeps the answer; the UI shows a notice in the Admin area. The request says
// nothing about this installation. Off in the UI (Admin → Notifications) or
// with TD_UPDATE_CHECK=off. Nothing is ever downloaded or installed.

const (
	settingUpdates = "updates"
	// ReleasesURL is where the latest release is read from.
	ReleasesURL   = "https://api.github.com/repos/shuricksumy/trapdoor/releases/latest"
	releaseNotes  = "https://github.com/shuricksumy/trapdoor/releases/tag/"
	updatesEvery  = 24 * time.Hour
	updateTimeout = 15 * time.Second
)

// updateState is kept in the settings table, so restarts do not ask again.
type updateState struct {
	Off     bool      `json:"off,omitempty"`
	Checked time.Time `json:"checked,omitzero"` // the last request, answered or not
	Error   string    `json:"error,omitempty"`
	Latest  *release  `json:"latest,omitempty"`
}

type release struct {
	Version   string    `json:"version"` // 1.2.3
	Commit    string    `json:"commit"`
	Published time.Time `json:"published"`
}

// UpdatesInfo is GET / PUT /api/v1/updates.
type UpdatesInfo struct {
	Enabled bool `json:"enabled"`
	// Available: false with TD_UPDATE_CHECK=off, then Enabled cannot be changed.
	Available bool        `json:"available"`
	Current   string      `json:"current"`
	Checked   *time.Time  `json:"checked,omitempty"`
	Error     string      `json:"error,omitempty"`
	Latest    string      `json:"latest,omitempty"` // the newest release known
	Update    *api.Update `json:"update,omitempty"` // set when it is newer than this trapdoor
}

type updateWatch struct{ mu sync.Mutex } // one check at a time; guards the setting

func (s *Server) registerUpdateRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/v1/updates", s.handleUpdates)
	mux.HandleFunc("PUT /api/v1/updates", s.handleSetUpdates)
}

// WatchUpdates checks once a day. The first check waits a minute, so a
// restart loop or a quick look at a new installation asks nobody.
func (s *Server) WatchUpdates(ctx context.Context) {
	if !s.UpdateCheck {
		return
	}
	t := time.NewTimer(time.Minute)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			if err := s.checkUpdates(ctx); err != nil {
				s.Log.Info("looking for a newer release", "err", err)
			}
			t.Reset(time.Hour)
		}
	}
}

func (s *Server) updateState(ctx context.Context) (updateState, error) {
	var st updateState
	_, err := s.Stats.DB.Setting(ctx, settingUpdates, &st)
	return st, err
}

// checkUpdates asks GitHub when that is on and a day has passed.
func (s *Server) checkUpdates(ctx context.Context) error {
	s.updates.mu.Lock()
	defer s.updates.mu.Unlock()
	st, err := s.updateState(ctx)
	if err != nil || st.Off || !s.UpdateCheck {
		return err
	}
	// A clock that was set back must not stop the checks for good.
	if since := s.Now().Sub(st.Checked); since >= 0 && since < updatesEvery {
		return nil
	}
	rel, asked := s.latestRelease(ctx)
	st.Checked, st.Error = s.Now().UTC(), ""
	if asked != nil {
		st.Error = asked.Error() // the release known before stays
	} else {
		st.Latest = &rel
	}
	return errors.Join(asked, s.Stats.DB.SetSetting(ctx, settingUpdates, st))
}

func (s *Server) latestRelease(ctx context.Context) (release, error) {
	ctx, cancel := context.WithTimeout(ctx, updateTimeout)
	defer cancel()
	url := s.ReleasesURL
	if url == "" {
		url = ReleasesURL
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return release{}, err
	}
	// GitHub wants a User-Agent; no version or anything else about this installation.
	req.Header.Set("User-Agent", "trapdoor")
	req.Header.Set("Accept", "application/vnd.github+json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return release{}, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return release{}, fmt.Errorf("GitHub answered %s", resp.Status)
	}
	var in struct {
		Tag       string    `json:"tag_name"`
		Commit    string    `json:"target_commitish"`
		Published time.Time `json:"published_at"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&in); err != nil {
		return release{}, fmt.Errorf("GitHub's answer: %w", err)
	}
	if !releaseTag.MatchString(in.Tag) {
		return release{}, errors.New("GitHub's answer has no release version")
	}
	return release{Version: strings.TrimPrefix(in.Tag, "v"), Commit: in.Commit, Published: in.Published}, nil
}

var (
	releaseTag = regexp.MustCompile(`^v\d{1,6}\.\d{1,6}\.\d{1,6}$`)
	// buildVersion: a release (1.2.3) or a build after one (v1.2.3-4-gabc1234).
	buildVersion = regexp.MustCompile(`^v?(\d{1,6})\.(\d{1,6})\.(\d{1,6})(-|$)`)
)

// newer reports whether r is newer than the running build. A release compares
// by number. An image of the main branch ("latest") has none: the release is
// newer when it came out after the build's commit and is not that commit.
func (r release) newer(ver, commit, date string) bool {
	cur := buildVersion.FindStringSubmatch(ver)
	rel := buildVersion.FindStringSubmatch(r.Version)
	if cur != nil && rel != nil {
		for i := 1; i <= 3; i++ {
			a, _ := strconv.Atoi(rel[i])
			b, _ := strconv.Atoi(cur[i])
			if a != b {
				return a > b
			}
		}
		return false
	}
	if len(commit) >= 7 && strings.HasPrefix(r.Commit, commit) {
		return false
	}
	built, err := time.Parse(time.RFC3339, date)
	return err == nil && r.Published.After(built) // no date: cannot tell
}

func (s *Server) updatesInfo(st updateState) UpdatesInfo {
	out := UpdatesInfo{Enabled: s.UpdateCheck && !st.Off, Available: s.UpdateCheck, Current: version.Version}
	if !out.Enabled {
		return out
	}
	out.Error = st.Error
	if !st.Checked.IsZero() {
		out.Checked = &st.Checked
	}
	if st.Latest != nil {
		out.Latest = st.Latest.Version
		if st.Latest.newer(version.Version, version.Commit, version.Date) {
			out.Update = &api.Update{Version: st.Latest.Version, URL: releaseNotes + "v" + st.Latest.Version, Published: st.Latest.Published}
		}
	}
	return out
}

func (s *Server) handleUpdates(w http.ResponseWriter, r *http.Request) {
	st, err := s.updateState(r.Context())
	if err != nil {
		httpx.WriteError(w, http.StatusInternalServerError, err.Error())
		return
	}
	httpx.WriteJSON(w, http.StatusOK, s.updatesInfo(st))
}

func (s *Server) handleSetUpdates(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Enabled bool `json:"enabled"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	if !s.UpdateCheck {
		httpx.WriteError(w, http.StatusConflict, "turned off with TD_UPDATE_CHECK=off")
		return
	}
	ctx := r.Context()
	s.updates.mu.Lock()
	st, err := s.updateState(ctx)
	if err == nil {
		st.Off = !req.Enabled
		err = s.Stats.DB.SetSetting(ctx, settingUpdates, st)
	}
	s.updates.mu.Unlock()
	if err != nil {
		httpx.WriteError(w, http.StatusInternalServerError, err.Error())
		return
	}
	target := "off"
	if req.Enabled {
		target = "on"
		_ = s.checkUpdates(ctx) // its error is in the answer
	}
	s.audit(r, "updates.settings", target)
	s.handleUpdates(w, r)
}
