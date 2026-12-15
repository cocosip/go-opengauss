package opengauss

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"

	"github.com/cocosip/go-opengauss/internal/proto"
)

// CapabilityState is the result of one capability probe.
type CapabilityState uint8

const (
	// CapabilityUnknown means the probe could not establish the state, for
	// example because the account lacks catalog access. It is not a negative
	// answer.
	CapabilityUnknown CapabilityState = iota
	// CapabilityAvailable means the server reported supporting the feature.
	CapabilityAvailable
	// CapabilityUnavailable means the server reported not supporting it.
	CapabilityUnavailable
)

func (s CapabilityState) String() string {
	switch s {
	case CapabilityUnknown:
		return "unknown"
	case CapabilityAvailable:
		return "available"
	case CapabilityUnavailable:
		return "unavailable"
	default:
		return fmt.Sprintf("capability state %d", uint8(s))
	}
}

// Capability records a state together with the evidence that produced it.
// Evidence is informational and must not be treated as a stable SQL contract.
type Capability struct {
	State    CapabilityState
	Evidence string
}

// Capabilities is the capability report of one physical session. It is cached
// on that session; a reconnect or another session starts a new report.
type Capabilities struct {
	Version         ServerVersion
	VersionKnown    bool
	VersionEvidence string
	Hstore          Capability
	VectorTypes     Capability
	LogicalDecoding Capability
	ListenNotify    Capability
	CopyProgress    Capability
}

const (
	hstoreCapabilityQuery = `SELECT 1 FROM pg_catalog.pg_type
WHERE typname = 'hstore' LIMIT 1`
	copyProgressCapabilityQuery = `SELECT 1 FROM pg_catalog.pg_class c
JOIN pg_catalog.pg_namespace n ON n.oid = c.relnamespace
WHERE n.nspname = 'pg_catalog' AND c.relname = 'pg_stat_progress_copy' LIMIT 1`
)

// DetectCapabilities probes the session's optional server features and returns
// available, unavailable or unknown together with the evidence. The answer is
// cached on the physical connection, so call it on a session taken with
// db.Conn. A session inside a transaction or with an open COPY stream is
// refused: a failed probe must not abort the caller's work.
//
// Missing catalog privileges leave a capability unknown rather than making the
// whole call fail. The call returns an error when the session is unusable or
// cannot be inspected. LogicalDecoding describes server configuration
// (wal_level and max_replication_slots), not whether this account may create a
// slot; CreateLogicalSlot can still be denied.
func DetectCapabilities(ctx context.Context, session *sql.Conn) (Capabilities, error) {
	if session == nil {
		return Capabilities{}, errors.New("opengauss: DetectCapabilities needs a connection taken with db.Conn")
	}
	var capabilities Capabilities
	err := session.Raw(func(driverConn any) error {
		c, ok := driverConn.(*conn)
		if !ok {
			return fmt.Errorf("opengauss: DetectCapabilities needs an openGauss connection, got %T", driverConn)
		}
		detected, err := c.detectCapabilities(ctx)
		capabilities = detected
		return err
	})
	if err != nil {
		return Capabilities{}, err
	}
	return capabilities, nil
}

func (c *conn) detectCapabilities(ctx context.Context) (Capabilities, error) {
	if c.capabilitiesKnown {
		return c.capabilities, nil
	}
	if c.txnStatus != proto.TxnIdle {
		return Capabilities{}, errors.New("opengauss: DetectCapabilities cannot run inside a transaction")
	}
	if c.copying {
		return Capabilities{}, errors.New("opengauss: DetectCapabilities cannot run while a COPY stream is open")
	}

	var capabilities Capabilities
	version, err := c.detectServerVersion(ctx)
	if err != nil {
		if c.bad || ctx.Err() != nil {
			return Capabilities{}, err
		}
		capabilities.VersionEvidence = capabilityEvidence(err)
	} else {
		capabilities.Version = version
		capabilities.VersionKnown = true
		capabilities.VersionEvidence = version.Raw
	}

	capabilities.VectorTypes, err = c.detectVectorCapability(ctx)
	if err != nil {
		return Capabilities{}, err
	}
	capabilities.Hstore, err = c.detectHstoreCapability(ctx)
	if err != nil {
		return Capabilities{}, err
	}
	capabilities.LogicalDecoding, err = c.detectLogicalDecodingCapability(ctx)
	if err != nil {
		return Capabilities{}, err
	}
	capabilities.ListenNotify, err = c.detectListenNotifyCapability(ctx, capabilities.VersionKnown, capabilities.Version)
	if err != nil {
		return Capabilities{}, err
	}
	capabilities.CopyProgress, err = c.detectCopyProgressCapability(ctx)
	if err != nil {
		return Capabilities{}, err
	}

	c.capabilities = capabilities
	c.capabilitiesKnown = true
	return capabilities, nil
}

func (c *conn) detectVectorCapability(ctx context.Context) (Capability, error) {
	types, err := c.detectVectorTypes(ctx)
	if err != nil {
		return capabilityFailure(ctx, c, err)
	}
	if types.Available() {
		return Capability{
			State: CapabilityAvailable,
			Evidence: fmt.Sprintf("vector=%d halfvec=%d sparsevec=%d",
				types.Vector, types.Halfvec, types.Sparsevec),
		}, nil
	}
	return Capability{State: CapabilityUnavailable, Evidence: "no vector type OID found in pg_type"}, nil
}

