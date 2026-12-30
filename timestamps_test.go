package opengauss

import (
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/cocosip/go-opengauss/internal/oid"
	"github.com/cocosip/go-opengauss/internal/proto"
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

func TestTimestampFormatOffsetSecondsAndParseLayouts(t *testing.T) {
	// An offset with seconds is appended after the hh:mm that Go's -07:00
	// layout renders.
	zone := time.FixedZone("", 8*3600+30*60+15)
	formatted := string(FormatTimestamp(time.Date(2026, 12, 15, 10, 0, 0, 0, zone)))
	if want := "2026-12-15 10:00:00+08:30:15"; formatted != want {
		t.Errorf("FormatTimestamp offset seconds = %q, want %q", formatted, want)
	}

	location := time.FixedZone("", 8*3600)
	cases := []struct {
		text    string
		want    time.Time
		zoneOff int
	}{
		{"2026-12-15 10:00:00", time.Date(2026, 12, 15, 10, 0, 0, 0, time.UTC), 0},
		{"2026-12-15 10:00:00.5", time.Date(2026, 12, 15, 10, 0, 0, 500000000, time.UTC), 0},
		{"2026-12-15 10:00:00+0800", time.Date(2026, 12, 15, 10, 0, 0, 0, location), 8 * 3600},
		{"2026-12-15 10:00:00+08:00", time.Date(2026, 12, 15, 10, 0, 0, 0, location), 8 * 3600},
		{"2026-12-15 10:00", time.Date(2026, 12, 15, 10, 0, 0, 0, time.UTC), 0},
		{"2026-12-15", time.Date(2026, 12, 15, 0, 0, 0, 0, time.UTC), 0},
		{"2026-12-15 10:00:00+08", time.Date(2026, 12, 15, 10, 0, 0, 0, location), 8 * 3600},
	}
	for _, tc := range cases {
		parsed, err := ParseTimestamp(location, tc.text)
		if err != nil {
			t.Errorf("ParseTimestamp(%q): %v", tc.text, err)
			continue
		}
		if !parsed.Equal(tc.want) {
			t.Errorf("ParseTimestamp(%q) = %v, want %v", tc.text, parsed, tc.want)
		}
		if _, offset := parsed.Zone(); offset != tc.zoneOff {
			t.Errorf("ParseTimestamp(%q) offset = %d, want %d", tc.text, offset, tc.zoneOff)
		}
	}

	// A location with a different offset must not change the parsed instant.
	parsed, err := ParseTimestamp(time.UTC, "2026-12-15 10:00:00+08")
	if err != nil {
		t.Fatalf("ParseTimestamp with a mismatched location: %v", err)
	}
	if _, offset := parsed.Zone(); offset != 8*3600 {
		t.Errorf("mismatched location offset = %d, want the input offset %d", offset, 8*3600)
	}
	if _, err := ParseTimestamp(nil, "not a timestamp"); err == nil || !strings.Contains(err.Error(), "parse timestamp") {
		t.Errorf("invalid timestamp error = %v", err)
	}
}

func TestTimestampParameterEncoding(t *testing.T) {
	stamp := time.Date(2026, 12, 15, 10, 0, 0, 123456789, time.FixedZone("", 8*3600))
	want := string(FormatTimestamp(stamp))
	server := newFakeServer(t, func(s *fakeSession) {
		s.completeStartup(nil)
		query, args := s.expectExtended()
		if query != "SELECT $1::timestamptz" {
			s.fail("query = %q", query)
		}
		if len(args) != 1 || args[0].isNull || args[0].text != want {
			s.fail("bound timestamp = %+v, want %q", args, want)
		}
		s.sendParseComplete()
		s.sendBindComplete()
		s.sendRowDescription(fakeColumn{name: "t", oid: oid.TimestampTZ})
		s.sendDataRow(want)
		s.sendCommandComplete("SELECT 1")
		s.sendReady(proto.TxnIdle)
		s.expectType(proto.MsgTerminate)
	})
	db := openTestDB(t, testDSN(server, ""))
	var got time.Time
	if err := db.QueryRowContext(testContext(t), "SELECT $1::timestamptz", stamp).Scan(&got); err != nil {
		t.Fatalf("QueryRowContext: %v", err)
	}
	if !got.Equal(stamp) {
		t.Errorf("scanned timestamp = %v, want %v", got, stamp)
	}
}

func TestEnableInfinityTsRejectsInvalidOrder(t *testing.T) {
	if enabled, _, _ := oid.InfinityTimestamps(); enabled {
		t.Skip("infinity timestamps are already enabled in this process")
	}
	positive := time.Date(2100, 1, 1, 0, 0, 0, 0, time.UTC)
	negative := time.Date(1900, 1, 1, 0, 0, 0, 0, time.UTC)
	defer func() {
		if recover() == nil {
			t.Error("EnableInfinityTs accepted negative after positive")
		}
		if enabled, _, _ := oid.InfinityTimestamps(); enabled {
			t.Error("a rejected EnableInfinityTs call enabled the mapping")
		}
	}()
	EnableInfinityTs(positive, negative)
}

// EnableInfinityTs configures process-wide state and panics when called twice,
// so the successful decode/encode path runs in a child test process.
func TestEnableInfinityTsMapsDecodeAndEncode(t *testing.T) {
	if os.Getenv("OPENGAUSS_INFINITY_HELPER") == "1" {
		t.Skip("helper runs in a subprocess")
	}
	cmd := exec.Command(os.Args[0], "-test.run=^TestInfinityTimestampHelper$")
	cmd.Env = append(os.Environ(), "OPENGAUSS_INFINITY_HELPER=1")
	output, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("infinity helper failed: %v\n%s", err, output)
	}
}

