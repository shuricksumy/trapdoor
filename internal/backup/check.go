package backup

import (
	"archive/tar"
	"bufio"
	"bytes"
	"compress/gzip"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"path"
	"sort"
	"strings"
)

// Errors of Check besides ErrPassphrase.
var (
	ErrNeedPassphrase = errors.New("this backup is encrypted: enter its passphrase")
	ErrNotBackup      = errors.New("not a trapdoor backup")
	ErrDamaged        = errors.New("the backup is damaged or incomplete: it cannot be restored as a whole")
)

// Report is what Check found in a backup.
type Report struct {
	Manifest
	Encrypted bool `json:"encrypted"`
	// Contents per part ("agent", "web", "hosts/<name>", "server").
	Contents []Part `json:"contents"`
	// Problems: parts that are missing or not usable. The rest can be restored.
	Problems []string `json:"problems,omitempty"`
}

// Part is one part of a backup.
type Part struct {
	Name  string `json:"name"`
	Files int    `json:"files"`
	Bytes int64  `json:"bytes"`
	// Servers in an agent's part.
	Servers []Server `json:"servers,omitempty"`
}

const sqliteMagic = "SQLite format 3\x00"

// Check reads a backup to its end, so every byte is verified (the encryption's
// and gzip's checksums), and says what is in it. Nothing is written.
func Check(r io.Reader, passphrase string) (Report, error) {
	var rep Report
	br := bufio.NewReader(r)
	in := io.Reader(br)
	if start, _ := br.Peek(len(magic)); Encrypted(start) {
		rep.Encrypted = true
		if passphrase == "" {
			return rep, ErrNeedPassphrase
		}
		var err error
		if in, err = NewDecrypter(br, passphrase); err != nil {
			return rep, err
		}
	}
	fail := func(err error) (Report, error) {
		if errors.Is(err, ErrPassphrase) {
			return rep, err
		}
		return rep, ErrNotBackup
	}
	gz, err := gzip.NewReader(in)
	if err != nil {
		return fail(err)
	}
	tr := tar.NewReader(gz)
	h, err := tr.Next()
	if err != nil || h.Name != "manifest.json" {
		return fail(err)
	}
	if err := json.NewDecoder(io.LimitReader(tr, 1<<20)).Decode(&rep.Manifest); err != nil {
		return fail(err)
	}
	if rep.Format != 1 {
		return rep, fmt.Errorf("backup format %d is not known to this trapdoor: update it first", rep.Format)
	}

	// The passphrase was right (the first chunk opened): from here on every
	// error means a damaged file. io errors of r itself look the same.
	parts := map[string]*Part{}
	for _, n := range rep.Parts {
		parts[n] = &Part{Name: n}
	}
	failed := map[string]bool{}
	dbOK, stateOK := false, false
	for {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return rep, ErrDamaged
		}
		if n, ok := strings.CutSuffix(h.Name, ".error"); ok && parts[n] != nil {
			msg, err := io.ReadAll(io.LimitReader(tr, 1000))
			if err != nil {
				return rep, ErrDamaged
			}
			failed[n] = true
			rep.Problems = append(rep.Problems, fmt.Sprintf("%s could not be backed up: %s", partTitle(n), bytes.TrimSpace(msg)))
			continue
		}
		name, rel := splitPart(h.Name)
		start, err := io.ReadAll(io.LimitReader(tr, int64(len(sqliteMagic))))
		if err == nil {
			_, err = io.Copy(io.Discard, tr)
		}
		if err != nil {
			return rep, ErrDamaged
		}
		p := parts[name]
		if p == nil || h.Typeflag != tar.TypeReg {
			continue
		}
		p.Files++
		p.Bytes += h.Size
		switch {
		case name == "web" && rel == "trapdoor.db":
			dbOK = string(start) == sqliteMagic
		case name == "server":
			stateOK = stateOK || rel == "server.json"
		default:
			if s, ok := serverOf(rel); ok {
				p.Servers = append(p.Servers, s)
			}
		}
	}
	// The end of the archive is not the end of the file: read on to gzip's
	// checksum and the last encrypted chunk.
	if _, err := io.Copy(io.Discard, gz); err != nil {
		return rep, ErrDamaged
	}

	for _, n := range rep.Parts {
		p := parts[n]
		sort.Slice(p.Servers, func(i, j int) bool { return p.Servers[i].ID < p.Servers[j].ID })
		rep.Contents = append(rep.Contents, *p)
		switch {
		case failed[n]:
		case p.Files == 0:
			rep.Problems = append(rep.Problems, partTitle(n)+": no files in the backup")
		case n == "web" && !dbOK:
			rep.Problems = append(rep.Problems, "the web database is missing or not a database")
		case n == "server" && !stateOK:
			rep.Problems = append(rep.Problems, "the server's description (server.json) is missing")
		}
	}
	return rep, nil
}

func partTitle(name string) string {
	switch {
	case name == "agent":
		return "this node"
	case name == "web":
		return "the web database"
	case name == "server":
		return "the server"
	}
	return "node " + strings.TrimPrefix(name, "hosts/")
}

// splitPart splits an entry's name into its part and the path in it.
func splitPart(name string) (part, rel string) {
	part, rel, _ = strings.Cut(name, "/")
	if part == "hosts" {
		var host string
		host, rel, _ = strings.Cut(rel, "/")
		part = "hosts/" + host
	}
	return part, rel
}

// serverOf recognises the file that makes a VPN server in an agent's part.
func serverOf(rel string) (Server, bool) {
	dir, base := path.Split(rel)
	dir = strings.TrimSuffix(dir, "/")
	switch {
	case dir == "wireguard" || dir == "amneziawg":
		id, ok := strings.CutSuffix(base, ".json")
		if !ok || strings.Contains(id, ".") { // <id>.scripts.json
			return Server{}, false
		}
		return Server{Type: dir, ID: id}, true
	case base != "server.conf":
		return Server{}, false
	case dir == "openvpn":
		return Server{Type: "openvpn", ID: "openvpn"}, true
	}
	// Added servers, in the OpenVPN directory or on their own.
	if parent, id := path.Split(dir); parent == "openvpn/servers/" || parent == "openvpn-servers/" {
		return Server{Type: "openvpn", ID: id}, true
	}
	return Server{}, false
}
