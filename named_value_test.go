package opengauss

import (
	"database/sql/driver"
	"math"
	"reflect"
	"strconv"
	"testing"
	"time"

	"github.com/cocosip/go-opengauss/internal/oid"
	"github.com/cocosip/go-opengauss/internal/proto"
)

// namedValueCase is one expectation for a driver.NamedValueChecker.
type namedValueCase struct {
	name string
	in   driver.Value
	// want is the value the checker must leave for the server; it is unused
	// when skip is set.
	want driver.Value
	// skip reports that the checker must return driver.ErrSkip and leave the
	// value untouched, so database/sql's existing conversion applies.
	skip bool
}

// TestCheckNamedValueUnsignedIntegers drives both NamedValueChecker
// implementations directly, without a server. database/sql consults the
// statement's checker before the connection's, so a prepared statement and a
// directly executed statement must accept the same arguments.
func TestCheckNamedValueUnsignedIntegers(t *testing.T) {
	tests := []namedValueCase{
		{name: "uint64 high bit set", in: uint64(math.MaxUint64), want: "18446744073709551615"},
		{name: "uint64 above MaxInt64", in: uint64(math.MaxInt64 + 1), want: "9223372036854775808"},
		{name: "uint64 at MaxInt64", in: uint64(math.MaxInt64), want: int64(math.MaxInt64)},
		{name: "uint64 small", in: uint64(7), want: int64(7)},
		{name: "uint small", in: uint(7), want: int64(7)},
		{name: "string", in: "text", skip: true},
		{name: "bytes", in: []byte("text"), skip: true},
		{name: "time", in: time.Unix(1700000000, 0).UTC(), skip: true},
		{name: "bool", in: true, skip: true},
		{name: "nil", in: nil, skip: true},
	}
	// uint is 32 bits wide on some platforms, where every value already fits
	// in int64; only a 64-bit build can carry a value above MaxInt64.
	if strconv.IntSize == 64 {
		tests = append(tests, namedValueCase{
			name: "uint high bit set",
			in:   uint(math.MaxUint64),
			want: "18446744073709551615",
		})
	}

	checkers := []struct {
		name    string
		checker driver.NamedValueChecker
	}{
		{"conn", &conn{}},
		{"stmt", &stmt{}},
	}
	for _, checker := range checkers {
		for _, tc := range tests {
			t.Run(checker.name+"/"+tc.name, func(t *testing.T) {
				arg := &driver.NamedValue{Ordinal: 1, Value: tc.in}
				err := checker.checker.CheckNamedValue(arg)
				if tc.skip {
					if err != driver.ErrSkip {
						t.Fatalf("CheckNamedValue(%T) error = %v, want driver.ErrSkip", tc.in, err)
					}
					if !reflect.DeepEqual(arg.Value, tc.in) {
						t.Errorf("CheckNamedValue(%T) left %v, want the value untouched", tc.in, arg.Value)
					}
					return
				}
				if err != nil {
					t.Fatalf("CheckNamedValue(%T) error = %v, want nil", tc.in, err)
				}
				if !reflect.DeepEqual(arg.Value, tc.want) {
					t.Errorf("CheckNamedValue(%T) = %#v, want %#v", tc.in, arg.Value, tc.want)
				}
			})
		}
	}
}

// TestUnsignedArgumentsReachTheServerAsText checks the whole database/sql path
// against the scripted peer. A statement executed directly on the connection
// uses the connection's checker; a prepared statement uses its own.
func TestUnsignedArgumentsReachTheServerAsText(t *testing.T) {
	const insertSQL = "INSERT INTO og_u (v) VALUES ($1)"
	direct := []string{"18446744073709551615", "9223372036854775808", "9223372036854775807"}

	// expectInsert answers one extended-protocol INSERT with its bound value.
	expectInsert := func(s *fakeSession, want string) {
		s.t.Helper()
		query, args := s.expectExtended()
		if query != insertSQL {
			s.fail("query = %q, want %q", query, insertSQL)
			return
		}
		if len(args) != 1 || args[0].isNull || args[0].text != want {
			s.fail("bound parameters = %+v, want the text %q", args, want)
			return
		}
		s.sendBindComplete()
		s.sendNoData()
		s.sendCommandComplete("INSERT 0 1")
		s.sendReady(proto.TxnIdle)
	}

	server := newFakeServer(t, func(s *fakeSession) {
		s.completeStartup(nil)
		for _, want := range direct {
			expectInsert(s, want)
		}
		name := prepareStatement(t, s, insertSQL, oid.Numeric)
		if _, args := s.expectBindExecute(); len(args) != 1 || args[0].isNull || args[0].text != direct[0] {
			s.fail("prepared bound parameters = %+v, want the text %q", args, direct[0])
			return
		}
		s.sendBindComplete()
		s.sendNoData()
		s.sendCommandComplete("INSERT 0 1")
		s.sendReady(proto.TxnIdle)
		closeStatement(s, name)
	})

	db := openTestDB(t, testDSN(server, ""))
	ctx := testContext(t)

	for _, value := range []uint64{math.MaxUint64, math.MaxInt64 + 1, math.MaxInt64} {
		if _, err := db.ExecContext(ctx, insertSQL, value); err != nil {
			t.Fatalf("ExecContext(uint64 %d): %v", value, err)
		}
	}

	stmt, err := db.PrepareContext(ctx, insertSQL)
	if err != nil {
		t.Fatalf("PrepareContext: %v", err)
	}
	if _, err := stmt.ExecContext(ctx, uint64(math.MaxUint64)); err != nil {
		t.Fatalf("prepared ExecContext(uint64 %d): %v", uint64(math.MaxUint64), err)
	}
	if err := stmt.Close(); err != nil {
		t.Fatalf("statement Close: %v", err)
	}
}
