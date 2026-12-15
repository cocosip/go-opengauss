package opengauss

import (
	"testing"
	"time"
)

func TestNullTime(t *testing.T) {
	stamp := time.Date(2026, 12, 15, 10, 0, 0, 0, time.UTC)
	var n NullTime
	if err := n.Scan(stamp); err != nil || !n.Valid || !n.Time.Equal(stamp) {
		t.Fatalf("Scan(time) = %v, %v; want %v, valid", n.Time, n.Valid, stamp)
	}
	if err := n.Scan(nil); err != nil || n.Valid {
		t.Fatalf("Scan(nil) = %v, %v; want invalid", n.Time, n.Valid)
	}
	if err := n.Scan("infinity"); err == nil {
		t.Fatal("Scan(string) was accepted, want an error")
	}
	if value, err := (NullTime{}).Value(); err != nil || value != nil {
		t.Fatalf("invalid Value = %#v, %v; want nil", value, err)
	}
	if value, err := (NullTime{Time: stamp, Valid: true}).Value(); err != nil || value != stamp {
		t.Fatalf("valid Value = %#v, %v; want %v", value, err, stamp)
	}
}
