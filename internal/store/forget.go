package store

import "context"

// clientTables hold what an admin set for a client, by server (agent) and
// client. A deleted client's rows go, or a new one with its name would get
// them; TestForgetCoversEveryTable fails when a table is missing here. The
// recorded history stays.
var clientTables = []string{"client_emails", "client_notify", "client_info", "owner_clients", "device_clients"}

// ForgetClient drops what was set for a deleted client.
func (db *DB) ForgetClient(ctx context.Context, k ClientKey) error {
	return db.forget(ctx, clientTables, `agent = ? AND client = ?`, k.Server, k.Name)
}

// ForgetServer drops what was set for a removed server and its clients.
func (db *DB) ForgetServer(ctx context.Context, server string) error {
	return db.forget(ctx, append([]string{"server_purpose"}, clientTables...), `agent = ?`, server)
}

func (db *DB) forget(ctx context.Context, tables []string, where string, args ...any) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	for _, t := range tables {
		if _, err := tx.ExecContext(ctx, `DELETE FROM `+t+` WHERE `+where, args...); err != nil {
			return err
		}
	}
	return tx.Commit()
}
