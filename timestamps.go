package opengauss

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/cocosip/go-opengauss/internal/oid"
)

// EnableInfinityTs maps the server's infinity and -infinity timestamp text to
// the given Go times, both when decoding results and when encoding time.Time
// parameters. Calling it more than once, or with negative not before positive,
// panics. Without a call, infinity stays the server's text.
func EnableInfinityTs(negative, positive time.Time) {
	oid.EnableInfinityTs(negative, positive)
}

// FormatTimestamp formats t in the server's timestamp text format, including
// fractional seconds, an offset with seconds, and the BC suffix for years
// before 1 AD. It does not apply the EnableInfinityTs mapping.
func FormatTimestamp(t time.Time) []byte {
	bc := false
	if t.Year() <= 0 {
		// Flip the year and add one: year 0 is 1 BC, year -1 is 2 BC.
		t = t.AddDate((-t.Year())*2+1, 0, 0)
		bc = true
	}
	// Use a numeric offset: B-mode openGauss treats a trailing Z as wall time
	// rather than UTC, so "Z" changes the instant.
	b := []byte(t.Format("2006-01-02 15:04:05.999999999-07:00"))
	_, offset := t.Zone()
	offset %= 60
	if offset != 0 {
		if offset < 0 {
			offset = -offset
		}
		b = append(b, ':')
		if offset < 10 {
			b = append(b, '0')
		}
		b = strconv.AppendInt(b, int64(offset), 10)
	}
	if bc {
		b = append(b, " BC"...)
	}
	return b
}

// ParseTimestamp parses the server's timestamp text (including BC and an
// offset) into time.Time. It returns a time in currentLocation when that
// location has the same offset as the input; otherwise it keeps the offset
// from the input.
func ParseTimestamp(currentLocation *time.Location, str string) (time.Time, error) {
	isBC := strings.HasSuffix(str, " BC")
	core := strings.TrimSuffix(str, " BC")
	layouts := []string{
		"2006-01-02 15:04:05.999999999Z07:00",
		"2006-01-02 15:04:05.999999999Z07",
		"2006-01-02 15:04:05.999999999Z0700",
		"2006-01-02 15:04:05.999999999",
		"2006-01-02 15:04:05Z07:00",
		"2006-01-02 15:04:05Z07",
		"2006-01-02 15:04:05Z0700",
		"2006-01-02 15:04:05",
		"2006-01-02 15:04Z07:00",
		"2006-01-02 15:04Z07",
		"2006-01-02 15:04",
		"2006-01-02",
	}
	var parsed time.Time
	var err error
	for _, layout := range layouts {
		parsed, err = time.Parse(layout, core)
		if err == nil {
			break
		}
	}
	if err != nil {
		return time.Time{}, fmt.Errorf("opengauss: parse timestamp %q: %w", str, err)
	}
	if isBC {
		parsed = time.Date(1-parsed.Year(), parsed.Month(), parsed.Day(),
			parsed.Hour(), parsed.Minute(), parsed.Second(), parsed.Nanosecond(), parsed.Location())
	}
	if currentLocation != nil {
		_, offset := parsed.Zone()
		local := parsed.In(currentLocation)
		if _, localOffset := local.Zone(); localOffset == offset {
			parsed = local
		}
	}
	return parsed, nil
}

func formatTimestampValue(t time.Time) []byte {
	if enabled, negative, positive := oid.InfinityTimestamps(); enabled {
		if !t.After(negative) {
			return []byte("-infinity")
		}
		if !t.Before(positive) {
			return []byte("infinity")
		}
	}
	return FormatTimestamp(t)
}
