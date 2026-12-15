package opengauss

import (
	"context"
	"database/sql/driver"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/cocosip/go-opengauss/internal/oid"
	"github.com/cocosip/go-opengauss/internal/proto"
)

// stmt is a prepared statement bound to one physical connection. It uses the
// extended protocol: Parse and Describe once, then Bind and Execute per call.
type stmt struct {
	conn       *conn
	name       string
	paramCount int
	columns    []column
	closed     bool
}

// Prepare implements driver.Conn.
func (c *conn) Prepare(statement string) (driver.Stmt, error) {
	return c.PrepareContext(context.Background(), statement)
}

// PrepareContext parses and describes statement so parameter count and type
// inference are resolved before the first execution.
func (c *conn) PrepareContext(ctx context.Context, statement string) (prepared driver.Stmt, err error) {
	start := time.Now()
	if c.logEnabled(ctx, slog.LevelDebug) {
		c.logAttrs(ctx, slog.LevelDebug, "prepare started", operationAttrs("prepare", start)...)
	}
	defer func() {
		if err != nil {
			c.logOperationError(ctx, "prepare failed", "prepare", start, err)
			return
		}
		if c.logEnabled(ctx, slog.LevelDebug) {
			c.logAttrs(ctx, slog.LevelDebug, "prepare completed", operationAttrs("prepare", start)...)
		}
	}()
	if err := validateQuery(statement); err != nil {
		return nil, err
	}
	kind, clauseEnd := copyDirection(statement)
	if kind == copyOut {
		return nil, errCopyOutRequired
	}
	// A COPY stream is not prepared on the server: it keeps the simple query
	// protocol so rows can be appended without a Bind/Execute per row. It is
	// only valid on a session pinned by a transaction, which database/sql
	// guarantees for a statement prepared from a *sql.Tx.
	if kind == copyIn {
		if c.bad {
			return nil, c.badConnError()
		}
		if c.txnStatus != proto.TxnInTransaction {
			return nil, errors.New("opengauss: COPY ... FROM STDIN must run inside a transaction: use CopyIn(tx, ...)")
		}
		options, err := parseCopyInOptions(statement, clauseEnd)
		if err != nil {
			return nil, err
		}
		if c.copying {
			return nil, errors.New("opengauss: a COPY stream is already open on this session")
		}
		return &copyStmt{conn: c, statement: statement, options: options}, nil
	}

	watcher, err := c.beginOperation(ctx)
	if err != nil {
		return nil, err
	}
	defer c.endOperation(watcher)

	c.stmtCounter++
	name := fmt.Sprintf("opengauss_stmt_%d", c.stmtCounter)

	parse := proto.NewMessageWriter(proto.MsgParse)
	parse.String(name)
	parse.String(statement)
	parse.Int16(0) // let the server infer parameter types

	describe := proto.NewMessageWriter(proto.MsgDescribe)
	describe.Byte('S')
	describe.String(name)

	if err := c.sendFrames(parse.Finish(), describe.Finish(), proto.NewMessageWriter(proto.MsgSync).Finish()); err != nil {
		return nil, c.wrapIOError(ctx, "prepare", err)
	}

	paramCount, columns, err := c.readPrepareResult()
	if err != nil {
		return nil, c.wrapIOError(ctx, "prepare", err)
	}
	return &stmt{conn: c, name: name, paramCount: paramCount, columns: columns}, nil
}

func (c *conn) readPrepareResult() (int, []column, error) {
	paramCount := 0
	var columns []column
	for {
		typ, body, err := c.recv()
		if err != nil {
			return 0, nil, err
		}
		switch typ {
		case proto.MsgParseComplete:
			// Parse accepted.
		case proto.MsgParameterDescription:
			r := &proto.ReadBuf{B: body}
			paramCount = int(r.Int16())
			for i := 0; i < paramCount; i++ {
				r.Int32()
			}
			if r.Err != nil {
				c.bad = true
				return 0, nil, r.Err
			}
		case proto.MsgRowDescription:
			described, err := parseRowDescription(body)
			if err != nil {
				c.bad = true
				return 0, nil, err
			}
			columns = described
		case proto.MsgNoData:
			// The statement returns no rows.
		case proto.MsgReadyForQuery:
			c.setTxnStatus(body)
			return paramCount, columns, nil
		case proto.MsgErrorResponse:
			serverErr := parseErrorResponse(body)
			if err := c.drainUntilReady(); err != nil {
				return 0, nil, err
			}
			return 0, nil, serverErr
		case proto.MsgParameterStatus:
			c.storeParameter(body)
			if c.encodingErr != nil {
				return 0, nil, c.encodingErr
			}
		case proto.MsgNoticeResponse:
			c.handleNotice(body)
		case proto.MsgNotificationResponse:
			// Asynchronous notifications.
		default:
			c.bad = true
			return 0, nil, fmt.Errorf("opengauss: unexpected message type %q while preparing", typ)
		}
	}
}

