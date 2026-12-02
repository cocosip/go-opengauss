package opengauss

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"database/sql"
	"database/sql/driver"
	"encoding/pem"
	"errors"
	"fmt"
	"github.com/cocosip/go-opengauss/internal/auth"
	"github.com/cocosip/go-opengauss/internal/oid"
	"github.com/cocosip/go-opengauss/internal/proto"
	"io"
	"math/big"
	"net"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

func testDSN(server *fakeServer, extra string) string {
	return fmt.Sprintf("host=127.0.0.1 port=%d user=%s password=%s dbname=%s sslmode=disable %s",
		server.port(), testUser, testPassword, testDatabase, extra)
}

func openTestDB(t *testing.T, dsn string) *sql.DB {
	t.Helper()
	db, err := sql.Open("opengauss", dsn)
	if err != nil {
		t.Fatalf("sql.Open: %v", err)
	}
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)
	t.Cleanup(func() { _ = db.Close() })
	return db
}

func testContext(t *testing.T) context.Context {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	t.Cleanup(cancel)
	return ctx
}

func TestSQLOpenPingAndSimpleQuery(t *testing.T) {
	server := newFakeServer(t, func(s *fakeSession) {
		s.completeStartup(nil)

		if query := s.expectSimpleQuery(); query != "" {
			s.fail("ping used query %q, want the empty statement", query)
		}
		s.sendEmptyQueryResponse()
		s.sendReady(proto.TxnIdle)

		if query := s.expectSimpleQuery(); query != "SELECT 1" {
			s.fail("query = %q, want SELECT 1", query)
		}
		s.sendRowDescription(fakeColumn{name: "?column?", oid: 23})
		s.sendDataRow("1")
		s.sendCommandComplete("SELECT 1")
		s.sendReady(proto.TxnIdle)
	})

	db := openTestDB(t, testDSN(server, ""))
	ctx := testContext(t)

	if err := db.PingContext(ctx); err != nil {
		t.Fatalf("PingContext: %v", err)
	}
	var got int
	if err := db.QueryRowContext(ctx, "SELECT 1").Scan(&got); err != nil {
		t.Fatalf("Scan: %v", err)
	}
	if got != 1 {
		t.Errorf("scanned %d, want 1", got)
	}
}

func TestStartupKeepsSessionState(t *testing.T) {
	server := newFakeServer(t, func(s *fakeSession) {
		s.completeStartup(func(params map[string]string) {
			if params["user"] != testUser {
				s.fail("startup user = %q", params["user"])
			}
			if params["database"] != testDatabase {
				s.fail("startup database = %q", params["database"])
			}
			if params["client_encoding"] != "UTF8" {
				s.fail("startup client_encoding = %q", params["client_encoding"])
			}
		})
	})

	connector, err := NewConnector(testDSN(server, ""))
	if err != nil {
		t.Fatalf("NewConnector: %v", err)
	}
	raw, err := connector.Connect(testContext(t))
	if err != nil {
		t.Fatalf("Connect: %v", err)
	}
	physical, ok := raw.(*conn)
	if !ok {
		t.Fatalf("Connect returned %T, want *conn", raw)
	}
	defer func() { _ = physical.Close() }()

	if got := physical.parameters["server_version"]; got != "7.0.0" {
		t.Errorf("server_version = %q, want 7.0.0", got)
	}
	if physical.backendPID != 4242 || physical.backendKey != 9001 {
		t.Errorf("backend key = %d/%d, want 4242/9001", physical.backendPID, physical.backendKey)
	}
	if physical.txnStatus != proto.TxnIdle {
		t.Errorf("transaction status = %q, want idle", physical.txnStatus)
	}
}

func TestStartupSendsApplicationNameAndOptions(t *testing.T) {
	clearPGEnvironment(t)
	server := newFakeServer(t, func(s *fakeSession) {
		s.completeStartup(func(params map[string]string) {
			if params["application_name"] != "checkout" {
				s.fail("startup application_name = %q, want checkout", params["application_name"])
			}
			if params["options"] != "-c search_path=app" {
				s.fail("startup options = %q, want the DSN options", params["options"])
			}
		})
	})

	connector, err := NewConnector(testDSN(server, `application_name=checkout options='-c search_path=app'`))
	if err != nil {
		t.Fatalf("NewConnector: %v", err)
	}
	raw, err := connector.Connect(testContext(t))
	if err != nil {
		t.Fatalf("Connect: %v", err)
	}
	_ = raw.Close()
}

func TestStartupOmitsUnsetStartupParameters(t *testing.T) {
	clearPGEnvironment(t)
	server := newFakeServer(t, func(s *fakeSession) {
		s.completeStartup(func(params map[string]string) {
			if value, ok := params["application_name"]; ok {
				s.fail("startup application_name = %q, want it omitted", value)
			}
			if value, ok := params["options"]; ok {
				s.fail("startup options = %q, want it omitted", value)
			}
		})
	})

	connector, err := NewConnector(testDSN(server, ""))
	if err != nil {
		t.Fatalf("NewConnector: %v", err)
	}
	raw, err := connector.Connect(testContext(t))
	if err != nil {
		t.Fatalf("Connect: %v", err)
	}
	_ = raw.Close()
}

func TestRuntimeParametersReachTheStartupPacket(t *testing.T) {
	clearPGEnvironment(t)
	server := newFakeServer(t, func(s *fakeSession) {
		s.completeStartup(func(params map[string]string) {
			if value := params["TimeZone"]; value != "Asia/Shanghai" {
				s.fail("startup TimeZone = %q, want Asia/Shanghai", value)
			}
			if value := params["search_path"]; value != "app" {
				s.fail("startup search_path = %q, want app", value)
			}
		})
	})

	connector, err := NewConnector(testDSN(server, "TimeZone=Asia/Shanghai search_path=app"))
	if err != nil {
		t.Fatalf("NewConnector: %v", err)
	}
	raw, err := connector.Connect(testContext(t))
	if err != nil {
		t.Fatalf("Connect: %v", err)
	}
	_ = raw.Close()
}

func TestBoundIntegerParameter(t *testing.T) {
	server := newFakeServer(t, func(s *fakeSession) {
		s.completeStartup(nil)

		query, args := s.expectExtended()
		if query != "SELECT $1::integer" {
			s.fail("query = %q", query)
		}
		if len(args) != 1 || args[0].isNull || args[0].text != "42" {
			s.fail("bound parameters = %+v, want text 42", args)
		}
		s.sendParseComplete()
		s.sendBindComplete()
		s.sendRowDescription(fakeColumn{name: "int4", oid: 23})
		s.sendDataRow("42")
		s.sendCommandComplete("SELECT 1")
		s.sendReady(proto.TxnIdle)
	})

	db := openTestDB(t, testDSN(server, ""))
	var got int
	if err := db.QueryRowContext(testContext(t), "SELECT $1::integer", 42).Scan(&got); err != nil {
		t.Fatalf("Scan: %v", err)
	}
	if got != 42 {
		t.Errorf("scanned %d, want 42", got)
	}
}

func TestPreparedStatementExec(t *testing.T) {
	server := newFakeServer(t, func(s *fakeSession) {
		s.completeStartup(nil)

		name := prepareStatement(t, s, "INSERT INTO t VALUES ($1)", 23)

		statement, args := s.expectBindExecute()
		if statement != name {
			s.fail("bind target = %q, want %q", statement, name)
		}
		if len(args) != 1 || args[0].isNull || args[0].text != "7" {
			s.fail("bound parameters = %+v, want text 7", args)
		}
		s.sendBindComplete()
		s.sendNoData()
		s.sendCommandComplete("INSERT 0 1")
		s.sendReady(proto.TxnIdle)

		closeStatement(s, name)
	})

	db := openTestDB(t, testDSN(server, ""))
	ctx := testContext(t)

	stmt, err := db.PrepareContext(ctx, "INSERT INTO t VALUES ($1)")
	if err != nil {
		t.Fatalf("PrepareContext: %v", err)
	}
	res, err := stmt.ExecContext(ctx, 7)
	if err != nil {
		t.Fatalf("ExecContext: %v", err)
	}
	affected, err := res.RowsAffected()
	if err != nil {
		t.Fatalf("RowsAffected: %v", err)
	}
	if affected != 1 {
		t.Errorf("RowsAffected = %d, want 1", affected)
	}
	if err := stmt.Close(); err != nil {
		t.Fatalf("stmt.Close: %v", err)
	}
}

// TestPreparedStatementQuery exercises a prepared SELECT: database/sql must
// bind the argument, describe the portal, execute and read the resulting rows.
func TestPreparedStatementQuery(t *testing.T) {
	const query = "SELECT c FROM t WHERE id = $1"
	server := newFakeServer(t, func(s *fakeSession) {
		s.completeStartup(nil)

		name := prepareStatement(t, s, query, 23)

		statement, args := s.expectBindExecute()
		if statement != name {
			s.fail("bind target = %q, want %q", statement, name)
		}
		if len(args) != 1 || args[0].isNull || args[0].text != "7" {
			s.fail("bound parameters = %+v, want text 7", args)
		}
		s.sendBindComplete()
		s.sendRowDescription(fakeColumn{name: "c", oid: 23})
		s.sendDataRow("42")
		s.sendCommandComplete("SELECT 1")
		s.sendReady(proto.TxnIdle)

		closeStatement(s, name)
		s.expectType(proto.MsgTerminate)
	})

	db := openTestDB(t, testDSN(server, ""))
	ctx := testContext(t)

	stmt, err := db.PrepareContext(ctx, query)
	if err != nil {
		t.Fatalf("PrepareContext: %v", err)
	}
	rows, err := stmt.QueryContext(ctx, 7)
	if err != nil {
		t.Fatalf("QueryContext: %v", err)
	}
	if !rows.Next() {
		t.Fatalf("no row returned: %v", rows.Err())
	}
	var got int
	if err := rows.Scan(&got); err != nil {
		t.Fatalf("Scan: %v", err)
	}
	if got != 42 {
		t.Errorf("value = %d, want 42", got)
	}
	if rows.Next() {
		t.Fatal("more than one row returned")
	}
	if err := rows.Close(); err != nil {
		t.Fatalf("rows.Close: %v", err)
	}
	if err := stmt.Close(); err != nil {
		t.Fatalf("stmt.Close: %v", err)
	}
}

