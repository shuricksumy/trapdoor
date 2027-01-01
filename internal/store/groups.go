package store

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"
)

// Group is several OpenVPN servers with the same clients.
type Group struct {
	ID        int64
	Name      string
	Main      string // the server with the CA
	ChangedAt time.Time
	// OldClients had a profile when the last server was added.
	OldClients []string
	Members    []GroupMember
}

// GroupMember is a server that follows the group's main one.
type GroupMember struct {
	ID       int64
	Server   string
	Remote   string // its "remote" line in the client template
	Hash     string
	SyncedAt time.Time // zero: never
	Revoked  []string  // serials of the revoked clients it knows
}

// ErrInGroup: a server can be in one group only.
var ErrInGroup = errors.New("this server is in a group already")

func groupErr(err error) error {
	if err != nil && strings.Contains(err.Error(), "UNIQUE constraint failed") {
		return ErrInGroup
	}
	return err
}

// Groups lists every group with its members.
func (db *DB) Groups(ctx context.Context) ([]Group, error) {
	rows, err := db.QueryContext(ctx, `SELECT g.id, g.name, g.main, g.changed_at, g.old_clients,
		COALESCE(m.id, 0), COALESCE(m.server, ''), COALESCE(m.remote, ''), COALESCE(m.hash, ''), COALESCE(m.synced_at, 0), COALESCE(m.revoked, '[]')
		FROM server_groups g LEFT JOIN group_members m ON m.group_id = g.id ORDER BY g.id, m.id`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []Group
	for rows.Next() {
		var g Group
		var m GroupMember
		var changed, synced int64
		var old, revoked string
		if err := rows.Scan(&g.ID, &g.Name, &g.Main, &changed, &old, &m.ID, &m.Server, &m.Remote, &m.Hash, &synced, &revoked); err != nil {
			return nil, err
		}
		if len(out) == 0 || out[len(out)-1].ID != g.ID {
			g.ChangedAt = time.Unix(changed, 0).UTC()
			if err := json.Unmarshal([]byte(old), &g.OldClients); err != nil {
				return nil, err
			}
			out = append(out, g)
		}
		if m.ID != 0 {
			if synced != 0 {
				m.SyncedAt = time.Unix(synced, 0).UTC()
			}
			if err := json.Unmarshal([]byte(revoked), &m.Revoked); err != nil {
				return nil, err
			}
			last := &out[len(out)-1]
			last.Members = append(last.Members, m)
		}
	}
	return out, rows.Err()
}

// AddGroup makes a group of one server.
func (db *DB) AddGroup(ctx context.Context, name, main string) (int64, error) {
	var n int
	if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM group_members WHERE server = ?`, main).Scan(&n); err != nil {
		return 0, err
	}
	if n > 0 {
		return 0, ErrInGroup
	}
	res, err := db.ExecContext(ctx, `INSERT INTO server_groups (name, main) VALUES (?, ?)`, name, main)
	if err != nil {
		return 0, groupErr(err)
	}
	return res.LastInsertId()
}

// RenameGroup changes a group's name.
func (db *DB) RenameGroup(ctx context.Context, id int64, name string) error {
	_, err := db.ExecContext(ctx, `UPDATE server_groups SET name = ? WHERE id = ?`, name, id)
	return err
}

// RemoveGroup forgets a group and its members.
func (db *DB) RemoveGroup(ctx context.Context, id int64) error {
	_, err := db.ExecContext(ctx, `DELETE FROM server_groups WHERE id = ?`, id)
	return err
}

// AddGroupMember adds a server; clients have a profile without it.
func (db *DB) AddGroupMember(ctx context.Context, group int64, m GroupMember, clients []string, now time.Time) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	var n int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM server_groups WHERE main = ?`, m.Server).Scan(&n); err != nil {
		return err
	}
	if n > 0 {
		return ErrInGroup
	}
	if clients == nil {
		clients = []string{}
	}
	old, err := json.Marshal(clients)
	if err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO group_members (group_id, server, remote) VALUES (?, ?, ?)`, group, m.Server, m.Remote); err != nil {
		return groupErr(err)
	}
	if _, err := tx.ExecContext(ctx, `UPDATE server_groups SET changed_at = ?, old_clients = ? WHERE id = ?`, now.Unix(), string(old), group); err != nil {
		return err
	}
	return tx.Commit()
}

// RemoveGroupMember takes a server out of its group.
func (db *DB) RemoveGroupMember(ctx context.Context, server string) error {
	_, err := db.ExecContext(ctx, `DELETE FROM group_members WHERE server = ?`, server)
	return err
}

// MemberSynced records the state a member has.
func (db *DB) MemberSynced(ctx context.Context, server, hash string, revoked []string, now time.Time) error {
	if revoked == nil {
		revoked = []string{}
	}
	data, err := json.Marshal(revoked)
	if err != nil {
		return err
	}
	_, err = db.ExecContext(ctx, `UPDATE group_members SET hash = ?, synced_at = ?, revoked = ? WHERE server = ?`, hash, now.Unix(), string(data), server)
	return err
}

// ProfileTaken records that a client's current profile, with every server of
// the group, was downloaded or sent.
func (db *DB) ProfileTaken(ctx context.Context, main, client string) error {
	_, err := db.ExecContext(ctx, `UPDATE server_groups SET old_clients =
		(SELECT COALESCE(json_group_array(value), '[]') FROM json_each(old_clients) WHERE value != ?) WHERE main = ?`, client, main)
	return err
}
