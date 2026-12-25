package serverconf

import (
	"slices"
	"testing"
)

func TestKeep(t *testing.T) {
	raw := "port 1194\n# ca old.crt\nca ca.crt\n  key\tserver.key  # secret\nscript-security 2\n<tls-crypt>\n# 2048 bit\nauth-user-pass-verify x\n</tls-crypt>\n<connection>\nca evil\n</connection>\nauth SHA256\nauth-user-pass-verify /x via-env\n"
	got := Keep(raw, "ca", "key", "auth", "tls-crypt")
	want := []string{"ca ca.crt", "key\tserver.key  # secret", "<tls-crypt>", "# 2048 bit", "auth-user-pass-verify x", "</tls-crypt>", "auth SHA256"}
	if !slices.Equal(got, want) {
		t.Errorf("got %q", got)
	}
}
