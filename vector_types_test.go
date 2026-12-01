package opengauss

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"testing"

	"github.com/cocosip/go-opengauss/internal/oid"
	"github.com/cocosip/go-opengauss/internal/proto"
)

// probeRows scripts the vector type probe's answer.
func probeRows(s *fakeSession, rows ...[3]string) {
	s.sendRowDescription(
		fakeColumn{name: "oid", oid: oid.Oid},
		fakeColumn{name: "typname", oid: oid.Name},
		fakeColumn{name: "typelem", oid: oid.Oid},
	)
	for _, row := range rows {
		s.sendDataRow(row[0], row[1], row[2])
	}
	s.sendCommandComplete("SELECT " + strconv.Itoa(len(rows)))
	s.sendReady(proto.TxnIdle)
}

func TestDetectVectorTypesDiscoversDataVecOIDs(t *testing.T) {
	server := newFakeServer(t, func(s *fakeSession) {
		s.completeStartup(nil)
		if query := s.expectSimpleQuery(); query != vectorTypeQuery {
			s.fail("probe query = %q", query)
			return
		}
		probeRows(s,
			[3]string{"9000", "vector", "0"},
			[3]string{"9001", "halfvec", "0"},
			[3]string{"9002", "sparsevec", "0"},
			[3]string{"9003", "vector", "9000"},
			[3]string{"9004", "halfvec", "9001"},
			[3]string{"9005", "sparsevec", "9002"},
		)

		if query := s.expectSimpleQuery(); query != "SELECT embedding, embedding_array FROM vectors" {
			s.fail("storage query = %q", query)
			return
		}
		s.sendRowDescription(
			fakeColumn{name: "embedding", oid: 9000},
			fakeColumn{name: "embedding_array", oid: 9003},
		)
		s.sendDataRow("[1,0,0]", "{[1,0,0]}")
		s.sendCommandComplete("SELECT 1")
		s.sendReady(proto.TxnIdle)

		s.expectPing()
		s.expectType(proto.MsgTerminate)
	})

	db := openTestDB(t, testDSN(server, ""))
	defer func() { _ = db.Close() }()
	ctx := testContext(t)
	pinned, err := db.Conn(ctx)
	if err != nil {
		t.Fatalf("db.Conn: %v", err)
	}
	defer func() { _ = pinned.Close() }()

	types, err := DetectVectorTypes(ctx, pinned)
	if err != nil {
		t.Fatalf("DetectVectorTypes: %v", err)
	}
	want := VectorTypes{Vector: 9000, Halfvec: 9001, Sparsevec: 9002}
	if types != want {
		t.Errorf("types = %+v, want %+v", types, want)
	}
	if !types.Available() {
		t.Error("Available = false, want true")
	}

	rows, err := pinned.QueryContext(ctx, "SELECT embedding, embedding_array FROM vectors")
	if err != nil {
		t.Fatalf("QueryContext: %v", err)
	}
	columnTypes, err := rows.ColumnTypes()
	if err != nil {
		t.Fatalf("ColumnTypes: %v", err)
	}
	if got := columnTypes[0].DatabaseTypeName(); got != "vector" {
		t.Errorf("embedding type name = %q, want vector", got)
	}
	if got := columnTypes[1].DatabaseTypeName(); got != "vector[]" {
		t.Errorf("embedding array type name = %q, want vector[]", got)
	}
	if err := rows.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if err := pinned.PingContext(ctx); err != nil {
		t.Fatalf("PingContext: %v", err)
	}
}

func TestDetectVectorTypesCachesTheProbe(t *testing.T) {
	server := newFakeServer(t, func(s *fakeSession) {
		s.completeStartup(nil)
		if query := s.expectSimpleQuery(); query != vectorTypeQuery {
			s.fail("probe query = %q", query)
			return
		}
		probeRows(s, [3]string{"9000", "vector", "0"})
		s.expectPing()
		s.expectType(proto.MsgTerminate)
	})

	db := openTestDB(t, testDSN(server, ""))
	defer func() { _ = db.Close() }()
	ctx := testContext(t)
	pinned, err := db.Conn(ctx)
	if err != nil {
		t.Fatalf("db.Conn: %v", err)
	}
	defer func() { _ = pinned.Close() }()

	first, err := DetectVectorTypes(ctx, pinned)
	if err != nil {
		t.Fatalf("first DetectVectorTypes: %v", err)
	}
	second, err := DetectVectorTypes(ctx, pinned)
	if err != nil {
		t.Fatalf("second DetectVectorTypes: %v", err)
	}
	if first != second {
		t.Errorf("cached types = %+v, want %+v", second, first)
	}
	if err := pinned.PingContext(ctx); err != nil {
		t.Fatalf("PingContext: %v", err)
	}
}