// NumInput reports the parameter count resolved by the server.
func (s *stmt) NumInput() int { return s.paramCount }

// Exec implements driver.Stmt.
func (s *stmt) Exec(args []driver.Value) (driver.Result, error) {
	return s.ExecContext(context.Background(), namedValues(args))
}

// Query implements driver.Stmt.
func (s *stmt) Query(args []driver.Value) (driver.Rows, error) {
	return s.QueryContext(context.Background(), namedValues(args))
}

// ExecContext binds args and executes the prepared statement.
func (s *stmt) ExecContext(ctx context.Context, args []driver.NamedValue) (driver.Result, error) {
	frames, err := s.frames(args)
	if err != nil {
		return nil, err
	}
	tag, err := s.conn.execFrames(ctx, "exec", frames)
	if err != nil {
		return nil, err
	}
	return result{tag: tag}, nil
}

// QueryContext binds args and executes the prepared statement, returning rows.
func (s *stmt) QueryContext(ctx context.Context, args []driver.NamedValue) (driver.Rows, error) {
	frames, err := s.frames(args)
	if err != nil {
		return nil, err
	}
	return s.conn.queryFramesOperation(ctx, "query", frames)
}

// Close deallocates the server-side statement.
func (s *stmt) Close() error {
	if s.closed {
		return nil
	}
	s.closed = true
	if s.conn.bad {
		return nil
	}

	closeStatement := proto.NewMessageWriter(proto.MsgClose)
	closeStatement.Byte('S')
	closeStatement.String(s.name)

	if err := s.conn.sendFrames(closeStatement.Finish(), proto.NewMessageWriter(proto.MsgSync).Finish()); err != nil {
		return err
	}
	return s.conn.readCloseResult()
}

func (s *stmt) frames(args []driver.NamedValue) ([][]byte, error) {
	if s.closed {
		return nil, errors.New("opengauss: statement is already closed")
	}
	if s.conn.bad {
		return nil, s.conn.badConnError()
	}
	if len(args) != s.paramCount {
		return nil, fmt.Errorf("opengauss: statement expects %d parameters, got %d", s.paramCount, len(args))
	}
	return bindExecuteFrames(s.name, args, s.resultFormats())
}

// resultFormats returns the per-column result format codes for a prepared
// statement. A nil result keeps every column text; it is used when the option
// is off or the statement has no binary-decodable column.
func (s *stmt) resultFormats() []int16 {
	if s.conn == nil || !s.conn.config.PreparedBinaryResults || len(s.columns) == 0 {
		return nil
	}
	formats := make([]int16, len(s.columns))
	anyBinary := false
	for i, column := range s.columns {
		if oid.BinaryResultSupported(column.oid) {
			formats[i] = 1
			anyBinary = true
		}
	}
	if !anyBinary {
		return nil
	}
	return formats
}

func (c *conn) readCloseResult() error {
	for {
		typ, body, err := c.recv()
		if err != nil {
			return err
		}
		switch typ {
		case proto.MsgCloseComplete:
			// Statement deallocated.
		case proto.MsgReadyForQuery:
			c.setTxnStatus(body)
			return nil
		case proto.MsgErrorResponse:
			serverErr := parseErrorResponse(body)
			if err := c.drainUntilReady(); err != nil {
				return err
			}
			return serverErr
		case proto.MsgParameterStatus:
			c.storeParameter(body)
			if c.encodingErr != nil {
				return c.encodingErr
			}
		case proto.MsgNoticeResponse:
			c.handleNotice(body)
		case proto.MsgNotificationResponse:
			// Asynchronous notifications.
		default:
			c.bad = true
			return fmt.Errorf("opengauss: unexpected message type %q while closing a statement", typ)
		}
	}
}

func namedValues(args []driver.Value) []driver.NamedValue {
	values := make([]driver.NamedValue, len(args))
	for i, arg := range args {
		values[i] = driver.NamedValue{Ordinal: i + 1, Value: arg}
	}
	return values
}