// TestSQLOpenUsesRegisteredDriver covers the documented sql.Open("opengauss")
// entry point, where database/sql resolves the driver by name.
func TestSQLOpenUsesRegisteredDriver(t *testing.T) {
	server := newFakeServer(t, func(s *fakeSession) {
		s.completeStartup(nil)
		if query := s.expectSimpleQuery(); query != "SELECT 1" {
			s.fail("query = %q, want SELECT 1", query)
		}
		s.sendRowDescription(fakeColumn{name: "?column?", oid: 23})
		s.sendDataRow("1")
		s.sendCommandComplete("SELECT 1")
		s.sendReady(proto.TxnIdle)
		s.expectType(proto.MsgTerminate)
	})

	db, err := sql.Open("opengauss", testDSN(server, ""))
	if err != nil {
		t.Fatalf("sql.Open: %v", err)
	}
	defer func() { _ = db.Close() }()

	var got int
	if err := db.QueryRowContext(testContext(t), "SELECT 1").Scan(&got); err != nil {
		t.Fatalf("QueryRowContext: %v", err)
	}
	if got != 1 {
		t.Errorf("value = %d, want 1", got)
	}
}

func TestTransactionRollbackAndReuse(t *testing.T) {
	server := newFakeServer(t, func(s *fakeSession) {
		s.completeStartup(nil)

		if query := s.expectSimpleQuery(); query != "BEGIN" {
			s.fail("begin query = %q", query)
		}
		s.sendCommandComplete("BEGIN")
		s.sendReady(proto.TxnInTransaction)

		if query := s.expectSimpleQuery(); query != "INSERT INTO t VALUES (1)" {
			s.fail("insert query = %q", query)
		}
		s.sendCommandComplete("INSERT 0 1")
		s.sendReady(proto.TxnInTransaction)

		if query := s.expectSimpleQuery(); query != "ROLLBACK" {
			s.fail("rollback query = %q", query)
		}
		s.sendCommandComplete("ROLLBACK")
		s.sendReady(proto.TxnIdle)

		if query := s.expectSimpleQuery(); query != "SELECT count(*) FROM t" {
			s.fail("count query = %q", query)
		}
		s.sendRowDescription(fakeColumn{name: "count", oid: 20})
		s.sendDataRow("0")
		s.sendCommandComplete("SELECT 1")
		s.sendReady(proto.TxnIdle)
	})

	db := openTestDB(t, testDSN(server, ""))
	ctx := testContext(t)

	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatalf("BeginTx: %v", err)
	}
	res, err := tx.ExecContext(ctx, "INSERT INTO t VALUES (1)")
	if err != nil {
		t.Fatalf("tx.ExecContext: %v", err)
	}
	if affected, err := res.RowsAffected(); err != nil || affected != 1 {
		t.Fatalf("RowsAffected = %d, %v; want 1, nil", affected, err)
	}
	if err := tx.Rollback(); err != nil {
		t.Fatalf("Rollback: %v", err)
	}

	var count int
	if err := db.QueryRowContext(ctx, "SELECT count(*) FROM t").Scan(&count); err != nil {
		t.Fatalf("count Scan: %v", err)
	}
	if count != 0 {
		t.Errorf("count after rollback = %d, want 0", count)
	}
}

func TestServerErrorPreservesSQLStateAndReuse(t *testing.T) {
	server := newFakeServer(t, func(s *fakeSession) {
		s.completeStartup(nil)

		if query := s.expectSimpleQuery(); query != "SELECT missing" {
			s.fail("query = %q", query)
		}
		s.sendError("42P01", `relation "missing" does not exist`)
		s.sendReady(proto.TxnIdle)

		if query := s.expectSimpleQuery(); query != "SELECT 1" {
			s.fail("follow-up query = %q", query)
		}
		s.sendRowDescription(fakeColumn{name: "?column?", oid: 23})
		s.sendDataRow("1")
		s.sendCommandComplete("SELECT 1")
		s.sendReady(proto.TxnIdle)
	})

	db := openTestDB(t, testDSN(server, ""))
	ctx := testContext(t)

	pinned, err := db.Conn(ctx)
	if err != nil {
		t.Fatalf("Conn: %v", err)
	}
	defer func() { _ = pinned.Close() }()

	_, err = pinned.QueryContext(ctx, "SELECT missing")
	if err == nil {
		t.Fatal("expected a server error")
	}
	var serverErr *Error
	if !errors.As(err, &serverErr) {
		t.Fatalf("error %v is not *Error", err)
	}
	if serverErr.SQLState() != "42P01" {
		t.Errorf("SQLState = %q, want 42P01", serverErr.SQLState())
	}
	if strings.Contains(err.Error(), testPassword) {
		t.Errorf("error %q leaks the password", err)
	}

	var got int
	if err := pinned.QueryRowContext(ctx, "SELECT 1").Scan(&got); err != nil {
		t.Fatalf("reuse after error: %v", err)
	}
	if got != 1 {
		t.Errorf("scanned %d, want 1", got)
	}
}

func TestAuthenticationFailure(t *testing.T) {
	server := newFakeServer(t, func(s *fakeSession) {
		s.readStartup()
		s.sendAuthenticationSHA256(katSalt, katToken, 10000)
		s.expectPassword()
		s.sendError("28P01", `password authentication failed for user "alice"`)
	})

	connector, err := NewConnector(testDSN(server, ""))
	if err != nil {
		t.Fatalf("NewConnector: %v", err)
	}
	_, err = connector.Connect(testContext(t))
	if err == nil {
		t.Fatal("expected the authentication to fail")
	}
	var serverErr *Error
	if !errors.As(err, &serverErr) {
		t.Fatalf("error %v is not *Error", err)
	}
	if serverErr.SQLState() != "28P01" {
		t.Errorf("SQLState = %q, want 28P01", serverErr.SQLState())
	}
	if errors.Is(err, driver.ErrBadConn) {
		t.Errorf("Connect returned driver.ErrBadConn: %v", err)
	}
	if strings.Contains(err.Error(), testPassword) {
		t.Errorf("error %q leaks the password", err)
	}
}

func TestFailedConnectLeavesPoolEmpty(t *testing.T) {
	server := newFakeServer(t, func(s *fakeSession) {
		s.readStartup()
		// AuthenticationOk without ReadyForQuery, then the peer disconnects.
		s.sendAuthenticationOK()
	})

	db := openTestDB(t, testDSN(server, ""))
	if err := db.PingContext(testContext(t)); err == nil {
		t.Fatal("expected the connection to fail before ReadyForQuery")
	}
	if got := db.Stats().OpenConnections; got != 0 {
		t.Errorf("OpenConnections = %d, want 0", got)
	}
}

func TestUnsupportedAuthenticationMethod(t *testing.T) {
	tests := []struct {
		name string
		code int32
		want string
	}{
		{"SSPI", auth.RequestSSPI, "SSPI"},
		{"Lite SHA256_RFC", auth.RequestLiteSHA256, "Lite SHA256_RFC"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			server := newFakeServer(t, func(s *fakeSession) {
				s.readStartup()
				s.sendAuthenticationRequest(tt.code)
			})

			connector, err := NewConnector(testDSN(server, ""))
			if err != nil {
				t.Fatalf("NewConnector: %v", err)
			}
			_, err = connector.Connect(testContext(t))
			if err == nil {
				t.Fatal("expected an unsupported-authentication error")
			}
			for _, want := range []string{"authentication", tt.want} {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("error %q does not mention %q", err, want)
				}
			}
			if errors.Is(err, driver.ErrBadConn) {
				t.Errorf("Connect returned driver.ErrBadConn: %v", err)
			}
		})
	}
}

func TestMD5Authentication(t *testing.T) {
	server := newFakeServer(t, func(s *fakeSession) {
		s.readStartup()
		s.sendAuthenticationMD5([]byte{1, 2, 3, 4})
		proof := s.expectPassword()
		if want := "md5c0bdd3ab2715422c9d1adb98cdd9e645\x00"; string(proof) != want {
			s.fail("MD5 proof = %q, want %q", proof, want)
		}
		s.sendAuthenticationOK()
		s.sendReady(proto.TxnIdle)
	})

	dsn := fmt.Sprintf("host=127.0.0.1 port=%d user=alice password=alice dbname=app sslmode=disable", server.port())
	connector, err := NewConnector(dsn)
	if err != nil {
		t.Fatalf("NewConnector: %v", err)
	}
	raw, err := connector.Connect(testContext(t))
	if err != nil {
		t.Fatalf("Connect: %v", err)
	}
	_ = raw.(*conn).Close()
}

func TestMD5SHA256Authentication(t *testing.T) {
	server := newFakeServer(t, func(s *fakeSession) {
		s.readStartup()
		s.sendAuthenticationMD5SHA256("0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef", []byte{1, 2, 3, 4})
		proof := s.expectPassword()
		if want := "md5decfe7602711422c70372aeb7e53e4ab\x00"; string(proof) != want {
			s.fail("MD5-SHA256 proof = %q, want %q", proof, want)
		}
		s.sendAuthenticationOK()
		s.sendReady(proto.TxnIdle)
	})

	dsn := fmt.Sprintf("host=127.0.0.1 port=%d user=alice password=md5sha256@abc123 dbname=app sslmode=disable", server.port())
	connector, err := NewConnector(dsn)
	if err != nil {
		t.Fatalf("NewConnector: %v", err)
	}
	raw, err := connector.Connect(testContext(t))
	if err != nil {
		t.Fatalf("Connect: %v", err)
	}
	_ = raw.(*conn).Close()
}

