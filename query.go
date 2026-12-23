package opengauss

import (
	"context"
	"database/sql/driver"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/cocosip/go-opengauss/internal/proto"
)

// ExecContext runs statement and returns the command tag. A statement without
// arguments uses the simple query protocol; arguments select the extended
// Parse/Bind/Describe/Execute/Sync path.
func (c *conn) ExecContext(ctx context.Context, statement string, args []driver.NamedValue) (driver.Result, error) {
	if err := validateQuery(statement); err != nil {
		return nil, err
	}
	switch kind, _ := copyDirection(statement); kind {
	case copyIn:
		return nil, errCopyInRequired
	case copyOut:
		return nil, errCopyOutRequired
	}
	frames, err := queryFrames(statement, args)
	if err != nil {
		return nil, err
	}
	tag, err := c.execFrames(ctx, "exec", frames)
	if err != nil {
		return nil, err
	}
	return result{tag: tag}, nil
}

// QueryContext runs statement and returns the result rows.
func (c *conn) QueryContext(ctx context.Context, statement string, args []driver.NamedValue) (driver.Rows, error) {
	if err := validateQuery(statement); err != nil {
		return nil, err
	}
	if statement == compatibilityQuery && ctx != nil && ctx.Value(copyCompatibilityContextKey{}) != nil &&
		!c.bad && !c.copying && c.txnStatus == proto.TxnInTransaction {
		mode, err := c.compatibilityMode(ctx)
		if err != nil {
			return nil, err
		}
		return &compatibilityRows{mode: mode}, nil
	}
	kind, clauseEnd := copyDirection(statement)
	switch kind {
	case copyIn:
		return nil, errCopyInRequired
	case copyOut:
		if len(args) > 0 {
			return nil, errCopyOutParameters
		}
		format, err := parseCopyOutOptions(statement, clauseEnd)
		if err != nil {
			return nil, err
		}
		return c.queryCopyOut(ctx, statement, format)
	}
	frames, err := queryFrames(statement, args)
	if err != nil {
		return nil, err
	}
	return c.queryFramesOperation(ctx, frames)
}

// execFrames sends messages and reads the command result within one operation
// scope, so the caller's deadline and cancellation cover the whole exchange.
func (c *conn) execFrames(ctx context.Context, stage string, frames [][]byte) (string, error) {
	start := time.Now()
	if c.logEnabled(ctx, slog.LevelDebug) {
		c.logAttrs(ctx, slog.LevelDebug, "exec started", operationAttrs(stage, start)...)
	}
	watcher, err := c.beginOperation(ctx)
	if err != nil {
		c.logOperationError(ctx, "exec failed", stage, start, err)
		return "", err
	}
	defer c.endOperation(watcher)

	if err := c.sendFrames(frames...); err != nil {
		c.logOperationError(ctx, "exec failed", stage, start, err)
		return "", c.wrapIOError(ctx, stage, err)
	}
	tag, err := c.readExecResult()
	if err != nil {
		c.logOperationError(ctx, "exec failed", stage, start, err)
		return "", c.wrapIOError(ctx, stage, err)
	}
	if c.logEnabled(ctx, slog.LevelDebug) {
		attrs := append(operationAttrs(stage, start), slog.String("command_tag", tag))
		c.logAttrs(ctx, slog.LevelDebug, "exec completed", attrs...)
	}
	return tag, nil
}

// queryFramesOperation sends messages and reads the row metadata. When the
// result streams rows, the operation scope stays open until the rows reach
// ReadyForQuery or are closed, so the caller's deadline covers every read.
func (c *conn) queryFramesOperation(ctx context.Context, frames [][]byte) (*rows, error) {
	const stage = "query"
	start := time.Now()
	if c.logEnabled(ctx, slog.LevelDebug) {
		c.logAttrs(ctx, slog.LevelDebug, "query started", operationAttrs(stage, start)...)
	}
	watcher, err := c.beginOperation(ctx)
	if err != nil {
		c.logOperationError(ctx, "query failed", stage, start, err)
		return nil, err
	}

	if err := c.sendFrames(frames...); err != nil {
		c.endOperation(watcher)
		c.logOperationError(ctx, "query failed", stage, start, err)
		return nil, c.wrapIOError(ctx, stage, err)
	}
	result, err := c.readQueryRows()
	if err != nil {
		c.endOperation(watcher)
		c.logOperationError(ctx, "query failed", stage, start, err)
		return nil, c.wrapIOError(ctx, stage, err)
	}
	if result.done {
		c.endOperation(watcher)
		if c.logEnabled(ctx, slog.LevelDebug) {
			c.logAttrs(ctx, slog.LevelDebug, "query completed",
				append(operationAttrs(stage, start), slog.Bool("rows", false))...)
		}
		return result, nil
	}
	if c.logEnabled(ctx, slog.LevelDebug) {
		c.logAttrs(ctx, slog.LevelDebug, "query ready",
			append(operationAttrs(stage, start), slog.Int("columns", len(result.columns)))...)
	}
	result.ctx = ctx
	result.watcher = watcher
	return result, nil
}