func TestInfinityTimestampHelper(t *testing.T) {
	if os.Getenv("OPENGAUSS_INFINITY_HELPER") != "1" {
		t.Skip("subprocess helper for TestEnableInfinityTsMapsDecodeAndEncode")
	}
	negative := time.Date(1900, 1, 1, 0, 0, 0, 0, time.UTC)
	positive := time.Date(2100, 1, 1, 0, 0, 0, 0, time.UTC)
	middle := time.Date(2026, 12, 15, 10, 0, 0, 0, time.UTC)
	EnableInfinityTs(negative, positive)

	for _, tc := range []struct {
		value time.Time
		want  string
	}{
		{negative, "-infinity"},
		{negative.Add(-time.Second), "-infinity"},
		{positive, "infinity"},
		{positive.Add(time.Second), "infinity"},
	} {
		got, err := encodeTextValue(tc.value)
		if err != nil || string(got) != tc.want {
			t.Errorf("encodeTextValue(%v) = %q, %v; want %q", tc.value, got, err, tc.want)
		}
	}
	if got, err := encodeTextValue(middle); err != nil || string(got) != string(FormatTimestamp(middle)) {
		t.Errorf("encodeTextValue(middle) = %q, %v; want the regular timestamp format", got, err)
	}

	server := newFakeServer(t, func(s *fakeSession) {
		s.completeStartup(nil)
		if query := s.expectSimpleQuery(); query != "SELECT 'infinity'::timestamptz, '-infinity'::timestamptz" {
			s.fail("query = %q", query)
		}
		s.sendRowDescription(
			fakeColumn{name: "infinity", oid: oid.TimestampTZ},
			fakeColumn{name: "negative", oid: oid.TimestampTZ},
		)
		s.sendDataRow("infinity", "-infinity")
		s.sendCommandComplete("SELECT 1")
		s.sendReady(proto.TxnIdle)
		s.expectType(proto.MsgTerminate)
	})
	db := openTestDB(t, testDSN(server, ""))
	var gotPositive, gotNegative time.Time
	if err := db.QueryRowContext(testContext(t),
		"SELECT 'infinity'::timestamptz, '-infinity'::timestamptz").Scan(&gotPositive, &gotNegative); err != nil {
		t.Fatalf("scan infinity timestamps: %v", err)
	}
	if !gotPositive.Equal(positive) || !gotNegative.Equal(negative) {
		t.Errorf("decoded infinity values = %v/%v, want %v/%v", gotPositive, gotNegative, positive, negative)
	}

	func() {
		defer func() {
			if recover() == nil {
				t.Error("a second EnableInfinityTs call did not panic")
			}
		}()
		EnableInfinityTs(negative, positive)
	}()
}