func TestSM3Authentication(t *testing.T) {
	server := newFakeServer(t, func(s *fakeSession) {
		s.readStartup()
		s.sendAuthenticationSM3(3,
			"5ae737626add65f8da1b063104a6c4e2dc25b7343d8512a74826dc5b5e3e5188",
			"01020304", 10000)
		proof := s.expectPassword()
		want := "5ac942bc74b003ab3d818ac2bd1ef3fcc40becc45bf393d550e8aa9f7932f7e3\x00"
		if string(proof) != want {
			s.fail("SM3 proof = %q, want %q", proof, want)
		}
		s.sendAuthenticationOK()
		s.sendReady(proto.TxnIdle)
	})

	dsn := fmt.Sprintf("host=127.0.0.1 port=%d user=alice password=sm3@abc123 dbname=app sslmode=disable", server.port())
	connector, err := NewConnector(dsn)
	if err != nil {
		t.Fatalf("NewConnector: %v", err)
	}
	raw, err := connector.Connect(testContext(t))
	if err != nil {
		t.Fatalf("Connect: %v", err)
	}
	_ = raw.(*conn).Close()
}

func TestStartupHonorsContextDeadline(t *testing.T) {
	server := newFakeServer(t, func(s *fakeSession) {
		s.readStartup()
		// Stall: never send AuthenticationRequest.
		time.Sleep(300 * time.Millisecond)
	})

	connector, err := NewConnector(testDSN(server, ""))
	if err != nil {
		t.Fatalf("NewConnector: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()

	_, err = connector.Connect(ctx)
	if err == nil {
		t.Fatal("expected the startup to time out")
	}
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("error %v does not wrap context.DeadlineExceeded", err)
	}
}

func TestEarlyRowsCloseResynchronizes(t *testing.T) {
	server := newFakeServer(t, func(s *fakeSession) {
		s.completeStartup(nil)

		if query := s.expectSimpleQuery(); query != "SELECT n FROM t" {
			s.fail("query = %q", query)
		}
		s.sendRowDescription(fakeColumn{name: "n", oid: 23})
		s.sendDataRow("1")
		s.sendDataRow("2")
		s.sendCommandComplete("SELECT 2")
		s.sendReady(proto.TxnIdle)

		if query := s.expectSimpleQuery(); query != "SELECT 1" {
			s.fail("follow-up query = %q", query)
		}
		s.sendRowDescription(fakeColumn{name: "?column?", oid: 23})
		s.sendDataRow("1")
		s.sendCommandComplete("SELECT 1")
		s.sendReady(proto.TxnIdle)
	})

	db := openTestDB(t, testDSN(server, ""))
	ctx := testContext(t)

	pinned, err := db.Conn(ctx)
	if err != nil {
		t.Fatalf("Conn: %v", err)
	}
	defer func() { _ = pinned.Close() }()

	rows, err := pinned.QueryContext(ctx, "SELECT n FROM t")
	if err != nil {
		t.Fatalf("QueryContext: %v", err)
	}
	if !rows.Next() {
		t.Fatalf("Next: %v", rows.Err())
	}
	var first int
	if err := rows.Scan(&first); err != nil {
		t.Fatalf("Scan: %v", err)
	}
	if first != 1 {
		t.Errorf("first row = %d, want 1", first)
	}
	if err := rows.Close(); err != nil {
		t.Fatalf("rows.Close: %v", err)
	}

	var got int
	if err := pinned.QueryRowContext(ctx, "SELECT 1").Scan(&got); err != nil {
		t.Fatalf("reuse after early close: %v", err)
	}
	if got != 1 {
		t.Errorf("scanned %d, want 1", got)
	}
}

func TestSplitAndCoalescedServerMessages(t *testing.T) {
	server := newFakeServer(t, func(s *fakeSession) {
		s.completeStartup(nil)

		if query := s.expectSimpleQuery(); query != "SELECT 42" {
			s.fail("query = %q", query)
		}
		// RowDescription arrives in single-byte writes.
		s.sendSlow(rowDescriptionFrame(fakeColumn{name: "x", oid: 23}))
		// DataRow, CommandComplete and ReadyForQuery arrive in one write.
		coalesced := append(append(append([]byte{},
			dataRowFrame("42")...),
			commandCompleteFrame("SELECT 1")...),
			readyFrame(proto.TxnIdle)...)
		s.writeRaw(coalesced)

		if query := s.expectSimpleQuery(); query != "SELECT 7" {
			s.fail("second query = %q", query)
		}
		s.sendRowDescription(fakeColumn{name: "x", oid: 23})
		s.sendDataRow("7")
		s.sendCommandComplete("SELECT 1")
		s.sendReady(proto.TxnIdle)
	})

	db := openTestDB(t, testDSN(server, ""))
	ctx := testContext(t)

	var got int
	if err := db.QueryRowContext(ctx, "SELECT 42").Scan(&got); err != nil {
		t.Fatalf("first Scan: %v", err)
	}
	if got != 42 {
		t.Errorf("first value = %d, want 42", got)
	}
	if err := db.QueryRowContext(ctx, "SELECT 7").Scan(&got); err != nil {
		t.Fatalf("second Scan: %v", err)
	}
	if got != 7 {
		t.Errorf("second value = %d, want 7", got)
	}
}

func TestTLSVerifyFull(t *testing.T) {
	cert, caPEM := newTestCertificate(t, nil, []net.IP{net.ParseIP("127.0.0.1")})
	rootCert := writeRootCert(t, caPEM)

	server := newFakeServer(t, func(s *fakeSession) {
		if !s.acceptTLS(cert) {
			return
		}
		s.completeStartup(nil)

		if query := s.expectSimpleQuery(); query != "" {
			s.fail("ping query = %q", query)
		}
		s.sendEmptyQueryResponse()
		s.sendReady(proto.TxnIdle)
	})

	db := openTestDB(t, testDSN(server, "sslmode=verify-full sslrootcert="+filepath.ToSlash(rootCert)))
	if err := db.PingContext(testContext(t)); err != nil {
		t.Fatalf("verify-full ping: %v", err)
	}
	if got := server.connections(); got != 1 {
		t.Errorf("connections = %d, want 1", got)
	}
}

func TestTLSHostnameMismatchIsRejected(t *testing.T) {
	cert, caPEM := newTestCertificate(t, []string{"db.example.com"}, nil)
	rootCert := writeRootCert(t, caPEM)

	server := newFakeServer(t, func(s *fakeSession) {
		// The client must reject the certificate; a plaintext retry would
		// open a second connection, which the assertion below rules out.
		s.acceptTLS(cert)
	})

	connector, err := NewConnector(testDSN(server, "sslmode=verify-full sslrootcert="+filepath.ToSlash(rootCert)))
	if err != nil {
		t.Fatalf("NewConnector: %v", err)
	}
	_, err = connector.Connect(testContext(t))
	if err == nil {
		t.Fatal("expected the host name verification to fail")
	}
	if !strings.Contains(strings.ToLower(err.Error()), "certificate") {
		t.Errorf("error %q does not mention the certificate", err)
	}
	if got := server.connections(); got != 1 {
		t.Errorf("connections = %d, want 1 (no plaintext fallback)", got)
	}
}

func TestTLSRequiredWhenServerRefuses(t *testing.T) {
	server := newFakeServer(t, func(s *fakeSession) {
		s.rejectTLS()
	})

	connector, err := NewConnector(testDSN(server, "sslmode=verify-full"))
	if err != nil {
		t.Fatalf("NewConnector: %v", err)
	}
	_, err = connector.Connect(testContext(t))
	if err == nil {
		t.Fatal("expected SSL to be required")
	}
	if !strings.Contains(err.Error(), "SSL") {
		t.Errorf("error %q does not mention SSL", err)
	}
	if got := server.connections(); got != 1 {
		t.Errorf("connections = %d, want 1 (no plaintext fallback)", got)
	}
}

func TestPreparedStatementHonorsContextDeadline(t *testing.T) {
	server := newFakeServer(t, func(s *fakeSession) {
		s.completeStartup(nil)

		name, _ := s.expectPrepare()
		describe := s.expectType(proto.MsgDescribe)
		dr := &proto.ReadBuf{B: describe}
		if target := dr.Byte(); target != 'S' {
			s.fail("Describe target = %q, want statement", target)
		}
		if described := dr.String(); described != name {
			s.fail("described statement = %q, want %q", described, name)
		}
		s.expectType(proto.MsgSync)
		s.sendParseComplete()
		s.sendParameterDescription()
		s.sendNoData()
		s.sendReady(proto.TxnIdle)

		// Read the execution request but never answer it; the client must give
		// up when its deadline expires.
		s.expectBindExecute()
		time.Sleep(300 * time.Millisecond)
	})

	db := openTestDB(t, testDSN(server, ""))
	stmt, err := db.PrepareContext(testContext(t), "UPDATE t SET v = 1")
	if err != nil {
		t.Fatalf("PrepareContext: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()

	_, err = stmt.ExecContext(ctx)
	if err == nil {
		t.Fatal("expected the execution to time out")
	}
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("error %v does not wrap context.DeadlineExceeded", err)
	}
}

func TestDialFailureIsNotBadConn(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	port := listener.Addr().(*net.TCPAddr).Port
	_ = listener.Close()

	connector, err := NewConnector(fmt.Sprintf(
		"host=127.0.0.1 port=%d user=%s password=%s connect_timeout=2", port, testUser, testPassword))
	if err != nil {
		t.Fatalf("NewConnector: %v", err)
	}
	_, err = connector.Connect(testContext(t))
	if err == nil {
		t.Fatal("expected the dial to fail")
	}
	if !strings.Contains(err.Error(), "dial") {
		t.Errorf("error %q does not identify the dial stage", err)
	}
	if errors.Is(err, driver.ErrBadConn) {
		t.Errorf("Connect returned driver.ErrBadConn: %v", err)
	}
}

func TestNewConnectorRejectsInvalidDSNWithoutNetwork(t *testing.T) {
	if _, err := NewConnector("user=alice port=notaport"); err == nil {
		t.Fatal("expected the DSN to be rejected")
	}
}

func TestPreferFallsBackToPlaintext(t *testing.T) {
	var (
		mu      sync.Mutex
		attempt int
	)
	server := newFakeServer(t, func(s *fakeSession) {
		mu.Lock()
		attempt++
		current := attempt
		mu.Unlock()

		if current == 1 {
			// sslmode=prefer offers TLS first; this server has none.
			s.rejectTLS()
			return
		}
		s.completeStartup(nil)
		if query := s.expectSimpleQuery(); query != "" {
			s.fail("ping query = %q", query)
		}
		s.sendEmptyQueryResponse()
		s.sendReady(proto.TxnIdle)
	})

	db := openTestDB(t, testDSN(server, "sslmode=prefer"))
	if err := db.PingContext(testContext(t)); err != nil {
		t.Fatalf("ping with prefer fallback: %v", err)
	}
	if got := server.connections(); got != 2 {
		t.Errorf("connections = %d, want 2", got)
	}
}

func TestAllowRetriesWithTLS(t *testing.T) {
	cert, _ := newTestCertificate(t, nil, []net.IP{net.ParseIP("127.0.0.1")})
	var (
		mu      sync.Mutex
		attempt int
	)
	server := newFakeServer(t, func(s *fakeSession) {
		mu.Lock()
		attempt++
		current := attempt
		mu.Unlock()

		if current == 1 {
			// sslmode=allow starts in plaintext; this server requires SSL.
			s.readStartup()
			s.sendError("28000", "SSL connection is required")
			return
		}
		if !s.acceptTLS(cert) {
			return
		}
		s.completeStartup(nil)
		if query := s.expectSimpleQuery(); query != "" {
			s.fail("ping query = %q", query)
		}
		s.sendEmptyQueryResponse()
		s.sendReady(proto.TxnIdle)
	})

	db := openTestDB(t, testDSN(server, "sslmode=allow"))
	if err := db.PingContext(testContext(t)); err != nil {
		t.Fatalf("ping with allow TLS retry: %v", err)
	}
	if got := server.connections(); got != 2 {
		t.Errorf("connections = %d, want 2", got)
	}
}

func TestRowStreamingHonorsContextDeadline(t *testing.T) {
	server := newFakeServer(t, func(s *fakeSession) {
		s.completeStartup(nil)
		if query := s.expectSimpleQuery(); query != "SELECT n FROM t" {
			s.fail("query = %q", query)
		}
		s.sendRowDescription(fakeColumn{name: "n", oid: 23})
		// Stall without sending rows or CommandComplete.
		time.Sleep(300 * time.Millisecond)
	})

	db := openTestDB(t, testDSN(server, ""))
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()

	rows, err := db.QueryContext(ctx, "SELECT n FROM t")
	if err != nil {
		t.Fatalf("QueryContext: %v", err)
	}
	defer func() { _ = rows.Close() }()

	if rows.Next() {
		t.Fatal("Next returned a row from a stalled stream")
	}
	if err := rows.Err(); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("rows.Err() = %v, want context.DeadlineExceeded", err)
	}
}

func TestInterruptedOperationDiscardsSession(t *testing.T) {
	// An operation interrupted by its context never read the reply, so the
	// session may still hold a pending result and must not be reused.
	physical := &conn{}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	err := physical.wrapIOError(ctx, "exec", errors.New("read failed"))
	if !errors.Is(err, context.Canceled) {
		t.Errorf("error = %v, want context.Canceled", err)
	}
	if !physical.bad {
		t.Error("the interrupted session was not marked bad")
	}
}

func TestCancelRequestAbortsStatementAndKeepsSession(t *testing.T) {
	queryReceived := make(chan struct{})
	var server *fakeServer
	server = newFakeServer(t, func(s *fakeSession) {
		s.completeStartup(nil)

		if query := s.expectSimpleQuery(); query != "UPDATE slow" {
			s.fail("query = %q", query)
		}
		close(queryReceived)

		// The cancellation arrives on a separate connection and names this
		// backend, so the server can abort exactly this statement.
		record := server.waitCancel(t)
		if record.pid != 4242 || record.key != 9001 {
			s.fail("cancel identity = pid %d key %d, want 4242/9001", record.pid, record.key)
		}
		s.sendError("57014", "canceling statement due to user request")
		s.sendReady(proto.TxnIdle)

		// The synchronized session must serve the next statement instead of
		// being discarded.
		if query := s.expectSimpleQuery(); query != "" {
			s.fail("reuse query = %q", query)
		}
		s.sendEmptyQueryResponse()
		s.sendReady(proto.TxnIdle)
	})

	db := openTestDB(t, testDSN(server, ""))
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() {
		<-queryReceived
		cancel()
	}()

	// Exec observes the server error directly, so the SQLSTATE is deterministic
	// here; Rows may instead report the caller's context error through
	// database/sql.
	_, err := db.ExecContext(ctx, "UPDATE slow")
	var serverErr *Error
	if !errors.As(err, &serverErr) {
		t.Fatalf("ExecContext = %v, want the server's cancellation error", err)
	}
	if serverErr.SQLState() != "57014" {
		t.Errorf("SQLState = %q, want 57014", serverErr.SQLState())
	}

	if err := db.PingContext(testContext(t)); err != nil {
		t.Fatalf("reuse the session after cancellation: %v", err)
	}
	if got := server.connections(); got != 1 {
		t.Errorf("connections = %d, want 1: the session should have been reused", got)
	}
}

func TestCancelDuringRowStreamingKeepsSession(t *testing.T) {
	queryReceived := make(chan struct{})
	var server *fakeServer
	server = newFakeServer(t, func(s *fakeSession) {
		s.completeStartup(nil)

		if query := s.expectSimpleQuery(); query != "SELECT slow" {
			s.fail("query = %q", query)
		}
		s.sendRowDescription(fakeColumn{name: "n", oid: 20})
		s.sendDataRow("1")
		close(queryReceived)

		record := server.waitCancel(t)
		if record.pid != 4242 || record.key != 9001 {
			s.fail("cancel identity = pid %d key %d, want 4242/9001", record.pid, record.key)
		}
		s.sendError("57014", "canceling statement due to user request")
		s.sendReady(proto.TxnIdle)

		if query := s.expectSimpleQuery(); query != "" {
			s.fail("reuse query = %q", query)
		}
		s.sendEmptyQueryResponse()
		s.sendReady(proto.TxnIdle)
	})

	db := openTestDB(t, testDSN(server, ""))
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	result, err := db.QueryContext(ctx, "SELECT slow")
	if err != nil {
		t.Fatalf("QueryContext: %v", err)
	}
	if !result.Next() {
		t.Fatalf("first row: %v", result.Err())
	}

	go func() {
		<-queryReceived
		cancel()
	}()
	// database/sql may either surface the server's cancellation error or the
	// context error it observed itself; both are legitimate.
	if result.Next() {
		t.Fatal("Next returned a row from a canceled statement")
	}
	err = result.Err()
	var serverErr *Error
	if !errors.As(err, &serverErr) && !errors.Is(err, context.Canceled) {
		t.Fatalf("rows.Err() = %v, want the cancellation", err)
	}
	if errors.As(err, &serverErr) && serverErr.SQLState() != "57014" {
		t.Errorf("SQLState = %q, want 57014", serverErr.SQLState())
	}
	if err := result.Close(); err != nil {
		t.Errorf("Close after cancellation: %v", err)
	}

	if err := db.PingContext(testContext(t)); err != nil {
		t.Fatalf("reuse the session after cancellation: %v", err)
	}
	if got := server.connections(); got != 1 {
		t.Errorf("connections = %d, want 1: the session should have been reused", got)
	}
}

func TestCancelWaitsForServerAcknowledgement(t *testing.T) {
	queryReceived := make(chan struct{})
	var server *fakeServer
	server = newFakeServerWithCancelHold(t, func(s *fakeSession) {
		s.completeStartup(nil)

		if query := s.expectSimpleQuery(); query != "UPDATE slow" {
			s.fail("query = %q", query)
		}
		close(queryReceived)

		server.waitCancel(t)
		// Answer the statement at once, but keep the cancel connection open,
		// so only a client that waits for the acknowledgement stays ordered.
		s.sendError("57014", "canceling statement due to user request")
		s.sendReady(proto.TxnIdle)
	}, 300*time.Millisecond)

	db := openTestDB(t, testDSN(server, ""))
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() {
		<-queryReceived
		cancel()
	}()

	start := time.Now()
	_, err := db.ExecContext(ctx, "UPDATE slow")
	elapsed := time.Since(start)
	if err == nil {
		t.Fatal("expected the canceled statement to fail")
	}
	if elapsed < 250*time.Millisecond {
		t.Errorf("Exec returned after %v, before the postmaster acknowledged the cancel", elapsed)
	}
}

func TestCancelWithoutServerAcknowledgementDiscardsSession(t *testing.T) {
	queryReceived := make(chan struct{})
	// release keeps the canceled session open until the test ends, so only the
	// client's own deadline can end the operation.
	release := make(chan struct{})
	var (
		mu      sync.Mutex
		handled int
	)
	var server *fakeServer
	server = newFakeServer(t, func(s *fakeSession) {
		s.completeStartup(nil)

		mu.Lock()
		handled++
		current := handled
		mu.Unlock()
		if current > 1 {
			// The discarded session was replaced by a fresh connection.
			if query := s.expectSimpleQuery(); query != "" {
				s.fail("replacement query = %q", query)
			}
			s.sendEmptyQueryResponse()
			s.sendReady(proto.TxnIdle)
			return
		}

		if query := s.expectSimpleQuery(); query != "UPDATE slow" {
			s.fail("query = %q", query)
		}
		close(queryReceived)

		// Accept the cancel request but never answer the statement.
		server.waitCancel(t)
		<-release
	})
	// Registered after the server so it runs before the server's cleanup, which
	// waits for this handler.
	t.Cleanup(func() { close(release) })

	db := openTestDB(t, testDSN(server, ""))
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() {
		<-queryReceived
		cancel()
	}()

	start := time.Now()
	done := make(chan error, 1)
	go func() {
		_, err := db.ExecContext(ctx, "UPDATE slow")
		done <- err
	}()

	select {
	case err := <-done:
		if elapsed := time.Since(start); elapsed > 2*time.Second {
			t.Errorf("cancellation took %v, want the cancel grace bound", elapsed)
		}
		if !errors.Is(err, context.Canceled) {
			t.Errorf("ExecContext = %v, want context.Canceled", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("ExecContext did not return after the cancel grace period")
	}

	if err := db.PingContext(testContext(t)); err != nil {
		t.Fatalf("ping after the unanswered cancel: %v", err)
	}
	if got := server.connections(); got != 2 {
		t.Errorf("connections = %d, want 2: the unacknowledged session must be discarded", got)
	}
}

// connectTargets dials the target list with the given extra parameters and
// returns the physical connection, which names the endpoint that won.
func connectTargets(t *testing.T, targets string, extras string) (*conn, error) {
	t.Helper()
	dsn := fmt.Sprintf("%s user=%s password=%s dbname=%s sslmode=disable", targets, testUser, testPassword, testDatabase)
	if extras != "" {
		dsn += " " + extras
	}
	connector, err := NewConnector(dsn)
	if err != nil {
		t.Fatalf("NewConnector: %v", err)
	}
	physical, err := connector.Connect(testContext(t))
	if err != nil {
		return nil, err
	}
	c, ok := physical.(*conn)
	if !ok {
		t.Fatalf("Connect returned %T, want *conn", physical)
	}
	return c, nil
}

func TestTargetSessionAttrsSelectsStandby(t *testing.T) {
	primary := newRoleServer(t, false, false)
	standby := newRoleServer(t, true, true)

	targets := fmt.Sprintf("host=127.0.0.1,127.0.0.1 port=%d,%d", primary.port(), standby.port())
	c, err := connectTargets(t, targets, "target_session_attrs=standby")
	if err != nil {
		t.Fatalf("Connect: %v", err)
	}
	defer func() { _ = c.Close() }()

	if c.target.Port != standby.port() {
		t.Errorf("connected to %s, want the standby %d", c.target, standby.port())
	}
	if primary.connections() != 1 || standby.connections() != 1 {
		t.Errorf("connections = %d/%d, want both targets probed", primary.connections(), standby.connections())
	}
}

func TestTargetSessionAttrsEnforcesReadWriteAndReadOnly(t *testing.T) {
	// The first target is a standby, so read-write must skip it.
	standbyFirst := newRoleServer(t, true, true)
	primarySecond := newRoleServer(t, false, false)
	readWriteTargets := fmt.Sprintf("host=127.0.0.1,127.0.0.1 port=%d,%d", standbyFirst.port(), primarySecond.port())

	readWrite, err := connectTargets(t, readWriteTargets, "target_session_attrs=read-write")
	if err != nil {
		t.Fatalf("read-write: %v", err)
	}
	defer func() { _ = readWrite.Close() }()
	if readWrite.target.Port != primarySecond.port() {
		t.Errorf("read-write connected to %s, want the primary", readWrite.target)
	}
	if standbyFirst.connections() != 1 || primarySecond.connections() != 1 {
		t.Errorf("connections = %d/%d, want both targets probed", standbyFirst.connections(), primarySecond.connections())
	}

	primaryFirst := newRoleServer(t, false, false)
	standbySecond := newRoleServer(t, true, true)
	readOnlyTargets := fmt.Sprintf("host=127.0.0.1,127.0.0.1 port=%d,%d", primaryFirst.port(), standbySecond.port())

	readOnly, err := connectTargets(t, readOnlyTargets, "target_session_attrs=read-only")
	if err != nil {
		t.Fatalf("read-only: %v", err)
	}
	defer func() { _ = readOnly.Close() }()
	if readOnly.target.Port != standbySecond.port() {
		t.Errorf("read-only connected to %s, want the standby", readOnly.target)
	}
}

func TestTargetSessionAttrsReportsNoMatchingTarget(t *testing.T) {
	first := newRoleServer(t, false, false)
	second := newRoleServer(t, false, false)
	targets := fmt.Sprintf("host=127.0.0.1,127.0.0.1 port=%d,%d", first.port(), second.port())

	_, err := connectTargets(t, targets, "target_session_attrs=standby")
	if err == nil {
		t.Fatal("expected the primary-only list to be rejected")
	}
	if !strings.Contains(err.Error(), "target_session_attrs=standby") ||
		!strings.Contains(err.Error(), "primary read-write") {
		t.Errorf("error = %v, want the rejected role", err)
	}
	if first.connections() != 1 || second.connections() != 1 {
		t.Errorf("connections = %d/%d, want every target tried", first.connections(), second.connections())
	}
}

func TestTargetSessionAttrsPreferStandbyFallsBackToPrimary(t *testing.T) {
	first := newRoleServer(t, false, false)
	second := newRoleServer(t, false, false)
	targets := fmt.Sprintf("host=127.0.0.1,127.0.0.1 port=%d,%d", first.port(), second.port())

	c, err := connectTargets(t, targets, "target_session_attrs=prefer-standby")
	if err != nil {
		t.Fatalf("Connect: %v", err)
	}
	defer func() { _ = c.Close() }()

	if c.target.Port != first.port() {
		t.Errorf("connected to %s, want the first acceptable primary", c.target)
	}
	if first.connections() != 1 {
		t.Errorf("first target accepted %d connections, want the fallback reused", first.connections())
	}
	if second.connections() != 1 {
		t.Errorf("second target accepted %d connections, want it probed too", second.connections())
	}
}

func TestTargetSessionAttrsAnySkipsProbe(t *testing.T) {
	server := newFakeServer(t, func(s *fakeSession) {
		s.completeStartup(nil)
		// Hold the session open without answering anything. A role probe would
		// get no reply; connecting must not send one.
		time.Sleep(300 * time.Millisecond)
	})

	targets := fmt.Sprintf("host=127.0.0.1 port=%d", server.port())
	start := time.Now()
	c, err := connectTargets(t, targets, "connect_timeout=1 target_session_attrs=any")
	if err != nil {
		t.Fatalf("Connect: %v", err)
	}
	defer func() { _ = c.Close() }()
	if elapsed := time.Since(start); elapsed > 500*time.Millisecond {
		t.Errorf("Connect took %v, want no role probe with target_session_attrs=any", elapsed)
	}
}

func TestSessionStateRejectsUnexpectedValue(t *testing.T) {
	server := newFakeServer(t, func(s *fakeSession) {
		s.completeStartup(nil)
		s.expectSimpleQuery()
		s.sendRowDescription(
			fakeColumn{name: "pg_is_in_recovery", oid: 16},
			fakeColumn{name: "current_setting", oid: 25},
		)
		s.sendDataRow("maybe", "on")
		s.sendCommandComplete("SELECT 1")
		s.sendReady(proto.TxnIdle)
	})

	targets := fmt.Sprintf("host=127.0.0.1 port=%d", server.port())
	_, err := connectTargets(t, targets, "target_session_attrs=standby")
	if err == nil {
		t.Fatal("expected an unreadable role to be rejected")
	}
	if !strings.Contains(err.Error(), "pg_is_in_recovery") {
		t.Errorf("error = %v, want the failing column", err)
	}
}

func TestTargetSessionAttrsSelectsPrimary(t *testing.T) {
	standbyFirst := newRoleServer(t, true, true)
	primarySecond := newRoleServer(t, false, false)
	targets := fmt.Sprintf("host=127.0.0.1,127.0.0.1 port=%d,%d", standbyFirst.port(), primarySecond.port())

	c, err := connectTargets(t, targets, "target_session_attrs=primary")
	if err != nil {
		t.Fatalf("Connect: %v", err)
	}
	defer func() { _ = c.Close() }()
	if c.target.Port != primarySecond.port() {
		t.Errorf("connected to %s, want the primary", c.target)
	}
}

func TestTargetSessionAttrsReadWriteRejectsReadOnlyPrimary(t *testing.T) {
	// A primary can still refuse writes through default_transaction_read_only,
	// which read-write must reject and read-only must accept.
	readOnlyPrimary := newRoleServer(t, false, true)
	targets := fmt.Sprintf("host=127.0.0.1 port=%d", readOnlyPrimary.port())

	if _, err := connectTargets(t, targets, "target_session_attrs=read-write"); err == nil {
		t.Fatal("read-write accepted a read-only primary")
	}
	c, err := connectTargets(t, targets, "target_session_attrs=read-only")
	if err != nil {
		t.Fatalf("read-only: %v", err)
	}
	defer func() { _ = c.Close() }()
}

func TestTargetSessionAttrsAcceptsOneAndZeroBooleans(t *testing.T) {
	server := newFakeServer(t, func(s *fakeSession) {
		s.completeStartup(nil)
		if query := s.expectSimpleQuery(); query != sessionStateQuery {
			s.fail("state query = %q", query)
			return
		}
		s.sendRowDescription(
			fakeColumn{name: "pg_is_in_recovery", oid: 16},
			fakeColumn{name: "current_setting", oid: 25},
		)
		// B-mode servers print 1/0 instead of t/f and on/off.
		s.sendDataRow("1", "0")
		s.sendCommandComplete("SELECT 1")
		s.sendReady(proto.TxnIdle)
	})

	targets := fmt.Sprintf("host=127.0.0.1 port=%d", server.port())
	standby, err := connectTargets(t, targets, "target_session_attrs=standby")
	if err != nil {
		t.Fatalf("standby: %v", err)
	}
	defer func() { _ = standby.Close() }()

	// The read-only fact arrives as text, so 1 must also be understood there.
	textOne := newFakeServer(t, func(s *fakeSession) {
		s.completeStartup(nil)
		s.expectSimpleQuery()
		s.sendRowDescription(
			fakeColumn{name: "pg_is_in_recovery", oid: 16},
			fakeColumn{name: "current_setting", oid: 25},
		)
		s.sendDataRow("0", "1")
		s.sendCommandComplete("SELECT 1")
		s.sendReady(proto.TxnIdle)
	})
	readOnly, err := connectTargets(t, fmt.Sprintf("host=127.0.0.1 port=%d", textOne.port()), "target_session_attrs=read-only")
	if err != nil {
		t.Fatalf("read-only with 1: %v", err)
	}
	defer func() { _ = readOnly.Close() }()
}

func TestTargetSessionAttrsPreferStandbyReportsCredentialRejection(t *testing.T) {
	primary := newRoleServer(t, false, false)
	rejecting := newFakeServer(t, func(s *fakeSession) {
		s.readStartup()
		// An unsupported method fails authentication before any probe.
		m := proto.NewMessageWriter(proto.MsgAuthenticationRequest)
		m.Int32(auth.RequestGSS)
		s.writeRaw(m.Finish())
	})
	targets := fmt.Sprintf("host=127.0.0.1,127.0.0.1 port=%d,%d", primary.port(), rejecting.port())

	_, err := connectTargets(t, targets, "target_session_attrs=prefer-standby")
	if err == nil {
		t.Fatal("expected the rejected credentials to fail the connection")
	}
	if !strings.Contains(err.Error(), "authentication") {
		t.Errorf("error = %v, want an authentication failure", err)
	}
}

func TestCommitReportsServerRollback(t *testing.T) {
	server := newFakeServer(t, func(s *fakeSession) {
		s.completeStartup(nil)

		if query := s.expectSimpleQuery(); query != "BEGIN" {
			s.fail("begin query = %q", query)
		}
		s.sendCommandComplete("BEGIN")
		s.sendReady(proto.TxnInTransaction)

		if query := s.expectSimpleQuery(); query != "INSERT INTO t VALUES (1)" {
			s.fail("insert query = %q", query)
		}
		s.sendError("23505", "duplicate key value violates unique constraint")
		s.sendReady(proto.TxnFailed)

		// A failed transaction answers COMMIT with a ROLLBACK tag.
		if query := s.expectSimpleQuery(); query != "COMMIT" {
			s.fail("commit query = %q", query)
		}
		s.sendCommandComplete("ROLLBACK")
		s.sendReady(proto.TxnIdle)
	})

	db := openTestDB(t, testDSN(server, ""))
	ctx := testContext(t)

	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatalf("BeginTx: %v", err)
	}
	if _, err := tx.ExecContext(ctx, "INSERT INTO t VALUES (1)"); err == nil {
		t.Fatal("expected the insert to fail")
	}
	err = tx.Commit()
	if err == nil {
		t.Fatal("Commit reported success after the server rolled the transaction back")
	}
	if !strings.Contains(err.Error(), "rolled the transaction back") {
		t.Errorf("Commit error = %v, want a server-rollback explanation", err)
	}
}

func TestScanNullAndEmptyValues(t *testing.T) {
	server := newFakeServer(t, func(s *fakeSession) {
		s.completeStartup(nil)
		if query := s.expectSimpleQuery(); query != "SELECT NULL::text, ''::text" {
			s.fail("query = %q", query)
		}
		s.sendRowDescription(fakeColumn{name: "a", oid: 25}, fakeColumn{name: "b", oid: 25})
		s.sendDataRow(nil, "")
		s.sendCommandComplete("SELECT 1")
		s.sendReady(proto.TxnIdle)
	})

	db := openTestDB(t, testDSN(server, ""))
	var nullValue sql.NullString
	var empty string
	if err := db.QueryRowContext(testContext(t), "SELECT NULL::text, ''::text").Scan(&nullValue, &empty); err != nil {
		t.Fatalf("Scan: %v", err)
	}
	if nullValue.Valid {
		t.Errorf("NULL scanned as %q", nullValue.String)
	}
	if empty != "" {
		t.Errorf("empty string scanned as %q", empty)
	}
}

func TestCoalescedStartupMessages(t *testing.T) {
	server := newFakeServer(t, func(s *fakeSession) {
		s.readStartup()

		// The AuthenticationRequest is split into single-byte writes.
		req := proto.NewMessageWriter(proto.MsgAuthenticationRequest)
		req.Int32(auth.RequestSHA256)
		req.Int32(auth.StoredSHA256)
		req.Bytes([]byte(katSalt))
		req.Bytes([]byte(katToken))
		req.Int32(10000)
		s.sendSlow(req.Finish())

		proof := s.expectPassword()
		if want := katProof + "\x00"; string(proof) != want {
			s.fail("client proof = %q, want %q", proof, want)
		}

		// AuthenticationOk, two session parameters and ReadyForQuery arrive
		// in one write.
		coalesced := append(append(append(append([]byte{},
			authOKFrame()...),
			parameterStatusFrame("server_version", "7.0.0")...),
			parameterStatusFrame("client_encoding", "UTF8")...),
			readyFrame(proto.TxnIdle)...)
		s.writeRaw(coalesced)

		if query := s.expectSimpleQuery(); query != "" {
			s.fail("ping query = %q", query)
		}
		s.sendEmptyQueryResponse()
		s.sendReady(proto.TxnIdle)
	})

	db := openTestDB(t, testDSN(server, ""))
	if err := db.PingContext(testContext(t)); err != nil {
		t.Fatalf("PingContext: %v", err)
	}
}

func TestTLSVerifyCAIgnoresHostname(t *testing.T) {
	cert, caPEM := newTestCertificate(t, []string{"db.example.com"}, nil)
	rootCert := writeRootCert(t, caPEM)

	server := newFakeServer(t, func(s *fakeSession) {
		if !s.acceptTLS(cert) {
			return
		}
		s.completeStartup(nil)

		if query := s.expectSimpleQuery(); query != "" {
			s.fail("ping query = %q", query)
		}
		s.sendEmptyQueryResponse()
		s.sendReady(proto.TxnIdle)
	})

	db := openTestDB(t, testDSN(server, "sslmode=verify-ca sslrootcert="+filepath.ToSlash(rootCert)))
	if err := db.PingContext(testContext(t)); err != nil {
		t.Fatalf("verify-ca ping with a mismatched host name: %v", err)
	}
}

func TestConnectorRejectsUnreadableRootCert(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "missing.pem")
	_, err := NewConnector("user=alice sslmode=prefer sslrootcert=" + filepath.ToSlash(missing))
	if err == nil {
		t.Fatal("expected the missing CA file to be rejected")
	}
	if !strings.Contains(err.Error(), "sslrootcert") {
		t.Errorf("error %q does not mention sslrootcert", err)
	}
}

func TestPassfilePasswordAuthenticates(t *testing.T) {
	// CI images may export PGPASSWORD (the Windows runner sets it to the
	// preinstalled PostgreSQL superuser), which by libpq precedence would
	// replace the passfile lookup under test.
	clearPGEnvironment(t)
	server := newFakeServer(t, func(s *fakeSession) {
		s.completeStartup(nil)

		if query := s.expectSimpleQuery(); query != "" {
			s.fail("ping query = %q", query)
		}
		s.sendEmptyQueryResponse()
		s.sendReady(proto.TxnIdle)
	})

	passfile := writeConfigFile(t, "pgpass", fmt.Sprintf("127.0.0.1:%d:%s:%s:%s\n",
		server.port(), testDatabase, testUser, testPassword))
	dsn := fmt.Sprintf("host=127.0.0.1 port=%d user=%s dbname=%s sslmode=disable passfile=%s",
		server.port(), testUser, testDatabase, filepath.ToSlash(passfile))

	db := openTestDB(t, dsn)
	if err := db.PingContext(testContext(t)); err != nil {
		t.Fatalf("PingContext with a passfile password: %v", err)
	}
}

func TestMultiHostFallsBackToSecondTarget(t *testing.T) {
	server := newFakeServer(t, func(s *fakeSession) {
		s.completeStartup(nil)

		if query := s.expectSimpleQuery(); query != "" {
			s.fail("ping query = %q", query)
		}
		s.sendEmptyQueryResponse()
		s.sendReady(proto.TxnIdle)
	})

	closed := closedPort(t)
	dsn := fmt.Sprintf("host=127.0.0.1,127.0.0.1 port=%d,%d user=%s password=%s dbname=%s sslmode=disable",
		closed, server.port(), testUser, testPassword, testDatabase)
	db := openTestDB(t, dsn)
	if err := db.PingContext(testContext(t)); err != nil {
		t.Fatalf("PingContext with a second target: %v", err)
	}
	if got := server.connections(); got != 1 {
		t.Errorf("connections = %d, want 1", got)
	}
}

func TestMultiHostReportsEveryFailedTarget(t *testing.T) {
	first, second := closedPort(t), closedPort(t)
	dsn := fmt.Sprintf("host=127.0.0.1,127.0.0.1 port=%d,%d user=%s sslmode=disable",
		first, second, testUser)
	db := openTestDB(t, dsn)
	err := db.PingContext(testContext(t))
	if err == nil {
		t.Fatal("expected every target to fail")
	}
	message := err.Error()
	if !strings.Contains(message, strconv.Itoa(first)) || !strings.Contains(message, strconv.Itoa(second)) {
		t.Errorf("error %q does not name both targets", message)
	}
}

func TestMultiHostUsesPerTargetServerName(t *testing.T) {
	cert, caPEM := newTestCertificate(t, []string{"localhost"}, nil)
	rootCert := writeRootCert(t, caPEM)

	server := newFakeServer(t, func(s *fakeSession) {
		if !s.acceptTLS(cert) {
			return
		}
		s.completeStartup(nil)

		if query := s.expectSimpleQuery(); query != "" {
			s.fail("ping query = %q", query)
		}
		s.sendEmptyQueryResponse()
		s.sendReady(proto.TxnIdle)
	})

	// The first target is unreachable, so the connection comes from the
	// second one, whose certificate names localhost rather than the first
	// target's address.
	dsn := fmt.Sprintf("host=127.0.0.1,%s port=%d,%d user=%s password=%s dbname=%s sslmode=verify-full sslrootcert=%s",
		"localhost", closedPort(t), server.port(), testUser, testPassword, testDatabase, filepath.ToSlash(rootCert))
	db := openTestDB(t, dsn)
	if err := db.PingContext(testContext(t)); err != nil {
		t.Fatalf("verify-full against the second target: %v", err)
	}
}

func TestMultiHostStopsAfterAuthenticationFailure(t *testing.T) {
	rejecting := newFakeServer(t, func(s *fakeSession) {
		s.readStartup()
		// Send an unsupported method so the client fails before any second
		// target is contacted.
		m := proto.NewMessageWriter(proto.MsgAuthenticationRequest)
		m.Int32(auth.RequestGSS)
		s.writeRaw(m.Finish())
	})
	second := newFakeServer(t, func(s *fakeSession) {
		s.completeStartup(nil)
	})

	dsn := fmt.Sprintf("host=127.0.0.1,127.0.0.1 port=%d,%d user=%s password=%s dbname=%s sslmode=disable",
		rejecting.port(), second.port(), testUser, testPassword, testDatabase)
	db := openTestDB(t, dsn)
	err := db.PingContext(testContext(t))
	if err == nil {
		t.Fatal("expected the authentication failure to be reported")
	}
	if !strings.Contains(err.Error(), "authentication") {
		t.Errorf("error = %v, want an authentication failure", err)
	}
	if got := second.connections(); got != 0 {
		t.Errorf("second target accepted %d connections, want 0", got)
	}
}

func TestMultiHostPassfileMatchesEachTarget(t *testing.T) {
	// Keep an ambient PGPASSWORD from standing in for the per-target lookup.
	clearPGEnvironment(t)
	server := newFakeServer(t, func(s *fakeSession) {
		s.completeStartup(nil)

		if query := s.expectSimpleQuery(); query != "" {
			s.fail("ping query = %q", query)
		}
		s.sendEmptyQueryResponse()
		s.sendReady(proto.TxnIdle)
	})

	// Only the second target has an entry, so a first-target-only lookup
	// would leave the password empty and fail authentication.
	passfile := writeConfigFile(t, "pgpass", fmt.Sprintf("127.0.0.1:%d:%s:%s:%s\n",
		server.port(), testDatabase, testUser, testPassword))
	dsn := fmt.Sprintf("host=127.0.0.1,127.0.0.1 port=%d,%d user=%s dbname=%s sslmode=disable passfile=%s",
		closedPort(t), server.port(), testUser, testDatabase, filepath.ToSlash(passfile))

	db := openTestDB(t, dsn)
	if err := db.PingContext(testContext(t)); err != nil {
		t.Fatalf("PingContext with a passfile entry for the second target: %v", err)
	}
}

func TestMultiHostAggregateErrorsAreDiscoverable(t *testing.T) {
	first, second := closedPort(t), closedPort(t)
	dsn := fmt.Sprintf("host=127.0.0.1,127.0.0.1 port=%d,%d user=%s sslmode=disable",
		first, second, testUser)
	db := openTestDB(t, dsn)

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	err := db.PingContext(ctx)
	if !errors.Is(err, context.Canceled) {
		t.Errorf("error = %v, want errors.Is(context.Canceled)", err)
	}
}

func TestMultiHostStopsAfterFallbackAuthenticationFailure(t *testing.T) {
	// sslmode=prefer fails the TLS attempt on the first target and the
	// authentication on its plaintext retry, so the joined failure does not
	// begin with the authentication error.
	var (
		mu       sync.Mutex
		attempts int
	)
	rejecting := newFakeServer(t, func(s *fakeSession) {
		mu.Lock()
		attempts++
		current := attempts
		mu.Unlock()

		if current%2 == 1 {
			// First attempt: refuse TLS so the policy falls back to plaintext.
			s.rejectTLS()
			return
		}
		s.readStartup()
		s.sendAuthenticationSHA256(katSalt, katToken, 10000)
		s.expectPassword()
		s.sendError("28P01", `password authentication failed for user "alice"`)
	})
	second := newFakeServer(t, func(s *fakeSession) {
		s.completeStartup(nil)
	})

	dsn := fmt.Sprintf("host=127.0.0.1,127.0.0.1 port=%d,%d user=%s password=%s dbname=%s sslmode=prefer",
		rejecting.port(), second.port(), testUser, testPassword, testDatabase)
	db := openTestDB(t, dsn)
	if err := db.PingContext(testContext(t)); err == nil {
		t.Fatal("expected the rejected password to fail the connection")
	}
	if got := second.connections(); got != 0 {
		t.Errorf("second target accepted %d connections after a rejected password, want 0", got)
	}
}

func TestMultiHostReportsLaterAuthenticationFailure(t *testing.T) {
	rejecting := newFakeServer(t, func(s *fakeSession) {
		s.readStartup()
		s.sendAuthenticationSHA256(katSalt, katToken, 10000)
		s.expectPassword()
		s.sendError("28P01", `password authentication failed for user "alice"`)
	})

	dsn := fmt.Sprintf("host=127.0.0.1,127.0.0.1 port=%d,%d user=%s password=%s dbname=%s sslmode=disable",
		closedPort(t), rejecting.port(), testUser, testPassword, testDatabase)
	db := openTestDB(t, dsn)
	err := db.PingContext(testContext(t))
	if err == nil {
		t.Fatal("expected the second target to reject the password")
	}
	var serverErr *Error
	if !errors.As(err, &serverErr) {
		t.Fatalf("error %v does not expose the server *Error", err)
	}
	if serverErr.SQLState() != "28P01" {
		t.Errorf("SQLState = %q, want 28P01 from the second target", serverErr.SQLState())
	}
}

func TestConnectTimeoutAppliesPerTarget(t *testing.T) {
	// The server accepts and never answers, so the whole target attempt is
	// bounded by connect_timeout; the old per-attempt timer would take twice
	// as long under sslmode=allow.
	silent := newSilentServer(t)
	dsn := fmt.Sprintf("host=127.0.0.1 port=%d user=%s password=%s dbname=%s sslmode=allow connect_timeout=1",
		silent, testUser, testPassword, testDatabase)

	db := openTestDB(t, dsn)
	start := time.Now()
	if err := db.PingContext(testContext(t)); err == nil {
		t.Fatal("expected the silent server to time out")
	}
	if elapsed := time.Since(start); elapsed > 1800*time.Millisecond {
		t.Errorf("connect_timeout took %v, want about 1s for the target", elapsed)
	}
}

// newSilentServer listens and accepts without ever replying, returning its
// port.
func newSilentServer(t *testing.T) int {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			wg.Add(1)
			go func() {
				defer wg.Done()
				defer func() { _ = conn.Close() }()
				_, _ = io.Copy(io.Discard, conn)
			}()
		}
	}()
	t.Cleanup(func() {
		_ = ln.Close()
		wg.Wait()
	})
	return ln.Addr().(*net.TCPAddr).Port
}

