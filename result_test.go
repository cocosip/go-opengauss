package opengauss

import "testing"

func TestRowsAffected(t *testing.T) {
	tests := []struct {
		tag  string
		want int64
	}{
		{"INSERT 0 3", 3},
		{"UPDATE 2", 2},
		{"DELETE 5", 5},
		{"MERGE 4", 4},
		{"MOVE 2", 2},
		{"FETCH 3", 3},
		{"COPY 7", 7},
		{"SELECT 1", 0},
		{"BEGIN", 0},
		{"COMMIT", 0},
		{"INSERT 0", 0},
		{"INSERT 0 x", 0},
		{"", 0},
	}
	for _, tc := range tests {
		if got := rowsAffected(tc.tag); got != tc.want {
			t.Errorf("rowsAffected(%q) = %d, want %d", tc.tag, got, tc.want)
		}
	}
}

func TestLastInsertIDIsUnsupported(t *testing.T) {
	res := result{tag: "INSERT 0 1"}
	id, err := res.LastInsertId()
	if err == nil {
		t.Fatal("LastInsertId returned no error")
	}
	if id != 0 {
		t.Errorf("LastInsertId = %d, want 0", id)
	}
	affected, err := res.RowsAffected()
	if err != nil || affected != 1 {
		t.Errorf("RowsAffected = %d, %v; want 1, nil", affected, err)
	}
}

func TestResultZeroValue(t *testing.T) {
	var res result
	if got, err := res.RowsAffected(); err != nil || got != 0 {
		t.Errorf("RowsAffected = %d, %v; want 0, nil", got, err)
	}
	if _, err := res.LastInsertId(); err == nil {
		t.Fatal("LastInsertId returned no error")
	}
}
