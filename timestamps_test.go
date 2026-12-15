package opengauss

import (
	"testing"
	"time"
)

func TestTimestampFormatAndParse(t *testing.T) {
	location := time.FixedZone("", 8*3600)
	stamp := time.Date(2026, 12, 15, 10, 0, 0, 123456789, location)
	formatted := string(FormatTimestamp(stamp))
	if want := "2026-12-15 10:00:00.123456789+08:00"; formatted != want {
		t.Fatalf("FormatTimestamp = %q, want %q", formatted, want)
	}
	parsed, err := ParseTimestamp(location, formatted)
	if err != nil {
		t.Fatalf("ParseTimestamp: %v", err)
	}
	if !parsed.Equal(stamp) {
		t.Errorf("parsed = %v, want %v", parsed, stamp)
	}
	if _, offset := parsed.Zone(); offset != 8*3600 {
		t.Errorf("offset = %d, want %d", offset, 8*3600)
	}

	parsed, err = ParseTimestamp(nil, "2026-12-15 10:00:00+08")
	if err != nil {
		t.Fatalf("ParseTimestamp without location: %v", err)
	}
	if _, offset := parsed.Zone(); offset != 8*3600 {
		t.Errorf("offset = %d, want %d", offset, 8*3600)
	}

	bc := time.Date(0, 1, 1, 0, 0, 0, 0, time.UTC)
	formatted = string(FormatTimestamp(bc))
	if want := "0001-01-01 00:00:00+00:00 BC"; formatted != want {
		t.Fatalf("BC FormatTimestamp = %q, want %q", formatted, want)
	}
	parsed, err = ParseTimestamp(nil, formatted)
	if err != nil {
		t.Fatalf("ParseTimestamp BC: %v", err)
	}
	if !parsed.Equal(bc) {
		t.Errorf("BC parsed = %v, want %v", parsed, bc)
	}
}