func TestTypedResultValues(t *testing.T) {
	server := newFakeServer(t, func(s *fakeSession) {
		s.completeStartup(nil)

		query := s.expectSimpleQuery()
		if query != "SELECT types" {
			s.fail("query = %q", query)
		}
		s.sendRowDescription(
			fakeColumn{name: "b", oid: 16},
			fakeColumn{name: "i8", oid: 20},
			fakeColumn{name: "f8", oid: 701},
			fakeColumn{name: "raw", oid: 17},
			fakeColumn{name: "ts", oid: 1114},
			fakeColumn{name: "tstz", oid: 1184},
			fakeColumn{name: "amount", oid: 1700},
			fakeColumn{name: "missing", oid: 25},
			fakeColumn{name: "other", oid: 999999},
		)
		s.sendDataRow("t", "-9007199254740993", "2.5", `\x0001ff`,
			"2026-01-02 15:04:05.5", "2026-01-02 15:04:05.5+08",
			"12345678901234567890.12", nil, "opaque")
		s.sendCommandComplete("SELECT 1")
		s.sendReady(proto.TxnIdle)
	})

	db := openTestDB(t, testDSN(server, ""))
	result, err := db.QueryContext(testContext(t), "SELECT types")
	if err != nil {
		t.Fatalf("QueryContext: %v", err)
	}
	defer func() { _ = result.Close() }()

	types, err := result.ColumnTypes()
	if err != nil {
		t.Fatalf("ColumnTypes: %v", err)
	}
	wantNames := []string{"bool", "int8", "float8", "bytea", "timestamp", "timestamptz", "numeric", "text", ""}
	wantScan := []reflect.Type{
		reflect.TypeOf(false), reflect.TypeOf(int64(0)), reflect.TypeOf(float64(0)),
		reflect.TypeOf([]byte(nil)), reflect.TypeOf(time.Time{}), reflect.TypeOf(time.Time{}),
		reflect.TypeOf(""), reflect.TypeOf(""), reflect.TypeOf(""),
	}
	if len(types) != len(wantNames) {
		t.Fatalf("ColumnTypes = %d columns, want %d", len(types), len(wantNames))
	}
	for i, columnType := range types {
		if got := columnType.DatabaseTypeName(); got != wantNames[i] {
			t.Errorf("DatabaseTypeName(%d) = %q, want %q", i, got, wantNames[i])
		}
		if got := columnType.ScanType(); got != wantScan[i] {
			t.Errorf("ScanType(%d) = %v, want %v", i, got, wantScan[i])
		}
	}

	if !result.Next() {
		t.Fatalf("Next: %v", result.Err())
	}
	var (
		b        bool
		i8       int64
		f8       float64
		raw      []byte
		ts, tstz time.Time
		amount   string
		missing  sql.NullString
		other    string
	)
	if err := result.Scan(&b, &i8, &f8, &raw, &ts, &tstz, &amount, &missing, &other); err != nil {
		t.Fatalf("Scan: %v", err)
	}
	if !b {
		t.Error("bool = false, want true")
	}
	if i8 != -9007199254740993 {
		t.Errorf("int8 = %d, want -9007199254740993", i8)
	}
	if f8 != 2.5 {
		t.Errorf("float8 = %v, want 2.5", f8)
	}
	if !bytes.Equal(raw, []byte{0x00, 0x01, 0xff}) {
		t.Errorf("bytea = %v, want 00 01 ff", raw)
	}
	wantTS := time.Date(2026, 1, 2, 15, 4, 5, 500000000, time.UTC)
	if !ts.Equal(wantTS) {
		t.Errorf("timestamp = %v, want %v", ts, wantTS)
	}
	if wantInstant := time.Date(2026, 1, 2, 7, 4, 5, 500000000, time.UTC); !tstz.Equal(wantInstant) {
		t.Errorf("timestamptz = %v, want the instant %v", tstz, wantInstant)
	}
	if hour, _, _ := tstz.Clock(); hour != 15 {
		t.Errorf("timestamptz hour = %d, want the wall clock of the +08 value", hour)
	}
	if _, offset := tstz.Zone(); offset != 8*3600 {
		t.Errorf("timestamptz offset = %d, want 28800", offset)
	}
	if amount != "12345678901234567890.12" {
		t.Errorf("numeric = %q, want the exact text", amount)
	}
	if missing.Valid {
		t.Errorf("NULL column scanned as %q, want invalid", missing.String)
	}
	if other != "opaque" {
		t.Errorf("unknown OID = %q, want the text", other)
	}
	if result.Next() {
		t.Error("a second row was returned")
	}
}

