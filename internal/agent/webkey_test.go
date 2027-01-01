package agent

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestWebKeyFile(t *testing.T) {
	p := filepath.Join(t.TempDir(), "trapdoor-web.json")
	a, b, c := "sha256:"+strings.Repeat("a", 64), "sha256:"+strings.Repeat("b", 64), "sha256:"+strings.Repeat("c", 64)
	load := func(env string) *WebKey {
		t.Helper()
		k, err := LoadWebKey(p, env)
		if err != nil {
			t.Fatal(err)
		}
		return k
	}
	var none *WebKey
	if none.Fingerprint() != "" || load("").Fingerprint() != "" || load(a).Fingerprint() != a {
		t.Error("without a file the setting counts")
	}
	k := load(a)
	if err := k.Set(b); err != nil || k.Fingerprint() != b {
		t.Fatal(err)
	}
	// The key the web UI gave survives a restart; a changed setting wins over it.
	if load(a).Fingerprint() != b || load(c).Fingerprint() != c || load("").Fingerprint() != "" {
		t.Error("after a restart")
	}
	if err := k.Set("nonsense"); err == nil || k.Fingerprint() != b {
		t.Error("nonsense was taken")
	}
	if fi, err := os.Stat(p); err != nil || fi.Mode().Perm() != 0o600 {
		t.Errorf("file: %v %v", fi, err)
	}
	if err := os.WriteFile(p, []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadWebKey(p, a); err == nil {
		t.Error("a broken file is ignored")
	}
}
