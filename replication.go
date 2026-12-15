package opengauss

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
)

// LogicalChange is one row returned by the SQL logical decoding interface.
// Data is the output plugin's text (for mppdb_decoding it is delimited BEGIN,
// JSON change and COMMIT lines; others such as wal2json return JSON).
type LogicalChange struct {
	Location string
	Xid      int64
	Data     string
}

const (
	logicalGetChanges  = "pg_logical_slot_get_changes"
	logicalPeekChanges = "pg_logical_slot_peek_changes"
)

// CreateLogicalSlot creates a logical replication slot with output plugin.
// The server needs wal_level=logical, a free slot (max_replication_slots) and
// an account with replication rights. It is the SQL function interface, not
// the streaming replication protocol.
func CreateLogicalSlot(ctx context.Context, db *sql.DB, slot, plugin string) error {
	if db == nil {
		return errors.New("opengauss: CreateLogicalSlot needs a database handle")
	}
	if slot == "" {
		return errors.New("opengauss: the logical slot name is empty")
	}
	if plugin == "" {
		return errors.New("opengauss: the logical output plugin is empty")
	}
	if _, err := db.ExecContext(ctx,
		"SELECT pg_create_logical_replication_slot($1, $2)", slot, plugin); err != nil {
		return fmt.Errorf("opengauss: create logical slot %q: %w", slot, err)
	}
	return nil
}

// DropLogicalSlot drops a logical replication slot.
func DropLogicalSlot(ctx context.Context, db *sql.DB, slot string) error {
	if db == nil {
		return errors.New("opengauss: DropLogicalSlot needs a database handle")
	}
	if slot == "" {
		return errors.New("opengauss: the logical slot name is empty")
	}
	if _, err := db.ExecContext(ctx, "SELECT pg_drop_replication_slot($1)", slot); err != nil {
		return fmt.Errorf("opengauss: drop logical slot %q: %w", slot, err)
	}
	return nil
}

// ReadLogicalChanges consumes pending changes from a logical slot. limit > 0
// caps the rows returned through the function's upto_nchanges argument; zero
// or a negative value reads everything pending. A slot retains changes until
// they are consumed, so the caller must keep polling and drop the slot when
// done.
func ReadLogicalChanges(ctx context.Context, db *sql.DB, slot string, limit int) ([]LogicalChange, error) {
	return readLogicalChanges(ctx, db, logicalGetChanges, slot, limit)
}

// PeekLogicalChanges reads pending changes without consuming them, so the
// next call sees the same rows. The limit rules match ReadLogicalChanges.
func PeekLogicalChanges(ctx context.Context, db *sql.DB, slot string, limit int) ([]LogicalChange, error) {
	return readLogicalChanges(ctx, db, logicalPeekChanges, slot, limit)
}

func logicalChangesQuery(function string, limit int) string {
	if limit > 0 {
		return "SELECT location, xid, data FROM " + function + "($1, NULL, $2::integer)"
	}
	return "SELECT location, xid, data FROM " + function + "($1, NULL, NULL)"
}

func readLogicalChanges(ctx context.Context, db *sql.DB, function, slot string, limit int) ([]LogicalChange, error) {
	if db == nil {
		return nil, errors.New("opengauss: reading logical changes needs a database handle")
	}
	if slot == "" {
		return nil, errors.New("opengauss: the logical slot name is empty")
	}
	args := []any{slot}
	if limit > 0 {
		args = append(args, limit)
	}
	rows, err := db.QueryContext(ctx, logicalChangesQuery(function, limit), args...)
	if err != nil {
		return nil, fmt.Errorf("opengauss: read logical slot %q: %w", slot, err)
	}
	defer func() { _ = rows.Close() }()
	var changes []LogicalChange
	for rows.Next() {
		var change LogicalChange
		if err := rows.Scan(&change.Location, &change.Xid, &change.Data); err != nil {
			return nil, fmt.Errorf("opengauss: scan logical slot %q: %w", slot, err)
		}
		changes = append(changes, change)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("opengauss: read logical slot %q: %w", slot, err)
	}
	if err := rows.Close(); err != nil {
		return nil, fmt.Errorf("opengauss: close logical slot %q: %w", slot, err)
	}
	return changes, nil
}