// TestUnmappedTypesStayText pins the documented type contract: arrays, UUID,
// JSONB and user-defined types keep the server's text verbatim instead of being
// guessed into a Go value.
func TestUnmappedTypesStayText(t *testing.T) {
	server := newFakeServer(t, func(s *fakeSession) {
		s.completeStartup(nil)

		if query := s.expectSimpleQuery(); query != "SELECT unmapped" {
			s.fail("query = %q", query)
		}
		s.sendRowDescription(
			fakeColumn{name: "arr", oid: 1007},      // int4[]
			fakeColumn{name: "multi", oid: 1009},    // text[]
			fakeColumn{name: "id", oid: 2950},       // uuid
			fakeColumn{name: "doc", oid: 3802},      // jsonb
			fakeColumn{name: "mood", oid: 20000},    // a user-defined enum
			fakeColumn{name: "domain", oid: 16401},  // a domain over text
			fakeColumn{name: "raw", oid: oid.Raw},   // B-compatibility RAW
			fakeColumn{name: "blob", oid: oid.Blob}, // B-compatibility BLOB
		)
		s.sendDataRow(
			"{1,2,NULL}",
			`{"a","b,c",NULL}`,
			"a0eebc99-9c0b-4ef8-bb6d-6bb9bd380a11",
			`{"k": "v", "n": 1}`,
			"happy",
			"domain value",
			"0a0b0c",
			"\\xdeadbeef",
		)
		s.sendCommandComplete("SELECT 1")
		s.sendReady(proto.TxnIdle)
	})

	db := openTestDB(t, testDSN(server, ""))
	rows, err := db.QueryContext(testContext(t), "SELECT unmapped")
	if err != nil {
		t.Fatalf("QueryContext: %v", err)
	}
	defer func() { _ = rows.Close() }()

	types, err := rows.ColumnTypes()
	if err != nil {
		t.Fatalf("ColumnTypes: %v", err)
	}
	for i, columnType := range types {
		// Known OIDs are named; a type outside the table reports no name, but
		// every one of these columns still scans as text.
		if got := columnType.ScanType(); got != reflect.TypeOf("") {
			t.Errorf("ScanType(%d) = %v, want string", i, got)
		}
	}
	if name := types[2].DatabaseTypeName(); name != "uuid" {
		t.Errorf("DatabaseTypeName(uuid) = %q", name)
	}
	if name := types[3].DatabaseTypeName(); name != "jsonb" {
		t.Errorf("DatabaseTypeName(jsonb) = %q", name)
	}
	// An array is named after its element, while a user-defined type outside
	// the table keeps the empty name that says the driver does not know it.
	if name := types[0].DatabaseTypeName(); name != "int4[]" {
		t.Errorf("DatabaseTypeName(array) = %q, want int4[]", name)
	}
	if name := types[1].DatabaseTypeName(); name != "text[]" {
		t.Errorf("DatabaseTypeName(text array) = %q, want text[]", name)
	}
	if name := types[4].DatabaseTypeName(); name != "" {
		t.Errorf("DatabaseTypeName(enum) = %q, want no name for an OID outside the table", name)
	}
	if name := types[5].DatabaseTypeName(); name != "" {
		t.Errorf("DatabaseTypeName(domain) = %q, want no name for an OID outside the table", name)
	}
	if name := types[6].DatabaseTypeName(); name != "raw" {
		t.Errorf("DatabaseTypeName(raw) = %q", name)
	}
	if name := types[7].DatabaseTypeName(); name != "blob" {
		t.Errorf("DatabaseTypeName(blob) = %q", name)
	}

	wantValues := []string{
		"{1,2,NULL}",
		`{"a","b,c",NULL}`,
		"a0eebc99-9c0b-4ef8-bb6d-6bb9bd380a11",
		`{"k": "v", "n": 1}`,
		"happy",
		"domain value",
		"0a0b0c",
		`\xdeadbeef`,
	}

	if !rows.Next() {
		t.Fatalf("Next: %v", rows.Err())
	}
	var values [8]string
	dest := []any{&values[0], &values[1], &values[2], &values[3], &values[4], &values[5], &values[6], &values[7]}
	if err := rows.Scan(dest...); err != nil {
		t.Fatalf("Scan: %v", err)
	}
	for i, want := range wantValues {
		if values[i] != want {
			t.Errorf("value %d = %q, want %q", i, values[i], want)
		}
	}
}

