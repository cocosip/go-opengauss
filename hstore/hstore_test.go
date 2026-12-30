package hstore

import (
	"database/sql"
	"reflect"
	"strings"
	"testing"
)

func TestScanAndValue(t *testing.T) {
	text := `"a"=>"1", "b"=>NULL, "c"=>"x y", "d"=>"quote\"slash\\"`
	var h Hstore
	if err := h.Scan(text); err != nil {
		t.Fatalf("Scan: %v", err)
	}
	want := map[string]sql.NullString{
		"a": {String: "1", Valid: true},
		"b": {},
		"c": {String: "x y", Valid: true},
		"d": {String: `quote"slash\`, Valid: true},
	}
	if !reflect.DeepEqual(h.Map, want) {
		t.Fatalf("Map = %#v, want %#v", h.Map, want)
	}
	value, err := h.Value()
	if err != nil {
		t.Fatalf("Value: %v", err)
	}
	var round Hstore
	if err := round.Scan(value); err != nil {
		t.Fatalf("round-trip Scan: %v", err)
	}
	if !reflect.DeepEqual(round.Map, want) {
		t.Fatalf("round-trip = %#v, want %#v", round.Map, want)
	}
}

func TestScanNullAndEmpty(t *testing.T) {
	var h Hstore
	if err := h.Scan(nil); err != nil || h.Map != nil {
		t.Fatalf("Scan(nil) = %#v, %v; want nil map", h.Map, err)
	}
	if err := h.Scan(""); err != nil || h.Map == nil || len(h.Map) != 0 {
		t.Fatalf("Scan(empty) = %#v, %v; want empty non-nil map", h.Map, err)
	}
	if value, err := (Hstore{}).Value(); err != nil || value != nil {
		t.Fatalf("nil Map Value = %#v, %v; want nil", value, err)
	}
}

func TestScanRejectsMalformed(t *testing.T) {
	for _, text := range []string{`"a"`, `"a"=>`, `"a"=>"unterminated`, `=>"x"`} {
		var h Hstore
		if err := h.Scan(text); err == nil {
			t.Errorf("Scan(%q) accepted malformed hstore", text)
		}
	}
}

func TestValueReturnsString(t *testing.T) {
	value, err := (Hstore{Map: map[string]sql.NullString{"a": {String: "1", Valid: true}}}).Value()
	if err != nil {
		t.Fatalf("Value: %v", err)
	}
	if _, ok := value.(string); !ok {
		t.Fatalf("Value type = %T, want string", value)
	}
	if !strings.Contains(value.(string), `"a"=>"1"`) {
		t.Fatalf("Value = %q, want a=>1", value)
	}
}

func TestScanUnquotedAtomsWhitespaceAndDuplicates(t *testing.T) {
	text := " a => 1 ,\n\tb=>NULL, c => d=e, \"a\" => \"2\", \"\" => \"\" "
	var h Hstore
	if err := h.Scan(text); err != nil {
		t.Fatalf("Scan: %v", err)
	}
	want := map[string]sql.NullString{
		"a": {String: "2", Valid: true},
		"b": {},
		"c": {String: "d=e", Valid: true},
		"":  {String: "", Valid: true},
	}
	if !reflect.DeepEqual(h.Map, want) {
		t.Fatalf("Map = %#v, want %#v", h.Map, want)
	}

	// []byte input takes the same path as string input.
	var fromBytes Hstore
	if err := fromBytes.Scan([]byte(`"k"=>"v"`)); err != nil {
		t.Fatalf("Scan []byte: %v", err)
	}
	if !reflect.DeepEqual(fromBytes.Map, map[string]sql.NullString{"k": {String: "v", Valid: true}}) {
		t.Fatalf("Map from []byte = %#v", fromBytes.Map)
	}
}

func TestScanRejectsWrongTypeAndMalformedBodies(t *testing.T) {
	var h Hstore
	if err := h.Scan(42); err == nil || !strings.Contains(err.Error(), "cannot scan int") {
		t.Errorf("Scan(int) error = %v, want a type error", err)
	}
	for _, text := range []string{
		`"a"=>"b" trailing`,
		`"a" "b"`,
		`"a"=>"trailing\`,
		`"a"=>"unterminated`,
	} {
		var scanned Hstore
		if err := scanned.Scan(text); err == nil {
			t.Errorf("Scan(%q) accepted malformed hstore", text)
		}
	}
}
