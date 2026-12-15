package oid

import (
	"testing"
	"time"
)

func TestInfinityTimestamps(t *testing.T) {
	negative := time.Date(1900, 1, 1, 0, 0, 0, 0, time.UTC)
	positive := time.Date(2100, 1, 1, 0, 0, 0, 0, time.UTC)
	EnableInfinityTs(negative, positive)
	defer disableInfinityTs()

	if got := Decode(TimestampTZ, []byte("infinity")); got != positive {
		t.Errorf("Decode(infinity) = %#v, want %v", got, positive)
	}
	if got := Decode(Timestamp, []byte("-infinity")); got != negative {
		t.Errorf("Decode(-infinity) = %#v, want %v", got, negative)
	}
}
