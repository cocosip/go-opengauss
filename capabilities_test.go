package opengauss

import (
	"context"
	"testing"

	"github.com/cocosip/go-opengauss/internal/oid"
	"github.com/cocosip/go-opengauss/internal/proto"
)

func capabilityReply(s *fakeSession, query string, columns []fakeColumn, values []any, tag string) {
	if got := s.expectSimpleQuery(); got != query {
		s.fail("capability query = %q, want %q", got, query)
		return
	}
	s.sendRowDescription(columns...)
	if values != nil {
		s.sendDataRow(values...)
	}
	s.sendCommandComplete(tag)
	s.sendReady(proto.TxnIdle)
}

func scriptCapabilityProbes(s *fakeSession, version, threadPool string) {
	s.completeStartup(nil)
	capabilityReply(s, "SELECT version()",
		[]fakeColumn{{name: "version", oid: oid.Text}}, []any{version}, "SELECT 1")
	capabilityReply(s, vectorTypeQuery,
		[]fakeColumn{
			{name: "oid", oid: oid.Oid},
			{name: "typname", oid: oid.Text},
			{name: "typelem", oid: oid.Oid},
		}, nil, "SELECT 0")
	capabilityReply(s, hstoreCapabilityQuery,
		[]fakeColumn{{name: "?column?", oid: oid.Int4}}, []any{"1"}, "SELECT 1")
	capabilityReply(s, "SHOW wal_level",
		[]fakeColumn{{name: "wal_level", oid: oid.Text}}, []any{"logical"}, "SHOW")
	capabilityReply(s, "SHOW max_replication_slots",
		[]fakeColumn{{name: "max_replication_slots", oid: oid.Text}}, []any{"8"}, "SHOW")
	capabilityReply(s, "SHOW enable_thread_pool",
		[]fakeColumn{{name: "enable_thread_pool", oid: oid.Text}}, []any{threadPool}, "SHOW")
	capabilityReply(s, copyProgressCapabilityQuery,
		[]fakeColumn{{name: "?column?", oid: oid.Int4}}, []any{"1"}, "SELECT 1")
	s.expectType(proto.MsgTerminate)
}

func TestDetectCapabilitiesAndCache(t *testing.T) {
	server := newFakeServer(t, func(s *fakeSession) {
		scriptCapabilityProbes(s, "openGauss 7.0.0 build 2397a86f", "off")
	})
	db := openTestDB(t, testDSN(server, ""))
	ctx := testContext(t)
	pinned, err := db.Conn(ctx)
	if err != nil {
		t.Fatalf("db.Conn: %v", err)
	}
	defer func() { _ = pinned.Close() }()

	capabilities, err := DetectCapabilities(ctx, pinned)
	if err != nil {
		t.Fatalf("DetectCapabilities: %v", err)
	}
	if !capabilities.VersionKnown || capabilities.Version.Product != "openGauss" ||
		capabilities.Version.Major != 7 {
		t.Errorf("Version = %+v, known %v; want openGauss 7", capabilities.Version, capabilities.VersionKnown)
	}
	if capabilities.Hstore.State != CapabilityAvailable {
		t.Errorf("Hstore = %+v, want available", capabilities.Hstore)
	}
	if capabilities.VectorTypes.State != CapabilityUnavailable {
		t.Errorf("VectorTypes = %+v, want unavailable", capabilities.VectorTypes)
	}
	if capabilities.LogicalDecoding.State != CapabilityAvailable {
		t.Errorf("LogicalDecoding = %+v, want available", capabilities.LogicalDecoding)
	}
	if capabilities.ListenNotify.State != CapabilityAvailable {
		t.Errorf("ListenNotify = %+v, want available", capabilities.ListenNotify)
	}
	if capabilities.CopyProgress.State != CapabilityAvailable {
		t.Errorf("CopyProgress = %+v, want available", capabilities.CopyProgress)
	}

	// The report is cached on the physical session; the scripted peer does not
	// expect a second set of probes.
	again, err := DetectCapabilities(ctx, pinned)
	if err != nil {
		t.Fatalf("second DetectCapabilities: %v", err)
	}
	if again != capabilities {
		t.Errorf("second report = %+v, want %+v", again, capabilities)
	}
}

