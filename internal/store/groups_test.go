package store

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"testing"
	"time"
)

func TestGroups(t *testing.T) {
	ctx := context.Background()
	db, err := Open(ctx, filepath.Join(t.TempDir(), "td.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	now := time.Date(2027, 1, 1, 12, 0, 0, 0, time.UTC)
	id, err := db.AddGroup(ctx, "Home", "openvpn")
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AddGroupMember(ctx, id, GroupMember{Server: "vps.openvpn", Remote: "remote b 1194"}, []string{"alice", "bob"}, now); err != nil {
		t.Fatal(err)
	}
	// One group per server, as main server or as another one.
	_, twice := db.AddGroup(ctx, "B", "openvpn")
	_, asMain := db.AddGroup(ctx, "B", "vps.openvpn")
	again := db.AddGroupMember(ctx, id, GroupMember{Server: "vps.openvpn"}, nil, now)
	self := db.AddGroupMember(ctx, id, GroupMember{Server: "openvpn"}, nil, now)
	for i, err := range []error{twice, asMain, again, self} {
		if !errors.Is(err, ErrInGroup) {
			t.Errorf("%d: %v, want ErrInGroup", i, err)
		}
	}
	if err := db.ProfileTaken(ctx, "openvpn", "alice"); err != nil {
		t.Fatal(err)
	}
	if err := db.ProfileTaken(ctx, "other", "bob"); err != nil {
		t.Fatal(err)
	}
	if err := db.MemberSynced(ctx, "vps.openvpn", "h1", []string{"0A"}, now); err != nil {
		t.Fatal(err)
	}
	gs, err := db.Groups(ctx)
	if err != nil || len(gs) != 1 || len(gs[0].Members) != 1 {
		t.Fatalf("groups: %+v, %v", gs, err)
	}
	if m := gs[0].Members[0]; fmt.Sprint(gs[0].OldClients) != "[bob]" || m.Hash != "h1" || !m.SyncedAt.Equal(now) || fmt.Sprint(m.Revoked) != "[0A]" {
		t.Errorf("group: %+v", gs[0])
	}
	if err := db.RemoveGroup(ctx, id); err != nil {
		t.Fatal(err)
	}
	if _, err := db.AddGroup(ctx, "B", "vps.openvpn"); err != nil {
		t.Errorf("the group's servers are not free again: %v", err)
	}
}
