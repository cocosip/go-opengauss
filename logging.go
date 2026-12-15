package opengauss

import (
	"context"
	"errors"
	"log/slog"
	"time"
)

// logConfig logs a connection-level event before a physical connection exists.
func logConfig(ctx context.Context, logger *slog.Logger, level slog.Level, msg string, attrs ...slog.Attr) {
	if logger == nil || !logger.Enabled(ctx, level) {
		return
	}
	base := make([]slog.Attr, 0, len(attrs)+1)
	base = append(base, slog.String("driver", "opengauss"))
	base = append(base, attrs...)
	logger.LogAttrs(ctx, level, msg, base...)
}

func (c *conn) logAttrs(ctx context.Context, level slog.Level, msg string, attrs ...slog.Attr) {
	if !c.logEnabled(ctx, level) {
		return
	}
	base := make([]slog.Attr, 0, len(attrs)+2)
	base = append(base, slog.String("driver", "opengauss"))
	if c.backendPID != 0 {
		base = append(base, slog.Int("connection_id", int(c.backendPID)))
	}
	base = append(base, attrs...)
	c.logger.LogAttrs(ctx, level, msg, base...)
}

func (c *conn) logEnabled(ctx context.Context, level slog.Level) bool {
	return c != nil && c.logger != nil && c.logger.Enabled(ctx, level)
}

func (c *conn) logOperationError(ctx context.Context, msg, stage string, start time.Time, err error) {
	if !c.logEnabled(ctx, slog.LevelError) {
		return
	}
	attrs := append(operationAttrs(stage, start), errorAttrs(err)...)
	c.logAttrs(ctx, slog.LevelError, msg, attrs...)
}

// errorAttrs renders an error for a log record. It never adds connection
// credentials; SQLSTATE is included when the server supplied it.
func errorAttrs(err error) []slog.Attr {
	if err == nil {
		return nil
	}
	attrs := []slog.Attr{slog.String("error", err.Error())}
	var serverErr *Error
	if errors.As(err, &serverErr) && serverErr.Code != "" {
		attrs = append(attrs, slog.String("sql_state", serverErr.Code))
	}
	return attrs
}

// operationAttrs builds the common attributes of a query or command record.
func operationAttrs(stage string, start time.Time) []slog.Attr {
	return []slog.Attr{
		slog.String("stage", stage),
		slog.Duration("duration", time.Since(start)),
	}
}