func TestDetectCapabilitiesArePerPhysicalConnection(t *testing.T) {
	server7 := newFakeServer(t, func(s *fakeSession) {
		scriptCapabilityProbes(s, "openGauss 7.0.0 build 2397a86f", "off")
	})
	server6 := newFakeServer(t, func(s *fakeSession) {
		scriptCapabilityProbes(s, "openGauss 6.0.0 build 0001", "off")
	})
	db7 := openTestDB(t, testDSN(server7, ""))
	db6 := openTestDB(t, testDSN(server6, ""))
	ctx := testContext(t)
	conn7, err := db7.Conn(ctx)
	if err != nil {
		t.Fatalf("db7.Conn: %v", err)
	}
	defer func() { _ = conn7.Close() }()
	conn6, err := db6.Conn(ctx)
	if err != nil {
		t.Fatalf("db6.Conn: %v", err)
	}
	defer func() { _ = conn6.Close() }()

	capabilities7, err := DetectCapabilities(ctx, conn7)
	if err != nil {
		t.Fatalf("DetectCapabilities(7): %v", err)
	}
	capabilities6, err := DetectCapabilities(ctx, conn6)
	if err != nil {
		t.Fatalf("DetectCapabilities(6): %v", err)
	}
	if capabilities7.Version.Major != 7 || capabilities6.Version.Major != 6 {
		t.Errorf("release versions = %d and %d, want 7 and 6",
			capabilities7.Version.Major, capabilities6.Version.Major)
	}
	if capabilities7.ListenNotify.State != CapabilityAvailable {
		t.Errorf("7.x ListenNotify = %+v, want available", capabilities7.ListenNotify)
	}
	if capabilities6.ListenNotify.State != CapabilityUnknown {
		t.Errorf("6.x ListenNotify = %+v, want unknown", capabilities6.ListenNotify)
	}
}

func TestDetectCapabilitiesUnknownOnPermissionDenied(t *testing.T) {
	server := newFakeServer(t, func(s *fakeSession) {
		s.completeStartup(nil)
		for _, query := range []string{
			"SELECT version()",
			vectorTypeQuery,
			hstoreCapabilityQuery,
			"SHOW wal_level",
			"SHOW enable_thread_pool",
			copyProgressCapabilityQuery,
		} {
			if got := s.expectSimpleQuery(); got != query {
				s.fail("capability query = %q, want %q", got, query)
				return
			}
			s.sendError("42501", "permission denied for relation")
			s.sendReady(proto.TxnIdle)
		}
		s.expectType(proto.MsgTerminate)
	})
	db := openTestDB(t, testDSN(server, ""))
	ctx := testContext(t)
	pinned, err := db.Conn(ctx)
	if err != nil {
		t.Fatalf("db.Conn: %v", err)
	}
	defer func() { _ = pinned.Close() }()

	capabilities, err := DetectCapabilities(ctx, pinned)
	if err != nil {
		t.Fatalf("DetectCapabilities: %v", err)
	}
	if capabilities.VersionKnown {
		t.Errorf("VersionKnown = true on permission error, want false")
	}
	if capabilities.Hstore.State != CapabilityUnknown ||
		capabilities.VectorTypes.State != CapabilityUnknown ||
		capabilities.LogicalDecoding.State != CapabilityUnknown ||
		capabilities.ListenNotify.State != CapabilityUnknown ||
		capabilities.CopyProgress.State != CapabilityUnknown {
		t.Errorf("capabilities = %+v, want all unknown", capabilities)
	}
}

func TestDetectCapabilitiesRefusesTransaction(t *testing.T) {
	c := &conn{txnStatus: proto.TxnInTransaction}
	if _, err := c.detectCapabilities(context.Background()); err == nil {
		t.Fatal("detectCapabilities inside a transaction = nil error, want a refusal")
	}
}

func TestDetectCapabilitiesNeedsAConnection(t *testing.T) {
	if _, err := DetectCapabilities(context.Background(), nil); err == nil {
		t.Fatal("DetectCapabilities(nil) = nil error, want a refusal")
	}
}

func TestCapabilityStateString(t *testing.T) {
	for state, want := range map[CapabilityState]string{
		CapabilityUnknown:     "unknown",
		CapabilityAvailable:   "available",
		CapabilityUnavailable: "unavailable",
	} {
		if got := state.String(); got != want {
			t.Errorf("CapabilityState(%d).String() = %q, want %q", state, got, want)
		}
	}
}
