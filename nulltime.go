package opengauss

import (
	"database/sql/driver"
	"fmt"
	"time"
)

// NullTime is a time.Time that may be SQL NULL. Scan accepts nil or the
// time.Time value the driver produces for date and timestamp columns; other
// values (such as the text form of infinity) report an error instead of being
// silently dropped.
type NullTime struct {
	Time  time.Time
	Valid bool
}

// Scan implements sql.Scanner.
func (n *NullTime) Scan(value any) error {
	switch v := value.(type) {
	case nil:
		n.Time, n.Valid = time.Time{}, false
		return nil
	case time.Time:
		n.Time, n.Valid = v, true
		return nil
	default:
		return fmt.Errorf("opengauss: cannot scan %T into NullTime", value)
	}
}

// Value implements driver.Valuer.
func (n NullTime) Value() (driver.Value, error) {
	if !n.Valid {
		return nil, nil
	}
	return n.Time, nil
}