func TestByteaParameterUsesTheHexInputForm(t *testing.T) {
	server := newFakeServer(t, func(s *fakeSession) {
		s.completeStartup(nil)

		query, args := s.expectExtended()
		if query != "SELECT $1::bytea" {
			s.fail("query = %q", query)
		}
		// A []byte parameter is a bytea value and is sent in the hex form.
		if len(args) != 1 || args[0].text != `\x0001ff` {
			s.fail("bound parameters = %+v, want the bytea hex form", args)
		}
		s.sendParseComplete()
		s.sendBindComplete()
		s.sendRowDescription(fakeColumn{name: "raw", oid: 17})
		s.sendDataRow(`\x0001ff`)
		s.sendCommandComplete("SELECT 1")
		s.sendReady(proto.TxnIdle)
	})

	db := openTestDB(t, testDSN(server, ""))
	var got []byte
	if err := db.QueryRowContext(testContext(t), "SELECT $1::bytea", []byte{0x00, 0x01, 0xff}).Scan(&got); err != nil {
		t.Fatalf("Scan: %v", err)
	}
	if !bytes.Equal(got, []byte{0x00, 0x01, 0xff}) {
		t.Errorf("bytea = %v, want 00 01 ff", got)
	}
}

func TestBooleanParameterUsesOneAndZero(t *testing.T) {
	var (
		mu   sync.Mutex
		seen []string
	)
	server := newFakeServer(t, func(s *fakeSession) {
		s.completeStartup(nil)
		query, args := s.expectExtended()
		if query != "SELECT $1::boolean, $2::boolean" {
			s.fail("query = %q", query)
		}
		texts := make([]string, 0, len(args))
		for _, arg := range args {
			texts = append(texts, arg.text)
		}
		mu.Lock()
		seen = texts
		mu.Unlock()
		s.sendParseComplete()
		s.sendBindComplete()
		s.sendRowDescription(fakeColumn{name: "a", oid: 16}, fakeColumn{name: "b", oid: 16})
		s.sendDataRow("1", "0")
		s.sendCommandComplete("SELECT 1")
		s.sendReady(proto.TxnIdle)
	})

	db := openTestDB(t, testDSN(server, ""))
	var first, second bool
	if err := db.QueryRowContext(testContext(t), "SELECT $1::boolean, $2::boolean", true, false).Scan(&first, &second); err != nil {
		t.Fatalf("Scan: %v", err)
	}
	mu.Lock()
	got := append([]string(nil), seen...)
	mu.Unlock()
	if len(got) != 2 || got[0] != "1" || got[1] != "0" {
		t.Errorf("bound booleans = %v, want 1 and 0", got)
	}
	if !first || second {
		t.Errorf("scanned booleans = %v/%v, want true/false", first, second)
	}
}