func TestDetectVectorTypesReportsAnAbsentExtension(t *testing.T) {
	server := newFakeServer(t, func(s *fakeSession) {
		s.completeStartup(nil)
		if query := s.expectSimpleQuery(); query != vectorTypeQuery {
			s.fail("probe query = %q", query)
			return
		}
		probeRows(s)

		if query := s.expectSimpleQuery(); query != "SELECT v, t FROM scalars" {
			s.fail("storage query = %q", query)
			return
		}
		s.sendRowDescription(
			fakeColumn{name: "v", oid: oid.Vector},
			fakeColumn{name: "t", oid: oid.Text},
		)
		s.sendDataRow("[1,0,0]", "text")
		s.sendCommandComplete("SELECT 1")
		s.sendReady(proto.TxnIdle)

		s.expectType(proto.MsgTerminate)
	})

	db := openTestDB(t, testDSN(server, ""))
	defer func() { _ = db.Close() }()
	ctx := testContext(t)
	pinned, err := db.Conn(ctx)
	if err != nil {
		t.Fatalf("db.Conn: %v", err)
	}
	defer func() { _ = pinned.Close() }()

	types, err := DetectVectorTypes(ctx, pinned)
	if err != nil {
		t.Fatalf("DetectVectorTypes: %v", err)
	}
	if types.Available() {
		t.Errorf("types = %+v, want no vector types", types)
	}

	rows, err := pinned.QueryContext(ctx, "SELECT v, t FROM scalars")
	if err != nil {
		t.Fatalf("QueryContext: %v", err)
	}
	columnTypes, err := rows.ColumnTypes()
	if err != nil {
		t.Fatalf("ColumnTypes: %v", err)
	}
	if got := columnTypes[0].DatabaseTypeName(); got != "" {
		t.Errorf("vector type name = %q, want no name when the probe found no vector type", got)
	}
	if got := columnTypes[1].DatabaseTypeName(); got != "text" {
		t.Errorf("text type name = %q, want text", got)
	}
	if err := rows.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
}

func TestDetectVectorTypesReportsServerError(t *testing.T) {
	server := newFakeServer(t, func(s *fakeSession) {
		s.completeStartup(nil)
		s.expectSimpleQuery()
		s.sendError("42501", "permission denied for table pg_type")
		s.sendReady(proto.TxnIdle)
		s.expectPing()
		s.expectType(proto.MsgTerminate)
	})

	db := openTestDB(t, testDSN(server, ""))
	defer func() { _ = db.Close() }()
	ctx := testContext(t)
	pinned, err := db.Conn(ctx)
	if err != nil {
		t.Fatalf("db.Conn: %v", err)
	}
	defer func() { _ = pinned.Close() }()

	_, err = DetectVectorTypes(ctx, pinned)
	var serverErr *Error
	if !errors.As(err, &serverErr) || serverErr.Code != "42501" {
		t.Fatalf("DetectVectorTypes = %v, want SQLSTATE 42501", err)
	}
	if err := pinned.PingContext(ctx); err != nil {
		t.Fatalf("PingContext after the failed probe: %v", err)
	}
}

func TestDetectVectorTypesRefusesInsideTransaction(t *testing.T) {
	server := newFakeServer(t, func(s *fakeSession) {
		s.completeStartup(nil)
		s.expectPing()
		s.expectType(proto.MsgTerminate)
	})

	db := openTestDB(t, testDSN(server, ""))
	defer func() { _ = db.Close() }()
	ctx := testContext(t)
	pinned, err := db.Conn(ctx)
	if err != nil {
		t.Fatalf("db.Conn: %v", err)
	}
	defer func() { _ = pinned.Close() }()

	err = pinned.Raw(func(driverConn any) error {
		c := driverConn.(*conn)
		c.txnStatus = proto.TxnInTransaction
		defer func() { c.txnStatus = proto.TxnIdle }()
		_, err := c.detectVectorTypes(ctx)
		return err
	})
	if err == nil || !strings.Contains(err.Error(), "inside a transaction") {
		t.Fatalf("detectVectorTypes = %v, want a transaction refusal", err)
	}
	if err := pinned.PingContext(ctx); err != nil {
		t.Fatalf("PingContext: %v", err)
	}
}

func TestDetectVectorTypesNeedsAConnection(t *testing.T) {
	if _, err := DetectVectorTypes(context.Background(), nil); err == nil {
		t.Fatal("DetectVectorTypes(nil) = nil error, want a refusal")
	}
}