// simpleExec sends one statement without parameters and returns its command
// tag, which lets transaction handling detect a server-side abort.
func (c *conn) simpleExec(ctx context.Context, statement string) (string, error) {
	if err := validateQuery(statement); err != nil {
		return "", err
	}
	query := proto.NewMessageWriter(proto.MsgQuery)
	query.String(statement)
	return c.execFrames(ctx, "exec", [][]byte{query.Finish()})
}

// Ping verifies that the session is usable. The empty statement returns
// EmptyQueryResponse followed by ReadyForQuery.
func (c *conn) Ping(ctx context.Context) error {
	rows, err := c.QueryContext(ctx, "", nil)
	if err != nil {
		return err
	}
	return rows.Close()
}

// ResetSession discards a connection that must not be reused, so the pool never
// hands out a session whose protocol state belongs to an abandoned operation.
// It returns ErrBadConn, the only error database/sql acts on here.
func (c *conn) ResetSession(context.Context) error {
	if !c.IsValid() {
		c.bad = true
		return driver.ErrBadConn
	}
	return nil
}

// IsValid implements driver.Validator: database/sql asks before returning a
// connection to the idle pool. A session that saw a protocol failure, holds an
// undecodable client encoding, has been closed, or still owns a transaction or
// COPY stream is discarded instead of reused. A server (SQL) error leaves the
// session valid only when the server reported it idle.
func (c *conn) IsValid() bool {
	if c.bad || c.encodingErr != nil || c.netConn == nil {
		return false
	}
	return c.txnStatus == proto.TxnIdle && !c.copying
}

// Close sends a best-effort Terminate message and closes the socket.
func (c *conn) Close() error {
	if c.netConn == nil {
		return nil
	}
	c.logAttrs(context.Background(), slog.LevelDebug, "connection closed")
	if c.copyWatcher != nil {
		// Stop an abandoned stream's watcher before the socket disappears.
		c.endOperation(c.copyWatcher)
		c.copyWatcher = nil
		c.copying = false
	}
	if !c.bad {
		_ = c.sendFrames(proto.NewMessageWriter(proto.MsgTerminate).Finish())
	}
	err := c.netConn.Close()
	c.netConn = nil
	return err
}

func validateQuery(statement string) error {
	if strings.IndexByte(statement, 0) >= 0 {
		return errors.New("opengauss: SQL text contains a NUL byte")
	}
	return nil
}

// queryFrames builds the frontend messages for one statement.
func queryFrames(statement string, args []driver.NamedValue) ([][]byte, error) {
	if len(args) == 0 {
		query := proto.NewMessageWriter(proto.MsgQuery)
		query.String(statement)
		return [][]byte{query.Finish()}, nil
	}

	parse := proto.NewMessageWriter(proto.MsgParse)
	parse.String("") // unnamed statement
	parse.String(statement)
	parse.Int16(0) // let the server infer parameter types

	bindExecute, err := bindExecuteFrames("", args, nil)
	if err != nil {
		return nil, err
	}
	return append([][]byte{parse.Finish()}, bindExecute...), nil
}

// bindExecuteFrames builds Bind, Describe(portal), Execute and Sync.
func bindExecuteFrames(statement string, args []driver.NamedValue, resultFormats []int16) ([][]byte, error) {
	bind, err := bindFrame(statement, args, resultFormats)
	if err != nil {
		return nil, err
	}

	describe := proto.NewMessageWriter(proto.MsgDescribe)
	describe.Byte('P')
	describe.String("") // unnamed portal

	execute := proto.NewMessageWriter(proto.MsgExecute)
	execute.String("")
	execute.Int32(0) // no row limit

	return [][]byte{
		bind,
		describe.Finish(),
		execute.Finish(),
		proto.NewMessageWriter(proto.MsgSync).Finish(),
	}, nil
}

