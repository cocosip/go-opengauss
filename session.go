package opengauss

import (
	"context"
	"database/sql/driver"
	"fmt"
	"strings"
	"sync"

	"github.com/cocosip/go-opengauss/internal/proto"
)

// sessionState is what target_session_attrs needs to know about a server. Both
// facts come from one query, so a checked connection costs one round trip.
type sessionState struct {
	inRecovery bool
	readOnly   bool
}

func (s sessionState) String() string {
	role := "primary"
	if s.inRecovery {
		role = "standby"
	}
	access := "read-write"
	if s.readOnly {
		access = "read-only"
	}
	return role + " " + access
}

// satisfiedBy reports whether the server state matches the requested policy.
// prefer-standby is handled by the caller, which keeps a fallback connection.
func (a TargetSessionAttrs) satisfiedBy(state sessionState) bool {
	switch a {
	case TargetSessionAttrsReadWrite:
		return !state.readOnly
	case TargetSessionAttrsReadOnly:
		return state.readOnly
	case TargetSessionAttrsPrimary:
		return !state.inRecovery
	case TargetSessionAttrsStandby:
		return state.inRecovery
	case TargetSessionAttrsPreferStandby:
		// Only a standby satisfies the preference; the caller keeps a
		// non-standby connection as the fallback.
		return state.inRecovery
	default:
		return true
	}
}

// sessionStateQuery reads both facts in one round trip.
const sessionStateQuery = "SELECT pg_catalog.pg_is_in_recovery(), pg_catalog.current_setting('transaction_read_only')"

// detectSessionState asks the server whether it is in recovery and read-only.
// The connection is already authenticated, so this runs as an ordinary query.
func (c *conn) detectSessionState(ctx context.Context) (sessionState, error) {
	query := proto.NewMessageWriter(proto.MsgQuery)
	query.String(sessionStateQuery)
	result, err := c.queryFramesOperation(ctx, "query", [][]byte{query.Finish()})
	if err != nil {
		return sessionState{}, err
	}
	defer func() { _ = result.Close() }()

	dest := make([]driver.Value, 2)
	if err := result.Next(dest); err != nil {
		return sessionState{}, fmt.Errorf("opengauss: read the server state: %w", err)
	}
	inRecovery, err := parseServerBool(dest[0])
	if err != nil {
		return sessionState{}, fmt.Errorf("opengauss: pg_is_in_recovery(): %w", err)
	}
	readOnly, err := parseServerBool(dest[1])
	if err != nil {
		return sessionState{}, fmt.Errorf("opengauss: transaction_read_only: %w", err)
	}
	return sessionState{inRecovery: inRecovery, readOnly: readOnly}, nil
}

// parseServerBool accepts the boolean spellings a server can produce, whether
// the value arrived as a decoded bool or as text.
func parseServerBool(value driver.Value) (bool, error) {
	switch v := value.(type) {
	case bool:
		return v, nil
	case string:
		switch v {
		case "t", "true", "on", "1":
			return true, nil
		case "f", "false", "off", "0":
			return false, nil
		}
		return false, fmt.Errorf("unexpected boolean value %q", v)
	case []byte:
		return parseServerBool(string(v))
	default:
		return false, fmt.Errorf("unexpected boolean value of type %T", value)
	}
}

const compatibilityQuery = "SHOW sql_compatibility"

// copyCompatibilityContextKey marks CopyIn's internal compatibility-mode
// request through database/sql. QueryContext serves that request from the
// physical connection's cache when the transaction is usable; an ordinary
// caller request, or an aborted transaction, still reaches the server.
type copyCompatibilityContextKey struct{}

// compatibilityPin enforces one server compatibility mode per connector. The
// connector shares it across its physical connections; a fresh Config starts
// with its own pin.
type compatibilityPin struct {
	mu   sync.Mutex
	mode CompatibilityMode
}

func (p *compatibilityPin) observe(actual CompatibilityMode) error {
	if p == nil {
		return nil
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.mode == "" {
		p.mode = actual
		return nil
	}
	if p.mode != actual {
		return fmt.Errorf("opengauss: connector compatibilityMode conflict: sql_compatibility %s was already observed, server now reports %s", p.mode, actual)
	}
	return nil
}

// compatibilityMode resolves and caches the session's sql_compatibility value.
// It is called when generated SQL needs the mode; a Listener also resolves it
// when its dedicated session opens. A pooled connection that only runs
// ordinary queries or simple-name COPY pays no extra round trip.
// The server report must be a concrete supported mode; a configured concrete
// CompatibilityMode must match it. An auto connection pins the first observed
// mode for its connector, so later connections cannot silently use another.
// When a quoted COPY is the first auto-mode need, this runs on its transaction's
// pinned session; a server-side probe failure leaves that transaction failed.
func (c *conn) compatibilityMode(ctx context.Context) (string, error) {
	if c.compatibility != "" {
		return c.compatibility, nil
	}
	query := proto.NewMessageWriter(proto.MsgQuery)
	query.String(compatibilityQuery)
	result, err := c.queryFramesOperation(ctx, "query", [][]byte{query.Finish()})
	if err != nil {
		return "", err
	}

	dest := make([]driver.Value, 1)
	nextErr := result.Next(dest)
	closeErr := result.Close()
	if nextErr != nil {
		return "", fmt.Errorf("opengauss: %s: %w", compatibilityQuery, nextErr)
	}
	if closeErr != nil {
		return "", fmt.Errorf("opengauss: %s: %w", compatibilityQuery, closeErr)
	}
	if c.bad {
		return "", fmt.Errorf("opengauss: %s left the session unusable", compatibilityQuery)
	}
	var mode string
	switch value := dest[0].(type) {
	case string:
		mode = value
	case []byte:
		mode = string(value)
	default:
		return "", fmt.Errorf("opengauss: %s returned %T, want text", compatibilityQuery, dest[0])
	}
	mode = strings.TrimSpace(mode)
	if mode == "" {
		return "", fmt.Errorf("opengauss: %s returned an empty value", compatibilityQuery)
	}
	actual, ok := canonicalCompatibilityMode(mode)
	if !ok || actual == CompatibilityModeAuto {
		return "", fmt.Errorf("opengauss: %s returned unsupported compatibility mode %q: use A, B, C, PG or D", compatibilityQuery, mode)
	}
	declared := CompatibilityModeAuto
	if c.config != nil && c.config.CompatibilityMode != "" {
		configured, valid := canonicalCompatibilityMode(string(c.config.CompatibilityMode))
		if !valid {
			return "", fmt.Errorf("opengauss: unsupported configured compatibilityMode %q", c.config.CompatibilityMode)
		}
		declared = configured
	}
	if declared != CompatibilityModeAuto && declared != actual {
		return "", fmt.Errorf("opengauss: compatibilityMode %s conflicts with sql_compatibility %s reported by %s", declared, actual, compatibilityQuery)
	}
	if c.config != nil {
		if err := c.config.compatibilityPin.observe(actual); err != nil {
			return "", err
		}
	}
	c.compatibility = string(actual)
	return c.compatibility, nil
}
