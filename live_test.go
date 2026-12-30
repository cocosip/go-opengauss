package opengauss

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"database/sql"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"math"
	"math/big"
	"net"
	"os"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/cocosip/go-opengauss/hstore"
)

// liveTableName returns a table name that no other run can already own. The
// process id alone repeats across runs, so the counter and the start time make
// the name unique and a leftover table cannot disturb a fresh run.
func liveTableName(prefix string) string {
	return fmt.Sprintf("%s_%d_%d_%d", prefix, os.Getpid(), liveTableSeq.Add(1), liveRunStamp)
}

// liveRunStamp identifies this process, so a name from an earlier run is never
// mistaken for one of this run's tables.
var liveRunStamp = time.Now().UnixNano() % 1_000_000

// liveTableSeq numbers the tables a single run creates.
var liveTableSeq atomic.Int32

// TestLiveFirstMilestone runs the minimum acceptance steps against a
// real openGauss server. It is skipped unless OPENGAUSS_DSN is set, because a
// live result cannot be produced offline. The DSN must point at a disposable
// database whose account may create temporary tables.
func TestLiveFirstMilestone(t *testing.T) {
	dsn := os.Getenv("OPENGAUSS_DSN")
	if dsn == "" {
		t.Skip("set OPENGAUSS_DSN to run against a live openGauss server")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	connector, err := NewConnector(dsn)
	if err != nil {
		t.Fatalf("NewConnector: %v", err)
	}
	db := sql.OpenDB(connector)
	defer func() { _ = db.Close() }()

	if err := db.PingContext(ctx); err != nil {
		t.Fatalf("PingContext: %v", err)
	}

	var version string
	if err := db.QueryRowContext(ctx, "SELECT version()").Scan(&version); err != nil {
		t.Fatalf("SELECT version(): %v", err)
	}
	if version == "" {
		t.Fatal("server returned an empty version banner")
	}
	t.Logf("server version: %s", version)

	var bound int
	if err := db.QueryRowContext(ctx, "SELECT $1::integer", 42).Scan(&bound); err != nil {
		t.Fatalf("bound integer: %v", err)
	}
	if bound != 42 {
		t.Errorf("bound integer = %d, want 42", bound)
	}

	// Keep the temporary table and the transaction on one pinned connection so
	// a pool switch cannot hide session or rollback errors.
	pinned, err := db.Conn(ctx)
	if err != nil {
		t.Fatalf("db.Conn: %v", err)
	}
	defer func() { _ = pinned.Close() }()

	// The banner is the only product signal: openGauss reports a
	// PostgreSQL-compatible server_version.
	detected, err := DetectServerVersion(ctx, pinned)
	if err != nil {
		t.Fatalf("DetectServerVersion: %v", err)
	}
	t.Logf("product version: %s", detected)
	if detected.Product == "" || detected.Major == 0 {
		t.Errorf("the banner %q did not name a product and version", detected.Raw)
	}

	if _, err := pinned.ExecContext(ctx, "CREATE TEMPORARY TABLE opengauss_milestone (v integer)"); err != nil {
		t.Fatalf("CREATE TEMPORARY TABLE: %v", err)
	}
	tx, err := pinned.BeginTx(ctx, nil)
	if err != nil {
		t.Fatalf("BeginTx: %v", err)
	}
	if _, err := tx.ExecContext(ctx, "INSERT INTO opengauss_milestone (v) VALUES ($1)", 7); err != nil {
		t.Fatalf("INSERT: %v", err)
	}
	if err := tx.Rollback(); err != nil {
		t.Fatalf("Rollback: %v", err)
	}

	var count int
	if err := pinned.QueryRowContext(ctx, "SELECT count(*) FROM opengauss_milestone").Scan(&count); err != nil {
		t.Fatalf("count after rollback: %v", err)
	}
	if count != 0 {
		t.Errorf("count after rollback = %d, want 0", count)
	}
}

// TestLiveCapabilities checks the capability report on a real session and that
// the second call is served from the per-connection cache.
func TestLiveCapabilities(t *testing.T) {
	dsn := os.Getenv("OPENGAUSS_DSN")
	if dsn == "" {
		t.Skip("set OPENGAUSS_DSN to run against a live openGauss server")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	db, err := sql.Open("opengauss", dsn)
	if err != nil {
		t.Fatalf("sql.Open: %v", err)
	}
	defer func() { _ = db.Close() }()
	pinned, err := db.Conn(ctx)
	if err != nil {
		t.Fatalf("db.Conn: %v", err)
	}
	defer func() { _ = pinned.Close() }()

	capabilities, err := DetectCapabilities(ctx, pinned)
	if err != nil {
		t.Fatalf("DetectCapabilities: %v", err)
	}
	if !capabilities.VersionKnown || capabilities.Version.Product == "" {
		t.Errorf("version = %+v, known %v; want a product banner", capabilities.Version, capabilities.VersionKnown)
	}
	for name, capability := range map[string]Capability{
		"Hstore":          capabilities.Hstore,
		"VectorTypes":     capabilities.VectorTypes,
		"LogicalDecoding": capabilities.LogicalDecoding,
		"ListenNotify":    capabilities.ListenNotify,
		"CopyProgress":    capabilities.CopyProgress,
	} {
		if capability.State == CapabilityUnknown || capability.Evidence == "" {
			t.Errorf("%s = %+v, want a resolved state with evidence", name, capability)
		}
	}
	again, err := DetectCapabilities(ctx, pinned)
	if err != nil {
		t.Fatalf("second DetectCapabilities: %v", err)
	}
	if again != capabilities {
		t.Errorf("second report = %+v, want %+v", again, capabilities)
	}
}

// TestLiveNotifications runs the F09 acceptance steps against a real server: a
// listener session and a separate publishing session, delivery only at commit,
// rollback, self-notification through the listener session and UNLISTEN. It is
// skipped unless OPENGAUSS_DSN is set.
func TestLiveNotifications(t *testing.T) {
	dsn := os.Getenv("OPENGAUSS_DSN")
	if dsn == "" {
		t.Skip("set OPENGAUSS_DSN to run against a live openGauss server")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	connector, err := NewConnector(dsn)
	if err != nil {
		t.Fatalf("NewConnector: %v", err)
	}
	db := sql.OpenDB(connector)
	defer func() { _ = db.Close() }()
	if err := db.PingContext(ctx); err != nil {
		t.Fatalf("PingContext: %v", err)
	}

	listener, err := NewListener(dsn, time.Second, time.Minute)
	if err != nil {
		t.Fatalf("NewListener: %v", err)
	}
	defer func() { _ = listener.Close() }()

	channel := fmt.Sprintf("opengauss_live_%d", os.Getpid())
	if err := listener.Listen(channel); err != nil {
		var serverErr *Error
		if errors.As(err, &serverErr) && serverErr.Code == "0A000" &&
			strings.Contains(serverErr.Message, "thread pool") {
			t.Skipf("the server rejects LISTEN in thread pool mode: %v", err)
		}
		t.Fatalf("Listen: %v", err)
	}

	publish := func(payload string) {
		t.Helper()
		if _, err := db.ExecContext(ctx, "SELECT pg_notify($1, $2)", channel, payload); err != nil {
			t.Fatalf("pg_notify(%q): %v", payload, err)
		}
	}
	expectNotification := func(want string) {
		t.Helper()
		select {
		case notification, ok := <-listener.NotificationChannel():
			if !ok {
				t.Fatal("the notification channel was closed")
			}
			if notification.Channel != channel || notification.Extra != want {
				t.Fatalf("notification = %+v, want payload %q on %q", notification, want, channel)
			}
		case <-time.After(30 * time.Second):
			t.Fatalf("no notification with payload %q arrived", want)
		}
	}
	expectNoNotification := func(why string) {
		t.Helper()
		select {
		case notification := <-listener.NotificationChannel():
			t.Fatalf("unexpected notification %+v: %s", notification, why)
		case <-time.After(500 * time.Millisecond):
		}
	}

	// A committed NOTIFY from another session reaches the listener.
	publish("committed")
	expectNotification("committed")

	// A listener can notify itself; the session is autocommit, so this commits
	// immediately.
	if err := listener.Notify(channel, "self"); err != nil {
		t.Fatalf("Listener.Notify: %v", err)
	}
	expectNotification("self")

	// A NOTIFY inside a rolled-back transaction is never delivered.
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatalf("BeginTx: %v", err)
	}
	if _, err := tx.ExecContext(ctx, "SELECT pg_notify($1, $2)", channel, "rolled back"); err != nil {
		t.Fatalf("pg_notify in a transaction: %v", err)
	}
	if err := tx.Rollback(); err != nil {
		t.Fatalf("Rollback: %v", err)
	}
	expectNoNotification("a rolled-back NOTIFY must not be delivered")

	// A NOTIFY inside a committed transaction is delivered at commit.
	tx, err = db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatalf("BeginTx: %v", err)
	}
	if _, err := tx.ExecContext(ctx, "SELECT pg_notify($1, $2)", channel, "committed in tx"); err != nil {
		t.Fatalf("pg_notify in a transaction: %v", err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatalf("Commit: %v", err)
	}
	expectNotification("committed in tx")

	// After UNLISTEN the session receives nothing more.
	if err := listener.Unlisten(channel); err != nil {
		t.Fatalf("Unlisten: %v", err)
	}
	publish("after unlisten")
	expectNoNotification("the channel was unlistened")
}

// TestLiveMultiVectorSearch runs the F11 acceptance steps against a real
// server: a vector table, two search vectors in parallel, scan settings applied
// to each session and an ordered per-item result. It is skipped unless
// OPENGAUSS_DSN is set and the server provides the vector type.
func TestLiveMultiVectorSearch(t *testing.T) {
	dsn := os.Getenv("OPENGAUSS_DSN")
	if dsn == "" {
		t.Skip("set OPENGAUSS_DSN to run against a live openGauss server")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()

	connector, err := NewConnector(dsn)
	if err != nil {
		t.Fatalf("NewConnector: %v", err)
	}
	db := sql.OpenDB(connector)
	defer func() { _ = db.Close() }()
	db.SetMaxOpenConns(2)
	db.SetMaxIdleConns(2)

	// The table is permanent because each worker searches on its own session
	// and temporary tables are visible only to their creator.
	table := liveTableName("opengauss_live_vector")
	if _, err := db.ExecContext(ctx, "CREATE TABLE "+table+" (id integer, embedding vector(3))"); err != nil {
		t.Skipf("the server does not provide the vector type: %v", err)
	}
	defer func() {
		cleanupCtx, cleanupCancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cleanupCancel()
		_, _ = db.ExecContext(cleanupCtx, "DROP TABLE IF EXISTS "+table)
	}()

	for i, vector := range []string{"[1,0,0]", "[0,1,0]", "[0,0,1]"} {
		if _, err := db.ExecContext(ctx, "INSERT INTO "+table+" (id, embedding) VALUES ($1, $2::vector)", i+1, vector); err != nil {
			t.Fatalf("INSERT vector %d: %v", i+1, err)
		}
	}

	query := "SELECT id FROM " + table + " ORDER BY embedding <-> $1 LIMIT $2"
	results, err := ExecuteMultiSearch(ctx, db, query,
		[][]any{{"[1,0,0]", 2}, {"[0,1,0]", 2}},
		map[string]any{"enable_seqscan": "on"}, 2)
	if err != nil {
		t.Fatalf("ExecuteMultiSearch: %v", err)
	}
	if len(results) != 2 {
		t.Fatalf("results = %d, want 2", len(results))
	}
	for i, want := range []int64{1, 2} {
		if results[i].Err != nil {
			t.Fatalf("result %d: %v", i, results[i].Err)
		}
		if len(results[i].Rows) != 2 {
			t.Fatalf("result %d rows = %d, want the requested limit", i, len(results[i].Rows))
		}
		id, ok := results[i].Rows[0]["id"].(int64)
		if !ok || id != want {
			t.Errorf("result %d nearest id = %v, want %d", i, results[i].Rows[0]["id"], want)
		}
	}
}

// TestLiveCopyOut reads a COPY ... TO STDOUT stream from a real server: a NULL
// field, a tab inside a value and an early close that must leave the session
// usable for the next statement.
//
//nolint:gocyclo // live acceptance scenario reads top to bottom
func TestLiveCopyOut(t *testing.T) {
	dsn := os.Getenv("OPENGAUSS_DSN")
	if dsn == "" {
		t.Skip("set OPENGAUSS_DSN to run against a live openGauss server")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	connector, err := NewConnector(dsn)
	if err != nil {
		t.Fatalf("NewConnector: %v", err)
	}
	db := sql.OpenDB(connector)
	defer func() { _ = db.Close() }()

	table := liveTableName("opengauss_live_copy_out")
	if _, err := db.ExecContext(ctx, "CREATE TABLE "+table+" (id integer, label text)"); err != nil {
		t.Skipf("cannot create a table: %v", err)
	}
	defer func() {
		cleanupCtx, cleanupCancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cleanupCancel()
		_, _ = db.ExecContext(cleanupCtx, "DROP TABLE IF EXISTS "+table)
	}()
	if _, err := db.ExecContext(ctx, "INSERT INTO "+table+" (id, label) VALUES (1, 'one'), (2, NULL), (3, 'tab\there')"); err != nil {
		t.Fatalf("INSERT: %v", err)
	}

	rows, err := db.QueryContext(ctx, "COPY "+table+" TO STDOUT")
	if err != nil {
		t.Fatalf("COPY TO STDOUT: %v", err)
	}
	type record struct {
		id    string
		label any
	}
	var got []record
	for rows.Next() {
		var id string
		var label any
		if err := rows.Scan(&id, &label); err != nil {
			t.Fatalf("Scan: %v", err)
		}
		got = append(got, record{id: id, label: label})
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("Rows.Err: %v", err)
	}
	if err := rows.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	want := []record{{id: "1", label: "one"}, {id: "2", label: nil}, {id: "3", label: "tab\there"}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("rows = %#v, want %#v", got, want)
	}

	// A caller that stops early must leave the session synchronized.
	rows, err = db.QueryContext(ctx, "COPY "+table+" TO STDOUT")
	if err != nil {
		t.Fatalf("second COPY TO STDOUT: %v", err)
	}
	if !rows.Next() {
		t.Fatalf("second stream returned no row: %v", rows.Err())
	}
	if err := rows.Close(); err != nil {
		t.Fatalf("Close after one row: %v", err)
	}
	var count int
	if err := db.QueryRowContext(ctx, "SELECT count(*) FROM "+table).Scan(&count); err != nil {
		t.Fatalf("query after early close: %v", err)
	}
	if count != 3 {
		t.Errorf("count = %d, want 3", count)
	}

	// CSV output: the header line is skipped, NULL is an empty unquoted field,
	// and a separator and a quote are quoted with a doubled quote.
	if _, err := db.ExecContext(ctx, "INSERT INTO "+table+" (id, label) VALUES (4, 'comma, \"quote\"')"); err != nil {
		t.Fatalf("INSERT for CSV: %v", err)
	}
	rows, err = db.QueryContext(ctx, "COPY "+table+" TO STDOUT WITH (FORMAT csv, HEADER)")
	if err != nil {
		t.Fatalf("COPY TO STDOUT csv: %v", err)
	}
	var csvRows [][]any
	for rows.Next() {
		var id, label any
		if err := rows.Scan(&id, &label); err != nil {
			t.Fatalf("Scan CSV: %v", err)
		}
		csvRows = append(csvRows, []any{id, label})
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("Rows.Err CSV: %v", err)
	}
	if err := rows.Close(); err != nil {
		t.Fatalf("Close CSV: %v", err)
	}
	wantCSV := [][]any{{"1", "one"}, {"2", nil}, {"3", "tab\there"}, {"4", `comma, "quote"`}}
	if !reflect.DeepEqual(csvRows, wantCSV) {
		t.Fatalf("CSV rows = %#v, want %#v", csvRows, wantCSV)
	}

	// CSV input: the same quoting is written back through CopyInWithOptions.
	csvTable := table + "_in"
	if _, err := db.ExecContext(ctx, "CREATE TABLE "+csvTable+" (id integer, label text)"); err != nil {
		t.Fatalf("CREATE TABLE for CSV input: %v", err)
	}
	defer func() {
		cleanupCtx, cleanupCancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cleanupCancel()
		_, _ = db.ExecContext(cleanupCtx, "DROP TABLE IF EXISTS "+csvTable)
	}()
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatalf("BeginTx: %v", err)
	}
	copyIn, err := CopyInWithOptions(tx, csvTable, CopyInOptions{Format: CopyFormatCSV}, "id", "label")
	if err != nil {
		t.Fatalf("CopyInWithOptions: %v", err)
	}
	wantIn := [][]any{{int64(1), "one"}, {int64(2), nil}, {int64(3), "line\nbreak"}, {int64(4), `comma, "quote"`}}
	for i, row := range wantIn {
		if err := copyIn.Exec(row...); err != nil {
			t.Fatalf("CSV Exec row %d: %v", i+1, err)
		}
	}
	if err := copyIn.Close(); err != nil {
		t.Fatalf("CSV Close: %v", err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatalf("CSV Commit: %v", err)
	}
	var gotIn []any
	rows, err = db.QueryContext(ctx, "SELECT label FROM "+csvTable+" ORDER BY id")
	if err != nil {
		t.Fatalf("SELECT after CSV input: %v", err)
	}
	for rows.Next() {
		var label any
		if err := rows.Scan(&label); err != nil {
			t.Fatalf("Scan after CSV input: %v", err)
		}
		gotIn = append(gotIn, label)
	}
	if err := rows.Close(); err != nil {
		t.Fatalf("Close after CSV input: %v", err)
	}
	wantLabels := []any{"one", nil, "line\nbreak", `comma, "quote"`}
	if !reflect.DeepEqual(gotIn, wantLabels) {
		t.Fatalf("labels = %#v, want %#v", gotIn, wantLabels)
	}

	// Binary output returns the raw field bytes: an int4 is four big-endian
	// bytes and text is UTF-8, because the protocol names no types.
	rows, err = db.QueryContext(ctx, "COPY "+table+" (id, label) TO STDOUT WITH (FORMAT binary)")
	if err != nil {
		t.Fatalf("COPY TO STDOUT binary: %v", err)
	}
	binaryLabels := map[uint32]any{}
	for rows.Next() {
		var id, label any
		if err := rows.Scan(&id, &label); err != nil {
			t.Fatalf("Scan binary: %v", err)
		}
		raw, ok := id.([]byte)
		if !ok || len(raw) != 4 {
			t.Fatalf("binary id = %#v, want four bytes", id)
		}
		binaryLabels[binary.BigEndian.Uint32(raw)] = label
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("Rows.Err binary: %v", err)
	}
	if err := rows.Close(); err != nil {
		t.Fatalf("Close binary: %v", err)
	}
	wantBinary := map[uint32]any{
		1: []byte("one"),
		2: nil,
		3: []byte("tab\there"),
		4: []byte(`comma, "quote"`),
	}
	if !reflect.DeepEqual(binaryLabels, wantBinary) {
		t.Fatalf("binary labels = %#v, want %#v", binaryLabels, wantBinary)
	}
}

// TestLiveCopyBinaryIn round-trips raw binary COPY input on a real server. The
// COPY protocol carries no type OIDs, so every field is supplied in its binary
// representation: int4 is four big-endian bytes, text is UTF-8 bytes and bytea
// is the raw value.
func TestLiveCopyBinaryIn(t *testing.T) {
	dsn := os.Getenv("OPENGAUSS_DSN")
	if dsn == "" {
		t.Skip("set OPENGAUSS_DSN to run against a live openGauss server")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	db, err := sql.Open("opengauss", dsn)
	if err != nil {
		t.Fatalf("sql.Open: %v", err)
	}
	defer func() { _ = db.Close() }()

	table := liveTableName("opengauss_live_copy_binary")
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatalf("BeginTx: %v", err)
	}
	// The temporary table and the COPY stream share the transaction's physical
	// session, so the table cannot disappear between the two calls.
	if _, err := tx.ExecContext(ctx, "CREATE TEMP TABLE "+table+" (id int4, label text, payload bytea)"); err != nil {
		_ = tx.Rollback()
		t.Fatalf("CREATE TEMP TABLE: %v", err)
	}
	copyIn, err := CopyInWithOptions(tx, table,
		CopyInOptions{Format: CopyFormatBinary}, "id", "label", "payload")
	if err != nil {
		_ = tx.Rollback()
		t.Fatalf("CopyInWithOptions: %v", err)
	}
	if err := copyIn.Exec([]byte{0, 0, 0, 1}, "alpha", []byte{0xde, 0xad}); err != nil {
		t.Fatalf("binary row 1: %v", err)
	}
	if err := copyIn.Exec(nil, []byte{}, nil); err != nil {
		t.Fatalf("binary row 2: %v", err)
	}
	if err := copyIn.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}

	rows, err := tx.QueryContext(ctx, "SELECT id, label, payload FROM "+table+" ORDER BY label")
	if err != nil {
		t.Fatalf("SELECT after binary input: %v", err)
	}
	var (
		ids      []sql.NullInt64
		labels   []string
		payloads [][]byte
	)
	for rows.Next() {
		var id sql.NullInt64
		var label string
		var payload []byte
		if err := rows.Scan(&id, &label, &payload); err != nil {
			t.Fatalf("Scan: %v", err)
		}
		ids = append(ids, id)
		labels = append(labels, label)
		payloads = append(payloads, payload)
	}
	if err := rows.Close(); err != nil {
		t.Fatalf("Close rows: %v", err)
	}
	if err := tx.Rollback(); err != nil {
		t.Fatalf("Rollback: %v", err)
	}
	if want := []string{"", "alpha"}; !reflect.DeepEqual(labels, want) {
		t.Fatalf("labels = %#v, want %#v", labels, want)
	}
	if len(ids) != 2 || ids[0].Valid || !ids[1].Valid || ids[1].Int64 != 1 {
		t.Fatalf("ids = %#v, want NULL then 1", ids)
	}
	if len(payloads) != 2 || payloads[0] != nil || !bytes.Equal(payloads[1], []byte{0xde, 0xad}) {
		t.Fatalf("payloads = %#v, want nil then the raw bytes", payloads)
	}
}

// TestLiveCopyProgress checks the 7.0 pg_stat_progress_copy view while a COPY
// ... FROM STDIN stream is still open: another session must see the COPY for
// the streaming backend and its processed byte or tuple count. It skips when
// the view is absent (older builds) or when the server does not publish
// progress for this configuration.
func TestLiveCopyProgress(t *testing.T) {
	dsn := os.Getenv("OPENGAUSS_DSN")
	if dsn == "" {
		t.Skip("set OPENGAUSS_DSN to run against a live openGauss server")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	db, err := sql.Open("opengauss", dsn)
	if err != nil {
		t.Fatalf("sql.Open: %v", err)
	}
	defer func() { _ = db.Close() }()

	table := liveTableName("opengauss_live_copy_progress")
	if _, err := db.ExecContext(ctx, "CREATE TABLE "+table+" (id integer, label text)"); err != nil {
		t.Skipf("cannot create a table: %v", err)
	}
	defer func() {
		cleanupCtx, cleanupCancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cleanupCancel()
		_, _ = db.ExecContext(cleanupCtx, "DROP TABLE IF EXISTS "+table)
	}()

	pinned, err := db.Conn(ctx)
	if err != nil {
		t.Fatalf("db.Conn: %v", err)
	}
	defer func() { _ = pinned.Close() }()
	var relid int64
	if err := db.QueryRowContext(ctx,
		"SELECT oid FROM pg_catalog.pg_class WHERE relname = $1", table).Scan(&relid); err != nil {
		t.Fatalf("pg_class oid: %v", err)
	}
	tx, err := pinned.BeginTx(ctx, nil)
	if err != nil {
		t.Fatalf("BeginTx: %v", err)
	}
	defer func() { _ = tx.Rollback() }()
	copyIn, err := CopyInWithOptions(tx, table, CopyInOptions{Format: CopyFormatCSV}, "id", "label")
	if err != nil {
		t.Fatalf("CopyInWithOptions: %v", err)
	}

	var seen bool
	for i := 0; i < 5000 && !seen; i++ {
		if err := copyIn.Exec(int64(i), "payload"); err != nil {
			t.Fatalf("Exec row %d: %v", i+1, err)
		}
		if i%500 != 0 {
			continue
		}
		var bytesProcessed, tuplesProcessed int64
		err := db.QueryRowContext(ctx,
			"SELECT bytes_processed, tuples_processed FROM pg_stat_progress_copy WHERE relid = $1",
			relid).Scan(&bytesProcessed, &tuplesProcessed)
		if errors.Is(err, sql.ErrNoRows) {
			time.Sleep(50 * time.Millisecond)
			continue
		}
		if err != nil {
			t.Skipf("pg_stat_progress_copy is unavailable: %v", err)
		}
		if bytesProcessed > 0 || tuplesProcessed > 0 {
			seen = true
		}
	}
	if err := copyIn.Close(); err != nil {
		t.Fatalf("CopyIn Close: %v", err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatalf("Commit: %v", err)
	}
	if !seen {
		t.Skip("the server did not publish COPY progress for this configuration")
	}
}

// TestLiveEncodings verifies the UTF-8 client contract and a non-ASCII round
// trip against a real server, including bytea bytes that are not valid UTF-8.
func TestLiveEncodings(t *testing.T) {
	dsn := os.Getenv("OPENGAUSS_DSN")
	if dsn == "" {
		t.Skip("set OPENGAUSS_DSN to run against a live openGauss server")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	connector, err := NewConnector(dsn)
	if err != nil {
		t.Fatalf("NewConnector: %v", err)
	}
	db := sql.OpenDB(connector)
	defer func() { _ = db.Close() }()

	var encoding string
	if err := db.QueryRowContext(ctx, "SHOW client_encoding").Scan(&encoding); err != nil {
		t.Fatalf("SHOW client_encoding: %v", err)
	}
	if !strings.EqualFold(encoding, "UTF8") {
		t.Fatalf("client_encoding = %q, want UTF8", encoding)
	}

	const text = "héllo — 世界 🚀"
	var gotText string
	if err := db.QueryRowContext(ctx, "SELECT $1::text", text).Scan(&gotText); err != nil {
		t.Fatalf("non-ASCII round trip: %v", err)
	}
	if gotText != text {
		t.Errorf("text = %q, want %q", gotText, text)
	}

	raw := []byte{0xff, 0x00, 0x80}
	var gotRaw []byte
	if err := db.QueryRowContext(ctx, "SELECT $1::bytea", `\x`+hex.EncodeToString(raw)).Scan(&gotRaw); err != nil {
		t.Fatalf("bytea round trip: %v", err)
	}
	if !reflect.DeepEqual(gotRaw, raw) {
		t.Errorf("bytea = %x, want %x", gotRaw, raw)
	}

	var gotNull any = "sentinel"
	if err := db.QueryRowContext(ctx, "SELECT NULL::text").Scan(&gotNull); err != nil {
		t.Fatalf("NULL round trip: %v", err)
	}
	if gotNull != nil {
		t.Errorf("NULL = %v, want nil", gotNull)
	}
}

// TestLiveMultipleResultSets verifies a simple query batch on a live server: the
// first row-producing statement yields the rows, statements without rows are
// skipped and NextResultSet advances to the next set.
func TestLiveMultipleResultSets(t *testing.T) {
	dsn := os.Getenv("OPENGAUSS_DSN")
	if dsn == "" {
		t.Skip("set OPENGAUSS_DSN to run against a live openGauss server")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	connector, err := NewConnector(dsn)
	if err != nil {
		t.Fatalf("NewConnector: %v", err)
	}
	db := sql.OpenDB(connector)
	defer func() { _ = db.Close() }()

	rows, err := db.QueryContext(ctx, "SET application_name = 'multi-result'; SELECT 1; SELECT 'two'")
	if err != nil {
		t.Fatalf("QueryContext: %v", err)
	}
	defer func() { _ = rows.Close() }()
	if !rows.Next() {
		t.Fatalf("first set: %v", rows.Err())
	}
	var first int64
	if err := rows.Scan(&first); err != nil || first != 1 {
		t.Fatalf("first value = %d, err = %v", first, err)
	}
	if rows.Next() {
		t.Fatal("the first set returned an extra row")
	}
	if !rows.NextResultSet() {
		t.Fatalf("NextResultSet to the second set = false, err = %v", rows.Err())
	}
	if !rows.Next() {
		t.Fatalf("second set: %v", rows.Err())
	}
	var second string
	if err := rows.Scan(&second); err != nil || second != "two" {
		t.Fatalf("second value = %q, err = %v", second, err)
	}
	if rows.Next() {
		t.Fatal("the second set returned an extra row")
	}
	if rows.NextResultSet() {
		t.Fatal("a third set was reported")
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("rows error: %v", err)
	}
}

// TestLiveOfficialExamples runs the official openGauss Go guide's common
// operations against a live server: DDL, a prepared insert loop, a prepared
// update, row iteration, a scalar function, a manual transaction and a JSONB
// round trip. Every object it creates carries a unique suffix and is dropped
// again, so the DSN may point at a shared disposable database.
//
//nolint:gocyclo // live acceptance scenario reads top to bottom
func TestLiveOfficialExamples(t *testing.T) {
	dsn := os.Getenv("OPENGAUSS_DSN")
	if dsn == "" {
		t.Skip("set OPENGAUSS_DSN to run against a live openGauss server")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()

	connector, err := NewConnector(dsn)
	if err != nil {
		t.Fatalf("NewConnector: %v", err)
	}
	db := sql.OpenDB(connector)
	defer func() { _ = db.Close() }()
	// Cleanup must not block on a lock held by a failed test, so it uses a
	// bounded context instead of an unbounded one.
	cleanupCtx, cleanupCancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cleanupCancel()

	suffix := fmt.Sprintf("%d", time.Now().UnixNano())
	table := liveTableName("customer_t1")
	jsonTable := liveTableName("t_jsonb")
	funcName := "testproc_" + suffix
	insertSQL := "INSERT INTO " + table + " (c_customer_sk, c_customer_name) VALUES ($1, $2)"

	if _, err := db.ExecContext(ctx, "CREATE TABLE "+table+" (c_customer_sk INTEGER, c_customer_name VARCHAR(32))"); err != nil {
		t.Fatalf("CREATE TABLE: %v", err)
	}
	defer func() {
		if _, err := db.ExecContext(cleanupCtx, "DROP TABLE IF EXISTS "+table); err != nil {
			t.Logf("drop %s: %v", table, err)
		}
	}()

	stmt, err := db.PrepareContext(ctx, insertSQL)
	if err != nil {
		t.Fatalf("PrepareContext: %v", err)
	}
	for i := 0; i < 3; i++ {
		if _, err := stmt.ExecContext(ctx, i, fmt.Sprintf("data %d", i)); err != nil {
			t.Fatalf("insert %d: %v", i, err)
		}
	}
	if err := stmt.Close(); err != nil {
		t.Fatalf("stmt.Close: %v", err)
	}

	res, err := db.ExecContext(ctx, "UPDATE "+table+" SET c_customer_name = $1 WHERE c_customer_sk = $2", "new Data", 1)
	if err != nil {
		t.Fatalf("UPDATE: %v", err)
	}
	if affected, err := res.RowsAffected(); err != nil || affected != 1 {
		t.Fatalf("UPDATE RowsAffected = %d, %v; want 1, nil", affected, err)
	}

	rows, err := db.QueryContext(ctx, "SELECT c_customer_sk, c_customer_name FROM "+table+" ORDER BY c_customer_sk")
	if err != nil {
		t.Fatalf("QueryContext: %v", err)
	}
	defer func() { _ = rows.Close() }()
	wantNames := []string{"data 0", "new Data", "data 2"}
	var index int
	for rows.Next() {
		var sk int
		var name string
		if err := rows.Scan(&sk, &name); err != nil {
			t.Fatalf("Scan: %v", err)
		}
		if sk != index || name != wantNames[index] {
			t.Fatalf("row %d = %d/%q, want %d/%q", index, sk, name, index, wantNames[index])
		}
		index++
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("rows error: %v", err)
	}
	if err := rows.Close(); err != nil {
		t.Fatalf("rows close: %v", err)
	}
	if index != len(wantNames) {
		t.Fatalf("read %d rows, want %d", index, len(wantNames))
	}

	createFunction := "CREATE OR REPLACE FUNCTION " + funcName + "(a int, b int, c int) RETURNS int " +
		"AS $$ BEGIN RETURN a + b + c; END; $$ LANGUAGE plpgsql"
	if _, err := db.ExecContext(ctx, createFunction); err != nil {
		t.Fatalf("CREATE FUNCTION: %v", err)
	}
	defer func() {
		if _, err := db.ExecContext(cleanupCtx, "DROP FUNCTION IF EXISTS "+funcName+"(int, int, int)"); err != nil {
			t.Logf("drop function %s: %v", funcName, err)
		}
	}()
	var sum int
	if err := db.QueryRowContext(ctx, "SELECT "+funcName+"($1, $2, $3)", 20, 50, 90).Scan(&sum); err != nil {
		t.Fatalf("call function: %v", err)
	}
	if sum != 160 {
		t.Errorf("function result = %d, want 160", sum)
	}

	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatalf("BeginTx: %v", err)
	}
	// A failure before Commit or Rollback must not leave the transaction open,
	// because the deferred drops below would then wait on its locks.
	defer func(tx *sql.Tx) { _ = tx.Rollback() }(tx)
	if _, err := tx.ExecContext(ctx, insertSQL, 100, "tx-data"); err != nil {
		t.Fatalf("tx insert: %v", err)
	}
	if _, err := tx.ExecContext(ctx, "UPDATE "+table+" SET c_customer_name = $1 WHERE c_customer_sk = $2", "tx-updated", 100); err != nil {
		t.Fatalf("tx update: %v", err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatalf("Commit: %v", err)
	}
	var updated string
	if err := db.QueryRowContext(ctx, "SELECT c_customer_name FROM "+table+" WHERE c_customer_sk = 100").Scan(&updated); err != nil {
		t.Fatalf("read committed row: %v", err)
	}
	if updated != "tx-updated" {
		t.Errorf("committed name = %q, want tx-updated", updated)
	}

	tx, err = db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatalf("BeginTx (rollback): %v", err)
	}
	defer func(tx *sql.Tx) { _ = tx.Rollback() }(tx)
	if _, err := tx.ExecContext(ctx, insertSQL, 200, "rolled-back"); err != nil {
		t.Fatalf("rollback insert: %v", err)
	}
	if err := tx.Rollback(); err != nil {
		t.Fatalf("Rollback: %v", err)
	}
	var rolledBack int
	if err := db.QueryRowContext(ctx, "SELECT count(*) FROM "+table+" WHERE c_customer_sk = 200").Scan(&rolledBack); err != nil {
		t.Fatalf("count rolled-back row: %v", err)
	}
	if rolledBack != 0 {
		t.Errorf("rolled-back rows = %d, want 0", rolledBack)
	}

	if _, err := db.ExecContext(ctx, "CREATE TABLE "+jsonTable+" (id serial PRIMARY KEY, data jsonb)"); err != nil {
		t.Fatalf("CREATE JSONB TABLE: %v", err)
	}
	defer func() {
		if _, err := db.ExecContext(cleanupCtx, "DROP TABLE IF EXISTS "+jsonTable); err != nil {
			t.Logf("drop %s: %v", jsonTable, err)
		}
	}()
	document := `{"name":"Alice","age":30}`
	if _, err := db.ExecContext(ctx, "INSERT INTO "+jsonTable+" (data) VALUES ($1)", document); err != nil {
		t.Fatalf("JSONB insert: %v", err)
	}
	var raw string
	if err := db.QueryRowContext(ctx, "SELECT data FROM "+jsonTable).Scan(&raw); err != nil {
		t.Fatalf("JSONB select: %v", err)
	}
	var decoded struct {
		Name string `json:"name"`
		Age  int    `json:"age"`
	}
	if err := json.Unmarshal([]byte(raw), &decoded); err != nil {
		t.Fatalf("Unmarshal(%q): %v", raw, err)
	}
	if decoded.Name != "Alice" || decoded.Age != 30 {
		t.Errorf("decoded payload = %+v, want Alice/30", decoded)
	}
	var id int
	if err := db.QueryRowContext(ctx, "INSERT INTO "+jsonTable+" (data) VALUES ($1) RETURNING id", document).Scan(&id); err != nil {
		t.Fatalf("JSONB RETURNING: %v", err)
	}
	if id != 2 {
		t.Errorf("returned id = %d, want 2", id)
	}
}

// TestLiveTypes runs the F05 acceptance steps against a real server: text-mode
// decoding and ColumnTypes for the types the driver decodes, plus the container
// types it keeps as text. A dolphin-compatible B database changes some of the
// type rules, so those cases are asserted only where the server reports that
// compatibility mode.
//
//nolint:gocyclo // live acceptance scenario reads top to bottom
func TestLiveTypes(t *testing.T) {
	dsn := os.Getenv("OPENGAUSS_DSN")
	if dsn == "" {
		t.Skip("set OPENGAUSS_DSN to run against a live openGauss server")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	connector, err := NewConnector(dsn)
	if err != nil {
		t.Fatalf("NewConnector: %v", err)
	}
	db := sql.OpenDB(connector)
	defer func() { _ = db.Close() }()

	var compatibility string
	if err := db.QueryRowContext(ctx, "SHOW sql_compatibility").Scan(&compatibility); err != nil {
		t.Fatalf("SHOW sql_compatibility: %v", err)
	}
	t.Logf("sql_compatibility = %s", compatibility)

	// checkOne reads one column and compares the value with reflect.DeepEqual,
	// so a nil want asserts NULL and a []byte want asserts exact bytes.
	checkOne := func(t *testing.T, query, wantType string, want any) {
		t.Helper()
		rows, err := db.QueryContext(ctx, query)
		if err != nil {
			t.Fatalf("%s: %v", query, err)
		}
		defer func() { _ = rows.Close() }()
		types, err := rows.ColumnTypes()
		if err != nil {
			t.Fatalf("ColumnTypes: %v", err)
		}
		if len(types) != 1 {
			t.Fatalf("%d columns, want 1", len(types))
		}
		if got := types[0].DatabaseTypeName(); !strings.EqualFold(got, wantType) {
			t.Errorf("DatabaseTypeName = %q, want %q", got, wantType)
		}
		if !rows.Next() {
			t.Fatalf("no row: %v", rows.Err())
		}
		var got any
		if err := rows.Scan(&got); err != nil {
			t.Fatalf("Scan: %v", err)
		}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("value = %#v (%T), want %#v (%T)", got, got, want, want)
		}
		if err := rows.Err(); err != nil {
			t.Fatalf("Rows.Err: %v", err)
		}
	}

	t.Run("scalars", func(t *testing.T) {
		checkOne(t, "SELECT true", "bool", true)
		checkOne(t, "SELECT false", "bool", false)
		checkOne(t, "SELECT NULL::bool", "bool", nil)
		checkOne(t, "SELECT 32767::int2", "int2", int64(32767))
		checkOne(t, "SELECT (-2147483648)::int4", "int4", int64(-2147483648))
		checkOne(t, "SELECT 9223372036854775807::int8", "int8", int64(9223372036854775807))
		checkOne(t, "SELECT 0.5::float4", "float4", 0.5)
		checkOne(t, "SELECT (-1.25)::float8", "float8", -1.25)
		checkOne(t, "SELECT 'plain'::text", "text", "plain")
		// A mode follows Oracle's empty-string-is-NULL rule, so the server sends
		// NULL for an empty text or bytea value; the driver must not invent "".
		emptyText, emptyBytea := any(""), any([]byte{})
		if compatibility == "A" {
			emptyText, emptyBytea = nil, nil
		}
		checkOne(t, "SELECT ''::text", "text", emptyText)
		checkOne(t, "SELECT 'v'::varchar(10)", "varchar", "v")
		// B mode reads a double-quoted token as a string, so the internal
		// "char" type cannot be named there; ::char is a different type.
		if compatibility != "B" {
			checkOne(t, "SELECT 'c'::\"char\"", "char", "c")
		}
		checkOne(t, "SELECT 'A0EEBC99-9C0B-4EF8-BB6D-6BB9BD380A11'::uuid",
			"uuid", "a0eebc99-9c0b-4ef8-bb6d-6bb9bd380a11")
		checkOne(t, `SELECT '\x00ff80'::bytea`, "bytea", []byte{0x00, 0xff, 0x80})
		checkOne(t, "SELECT ''::bytea", "bytea", emptyBytea)
		checkOne(t, "SELECT B'1010'", "bit", "1010")
		checkOne(t, "SELECT '1 day 02:03:04'::interval", "interval", "1 day 02:03:04")
		// timetz stays the server's text; no Go time-of-day type would keep
		// the offset, so the driver does not decode it.
		checkOne(t, "SELECT '12:34:56+08'::timetz", "timetz", "12:34:56+08")
		// Numeric keeps every digit as text, so no precision is lost to a float.
		checkOne(t, "SELECT CAST(123456789012345678901234567890 AS numeric(38,0))",
			"numeric", "123456789012345678901234567890")
		checkOne(t, "SELECT 12.345::numeric(8,3)", "numeric", "12.345")
		dateType := "date"
		if compatibility == "A" {
			// Oracle's DATE carries a time, so A mode reports this cast as
			// timestamp without time zone.
			dateType = "timestamp"
		}
		checkOne(t, "SELECT '2024-02-29'::date", dateType,
			time.Date(2024, 2, 29, 0, 0, 0, 0, time.UTC))
		// A timestamp with a fractional precision keeps the fraction; the zone
		// the server appends is decoded into a fixed offset, which is what the
		// value below compares against.
		var zoned any
		if err := db.QueryRowContext(ctx,
			"SELECT '2024-02-29 13:14:15.123456'::timestamp(6)").Scan(&zoned); err != nil {
			t.Fatalf("timestamp(6): %v", err)
		}
		stamp, ok := zoned.(time.Time)
		if !ok {
			t.Fatalf("timestamp(6) = %#v, want a time.Time", zoned)
		}
		if stamp.Year() != 2024 || stamp.Month() != time.February || stamp.Day() != 29 ||
			stamp.Hour() != 13 || stamp.Minute() != 14 || stamp.Second() != 15 ||
			stamp.Nanosecond() != 123456000 {
			t.Errorf("timestamp(6) = %v, want 2024-02-29 13:14:15.123456", stamp)
		}
	})

	t.Run("containers stay text", func(t *testing.T) {
		checkOne(t, "SELECT ARRAY[1,2,3]", "int4[]", "{1,2,3}")
		checkOne(t, `SELECT ARRAY['a,b','c"d']`, "text[]", `{"a,b","c\"d"}`)
		checkOne(t, "SELECT ARRAY[[1,2],[3,4]]", "int4[]", "{{1,2},{3,4}}")
		checkOne(t, "SELECT NULL::int4[]", "int4[]", nil)
	})

	// ColumnTypes metadata comes from the type modifier in RowDescription, so it
	// needs real columns: a literal carries no modifier.
	t.Run("column metadata", func(t *testing.T) {
		pinned, err := db.Conn(ctx)
		if err != nil {
			t.Fatalf("db.Conn: %v", err)
		}
		defer func() { _ = pinned.Close() }()
		if _, err := pinned.ExecContext(ctx, `CREATE TEMPORARY TABLE opengauss_live_types (
			v10 varchar(10),
			c5 char(5),
			b4 bit(4),
			n83 numeric(8,3),
			stamp timestamptz
		)`); err != nil {
			t.Skipf("cannot create a temporary table: %v", err)
		}
		rows, err := pinned.QueryContext(ctx,
			"SELECT v10, c5, b4, n83, stamp FROM opengauss_live_types")
		if err != nil {
			t.Fatalf("select: %v", err)
		}
		defer func() { _ = rows.Close() }()
		types, err := rows.ColumnTypes()
		if err != nil {
			t.Fatalf("ColumnTypes: %v", err)
		}
		for _, c := range []struct {
			name      string
			wantType  string
			length    int64
			lengthOK  bool
			precision int64
			scale     int64
			scaleOK   bool
		}{
			{name: "v10", wantType: "varchar", length: 10, lengthOK: true},
			{name: "c5", wantType: "bpchar", length: 5, lengthOK: true},
			{name: "b4", wantType: "bit", length: 4, lengthOK: true},
			{name: "n83", wantType: "numeric", precision: 8, scale: 3, scaleOK: true},
			{name: "stamp", wantType: "timestamptz"},
		} {
			column, found := columnByName(types, c.name)
			if !found {
				t.Fatalf("column %s is missing", c.name)
			}
			if !strings.EqualFold(column.DatabaseTypeName(), c.wantType) {
				t.Errorf("%s type = %q, want %q", c.name, column.DatabaseTypeName(), c.wantType)
			}
			if length, ok := column.Length(); ok != c.lengthOK || length != c.length {
				t.Errorf("%s Length = %d, ok %v, want %d, %v", c.name, length, ok, c.length, c.lengthOK)
			}
			precision, scale, ok := column.DecimalSize()
			if ok != c.scaleOK || precision != c.precision || scale != c.scale {
				t.Errorf("%s DecimalSize = %d, %d, %v, want %d, %d, %v",
					c.name, precision, scale, ok, c.precision, c.scale, c.scaleOK)
			}
			// RowDescription carries no nullability, so the driver must report
			// that it does not know rather than guess.
			if nullable, ok := column.Nullable(); ok {
				t.Errorf("%s Nullable = %v, ok %v, want an unknown nullability", c.name, nullable, ok)
			}
		}
		if err := rows.Close(); err != nil {
			t.Fatalf("close metadata rows: %v", err)
		}
		// A mode can declare a negative numeric scale, which PG and B mode
		// reject; the type modifier must survive into ColumnTypes.
		if compatibility == "A" {
			if _, err := pinned.ExecContext(ctx,
				`CREATE TEMPORARY TABLE opengauss_live_negscale (n numeric(10,-2))`); err != nil {
				t.Skipf("cannot create a negative-scale column: %v", err)
			}
			negativeRows, err := pinned.QueryContext(ctx, "SELECT n FROM opengauss_live_negscale")
			if err != nil {
				t.Fatalf("select negative scale: %v", err)
			}
			defer func() { _ = negativeRows.Close() }()
			negativeTypes, err := negativeRows.ColumnTypes()
			if err != nil {
				t.Fatalf("ColumnTypes negative scale: %v", err)
			}
			if len(negativeTypes) != 1 {
				t.Fatalf("negative scale columns = %d, want 1", len(negativeTypes))
			}
			precision, scale, ok := negativeTypes[0].DecimalSize()
			if !ok || precision != 10 || scale != -2 {
				t.Errorf("negative scale DecimalSize = %d, %d, %v, want 10, -2, true",
					precision, scale, ok)
			}
		}
	})

	// A B database follows MySQL rules for the spellings it shares, and the
	// driver must continue to report what the server actually sends.
	if strings.EqualFold(compatibility, "B") {
		t.Run("B mode rules", func(t *testing.T) {
			// The bare numeric is decimal(10,0), so a cast rounds it.
			checkOne(t, "SELECT 1.5::numeric", "numeric", "2")
			// The bare timestamp is a timestamptz with zero fractional
			// precision, so the fraction is dropped.
			checkOne(t, "SELECT '2024-02-29 13:14:15.123456'::timestamp", "timestamptz",
				func() any {
					var got any
					if err := db.QueryRowContext(ctx,
						"SELECT '2024-02-29 13:14:15.123456'::timestamp").Scan(&got); err != nil {
						t.Fatalf("timestamp: %v", err)
					}
					return got
				}())
			// The character length syntax of the native modes is a syntax error.
			if _, err := db.ExecContext(ctx, "SELECT 'x'::varchar(7 char)"); err == nil {
				t.Error("varchar(7 char) was accepted in B mode")
			}
		})
	}
}

// columnByName returns the column metadata with the given name.
func columnByName(types []*sql.ColumnType, name string) (*sql.ColumnType, bool) {
	for _, column := range types {
		if column.Name() == name {
			return column, true
		}
	}
	return nil, false
}

// TestLiveVectorTypes runs the F10 acceptance steps against a real server: the
// vector column type is named, its text form round-trips, NULL and a missing
// dimension behave, and a nearest-neighbour order comes back as the distance
// operator defines it.
func TestLiveVectorTypes(t *testing.T) {
	dsn := os.Getenv("OPENGAUSS_DSN")
	if dsn == "" {
		t.Skip("set OPENGAUSS_DSN to run against a live openGauss server")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	connector, err := NewConnector(dsn)
	if err != nil {
		t.Fatalf("NewConnector: %v", err)
	}
	db := sql.OpenDB(connector)
	defer func() { _ = db.Close() }()

	// One session, so a temporary table is visible to every statement here.
	pinned, err := db.Conn(ctx)
	if err != nil {
		t.Fatalf("db.Conn: %v", err)
	}
	defer func() { _ = pinned.Close() }()

	// Resolve the vector OIDs from the catalog, so a 6.x dataVec build whose
	// OIDs differ from the 7.x kernel types is named as well.
	vectorTypes, err := DetectVectorTypes(ctx, pinned)
	if err != nil {
		t.Fatalf("DetectVectorTypes: %v", err)
	}
	if !vectorTypes.Available() {
		t.Skip("the server does not provide a vector type")
	}

	if _, err := pinned.ExecContext(ctx, "CREATE TEMPORARY TABLE opengauss_live_vectors (id integer, embedding vector(3))"); err != nil {
		t.Skipf("the server does not provide the vector type: %v", err)
	}

	rows, err := pinned.QueryContext(ctx, "SELECT id, embedding FROM opengauss_live_vectors")
	if err != nil {
		t.Fatalf("select: %v", err)
	}
	types, err := rows.ColumnTypes()
	if err != nil {
		t.Fatalf("ColumnTypes: %v", err)
	}
	if got := types[1].DatabaseTypeName(); !strings.EqualFold(got, "vector") {
		t.Errorf("vector DatabaseTypeName = %q, want vector", got)
	}
	// The driver decodes a vector as its text form, so a scan reports a string.
	if got := types[1].ScanType(); got == nil || got.Kind().String() != "string" {
		t.Errorf("vector ScanType = %v, want a string", got)
	}
	if err := rows.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}

	// The text form is what the official guide binds, and it round-trips.
	for i, value := range []string{"[1,0,0]", "[0,1,0]", "[0,0,1]"} {
		if _, err := pinned.ExecContext(ctx, "INSERT INTO opengauss_live_vectors (id, embedding) VALUES ($1, $2::vector)", i+1, value); err != nil {
			t.Fatalf("INSERT vector %q: %v", value, err)
		}
	}
	if _, err := pinned.ExecContext(ctx, "INSERT INTO opengauss_live_vectors (id, embedding) VALUES ($1, NULL)", 4); err != nil {
		t.Fatalf("INSERT NULL vector: %v", err)
	}
	var gotText string
	if err := pinned.QueryRowContext(ctx, "SELECT embedding::text FROM opengauss_live_vectors WHERE id = 1").Scan(&gotText); err != nil {
		t.Fatalf("vector as text: %v", err)
	}
	if gotText != "[1,0,0]" {
		t.Errorf("vector text = %q, want [1,0,0]", gotText)
	}
	var nullVector *string
	if err := pinned.QueryRowContext(ctx, "SELECT embedding::text FROM opengauss_live_vectors WHERE id = 4").Scan(&nullVector); err != nil {
		t.Fatalf("NULL vector: %v", err)
	}
	if nullVector != nil {
		t.Errorf("NULL vector = %q, want NULL", *nullVector)
	}

	// A vector of the wrong width is rejected by the server, not silently
	// truncated by the driver.
	if _, err := pinned.ExecContext(ctx, "INSERT INTO opengauss_live_vectors (id, embedding) VALUES ($1, $2::vector)", 5, "[1,2]"); err == nil {
		t.Error("a two-dimensional vector was accepted by a vector(3) column")
	}

	// The distance operator orders the rows, and the nearest one comes first.
	rows, err = pinned.QueryContext(ctx, "SELECT id FROM opengauss_live_vectors WHERE embedding IS NOT NULL ORDER BY embedding <-> $1::vector LIMIT 2", "[0,1,0]")
	if err != nil {
		t.Fatalf("nearest-neighbour query: %v", err)
	}
	defer func() { _ = rows.Close() }()
	var nearest []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			t.Fatalf("Scan: %v", err)
		}
		nearest = append(nearest, id)
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("Rows.Err: %v", err)
	}
	if want := []int64{2, 1}; !reflect.DeepEqual(nearest, want) {
		t.Errorf("nearest ids = %v, want %v", nearest, want)
	}
}

// withVectorTypesAuto adds the DSN option to either a keyword/value or a URL
// DSN, so the live test can exercise the automatic probe.
func withVectorTypesAuto(dsn string) string {
	if strings.Contains(dsn, "://") {
		separator := "?"
		if strings.Contains(dsn, "?") {
			separator = "&"
		}
		return dsn + separator + "vector_types=auto"
	}
	return dsn + " vector_types=auto"
}

func TestLiveAutoVectorTypes(t *testing.T) {
	dsn := os.Getenv("OPENGAUSS_DSN")
	if dsn == "" {
		t.Skip("set OPENGAUSS_DSN to run against a live openGauss server")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	connector, err := NewConnector(withVectorTypesAuto(dsn))
	if err != nil {
		t.Fatalf("NewConnector: %v", err)
	}
	db := sql.OpenDB(connector)
	defer func() { _ = db.Close() }()
	if err := db.PingContext(ctx); err != nil {
		t.Fatalf("PingContext: %v", err)
	}

	pinned, err := db.Conn(ctx)
	if err != nil {
		t.Fatalf("db.Conn: %v", err)
	}
	defer func() { _ = pinned.Close() }()

	var available bool
	if err := pinned.Raw(func(driverConn any) error {
		c := driverConn.(*conn)
		if !c.vectorTypesKnown {
			t.Fatal("vector_types=auto did not probe the catalog")
		}
		available = c.vectorTypes.Available()
		t.Logf("auto-detected vector types: %+v", c.vectorTypes)
		return nil
	}); err != nil {
		t.Fatalf("Raw: %v", err)
	}
	if !available {
		t.Log("the server has no vector type; the automatic probe reported none")
		return
	}

	rows, err := pinned.QueryContext(ctx, "SELECT '[1,2,3]'::vector")
	if err != nil {
		t.Fatalf("vector query: %v", err)
	}
	defer func() { _ = rows.Close() }()
	types, err := rows.ColumnTypes()
	if err != nil {
		t.Fatalf("ColumnTypes: %v", err)
	}
	if got := types[0].DatabaseTypeName(); !strings.EqualFold(got, "vector") {
		t.Errorf("DatabaseTypeName = %q, want vector", got)
	}
}

func TestLiveTransactionOptions(t *testing.T) {
	dsn := os.Getenv("OPENGAUSS_DSN")
	if dsn == "" {
		t.Skip("set OPENGAUSS_DSN to run against a live openGauss server")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	connector, err := NewConnector(dsn)
	if err != nil {
		t.Fatalf("NewConnector: %v", err)
	}
	db := sql.OpenDB(connector)
	defer func() { _ = db.Close() }()

	tests := []struct {
		name      string
		opts      *sql.TxOptions
		isolation []string
		readOnly  string
	}{
		{"default", nil, []string{"read committed"}, "off"},
		{"read committed", &sql.TxOptions{Isolation: sql.LevelReadCommitted}, []string{"read committed"}, "off"},
		{"repeatable read", &sql.TxOptions{Isolation: sql.LevelRepeatableRead}, []string{"repeatable read"}, "off"},
		{"snapshot", &sql.TxOptions{Isolation: sql.LevelSnapshot}, []string{"repeatable read"}, "off"},
		// This 7.0 B-mode build accepts SERIALIZABLE and reports repeatable read.
		{"serializable", &sql.TxOptions{Isolation: sql.LevelSerializable}, []string{"serializable", "repeatable read"}, "off"},
		{"read only", &sql.TxOptions{ReadOnly: true}, []string{"read committed"}, "on"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			tx, err := db.BeginTx(ctx, tc.opts)
			if err != nil {
				t.Fatalf("BeginTx: %v", err)
			}
			var isolation, readOnly string
			if err := tx.QueryRowContext(ctx,
				"SELECT current_setting('transaction_isolation'), current_setting('transaction_read_only')").
				Scan(&isolation, &readOnly); err != nil {
				_ = tx.Rollback()
				t.Fatalf("read transaction settings: %v", err)
			}
			matched := false
			for _, want := range tc.isolation {
				if strings.EqualFold(isolation, want) {
					matched = true
					break
				}
			}
			if !matched {
				t.Errorf("transaction_isolation = %q, want one of %v", isolation, tc.isolation)
			}
			if !strings.EqualFold(readOnly, tc.readOnly) {
				t.Errorf("transaction_read_only = %q, want %q", readOnly, tc.readOnly)
			}
			if err := tx.Rollback(); err != nil {
				t.Fatalf("Rollback: %v", err)
			}
		})
	}
}

func TestLiveCancellation(t *testing.T) {
	dsn := os.Getenv("OPENGAUSS_DSN")
	if dsn == "" {
		t.Skip("set OPENGAUSS_DSN to run against a live openGauss server")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	connector, err := NewConnector(dsn)
	if err != nil {
		t.Fatalf("NewConnector: %v", err)
	}
	db := sql.OpenDB(connector)
	defer func() { _ = db.Close() }()

	pinned, err := db.Conn(ctx)
	if err != nil {
		t.Fatalf("db.Conn: %v", err)
	}
	defer func() { _ = pinned.Close() }()

	queryCtx, queryCancel := context.WithTimeout(ctx, 250*time.Millisecond)
	rows, err := pinned.QueryContext(queryCtx, "SELECT pg_sleep(5)")
	if err == nil {
		for rows.Next() {
		}
		err = rows.Err()
		_ = rows.Close()
	}
	queryCancel()
	if err == nil {
		t.Fatal("pg_sleep completed without a cancellation")
	}
	// A CancelRequest is sent as soon as the context expires, and the server's
	// answer (query_canceled) can reach the driver before the client-side
	// deadline check does; both prove that the cancellation took effect.
	var serverErr *Error
	serverCancelled := errors.As(err, &serverErr) && serverErr.Code == "57014"
	if !errors.Is(err, context.DeadlineExceeded) && !errors.Is(err, context.Canceled) && !serverCancelled {
		t.Fatalf("cancellation error = %v, want context deadline, cancellation or SQLSTATE 57014", err)
	}
	pingCtx, pingCancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer pingCancel()
	if err := pinned.PingContext(pingCtx); err != nil {
		// The driver discards a session whose cancellation the server did not
		// acknowledge inside the grace period. The pool must still recover.
		t.Logf("the pinned session was discarded after cancellation: %v", err)
		if err := db.PingContext(pingCtx); err != nil {
			t.Fatalf("the pool did not recover after cancellation: %v", err)
		}
	}
}

func TestLiveModernSQL(t *testing.T) {
	dsn := os.Getenv("OPENGAUSS_DSN")
	if dsn == "" {
		t.Skip("set OPENGAUSS_DSN to run against a live openGauss server")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	connector, err := NewConnector(dsn)
	if err != nil {
		t.Fatalf("NewConnector: %v", err)
	}
	db := sql.OpenDB(connector)
	defer func() { _ = db.Close() }()

	var compatibility string
	if err := db.QueryRowContext(ctx, "SHOW sql_compatibility").Scan(&compatibility); err != nil {
		t.Fatalf("SHOW sql_compatibility: %v", err)
	}
	t.Logf("sql_compatibility = %s", compatibility)

	pinned, err := db.Conn(ctx)
	if err != nil {
		t.Fatalf("db.Conn: %v", err)
	}
	defer func() { _ = pinned.Close() }()

	if _, err := pinned.ExecContext(ctx, "CREATE TEMPORARY TABLE opengauss_modern_json (id integer, data jsonb)"); err != nil {
		t.Skipf("jsonb is unavailable: %v", err)
	}
	if _, err := pinned.ExecContext(ctx,
		`INSERT INTO opengauss_modern_json (id, data) VALUES ($1, $2::jsonb)`,
		1, `{"a":{"b":1},"c":[1,2]}`); err != nil {
		t.Fatalf("insert jsonb: %v", err)
	}
	var extracted, first, kind string
	if err := pinned.QueryRowContext(ctx,
		`SELECT jsonb_extract_path_text(data, 'a', 'b'),
		        jsonb_extract_path_text(data, 'c', '0'),
		        jsonb_typeof(jsonb_extract_path(data, 'c'))
		   FROM opengauss_modern_json WHERE id = 1`).
		Scan(&extracted, &first, &kind); err != nil {
		t.Fatalf("jsonb path query: %v", err)
	}
	if extracted != "1" || first != "1" || kind != "array" {
		t.Errorf("jsonb path values = %q/%q/%q, want 1/1/array", extracted, first, kind)
	}

	if compatibility != "B" && compatibility != "PG" {
		t.Logf("identity and ON CONFLICT are not exercised in %s mode", compatibility)
		return
	}

	if _, err := pinned.ExecContext(ctx,
		"CREATE TEMPORARY TABLE opengauss_modern_identity (id integer GENERATED BY DEFAULT AS IDENTITY PRIMARY KEY, v text)"); err != nil {
		t.Skipf("identity columns are unavailable: %v", err)
	}
	var id int64
	if err := pinned.QueryRowContext(ctx,
		"INSERT INTO opengauss_modern_identity (v) VALUES ($1) RETURNING id", "first").Scan(&id); err != nil {
		t.Fatalf("identity insert: %v", err)
	}
	if id != 1 {
		t.Errorf("identity id = %d, want 1", id)
	}

	if _, err := pinned.ExecContext(ctx,
		`INSERT INTO opengauss_modern_identity (id, v) VALUES ($1, $2)
		 ON CONFLICT (id) DO UPDATE SET v = EXCLUDED.v`, 1, "second"); err != nil {
		var serverErr *Error
		if errors.As(err, &serverErr) && serverErr.Code == "0A000" {
			t.Logf("ON CONFLICT is unavailable on this build: %v", err)
			return
		}
		t.Fatalf("ON CONFLICT: %v", err)
	}
	var updated string
	if err := pinned.QueryRowContext(ctx,
		"SELECT v FROM opengauss_modern_identity WHERE id = 1").Scan(&updated); err != nil {
		t.Fatalf("read the ON CONFLICT row: %v", err)
	}
	if updated != "second" {
		t.Errorf("ON CONFLICT returned %q, want second", updated)
	}
}

// TestLiveUint64Parameters runs the unsigned-integer acceptance steps against a
// real server: a value above math.MaxInt64 is stored unchanged in numeric, can
// be matched with a bound parameter, and still fails on a bigint column with a
// server range error instead of a client-side conversion error. It is skipped
// unless OPENGAUSS_DSN is set.
func TestLiveUint64Parameters(t *testing.T) {
	dsn := os.Getenv("OPENGAUSS_DSN")
	if dsn == "" {
		t.Skip("set OPENGAUSS_DSN to run against a live openGauss server")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	connector, err := NewConnector(dsn)
	if err != nil {
		t.Fatalf("NewConnector: %v", err)
	}
	db := sql.OpenDB(connector)
	defer func() { _ = db.Close() }()

	// numeric(20,0) holds every uint64, while b is a bigint and rejects the
	// values that belong above math.MaxInt64.
	table := liveTableName("opengauss_live_uint")
	if _, err := db.ExecContext(ctx, "CREATE TABLE "+table+" (id bigserial PRIMARY KEY, v numeric(20,0), b bigint)"); err != nil {
		t.Skipf("cannot create a table: %v", err)
	}
	defer func() {
		cleanupCtx, cleanupCancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cleanupCancel()
		_, _ = db.ExecContext(cleanupCtx, "DROP TABLE IF EXISTS "+table)
	}()

	for _, tc := range []struct {
		value uint64
		want  string
	}{
		{math.MaxUint64, "18446744073709551615"},
		{math.MaxInt64 + 1, "9223372036854775808"},
		{math.MaxInt64, "9223372036854775807"},
	} {
		var id int64
		var inserted string
		if err := db.QueryRowContext(ctx,
			"INSERT INTO "+table+" (v) VALUES ($1) RETURNING id, v", tc.value).Scan(&id, &inserted); err != nil {
			t.Fatalf("INSERT ... RETURNING uint64 %d: %v", tc.value, err)
		}
		if inserted != tc.want {
			t.Errorf("INSERT ... RETURNING uint64 %d returned %q, want %q", tc.value, inserted, tc.want)
		}

		var byID string
		if err := db.QueryRowContext(ctx, "SELECT v FROM "+table+" WHERE id = $1", id).Scan(&byID); err != nil {
			t.Fatalf("SELECT v WHERE id = %d: %v", id, err)
		}
		if byID != tc.want {
			t.Errorf("SELECT v WHERE id = %d returned %q, want %q", id, byID, tc.want)
		}
		// The column arrives as the exact server text. database/sql has no
		// *big.Int destination, so the text is parsed, which is the conversion
		// an application performs before it stores an unsigned 64-bit value.
		parsed, ok := new(big.Int).SetString(byID, 10)
		if !ok {
			t.Fatalf("SELECT v WHERE id = %d returned %q, which is not a decimal integer", id, byID)
		}
		if parsed.Cmp(new(big.Int).SetUint64(tc.value)) != 0 {
			t.Errorf("SELECT v WHERE id = %d parsed to %s, want %d", id, parsed, tc.value)
		}
	}

	// uint is 64 bits wide on the recorded platform; a 32-bit build cannot
	// carry a value above MaxInt64 through it.
	wantMaxRows, wantTotal := 1, 3
	if maxUint := ^uint(0); uint64(maxUint) > math.MaxInt64 {
		var id int64
		var inserted string
		if err := db.QueryRowContext(ctx,
			"INSERT INTO "+table+" (v) VALUES ($1) RETURNING id, v", maxUint).Scan(&id, &inserted); err != nil {
			t.Fatalf("INSERT ... RETURNING uint %d: %v", maxUint, err)
		}
		if inserted != "18446744073709551615" {
			t.Errorf("INSERT ... RETURNING uint %d returned %q, want 18446744073709551615", maxUint, inserted)
		}
		wantMaxRows, wantTotal = 2, 4
	} else {
		t.Logf("uint is 32 bits wide here, so every uint fits in int64")
	}

	var count int
	if err := db.QueryRowContext(ctx, "SELECT count(*) FROM "+table+" WHERE v = $1", uint64(math.MaxUint64)).Scan(&count); err != nil {
		t.Fatalf("SELECT count(*) WHERE v = uint64 max: %v", err)
	}
	if count != wantMaxRows {
		t.Errorf("count of rows holding the maximum uint64 = %d, want %d", count, wantMaxRows)
	}

	// The value is in range for numeric but not for bigint. The server must
	// report the range error, not database/sql's "high bit set" conversion
	// error, which would mean the argument never left the client.
	_, err = db.ExecContext(ctx, "INSERT INTO "+table+" (b) VALUES ($1)", uint64(math.MaxUint64))
	if err == nil {
		t.Fatal("INSERT of uint64 max into bigint succeeded, want a server range error")
	}
	var serverErr *Error
	if !errors.As(err, &serverErr) {
		t.Fatalf("INSERT of uint64 max into bigint = %v, want a server error rather than a client-side conversion error", err)
	}
	if serverErr.Code != "22003" {
		t.Errorf("INSERT of uint64 max into bigint SQLSTATE = %q, want 22003 (numeric value out of range)", serverErr.Code)
	}

	// The failed statement must leave the session usable.
	var total int
	if err := db.QueryRowContext(ctx, "SELECT count(*) FROM "+table).Scan(&total); err != nil {
		t.Fatalf("SELECT count(*) after the rejected bigint insert: %v", err)
	}
	if total != wantTotal {
		t.Errorf("row count after the rejected bigint insert = %d, want %d", total, wantTotal)
	}
}

// TestLiveRuntimeParameters checks that a startup runtime parameter reaches a
// real server and takes effect as a session default. It is skipped unless
// OPENGAUSS_DSN is set.
func TestLiveRuntimeParameters(t *testing.T) {
	dsn := os.Getenv("OPENGAUSS_DSN")
	if dsn == "" {
		t.Skip("set OPENGAUSS_DSN to run against a live openGauss server")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	cfg, err := ParseDSN(dsn)
	if err != nil {
		t.Fatalf("ParseDSN: %v", err)
	}
	cfg.RuntimeParams = map[string]string{"TimeZone": "UTC"}
	connector, err := NewConnectorFromConfig(*cfg)
	if err != nil {
		t.Fatalf("NewConnectorFromConfig: %v", err)
	}
	db := sql.OpenDB(connector)
	defer func() { _ = db.Close() }()

	var zone string
	if err := db.QueryRowContext(ctx, "SELECT current_setting('TimeZone')").Scan(&zone); err != nil {
		t.Fatalf("SELECT current_setting('TimeZone'): %v", err)
	}
	if zone != "UTC" {
		t.Errorf("TimeZone = %q, want UTC", zone)
	}
}

// TestLiveArrays round-trips array parameters and results on a real server,
// including quoting, a NULL array, a NULL element and an empty array. It is
// skipped unless OPENGAUSS_DSN is set.
func TestLiveArrays(t *testing.T) {
	dsn := os.Getenv("OPENGAUSS_DSN")
	if dsn == "" {
		t.Skip("set OPENGAUSS_DSN to run against a live openGauss server")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	db, err := sql.Open("opengauss", dsn)
	if err != nil {
		t.Fatalf("sql.Open: %v", err)
	}
	defer func() { _ = db.Close() }()

	pinned, err := db.Conn(ctx)
	if err != nil {
		t.Fatalf("db.Conn: %v", err)
	}
	defer func() { _ = pinned.Close() }()

	table := liveTableName("opengauss_live_array")
	if _, err := pinned.ExecContext(ctx, "CREATE TEMPORARY TABLE "+table+" (id integer, ids bigint[], names text[])"); err != nil {
		t.Fatalf("CREATE TEMPORARY TABLE: %v", err)
	}

	wantNames := []string{"a", "b,c", `d"e`, `f\g`, ""}
	if _, err := pinned.ExecContext(ctx, "INSERT INTO "+table+" (id, ids, names) VALUES (1, $1, $2)",
		Array([]int64{1, 2, 3}), Array(wantNames)); err != nil {
		t.Fatalf("INSERT array row: %v", err)
	}
	if _, err := pinned.ExecContext(ctx, "INSERT INTO "+table+" (id, ids, names) VALUES (2, NULL, $1)",
		Array([]string{"solo"})); err != nil {
		t.Fatalf("INSERT NULL array: %v", err)
	}
	if _, err := pinned.ExecContext(ctx, "INSERT INTO "+table+" (id, ids) VALUES (3, '{1,NULL,3}')"); err != nil {
		t.Fatalf("INSERT array with a NULL element: %v", err)
	}

	var (
		ids   []int64
		names []string
	)
	if err := pinned.QueryRowContext(ctx, "SELECT ids, names FROM "+table+" WHERE id = 1").Scan(Array(&ids), Array(&names)); err != nil {
		t.Fatalf("scan array row: %v", err)
	}
	if want := []int64{1, 2, 3}; !reflect.DeepEqual(ids, want) {
		t.Errorf("ids = %v, want %v", ids, want)
	}
	if !reflect.DeepEqual(names, wantNames) {
		t.Errorf("names = %q, want %q", names, wantNames)
	}

	var nilIDs []int64
	if err := pinned.QueryRowContext(ctx, "SELECT ids FROM "+table+" WHERE id = 2").Scan(Array(&nilIDs)); err != nil {
		t.Fatalf("scan NULL array: %v", err)
	}
	if nilIDs != nil {
		t.Errorf("NULL array = %v, want nil", nilIDs)
	}

	var nullable []sql.NullInt64
	if err := pinned.QueryRowContext(ctx, "SELECT ids FROM "+table+" WHERE id = 3").Scan(Array(&nullable)); err != nil {
		t.Fatalf("scan array with a NULL element: %v", err)
	}
	wantNullable := []sql.NullInt64{{Int64: 1, Valid: true}, {}, {Int64: 3, Valid: true}}
	if !reflect.DeepEqual(nullable, wantNullable) {
		t.Errorf("nullable array = %v, want %v", nullable, wantNullable)
	}

	var empty []int64
	if err := pinned.QueryRowContext(ctx, "SELECT '{}'::bigint[]").Scan(Array(&empty)); err != nil {
		t.Fatalf("scan empty array: %v", err)
	}
	if empty == nil || len(empty) != 0 {
		t.Errorf("empty array = %v, want a non-nil empty slice", empty)
	}
}

// TestLiveByteaParameter writes a raw []byte parameter to a real bytea column
// and reads it back, and checks that a []byte bound to a text column is stored
// as its hex text. It is skipped unless OPENGAUSS_DSN is set.
func TestLiveByteaParameter(t *testing.T) {
	dsn := os.Getenv("OPENGAUSS_DSN")
	if dsn == "" {
		t.Skip("set OPENGAUSS_DSN to run against a live openGauss server")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	db, err := sql.Open("opengauss", dsn)
	if err != nil {
		t.Fatalf("sql.Open: %v", err)
	}
	defer func() { _ = db.Close() }()

	pinned, err := db.Conn(ctx)
	if err != nil {
		t.Fatalf("db.Conn: %v", err)
	}
	defer func() { _ = pinned.Close() }()

	table := liveTableName("opengauss_live_bytea")
	if _, err := pinned.ExecContext(ctx, "CREATE TEMPORARY TABLE "+table+" (id integer, payload bytea, label text)"); err != nil {
		t.Fatalf("CREATE TEMPORARY TABLE: %v", err)
	}

	raw := []byte{0x00, 0x01, 0xff, 0xde, 0xad}
	if _, err := pinned.ExecContext(ctx, "INSERT INTO "+table+" (id, payload, label) VALUES (1, $1, $2)", raw, "ok"); err != nil {
		t.Fatalf("INSERT raw bytea: %v", err)
	}
	if _, err := pinned.ExecContext(ctx, "INSERT INTO "+table+" (id, payload) VALUES (2, $1)", []byte{}); err != nil {
		t.Fatalf("INSERT empty bytea: %v", err)
	}
	if _, err := pinned.ExecContext(ctx, "INSERT INTO "+table+" (id, label) VALUES (3, $1)", raw); err != nil {
		t.Fatalf("INSERT bytea into text: %v", err)
	}

	var (
		payload []byte
		label   string
	)
	if err := pinned.QueryRowContext(ctx, "SELECT payload, label FROM "+table+" WHERE id = 1").Scan(&payload, &label); err != nil {
		t.Fatalf("scan raw bytea: %v", err)
	}
	if !bytes.Equal(payload, raw) {
		t.Errorf("payload = %x, want %x", payload, raw)
	}
	if label != "ok" {
		t.Errorf("label = %q, want ok", label)
	}

	var empty []byte
	if err := pinned.QueryRowContext(ctx, "SELECT payload FROM "+table+" WHERE id = 2").Scan(&empty); err != nil {
		t.Fatalf("scan empty bytea: %v", err)
	}
	if empty == nil || len(empty) != 0 {
		t.Errorf("empty bytea = %v, want a non-nil empty slice", empty)
	}

	if err := pinned.QueryRowContext(ctx, "SELECT label FROM "+table+" WHERE id = 3").Scan(&label); err != nil {
		t.Fatalf("scan text from a []byte parameter: %v", err)
	}
	if want := `\x` + hex.EncodeToString(raw); label != want {
		t.Errorf("text column = %q, want %q", label, want)
	}
}

// TestLiveTLS verifies the driver's TLS paths against a real server: an
// encrypted connection with sslmode=require, certificate and host-name
// verification with verify-full, a caller-supplied config through
// RegisterTLSConfig, and a verify-full attempt that must fail when the server
// certificate is not signed by the configured roots. It needs OPENGAUSS_DSN and
// OPENGAUSS_SSLROOTCERT, the server CA as a PEM file. Because sslmode=require
// never retries in plaintext, a successful connection proves the session was
// encrypted.
func TestLiveTLS(t *testing.T) {
	dsn := os.Getenv("OPENGAUSS_DSN")
	if dsn == "" {
		t.Skip("set OPENGAUSS_DSN to run against a live openGauss server")
	}
	caPath := os.Getenv("OPENGAUSS_SSLROOTCERT")
	if caPath == "" {
		t.Skip("set OPENGAUSS_SSLROOTCERT to the server CA PEM to run the TLS cases")
	}
	caPEM, err := os.ReadFile(caPath)
	if err != nil {
		t.Fatalf("read %s: %v", caPath, err)
	}
	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM(caPEM) {
		t.Fatalf("%s contains no certificate", caPath)
	}

	base, err := ParseDSN(dsn)
	if err != nil {
		t.Fatalf("ParseDSN: %v", err)
	}
	open := func(name string, cfg Config) {
		t.Helper()
		connector, err := NewConnectorFromConfig(cfg)
		if err != nil {
			t.Fatalf("%s: NewConnectorFromConfig: %v", name, err)
		}
		db := sql.OpenDB(connector)
		t.Cleanup(func() { _ = db.Close() })
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		if err := db.PingContext(ctx); err != nil {
			t.Fatalf("%s: PingContext: %v", name, err)
		}
		var version string
		if err := db.QueryRowContext(ctx, "SELECT version()").Scan(&version); err != nil {
			t.Fatalf("%s: SELECT version(): %v", name, err)
		}
		if !strings.Contains(version, "openGauss") {
			t.Fatalf("%s: version = %q, want an openGauss banner", name, version)
		}
	}

	requireCfg := *base
	requireCfg.SSLMode = SSLModeRequire
	requireCfg.SSLRootCert = ""
	requireCfg.SSLClientCert = ""
	requireCfg.SSLClientKey = ""
	open("sslmode=require", requireCfg)

	verifyCfg := *base
	verifyCfg.SSLMode = SSLModeVerifyFull
	verifyCfg.SSLRootCert = caPath
	verifyCfg.SSLClientCert = ""
	verifyCfg.SSLClientKey = ""
	open("sslmode=verify-full", verifyCfg)

	// Inline PEM material and an encrypted client key: the server does not
	// request a client certificate, so this exercises the driver's loading and
	// decryption path while the root certificate verifies the server.
	clientKey, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatalf("generate client key: %v", err)
	}
	template := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject:      pkix.Name{CommonName: "opengauss-live-client"},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(time.Hour),
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &clientKey.PublicKey, clientKey)
	if err != nil {
		t.Fatalf("create client certificate: %v", err)
	}
	certPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	encrypted, err := x509.EncryptPEMBlock(rand.Reader, "RSA PRIVATE KEY", //nolint:staticcheck // legacy PEM is what the driver decrypts
		x509.MarshalPKCS1PrivateKey(clientKey), []byte("inline-secret"), x509.PEMCipherAES256)
	if err != nil {
		t.Fatalf("encrypt client key: %v", err)
	}
	keyPEM := pem.EncodeToMemory(encrypted)
	inlineCfg := *base
	inlineCfg.SSLMode = SSLModeVerifyFull
	inlineCfg.SSLInline = true
	inlineCfg.SSLRootCert = string(caPEM)
	inlineCfg.SSLClientCert = string(certPEM)
	inlineCfg.SSLClientKey = string(keyPEM)
	inlineCfg.SSLPassword = "inline-secret"
	open("inline PEM and encrypted key", inlineCfg)
	wrongPasswordCfg := inlineCfg
	wrongPasswordCfg.SSLPassword = "wrong-password"
	if _, err := NewConnectorFromConfig(wrongPasswordCfg); err == nil {
		t.Error("an encrypted key with the wrong sslpassword was accepted")
	}

	name := fmt.Sprintf("live_tls_%d", time.Now().UnixNano())
	if err := RegisterTLSConfig(name, &tls.Config{RootCAs: roots}); err != nil {
		t.Fatalf("RegisterTLSConfig: %v", err)
	}
	t.Cleanup(func() { DeregisterTLSConfig(name) })
	registeredCfg := *base
	registeredCfg.SSLMode = SSLMode(name)
	registeredCfg.SSLRootCert = ""
	open("registered TLS config", registeredCfg)

	// A verify-full connection that trusts only the system roots must reject
	// the self-signed server certificate instead of silently skipping
	// verification.
	wrongCfg := *base
	wrongCfg.SSLMode = SSLModeVerifyFull
	wrongCfg.SSLRootCert = ""
	connector, err := NewConnectorFromConfig(wrongCfg)
	if err == nil {
		db := sql.OpenDB(connector)
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		err = db.PingContext(ctx)
		cancel()
		_ = db.Close()
	}
	if err == nil {
		t.Fatal("verify-full accepted a server certificate from an unrelated CA")
	}

	// Dial the real address while claiming another host name: verify-full must
	// reject the certificate because its SAN does not cover that name.
	mismatchCfg := *base
	mismatchCfg.SSLMode = SSLModeVerifyFull
	mismatchCfg.SSLRootCert = caPath
	mismatchCfg.Targets = []Target{{Host: "wrong.example", Port: 5432}}
	mismatchCfg.Host = "wrong.example"
	mismatchCfg.Port = 5432
	mismatchConnector, err := NewConnectorFromConfig(mismatchCfg)
	if err != nil {
		t.Fatalf("NewConnectorFromConfig mismatch: %v", err)
	}
	mismatchConnector.config.dialFunc = func(ctx context.Context, network, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, network, "172.16.2.101:5432")
	}
	mismatchDB := sql.OpenDB(mismatchConnector)
	mismatchCtx, mismatchCancel := context.WithTimeout(context.Background(), 30*time.Second)
	err = mismatchDB.PingContext(mismatchCtx)
	mismatchCancel()
	_ = mismatchDB.Close()
	if err == nil {
		t.Fatal("verify-full accepted a certificate for a different host name")
	}
}

// TestLiveAuthenticationVariant checks that a connection using a different
// server authentication exchange succeeds. Set OPENGAUSS_AUTH_DSN to a DSN
// for the temporary account; OPENGAUSS_AUTH_USER optionally names the account
// expected from SELECT current_user, otherwise the DSN user is used. The test
// is skipped in a normal run.
func TestLiveAuthenticationVariant(t *testing.T) {
	dsn := os.Getenv("OPENGAUSS_AUTH_DSN")
	if dsn == "" {
		t.Skip("set OPENGAUSS_AUTH_DSN to exercise an alternate authentication exchange")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	cfg, err := ParseDSN(dsn)
	if err != nil {
		t.Fatalf("ParseDSN: %v", err)
	}
	want := os.Getenv("OPENGAUSS_AUTH_USER")
	if want == "" {
		want = cfg.User
	}
	db, err := sql.Open("opengauss", dsn)
	if err != nil {
		t.Fatalf("sql.Open: %v", err)
	}
	defer func() { _ = db.Close() }()
	var current string
	if err := db.QueryRowContext(ctx, "SELECT current_user").Scan(&current); err != nil {
		t.Fatalf("connect with the alternate authentication exchange: %v", err)
	}
	if current != want {
		t.Errorf("current_user = %q, want %q", current, want)
	}
}

// TestLiveClientCertificate verifies a mutually authenticated TLS session and
// the rejection of a connection without the client certificate. Set
// OPENGAUSS_MTLS_DSN (including the certificate account, database and TLS
// root), OPENGAUSS_MTLS_CERT and OPENGAUSS_MTLS_KEY to run it; the test is
// skipped in a normal run.
func TestLiveClientCertificate(t *testing.T) {
	dsn := os.Getenv("OPENGAUSS_MTLS_DSN")
	certPath := os.Getenv("OPENGAUSS_MTLS_CERT")
	keyPath := os.Getenv("OPENGAUSS_MTLS_KEY")
	if dsn == "" || certPath == "" || keyPath == "" {
		t.Skip("set OPENGAUSS_MTLS_DSN, OPENGAUSS_MTLS_CERT and OPENGAUSS_MTLS_KEY to run the mutual TLS cases")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	cfg, err := ParseDSN(dsn)
	if err != nil {
		t.Fatalf("ParseDSN: %v", err)
	}
	if cfg.SSLRootCert == "" {
		cfg.SSLRootCert = os.Getenv("OPENGAUSS_SSLROOTCERT")
	}
	cfg.SSLMode = SSLModeVerifyFull
	cfg.SSLClientCert = certPath
	cfg.SSLClientKey = keyPath
	cfg.SSLInline = false
	want := os.Getenv("OPENGAUSS_MTLS_USER")
	if want == "" {
		want = cfg.User
	}

	connector, err := NewConnectorFromConfig(*cfg)
	if err != nil {
		t.Fatalf("NewConnectorFromConfig with client certificate: %v", err)
	}
	db := sql.OpenDB(connector)
	var current string
	err = db.QueryRowContext(ctx, "SELECT current_user").Scan(&current)
	_ = db.Close()
	if err != nil {
		t.Fatalf("mutual TLS connection: %v", err)
	}
	if current != want {
		t.Errorf("current_user = %q, want %q", current, want)
	}

	noCert := *cfg
	noCert.SSLClientCert = ""
	noCert.SSLClientKey = ""
	plainConnector, err := NewConnectorFromConfig(noCert)
	if err != nil {
		t.Fatalf("NewConnectorFromConfig without client certificate: %v", err)
	}
	plain := sql.OpenDB(plainConnector)
	defer func() { _ = plain.Close() }()
	err = plain.PingContext(ctx)
	if err == nil {
		t.Fatal("the server accepted a cert-auth account without a client certificate")
	}
	if !strings.Contains(strings.ToLower(err.Error()), "client certificate") {
		t.Errorf("missing-certificate error = %v, want a client-certificate rejection", err)
	}
}

// TestLiveLogicalDecoding proves the SQL-function logical decoding path works
// through the driver: it creates a slot, changes a committed row, reads the
// decode output and drops the slot. It needs wal_level=logical and an account
// with replication rights, so it skips when the server or the account cannot
// provide them. The streaming replication protocol is not used; this is the
// documented SQL function interface.
func TestLiveLogicalDecoding(t *testing.T) {
	dsn := os.Getenv("OPENGAUSS_DSN")
	if dsn == "" {
		t.Skip("set OPENGAUSS_DSN to run against a live openGauss server")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	db, err := sql.Open("opengauss", dsn)
	if err != nil {
		t.Fatalf("sql.Open: %v", err)
	}
	defer func() { _ = db.Close() }()

	slot := liveTableName("opengauss_live_slot")
	table := liveTableName("opengauss_live_logical")
	created := false
	defer func() {
		cleanupCtx, cleanupCancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cleanupCancel()
		if created {
			_ = DropLogicalSlot(cleanupCtx, db, slot)
		}
		_, _ = db.ExecContext(cleanupCtx, "DROP TABLE IF EXISTS "+table)
	}()

	if err := CreateLogicalSlot(ctx, db, slot, "mppdb_decoding"); err != nil {
		t.Skipf("logical decoding is unavailable for this account or build: %v", err)
	}
	created = true
	if _, err := db.ExecContext(ctx,
		"CREATE TABLE "+table+" (id integer, label text)"); err != nil {
		t.Fatalf("CREATE TABLE: %v", err)
	}
	if _, err := db.ExecContext(ctx,
		"INSERT INTO "+table+" (id, label) VALUES ($1, $2)", 1, "hello"); err != nil {
		t.Fatalf("INSERT: %v", err)
	}

	containsInsert := func(changes []LogicalChange) bool {
		for _, change := range changes {
			if strings.Contains(change.Data, table) &&
				strings.Contains(change.Data, `"op_type":"INSERT"`) {
				return true
			}
		}
		return false
	}
	peeked, err := PeekLogicalChanges(ctx, db, slot, 0)
	if err != nil {
		t.Fatalf("PeekLogicalChanges: %v", err)
	}
	if !containsInsert(peeked) {
		t.Errorf("PeekLogicalChanges did not return the INSERT for %s", table)
	}
	consumed, err := ReadLogicalChanges(ctx, db, slot, 10)
	if err != nil {
		t.Fatalf("ReadLogicalChanges: %v", err)
	}
	if !containsInsert(consumed) {
		t.Errorf("ReadLogicalChanges did not return the INSERT for %s", table)
	}
	empty, err := ReadLogicalChanges(ctx, db, slot, 0)
	if err != nil {
		t.Fatalf("second ReadLogicalChanges: %v", err)
	}
	if containsInsert(empty) {
		t.Errorf("the slot returned the INSERT again after it was consumed")
	}
}

// TestLiveQuotedIdentifiers round-trips CopyIn for table and column names that
// need quoting. PG and A mode use double quotes; B mode reads a double-quoted
// token as a string and needs backticks, which the driver selects after
// probing sql_compatibility.
func TestLiveQuotedIdentifiers(t *testing.T) {
	dsn := os.Getenv("OPENGAUSS_DSN")
	if dsn == "" {
		t.Skip("set OPENGAUSS_DSN to run against a live openGauss server")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	db, err := sql.Open("opengauss", dsn)
	if err != nil {
		t.Fatalf("sql.Open: %v", err)
	}
	defer func() { _ = db.Close() }()

	var compatibility string
	if err := db.QueryRowContext(ctx, "SHOW sql_compatibility").Scan(&compatibility); err != nil {
		t.Fatalf("SHOW sql_compatibility: %v", err)
	}
	const idColumn = "select"
	const labelColumn = "MixedLabel"
	for _, table := range []string{liveTableName("Order"), liveTableName("we`ird")} {
		t.Run(table, func(t *testing.T) {
			quote := func(name string) string { return quoteIdentifierFor(compatibility, name) }
			create := "CREATE TABLE " + quote(table) + " (" + quote(idColumn) + " integer, " +
				quote(labelColumn) + " text)"
			if _, err := db.ExecContext(ctx, create); err != nil {
				t.Skipf("cannot create a quoted table: %v", err)
			}
			defer func() {
				cleanupCtx, cleanupCancel := context.WithTimeout(context.Background(), 10*time.Second)
				defer cleanupCancel()
				_, _ = db.ExecContext(cleanupCtx, "DROP TABLE IF EXISTS "+quote(table))
			}()

			tx, err := db.BeginTx(ctx, nil)
			if err != nil {
				t.Fatalf("BeginTx: %v", err)
			}
			copyIn, err := CopyInWithOptions(tx, table, CopyInOptions{Format: CopyFormatCSV}, idColumn, labelColumn)
			if err != nil {
				_ = tx.Rollback()
				t.Fatalf("CopyInWithOptions: %v", err)
			}
			if err := copyIn.Exec(int64(1), "quoted"); err != nil {
				_ = tx.Rollback()
				t.Fatalf("Exec: %v", err)
			}
			if err := copyIn.Close(); err != nil {
				_ = tx.Rollback()
				t.Fatalf("Close: %v", err)
			}
			if err := tx.Commit(); err != nil {
				t.Fatalf("Commit: %v", err)
			}

			var id int64
			var label string
			selectSQL := "SELECT " + quote(idColumn) + ", " + quote(labelColumn) + " FROM " + quote(table)
			if err := db.QueryRowContext(ctx, selectSQL).Scan(&id, &label); err != nil {
				t.Fatalf("SELECT quoted columns: %v", err)
			}
			if id != 1 || label != "quoted" {
				t.Errorf("row = %d/%q, want 1/quoted", id, label)
			}
		})
	}
}

// TestLiveCompatibilityMode verifies auto detection, an explicit matching
// declaration and rejection of a conflicting declaration against a live
// server. It is skipped unless OPENGAUSS_DSN is set.
func TestLiveCompatibilityMode(t *testing.T) {
	dsn := os.Getenv("OPENGAUSS_DSN")
	if dsn == "" {
		t.Skip("set OPENGAUSS_DSN to run against a live openGauss server")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	cfg, err := ParseDSN(dsn)
	if err != nil {
		t.Fatalf("ParseDSN: %v", err)
	}
	db := sql.OpenDB(mustConnectorFromConfig(t, *cfg))
	var report string
	if err := db.QueryRowContext(ctx, "SHOW sql_compatibility").Scan(&report); err != nil {
		_ = db.Close()
		t.Fatalf("SHOW sql_compatibility: %v", err)
	}
	if err := db.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	actual, ok := canonicalCompatibilityMode(report)
	if !ok || actual == CompatibilityModeAuto {
		t.Fatalf("server reported unsupported sql_compatibility %q", report)
	}

	// Auto stays lazy: the physical session resolves the mode on demand.
	autoCfg := *cfg
	autoCfg.CompatibilityMode = CompatibilityModeAuto
	autoCfg.compatibilityPin = nil
	autoConnector := mustConnectorFromConfig(t, autoCfg)
	autoPhysical, err := autoConnector.Connect(ctx)
	if err != nil {
		t.Fatalf("auto Connect: %v", err)
	}
	if got := autoPhysical.(*conn).compatibility; got != "" {
		_ = autoPhysical.Close()
		t.Fatalf("auto Connect resolved compatibility = %q eagerly, want empty until needed", got)
	}
	mode, err := autoPhysical.(*conn).compatibilityMode(ctx)
	if err != nil {
		_ = autoPhysical.Close()
		t.Fatalf("auto compatibilityMode: %v", err)
	}
	if mode != string(actual) {
		_ = autoPhysical.Close()
		t.Fatalf("auto mode = %q, want %q", mode, actual)
	}
	if err := autoPhysical.Close(); err != nil {
		t.Fatalf("auto Close: %v", err)
	}

	// An explicit matching declaration is validated while connecting.
	matchCfg := *cfg
	matchCfg.CompatibilityMode = actual
	matchCfg.compatibilityPin = nil
	matchPhysical, err := mustConnectorFromConfig(t, matchCfg).Connect(ctx)
	if err != nil {
		t.Fatalf("matching explicit Connect: %v", err)
	}
	if got := matchPhysical.(*conn).compatibility; got != string(actual) {
		_ = matchPhysical.Close()
		t.Fatalf("matching explicit Connect cache = %q, want %q validated during connect", got, actual)
	}
	if mode, err := matchPhysical.(*conn).compatibilityMode(ctx); err != nil || mode != string(actual) {
		_ = matchPhysical.Close()
		t.Fatalf("explicit mode = %q, %v; want %q", mode, err, actual)
	}
	if err := matchPhysical.Close(); err != nil {
		t.Fatalf("explicit Close: %v", err)
	}

	// A conflicting declaration must fail with a local compatibility error.
	other := CompatibilityModeB
	if actual == CompatibilityModeB {
		other = CompatibilityModeA
	}
	mismatchCfg := *cfg
	mismatchCfg.CompatibilityMode = other
	mismatchCfg.compatibilityPin = nil
	mismatchPhysical, err := mustConnectorFromConfig(t, mismatchCfg).Connect(ctx)
	if err == nil {
		_ = mismatchPhysical.Close()
		t.Fatal("Connect accepted a conflicting explicit compatibilityMode")
	}
	var serverErr *Error
	if errors.As(err, &serverErr) {
		t.Fatalf("mismatch error = %v, want a local compatibility error", err)
	}
	for _, want := range []string{"compatibilityMode", string(other), "sql_compatibility", string(actual)} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("mismatch error = %q, want substring %q", err, want)
		}
	}
}

// TestLiveTargetSessionAttrs verifies target_session_attrs against the real
// server role. The expectations adapt to a primary, read-only primary or
// standby server, so the same test also works when the endpoint changes role.
func TestLiveTargetSessionAttrs(t *testing.T) {
	dsn := os.Getenv("OPENGAUSS_DSN")
	if dsn == "" {
		t.Skip("set OPENGAUSS_DSN to run against a live openGauss server")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	cfg, err := ParseDSN(dsn)
	if err != nil {
		t.Fatalf("ParseDSN: %v", err)
	}
	probeCfg := *cfg
	probeCfg.TargetSessionAttrs = TargetSessionAttrsAny
	probe := sql.OpenDB(mustConnectorFromConfig(t, probeCfg))
	defer func() { _ = probe.Close() }()

	var inRecoveryText, readOnlyText string
	if err := probe.QueryRowContext(ctx,
		"SELECT pg_catalog.pg_is_in_recovery()::text, pg_catalog.current_setting('transaction_read_only')").
		Scan(&inRecoveryText, &readOnlyText); err != nil {
		t.Fatalf("read server role: %v", err)
	}
	inRecovery, err := parseServerBool(inRecoveryText)
	if err != nil {
		t.Fatalf("parse pg_is_in_recovery: %v", err)
	}
	readOnly, err := parseServerBool(readOnlyText)
	if err != nil {
		t.Fatalf("parse transaction_read_only: %v", err)
	}
	t.Logf("server state: inRecovery=%v readOnly=%v", inRecovery, readOnly)

	tests := []struct {
		attrs TargetSessionAttrs
		want  bool
	}{
		{TargetSessionAttrsAny, true},
		{TargetSessionAttrsPreferStandby, true},
		{TargetSessionAttrsReadWrite, !readOnly},
		{TargetSessionAttrsReadOnly, readOnly},
		{TargetSessionAttrsPrimary, !inRecovery},
		{TargetSessionAttrsStandby, inRecovery},
	}
	for _, tc := range tests {
		t.Run(string(tc.attrs), func(t *testing.T) {
			caseCfg := *cfg
			caseCfg.TargetSessionAttrs = tc.attrs
			db := sql.OpenDB(mustConnectorFromConfig(t, caseCfg))
			defer func() { _ = db.Close() }()

			err := db.PingContext(ctx)
			if tc.want && err != nil {
				t.Fatalf("target_session_attrs=%s rejected an eligible server: %v", tc.attrs, err)
			}
			if tc.want {
				return
			}
			if err == nil {
				t.Fatalf("target_session_attrs=%s accepted an ineligible server", tc.attrs)
			}
			if !strings.Contains(err.Error(), "target_session_attrs="+string(tc.attrs)) {
				t.Errorf("rejection error = %v, want the requested attrs in the message", err)
			}
		})
	}
}

func mustConnectorFromConfig(t *testing.T, cfg Config) *Connector {
	t.Helper()
	connector, err := NewConnectorFromConfig(cfg)
	if err != nil {
		t.Fatalf("NewConnectorFromConfig: %v", err)
	}
	return connector
}

// TestLiveNoticeHandler checks that a NOTICE from a real server reaches the
// handler configured on a pooled connection.
func TestLiveNoticeHandler(t *testing.T) {
	dsn := os.Getenv("OPENGAUSS_DSN")
	if dsn == "" {
		t.Skip("set OPENGAUSS_DSN to run against a live openGauss server")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	cfg, err := ParseDSN(dsn)
	if err != nil {
		t.Fatalf("ParseDSN: %v", err)
	}
	notices := make(chan *Error, 4)
	cfg.NoticeHandler = func(notice *Error) {
		select {
		case notices <- notice:
		default:
		}
	}
	connector, err := NewConnectorFromConfig(*cfg)
	if err != nil {
		t.Fatalf("NewConnectorFromConfig: %v", err)
	}
	db := sql.OpenDB(connector)
	defer func() { _ = db.Close() }()

	missing := liveTableName("opengauss_live_missing")
	if _, err := db.ExecContext(ctx, "DROP TABLE IF EXISTS "+missing); err != nil {
		t.Fatalf("DROP TABLE IF EXISTS: %v", err)
	}
	deadline := time.After(5 * time.Second)
	for {
		select {
		case notice := <-notices:
			if strings.Contains(notice.Message, "does not exist") {
				return
			}
		case <-deadline:
			t.Fatal("no NOTICE reached the configured handler")
		}
	}
}

// TestLivePreparedBinaryResults enables the opt-in binary result format on a
// prepared statement and checks that the known types decode to the same Go
// values as their text form while a text column stays text.
func TestLivePreparedBinaryResults(t *testing.T) {
	dsn := os.Getenv("OPENGAUSS_DSN")
	if dsn == "" {
		t.Skip("set OPENGAUSS_DSN to run against a live openGauss server")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	cfg, err := ParseDSN(dsn)
	if err != nil {
		t.Fatalf("ParseDSN: %v", err)
	}
	cfg.PreparedBinaryResults = true
	connector, err := NewConnectorFromConfig(*cfg)
	if err != nil {
		t.Fatalf("NewConnectorFromConfig: %v", err)
	}
	db := sql.OpenDB(connector)
	defer func() { _ = db.Close() }()

	stmt, err := db.PrepareContext(ctx,
		"SELECT $1::int2, $2::int4, $3::int8, $4::bytea, $5::uuid, $6::text")
	if err != nil {
		t.Fatalf("PrepareContext: %v", err)
	}
	defer func() { _ = stmt.Close() }()

	var i2, i4, i8 int64
	var raw []byte
	var id, text string
	const idText = "a0eebc99-9c0b-4ef8-bb6d-6bb9bd380a11"
	if err := stmt.QueryRowContext(ctx,
		int16(-2), int32(-3), int64(7), []byte{0x00, 0xff}, idText, "plain",
	).Scan(&i2, &i4, &i8, &raw, &id, &text); err != nil {
		t.Fatalf("QueryRowContext: %v", err)
	}
	if i2 != -2 || i4 != -3 || i8 != 7 {
		t.Errorf("integers = %d/%d/%d, want -2/-3/7", i2, i4, i8)
	}
	if !bytes.Equal(raw, []byte{0x00, 0xff}) {
		t.Errorf("bytea = %x, want 00ff", raw)
	}
	if id != idText {
		t.Errorf("uuid = %q, want %q", id, idText)
	}
	if text != "plain" {
		t.Errorf("text = %q, want plain", text)
	}
}

// TestLiveHstore round-trips an hstore parameter through a real column. The
// extension is installed in appdb but may be absent in another database, so
// the test skips when the type is unavailable.
func TestLiveHstore(t *testing.T) {
	dsn := os.Getenv("OPENGAUSS_DSN")
	if dsn == "" {
		t.Skip("set OPENGAUSS_DSN to run against a live openGauss server")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	db, err := sql.Open("opengauss", dsn)
	if err != nil {
		t.Fatalf("sql.Open: %v", err)
	}
	defer func() { _ = db.Close() }()

	var probe string
	if err := db.QueryRowContext(ctx, `SELECT 'a=>1'::hstore`).Scan(&probe); err != nil {
		t.Skipf("hstore is unavailable in this database: %v", err)
	}
	table := liveTableName("opengauss_live_hstore")
	if _, err := db.ExecContext(ctx, "CREATE TABLE "+table+" (id integer, attrs hstore)"); err != nil {
		t.Skipf("cannot create an hstore table: %v", err)
	}
	defer func() {
		cleanupCtx, cleanupCancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cleanupCancel()
		_, _ = db.ExecContext(cleanupCtx, "DROP TABLE IF EXISTS "+table)
	}()

	want := map[string]sql.NullString{
		"a": {String: "1", Valid: true},
		"b": {},
		"c": {String: `x "y" \z`, Valid: true},
	}
	if _, err := db.ExecContext(ctx,
		"INSERT INTO "+table+" (id, attrs) VALUES ($1, $2)", 1, hstore.Hstore{Map: want}); err != nil {
		t.Fatalf("INSERT hstore: %v", err)
	}
	if _, err := db.ExecContext(ctx,
		"INSERT INTO "+table+" (id, attrs) VALUES ($1, $2)", 2, nil); err != nil {
		t.Fatalf("INSERT NULL hstore: %v", err)
	}

	var got hstore.Hstore
	if err := db.QueryRowContext(ctx,
		"SELECT attrs FROM "+table+" WHERE id = 1").Scan(&got); err != nil {
		t.Fatalf("SELECT hstore: %v", err)
	}
	if !reflect.DeepEqual(got.Map, want) {
		t.Errorf("hstore = %#v, want %#v", got.Map, want)
	}
	var null hstore.Hstore
	if err := db.QueryRowContext(ctx,
		"SELECT attrs FROM "+table+" WHERE id = 2").Scan(&null); err != nil {
		t.Fatalf("SELECT NULL hstore: %v", err)
	}
	if null.Map != nil {
		t.Errorf("NULL hstore = %#v, want nil map", null.Map)
	}
}

// TestLiveNullTime scans a non-NULL and a NULL timestamptz into NullTime.
func TestLiveNullTime(t *testing.T) {
	dsn := os.Getenv("OPENGAUSS_DSN")
	if dsn == "" {
		t.Skip("set OPENGAUSS_DSN to run against a live openGauss server")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	db, err := sql.Open("opengauss", dsn)
	if err != nil {
		t.Fatalf("sql.Open: %v", err)
	}
	defer func() { _ = db.Close() }()

	stamp := time.Date(2026, 12, 15, 10, 0, 0, 0, time.UTC)
	var n NullTime
	if err := db.QueryRowContext(ctx, "SELECT $1::timestamptz", stamp).Scan(&n); err != nil {
		t.Fatalf("scan timestamptz: %v", err)
	}
	if !n.Valid || !n.Time.Equal(stamp) {
		t.Errorf("NullTime = %v, valid %v; want %v", n.Time, n.Valid, stamp)
	}
	if err := db.QueryRowContext(ctx, "SELECT NULL::timestamptz").Scan(&n); err != nil {
		t.Fatalf("scan NULL timestamptz: %v", err)
	}
	if n.Valid {
		t.Errorf("NULL timestamptz = %v, want invalid", n.Time)
	}
}