func TestVectorTypesAutoProbesOnConnect(t *testing.T) {
	server := newFakeServer(t, func(s *fakeSession) {
		s.completeStartup(nil)
		if query := s.expectSimpleQuery(); query != vectorTypeQuery {
			s.fail("probe query = %q", query)
			return
		}
		probeRows(s,
			[3]string{"9000", "vector", "0"},
			[3]string{"9001", "vector", "9000"},
		)
		s.expectPing()
		s.expectType(proto.MsgTerminate)
	})

	db := openTestDB(t, testDSN(server, "vector_types=auto"))
	defer func() { _ = db.Close() }()
	ctx := testContext(t)
	if err := db.PingContext(ctx); err != nil {
		t.Fatalf("PingContext: %v", err)
	}
	pinned, err := db.Conn(ctx)
	if err != nil {
		t.Fatalf("db.Conn: %v", err)
	}
	defer func() { _ = pinned.Close() }()

	if err := pinned.Raw(func(driverConn any) error {
		c := driverConn.(*conn)
		if !c.vectorTypesKnown {
			t.Error("the probe was not cached on the physical connection")
		}
		if c.vectorTypes.Vector != 9000 {
			t.Errorf("Vector = %d, want 9000", c.vectorTypes.Vector)
		}
		if got := columnTypeName(c, 9000); got != "vector" {
			t.Errorf("9000 name = %q, want vector", got)
		}
		if got := columnTypeName(c, 9001); got != "vector[]" {
			t.Errorf("9001 name = %q, want vector[]", got)
		}
		return nil
	}); err != nil {
		t.Fatalf("Raw: %v", err)
	}
}

func TestVectorTypesOffDoesNotProbe(t *testing.T) {
	server := newFakeServer(t, func(s *fakeSession) {
		s.completeStartup(nil)
		s.expectPing()
		s.expectType(proto.MsgTerminate)
	})

	db := openTestDB(t, testDSN(server, ""))
	defer func() { _ = db.Close() }()
	ctx := testContext(t)
	if err := db.PingContext(ctx); err != nil {
		t.Fatalf("PingContext: %v", err)
	}
	pinned, err := db.Conn(ctx)
	if err != nil {
		t.Fatalf("db.Conn: %v", err)
	}
	defer func() { _ = pinned.Close() }()

	if err := pinned.Raw(func(driverConn any) error {
		c := driverConn.(*conn)
		if c.vectorTypesKnown {
			t.Error("the probe ran although vector_types was off")
		}
		if got := columnTypeName(c, oid.Vector); got != "vector" {
			t.Errorf("hardcoded 7.x name = %q, want vector", got)
		}
		return nil
	}); err != nil {
		t.Fatalf("Raw: %v", err)
	}
}

func TestVectorTypesAutoToleratesAFailedProbe(t *testing.T) {
	server := newFakeServer(t, func(s *fakeSession) {
		s.completeStartup(nil)
		s.expectSimpleQuery()
		s.sendError("42501", "permission denied for table pg_type")
		s.sendReady(proto.TxnIdle)
		s.expectPing()
		s.expectType(proto.MsgTerminate)
	})

	db := openTestDB(t, testDSN(server, "vector_types=auto"))
	defer func() { _ = db.Close() }()
	ctx := testContext(t)
	if err := db.PingContext(ctx); err != nil {
		t.Fatalf("PingContext after a failed probe: %v", err)
	}
	pinned, err := db.Conn(ctx)
	if err != nil {
		t.Fatalf("db.Conn: %v", err)
	}
	defer func() { _ = pinned.Close() }()

	if err := pinned.Raw(func(driverConn any) error {
		c := driverConn.(*conn)
		if c.vectorTypesKnown {
			t.Error("a failed probe was cached as a successful one")
		}
		if c.bad {
			t.Error("a server-side probe failure discarded the session")
		}
		return nil
	}); err != nil {
		t.Fatalf("Raw: %v", err)
	}
}

func TestVectorTypesAutoShowsNoVectorTypeWithoutThem(t *testing.T) {
	server := newFakeServer(t, func(s *fakeSession) {
		s.completeStartup(nil)
		s.expectSimpleQuery()
		probeRows(s)
		s.expectPing()
		s.expectType(proto.MsgTerminate)
	})

	db := openTestDB(t, testDSN(server, "vector_types=auto"))
	defer func() { _ = db.Close() }()
	ctx := testContext(t)
	if err := db.PingContext(ctx); err != nil {
		t.Fatalf("PingContext: %v", err)
	}
	pinned, err := db.Conn(ctx)
	if err != nil {
		t.Fatalf("db.Conn: %v", err)
	}
	defer func() { _ = pinned.Close() }()

	if err := pinned.Raw(func(driverConn any) error {
		c := driverConn.(*conn)
		if !c.vectorTypesKnown {
			t.Error("the empty probe result was not cached")
		}
		if c.vectorTypes.Available() {
			t.Errorf("types = %+v, want no vector type", c.vectorTypes)
		}
		if got := columnTypeName(c, oid.Vector); got != "" {
			t.Errorf("hardcoded name = %q, want empty after an empty probe", got)
		}
		return nil
	}); err != nil {
		t.Fatalf("Raw: %v", err)
	}
}