// closedPort returns a local port with no listener.
func closedPort(t *testing.T) int {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	if err := ln.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}
	return port
}

func newTestCertificate(t *testing.T, dnsNames []string, ips []net.IP) (tls.Certificate, []byte) {
	t.Helper()
	certPEM, keyPEM := newTestCertificatePEM(t, dnsNames, ips)
	cert, err := tls.X509KeyPair(certPEM, keyPEM)
	if err != nil {
		t.Fatalf("X509KeyPair: %v", err)
	}
	return cert, certPEM
}

func newTestCertificatePEM(t *testing.T, dnsNames []string, ips []net.IP) (certPEM, keyPEM []byte) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("generate key: %v", err)
	}
	template := x509.Certificate{
		SerialNumber:          big.NewInt(1),
		Subject:               pkix.Name{CommonName: "opengauss test"},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().Add(time.Hour),
		KeyUsage:              x509.KeyUsageCertSign | x509.KeyUsageDigitalSignature,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		BasicConstraintsValid: true,
		IsCA:                  true,
		DNSNames:              dnsNames,
		IPAddresses:           ips,
	}
	der, err := x509.CreateCertificate(rand.Reader, &template, &template, &key.PublicKey, key)
	if err != nil {
		t.Fatalf("create certificate: %v", err)
	}
	keyDER, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		t.Fatalf("marshal key: %v", err)
	}
	return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}),
		pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: keyDER})
}

func writeRootCert(t *testing.T, certPEM []byte) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "root.crt")
	if err := os.WriteFile(path, certPEM, 0o600); err != nil {
		t.Fatalf("write root certificate: %v", err)
	}
	return path
}