func (c *conn) detectHstoreCapability(ctx context.Context) (Capability, error) {
	exists, err := c.capabilityRowExists(ctx, hstoreCapabilityQuery)
	if err != nil {
		return capabilityFailure(ctx, c, err)
	}
	if exists {
		return Capability{State: CapabilityAvailable, Evidence: "pg_type hstore present"}, nil
	}
	return Capability{State: CapabilityUnavailable, Evidence: "pg_type hstore absent"}, nil
}

func (c *conn) detectLogicalDecodingCapability(ctx context.Context) (Capability, error) {
	walLevel, err := c.capabilityText(ctx, "SHOW wal_level")
	if err != nil {
		return capabilityFailure(ctx, c, err)
	}
	slotsText, err := c.capabilityText(ctx, "SHOW max_replication_slots")
	if err != nil {
		return capabilityFailure(ctx, c, err)
	}
	slots, err := strconv.Atoi(strings.TrimSpace(slotsText))
	if err != nil {
		return Capability{
			State:    CapabilityUnknown,
			Evidence: fmt.Sprintf("max_replication_slots=%q is not an integer", slotsText),
		}, nil
	}
	evidence := fmt.Sprintf("wal_level=%s max_replication_slots=%d", walLevel, slots)
	if strings.EqualFold(strings.TrimSpace(walLevel), "logical") && slots > 0 {
		return Capability{State: CapabilityAvailable, Evidence: evidence}, nil
	}
	return Capability{State: CapabilityUnavailable, Evidence: evidence}, nil
}

func (c *conn) detectListenNotifyCapability(ctx context.Context, versionKnown bool, version ServerVersion) (Capability, error) {
	threadPoolText, err := c.capabilityText(ctx, "SHOW enable_thread_pool")
	if err != nil {
		return capabilityFailure(ctx, c, err)
	}
	threadPool, err := parseServerBool(strings.TrimSpace(threadPoolText))
	if err != nil {
		return Capability{State: CapabilityUnknown, Evidence: err.Error()}, nil
	}
	if threadPool {
		return Capability{
			State:    CapabilityUnavailable,
			Evidence: "enable_thread_pool=on; LISTEN is rejected with SQLSTATE 0A000",
		}, nil
	}
	if versionKnown && version.Major >= 7 {
		return Capability{
			State:    CapabilityAvailable,
			Evidence: "enable_thread_pool=off and server release is 7.x or newer",
		}, nil
	}
	return Capability{
		State:    CapabilityUnknown,
		Evidence: "enable_thread_pool=off but the server release is not verified for LISTEN/NOTIFY",
	}, nil
}

func (c *conn) detectCopyProgressCapability(ctx context.Context) (Capability, error) {
	exists, err := c.capabilityRowExists(ctx, copyProgressCapabilityQuery)
	if err != nil {
		return capabilityFailure(ctx, c, err)
	}
	if exists {
		return Capability{State: CapabilityAvailable, Evidence: "pg_stat_progress_copy present"}, nil
	}
	return Capability{State: CapabilityUnavailable, Evidence: "pg_stat_progress_copy absent"}, nil
}

func (c *conn) capabilityText(ctx context.Context, query string) (string, error) {
	rows, err := c.QueryContext(ctx, query, nil)
	if err != nil {
		return "", err
	}
	dest := make([]driver.Value, 1)
	if err := rows.Next(dest); err != nil {
		_ = rows.Close()
		return "", err
	}
	var text string
	switch value := dest[0].(type) {
	case string:
		text = value
	case []byte:
		text = string(value)
	default:
		_ = rows.Close()
		return "", fmt.Errorf("opengauss: %s returned %T, want text", query, dest[0])
	}
	if err := rows.Close(); err != nil {
		return "", err
	}
	return text, nil
}

func (c *conn) capabilityRowExists(ctx context.Context, query string) (bool, error) {
	rows, err := c.QueryContext(ctx, query, nil)
	if err != nil {
		return false, err
	}
	dest := make([]driver.Value, 1)
	err = rows.Next(dest)
	exists := err == nil
	if err != nil && !errors.Is(err, io.EOF) {
		_ = rows.Close()
		return false, err
	}
	closeErr := rows.Close()
	if closeErr != nil {
		return false, closeErr
	}
	return exists, nil
}

// capabilityProbeFailure separates a capability answer from a broken session.
// A permission or server error leaves the state unknown; a canceled context or
// a connection marked bad is returned to the caller.
func capabilityProbeFailure(ctx context.Context, c *conn, err error) (Capability, bool) {
	if c.bad || ctx.Err() != nil {
		return Capability{}, true
	}
	return Capability{State: CapabilityUnknown, Evidence: capabilityEvidence(err)}, false
}

func capabilityFailure(ctx context.Context, c *conn, err error) (Capability, error) {
	capability, fatal := capabilityProbeFailure(ctx, c, err)
	if fatal {
		return Capability{}, err
	}
	return capability, nil
}

func capabilityEvidence(err error) string {
	var serverErr *Error
	if errors.As(err, &serverErr) {
		if serverErr.Code != "" {
			return serverErr.Code + ": " + serverErr.Message
		}
		return serverErr.Message
	}
	return err.Error()
}