// bindFrame builds a Bind message with text-format parameters. resultFormats
// is nil when every result stays text; otherwise it carries one format code
// per result column.
func bindFrame(statement string, args []driver.NamedValue, resultFormats []int16) ([]byte, error) {
	if len(args) > math.MaxInt16 {
		return nil, fmt.Errorf("opengauss: too many parameters: %d", len(args))
	}
	bind := proto.NewMessageWriter(proto.MsgBind)
	bind.String("") // unnamed portal
	bind.String(statement)
	bind.Int16(0) // all parameters use text format
	bind.Int16(int16(len(args)))
	for _, arg := range args {
		if arg.Value == nil {
			bind.Int32(-1)
			continue
		}
		data, err := encodeTextValue(arg.Value)
		if err != nil {
			return nil, fmt.Errorf("opengauss: parameter %d: %w", arg.Ordinal, err)
		}
		if len(data) > math.MaxInt32 {
			return nil, fmt.Errorf("opengauss: parameter %d is too large: %d bytes", arg.Ordinal, len(data))
		}
		bind.Int32(int32(len(data)))
		bind.Bytes(data)
	}
	if len(resultFormats) == 0 {
		bind.Int16(0) // all results use text format
	} else {
		bind.Int16(int16(len(resultFormats)))
		for _, format := range resultFormats {
			bind.Int16(format)
		}
	}
	return bind.Finish(), nil
}

func encodeTextValue(value driver.Value) ([]byte, error) {
	switch v := value.(type) {
	case string:
		return []byte(v), nil
	case []byte:
		// A []byte parameter is a bytea value, as in lib/pq and pgx: every
		// supported openGauss release reports server_version 9.2.4 and accepts
		// the hex input form, so the bytes are written as "\x" plus hex digits.
		// Use a string for a text parameter.
		encoded := make([]byte, 2+hex.EncodedLen(len(v)))
		encoded[0], encoded[1] = '\\', 'x'
		hex.Encode(encoded[2:], v)
		return encoded, nil
	case int64:
		return strconv.AppendInt(nil, v, 10), nil
	case float64:
		return strconv.AppendFloat(nil, v, 'f', -1, 64), nil
	case bool:
		// 1/0 is accepted by the native and the dolphin-compatible B mode
		// parsers, while "true" is not portable to B mode.
		if v {
			return []byte("1"), nil
		}
		return []byte("0"), nil
	case time.Time:
		return formatTimestampValue(v), nil
	default:
		return nil, fmt.Errorf("unsupported Go type %T: supply a string, []byte, int64, float64, bool, time.Time or nil", value)
	}
}

// CheckNamedValue implements driver.NamedValueChecker. database/sql consults the
// statement's checker first and only falls back to the connection's, so both
// types implement it: the same arguments must be accepted by a prepared
// statement and by a statement executed directly on the connection.
func (c *conn) CheckNamedValue(arg *driver.NamedValue) error { return checkNamedValue(arg) }

// CheckNamedValue implements driver.NamedValueChecker for prepared statements;
// see (*conn).CheckNamedValue.
func (s *stmt) CheckNamedValue(arg *driver.NamedValue) error { return checkNamedValue(arg) }

// checkNamedValue converts an unsigned integer to one of the values the text
// protocol can carry. database/sql's default converter rejects a uint64 whose
// high bit is set, which would block every ORM write of a value above
// math.MaxInt64. Such a value is sent as decimal text: parameters are text, so
// the server parses it as numeric and nothing is truncated or routed through
// float64. Every other type returns driver.ErrSkip, which leaves the existing
// conversion path unchanged.
func checkNamedValue(arg *driver.NamedValue) error {
	switch v := arg.Value.(type) {
	case uint64:
		if v <= math.MaxInt64 {
			arg.Value = int64(v)
			return nil
		}
		arg.Value = strconv.FormatUint(v, 10)
		return nil
	case uint:
		if uint64(v) <= math.MaxInt64 {
			arg.Value = int64(v)
			return nil
		}
		arg.Value = strconv.FormatUint(uint64(v), 10)
		return nil
	default:
		return driver.ErrSkip
	}
}

