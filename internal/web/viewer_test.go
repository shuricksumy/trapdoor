package web

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/shuricksumy/trapdoor/internal/api"
	"github.com/shuricksumy/trapdoor/internal/auth"
)

type textsAgent struct{ Agent }

func (textsAgent) Server(string) AgentClient { return textsServer{} }

type textsServer struct{ AgentClient }

func (textsServer) ServerConfig(context.Context) (api.ServerConfig, error) {
	return api.ServerConfig{Raw: "port 1194\n<key>\nSECRET\n</key>\n", Settings: api.ServerSettings{Port: 1194}}, nil
}

func (textsServer) Scripts(context.Context) (api.Scripts, error) {
	return api.Scripts{HookPresets: api.HookPresets{Isolate: true}, Up: "curl -u me:SECRET", Down: "SECRET"}, nil
}

// A read-only account sees the settings, not the texts a key may be in.
func TestViewerSeesNoRawTexts(t *testing.T) {
	s := New(Deps{Agent: textsAgent{}})
	for name, h := range map[string]http.HandlerFunc{`"port":1194`: s.handleGetServerConfig, `"isolate":true`: s.handleScripts} {
		for role, secret := range map[string]bool{auth.RoleAdmin: true, auth.RoleViewer: false} {
			r := httptest.NewRequest(http.MethodGet, "/", nil)
			w := httptest.NewRecorder()
			h(w, r.WithContext(context.WithValue(r.Context(), ctxKey{}, Principal{Role: role})))
			body := w.Body.String()
			if !strings.Contains(body, name) || strings.Contains(body, "SECRET") != secret {
				t.Errorf("%s: %s", role, body)
			}
		}
	}
}
