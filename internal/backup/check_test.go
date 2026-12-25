package backup

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"errors"
	"math/rand"
	"strings"
	"testing"
)

type entry struct{ name, body string }

// archive is a backup file: manifest.json and entries, encrypted with pass.
func archive(t *testing.T, manifest, pass string, entries ...entry) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for _, e := range append([]entry{{"manifest.json", manifest}}, entries...) {
		if err := tw.WriteHeader(&tar.Header{Name: e.name, Mode: 0o600, Size: int64(len(e.body)), Typeflag: tar.TypeReg}); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write([]byte(e.body)); err != nil {
			t.Fatal(err)
		}
	}
	if err := errors.Join(tw.Close(), gz.Close()); err != nil {
		t.Fatal(err)
	}
	if pass == "" {
		return buf.Bytes()
	}
	return encrypt(t, buf.Bytes(), pass)
}

// noise does not compress, so the file has several encrypted chunks.
func noise(n int) string {
	b := make([]byte, n)
	r := rand.New(rand.NewSource(1))
	for i := range b {
		b[i] = byte(r.Intn(256))
	}
	return string(b)
}

const machineManifest = `{"format":1,"kind":"machine","version":"v1.2.3","hostname":"box","parts":["agent","web","hosts/vps","hosts/nas"]}`

func machineEntries() []entry {
	return []entry{
		{"agent/openvpn/server.conf", "port 1194\n"},
		{"agent/openvpn/servers/tcp/server.conf", "port 443\n"},
		{"agent/openvpn/servers/.removed/old-1/server.conf", "port 1\n"},
		{"agent/openvpn/easy-rsa/pki/ca.crt", noise(200_000)},
		{"agent/wireguard/wg0.json", "{}"},
		{"agent/wireguard/wg0.scripts.json", "{}"},
		{"web/trapdoor.db", sqliteMagic + "…"},
		{"hosts/vps/amneziawg/awg0.json", "{}"},
		{"hosts/nas.error", "no route to host\n"},
	}
}

func TestCheck(t *testing.T) {
	for _, pass := range []string{"", "pw"} {
		rep, err := Check(bytes.NewReader(archive(t, machineManifest, pass, machineEntries()...)), pass)
		if err != nil {
			t.Fatal(err)
		}
		if rep.Encrypted != (pass != "") || rep.Hostname != "box" || rep.Version != "v1.2.3" || len(rep.Contents) != 4 {
			t.Fatalf("%+v", rep)
		}
		ids := func(p Part) string {
			var out []string
			for _, s := range p.Servers {
				out = append(out, s.Type+":"+s.ID)
			}
			return strings.Join(out, " ")
		}
		if got := ids(rep.Contents[0]); got != "openvpn:openvpn openvpn:tcp wireguard:wg0" {
			t.Errorf("agent's servers: %s", got)
		}
		if got := ids(rep.Contents[2]); got != "amneziawg:awg0" {
			t.Errorf("vps's servers: %s", got)
		}
		if rep.Contents[0].Files != 6 {
			t.Errorf("agent: %d files", rep.Contents[0].Files)
		}
		if len(rep.Problems) != 1 || rep.Problems[0] != "node nas could not be backed up: no route to host" {
			t.Errorf("problems: %q", rep.Problems)
		}
	}
}

func TestCheckProblems(t *testing.T) {
	rep, err := Check(bytes.NewReader(archive(t, `{"format":1,"parts":["agent","web"]}`, "", entry{"web/trapdoor.db", "not a database"})), "")
	if err != nil || len(rep.Problems) != 2 {
		t.Fatalf("%v %q", err, rep.Problems)
	}
	server := `{"format":1,"kind":"server","parts":["server"],"server":{"type":"wireguard","id":"wg0","name":"Home"}}`
	rep, err = Check(bytes.NewReader(archive(t, server, "", entry{"history.jsonl", ""}, entry{"server/server.json", "{}"}, entry{"server/state.json", "{}"})), "")
	if err != nil || len(rep.Problems) != 0 || rep.Server.Name != "Home" || rep.Contents[0].Files != 2 {
		t.Fatalf("%v %+v", err, rep)
	}
	rep, _ = Check(bytes.NewReader(archive(t, server, "", entry{"server/state.json", "{}"})), "")
	if len(rep.Problems) != 1 {
		t.Errorf("no server.json: %q", rep.Problems)
	}
}

func TestCheckRefuses(t *testing.T) {
	enc := archive(t, machineManifest, "pw", machineEntries()...)
	plain := archive(t, machineManifest, "", machineEntries()...)
	flip := func(b []byte, at int) []byte { b = bytes.Clone(b); b[at] ^= 1; return b }
	for name, c := range map[string]struct {
		data []byte
		pass string
		want error
	}{
		"no passphrase":        {enc, "", ErrNeedPassphrase},
		"wrong passphrase":     {enc, "wrong", ErrPassphrase},
		"encrypted, cut":       {enc[:len(enc)-100], "pw", ErrDamaged},
		"encrypted, last byte": {flip(enc, len(enc)-1), "pw", ErrDamaged},
		"plain, cut":           {plain[:len(plain)-100], "", ErrDamaged},
		"plain, no checksum":   {plain[:len(plain)-8], "", ErrDamaged},
		"plain, wrong sum":     {flip(plain, len(plain)-6), "", ErrDamaged},
		"another file":         {[]byte("hello"), "", ErrNotBackup},
		"empty":                {nil, "", ErrNotBackup},
		"another archive":      {archive(t, "[]", ""), "", ErrNotBackup},
	} {
		if _, err := Check(bytes.NewReader(c.data), c.pass); !errors.Is(err, c.want) {
			t.Errorf("%s: %v, want %v", name, err, c.want)
		}
	}
	if _, err := Check(bytes.NewReader(archive(t, `{"format":2}`, "")), ""); err == nil || !strings.Contains(err.Error(), "format 2") {
		t.Errorf("a newer format: %v", err)
	}
}
