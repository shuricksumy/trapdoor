package pki

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func memberPair(t *testing.T) (main, member *Store, crlCopy string) {
	t.Helper()
	ctx := context.Background()
	main, err := Init(filepath.Join(t.TempDir(), "pki"), InitOptions{}, Options{})
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range []IssueRequest{{Name: "server", Kind: KindServer}, {Name: "alice"}, {Name: "bob"}} {
		if _, err := main.Issue(ctx, r); err != nil {
			t.Fatal(err)
		}
	}
	snap, err := main.Snapshot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	crlCopy = filepath.Join(dir, "crl.pem")
	member, err = CreateMember(filepath.Join(dir, "pki"), snap, Options{CRLCopies: []string{crlCopy}})
	if err != nil {
		t.Fatal(err)
	}
	return main, member, crlCopy
}

func follow(t *testing.T, main, member *Store) {
	t.Helper()
	snap, err := main.Snapshot(context.Background())
	if err == nil {
		err = member.Replace(context.Background(), snap)
	}
	if err != nil {
		t.Fatal(err)
	}
}

func TestMemberFollows(t *testing.T) {
	ctx := context.Background()
	main, member, crlCopy := memberPair(t)
	for _, err := range []error{main.Revoke(ctx, "alice"), main.Remove(ctx, "bob")} {
		if err != nil {
			t.Fatal(err)
		}
	}
	if _, err := main.Issue(ctx, IssueRequest{Name: "carol"}); err != nil {
		t.Fatal(err)
	}
	follow(t, main, member)

	// Opened again, as after the agent's restart.
	member, err := Open(member.Dir(), Options{})
	if err != nil {
		t.Fatal(err)
	}
	want, _ := main.List(ctx)
	got, err := member.List(ctx)
	if err != nil || len(got) != len(want) {
		t.Fatalf("list: %+v, %v; want %+v", got, err, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("entry %d: %+v, want %+v", i, got[i], want[i])
		}
	}
	a, _ := os.ReadFile(filepath.Join(main.Dir(), "crl.pem"))
	b, _ := os.ReadFile(crlCopy)
	if string(a) != string(b) {
		t.Error("OpenVPN's CRL is not the main server's")
	}
}

// A member holds no private key of the CA or of a client, and changes nothing itself.
func TestMemberHasNoKeys(t *testing.T) {
	ctx := context.Background()
	_, member, _ := memberPair(t)
	if files, _ := os.ReadDir(filepath.Join(member.Dir(), "private")); len(files) != 0 {
		t.Errorf("private keys on a member: %v", files)
	}
	before, _ := os.ReadFile(filepath.Join(member.Dir(), "index.txt"))
	_, issue := member.Issue(ctx, IssueRequest{Name: "dave"})
	_, renew := member.Renew(ctx, "alice", 0)
	for what, err := range map[string]error{
		"issue": issue, "renew": renew, "revoke": member.Revoke(ctx, "alice"),
		"unrevoke": member.Unrevoke(ctx, "alice"), "remove": member.Remove(ctx, "alice"), "crl": member.GenCRL(ctx),
	} {
		if !errors.Is(err, ErrMember) {
			t.Errorf("%s: %v, want ErrMember", what, err)
		}
	}
	if after, _ := os.ReadFile(filepath.Join(member.Dir(), "index.txt")); string(after) != string(before) {
		t.Error("index.txt changed")
	}
}

func TestMemberRefuses(t *testing.T) {
	ctx := context.Background()
	main, member, _ := memberPair(t)
	other, _, _ := memberPair(t)
	foreign, _ := other.Snapshot(ctx)
	if err := member.Replace(ctx, foreign); err == nil {
		t.Error("another CA accepted")
	}
	good, _ := main.Snapshot(ctx)
	if err := main.Replace(ctx, good); err == nil {
		t.Error("a server with its own CA was overwritten")
	}
	mixed := good
	mixed.CRL = foreign.CRL
	if err := member.Replace(ctx, mixed); err == nil {
		t.Error("another CA's CRL accepted")
	}
	bad := good
	bad.Certs = map[string][]byte{"../../evil": good.CA}
	if err := member.Replace(ctx, bad); err == nil {
		t.Error("a path as serial accepted")
	}
	if _, err := CreateMember(main.Dir(), good, Options{}); !errors.Is(err, ErrAlreadyExists) {
		t.Errorf("member made over an existing PKI: %v", err)
	}
}
