// Package hstore reads and writes the PostgreSQL/openGauss hstore text
// representation through database/sql.
package hstore

import (
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"
	"strings"
)

// Hstore wraps an hstore value. A nil Map represents SQL NULL; an empty,
// non-nil Map represents an empty hstore.
type Hstore struct {
	Map map[string]sql.NullString
}

// Scan implements sql.Scanner. The server's hstore text may arrive as a
// string (an unknown OID) or as []byte; both are accepted.
func (h *Hstore) Scan(value any) error {
	if value == nil {
		h.Map = nil
		return nil
	}
	var text string
	switch v := value.(type) {
	case string:
		text = v
	case []byte:
		text = string(v)
	default:
		return fmt.Errorf("hstore: cannot scan %T into Hstore", value)
	}
	parsed, err := parse(text)
	if err != nil {
		return err
	}
	h.Map = parsed
	return nil
}

// Value implements driver.Valuer. It returns a string, never []byte, because
// this driver encodes []byte parameters as bytea.
func (h Hstore) Value() (driver.Value, error) {
	if h.Map == nil {
		return nil, nil
	}
	parts := make([]string, 0, len(h.Map))
	for key, value := range h.Map {
		if value.Valid {
			parts = append(parts, quote(key)+"=>"+quote(value.String))
		} else {
			parts = append(parts, quote(key)+"=>NULL")
		}
	}
	return strings.Join(parts, ", "), nil
}

func quote(text string) string {
	text = strings.ReplaceAll(text, `\`, `\\`)
	text = strings.ReplaceAll(text, `"`, `\"`)
	return `"` + text + `"`
}

func parse(text string) (map[string]sql.NullString, error) {
	result := make(map[string]sql.NullString)
	i := 0
	for {
		skipSpace(text, &i)
		if i >= len(text) {
			return result, nil
		}
		key, err := atom(text, &i, true)
		if err != nil {
			return nil, err
		}
		skipSpace(text, &i)
		if !strings.HasPrefix(text[i:], "=>") {
			return nil, fmt.Errorf("hstore: expected => after key %q", key)
		}
		i += 2
		skipSpace(text, &i)
		if hasUnquotedNull(text, i) {
			result[key] = sql.NullString{}
			i += len("NULL")
		} else {
			value, err := atom(text, &i, false)
			if err != nil {
				return nil, err
			}
			result[key] = sql.NullString{String: value, Valid: true}
		}
		skipSpace(text, &i)
		if i >= len(text) {
			return result, nil
		}
		if text[i] != ',' {
			return nil, fmt.Errorf("hstore: expected comma at offset %d", i)
		}
		i++
	}
}

func skipSpace(text string, i *int) {
	for *i < len(text) && (text[*i] == ' ' || text[*i] == '\t' || text[*i] == '\n' || text[*i] == '\r') {
		*i++
	}
}

func atom(text string, i *int, isKey bool) (string, error) {
	if *i >= len(text) {
		return "", errors.New("hstore: unexpected end of value")
	}
	if text[*i] == '"' {
		*i++
		var b strings.Builder
		for *i < len(text) {
			c := text[*i]
			*i++
			if c == '\\' {
				if *i >= len(text) {
					return "", errors.New("hstore: trailing backslash")
				}
				b.WriteByte(text[*i])
				*i++
				continue
			}
			if c == '"' {
				return b.String(), nil
			}
			b.WriteByte(c)
		}
		return "", errors.New("hstore: unterminated quoted string")
	}
	start := *i
	for *i < len(text) {
		c := text[*i]
		if c == ' ' || c == '\t' || c == '\n' || c == '\r' || c == ',' {
			break
		}
		if isKey && c == '=' {
			break
		}
		*i++
	}
	if *i == start {
		return "", fmt.Errorf("hstore: empty atom at offset %d", start)
	}
	return text[start:*i], nil
}

func hasUnquotedNull(text string, i int) bool {
	if !strings.HasPrefix(text[i:], "NULL") {
		return false
	}
	end := i + len("NULL")
	return end == len(text) || text[end] == ',' || text[end] == ' ' || text[end] == '\t' ||
		text[end] == '\n' || text[end] == '\r'
}
