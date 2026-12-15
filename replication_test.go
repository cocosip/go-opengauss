package opengauss

import "testing"

func TestLogicalChangesQuery(t *testing.T) {
	tests := []struct {
		function string
		limit    int
		want     string
	}{
		{logicalGetChanges, 0, "SELECT location, xid, data FROM pg_logical_slot_get_changes($1, NULL, NULL)"},
		{logicalGetChanges, 25, "SELECT location, xid, data FROM pg_logical_slot_get_changes($1, NULL, $2::integer)"},
		{logicalPeekChanges, -1, "SELECT location, xid, data FROM pg_logical_slot_peek_changes($1, NULL, NULL)"},
		{logicalPeekChanges, 5, "SELECT location, xid, data FROM pg_logical_slot_peek_changes($1, NULL, $2::integer)"},
	}
	for _, tc := range tests {
		if got := logicalChangesQuery(tc.function, tc.limit); got != tc.want {
			t.Errorf("logicalChangesQuery(%q, %d) = %q, want %q", tc.function, tc.limit, got, tc.want)
		}
	}
}