func (c *conn) readExecResult() (string, error) {
	var tag string
	for {
		typ, body, err := c.recv()
		if err != nil {
			return "", err
		}
		switch typ {
		case proto.MsgCommandComplete:
			tag = commandTag(body)
		case proto.MsgReadyForQuery:
			c.setTxnStatus(body)
			return tag, nil
		case proto.MsgErrorResponse:
			serverErr := parseErrorResponse(body)
			if err := c.drainUntilReady(); err != nil {
				return "", err
			}
			return "", serverErr
		case proto.MsgParameterStatus:
			c.storeParameter(body)
			if c.encodingErr != nil {
				return "", c.encodingErr
			}
		case proto.MsgNoticeResponse:
			c.handleNotice(body)
		case proto.MsgNotificationResponse:
			// Asynchronous notifications are not part of the command result.
		case proto.MsgRowDescription, proto.MsgDataRow, proto.MsgEmptyQueryResponse, proto.MsgNoData,
			proto.MsgParseComplete, proto.MsgBindComplete, proto.MsgParameterDescription, proto.MsgCloseComplete:
			// Exec discards any result payload.
		case proto.MsgCopyInResponse, proto.MsgCopyOutResponse, proto.MsgCopyBothResponse:
			c.bad = true
			return "", copyStreamError(typ)
		default:
			c.bad = true
			return "", fmt.Errorf("opengauss: unexpected message type %q while executing", typ)
		}
	}
}

func (c *conn) readQueryRows() (*rows, error) {
	for {
		typ, body, err := c.recv()
		if err != nil {
			return nil, err
		}
		switch typ {
		case proto.MsgRowDescription:
			columns, err := parseRowDescription(body)
			if err != nil {
				c.bad = true
				return nil, err
			}
			return &rows{conn: c, columns: columns}, nil
		case proto.MsgCommandComplete:
			// A statement that produces no rows (SET, INSERT without
			// RETURNING) ends here; a later statement in the same simple query
			// may still produce the result set.
			continue
		case proto.MsgReadyForQuery:
			c.setTxnStatus(body)
			return &rows{conn: c, done: true}, nil
		case proto.MsgErrorResponse:
			serverErr := parseErrorResponse(body)
			if err := c.drainUntilReady(); err != nil {
				return nil, err
			}
			return nil, serverErr
		case proto.MsgParameterStatus:
			c.storeParameter(body)
			if c.encodingErr != nil {
				return nil, c.encodingErr
			}
		case proto.MsgEmptyQueryResponse, proto.MsgNotificationResponse,
			proto.MsgParseComplete, proto.MsgBindComplete, proto.MsgNoData, proto.MsgParameterDescription, proto.MsgCloseComplete:
			// Empty query and extended-protocol acknowledgements carry no rows.
		case proto.MsgNoticeResponse:
			c.handleNotice(body)
		case proto.MsgCopyInResponse, proto.MsgCopyOutResponse, proto.MsgCopyBothResponse:
			c.bad = true
			return nil, copyStreamError(typ)
		default:
			c.bad = true
			return nil, fmt.Errorf("opengauss: unexpected message type %q while reading query result", typ)
		}
	}
}

// drainUntilReady consumes messages until ReadyForQuery, which the server
// sends after any error or completed command. Reusing the connection
// afterwards is only safe once this point is reached.
func (c *conn) drainUntilReady() error {
	for {
		typ, body, err := c.recv()
		if err != nil {
			return err
		}
		switch typ {
		case proto.MsgReadyForQuery:
			c.setTxnStatus(body)
			return nil
		case proto.MsgParameterStatus:
			c.storeParameter(body)
		case proto.MsgNoticeResponse:
			c.handleNotice(body)
		case proto.MsgErrorResponse, proto.MsgNotificationResponse,
			proto.MsgCommandComplete, proto.MsgDataRow, proto.MsgRowDescription, proto.MsgEmptyQueryResponse,
			proto.MsgParseComplete, proto.MsgBindComplete, proto.MsgNoData, proto.MsgParameterDescription, proto.MsgCloseComplete,
			proto.MsgCopyData, proto.MsgCopyDone:
			// Discarded while resynchronizing.
		case proto.MsgCopyInResponse, proto.MsgCopyOutResponse, proto.MsgCopyBothResponse:
			c.bad = true
			return copyStreamError(typ)
		default:
			c.bad = true
			return fmt.Errorf("opengauss: unexpected message type %q while resynchronizing", typ)
		}
	}
}

func commandTag(body []byte) string {
	r := &proto.ReadBuf{B: body}
	return r.String()
}

// compatibilityRows serves CopyIn's internal mode request from the physical
// connection cache. It returns the same one-column text row as
// SHOW sql_compatibility without sending a second query.
type compatibilityRows struct {
	mode     string
	returned bool
}

func (r *compatibilityRows) Columns() []string { return []string{"sql_compatibility"} }

func (r *compatibilityRows) Close() error {
	r.returned = true
	return nil
}

func (r *compatibilityRows) Next(dest []driver.Value) error {
	if r.returned {
		return io.EOF
	}
	r.returned = true
	dest[0] = r.mode
	return nil
}
