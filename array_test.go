package opengauss

import (
	"database/sql"
	"database/sql/driver"
	"reflect"
	"strings"
	"testing"

	"github.com/cocosip/go-opengauss/internal/proto"
)

func TestArrayValueEncoding(t *testing.T) {
	tests := []struct {
		name  string
		value any
		want  driver.Value
	}{
		{"int64", Array([]int64{1, 2, 3}), "{1,2,3}"},
		{"int32", Array([]int32{-1, 0, 1}), "{-1,0,1}"},
		{"float64", Array([]float64{1.5, -2}), "{1.5,-2}"},
		{"float32", Array([]float32{0.5}), "{0.5}"},
		{"bool", Array([]bool{true, false}), "{t,f}"},
		{"int64 pointer", Array(&[]int64{7}), "{7}"},
		{"nil slice", Array([]int64(nil)), nil},
		{"empty slice", Array([]int64{}), "{}"},
		{"nil generic slice", Array([]int(nil)), nil},
		{"string quoting", Array([]string{`a`, `b c`, `d"e`, `f\g`}), `{"a","b c","d\"e","f\\g"}`},
		{"empty strings", Array([]string{""}), `{""}`},
		{"bytea", Array([][]byte{{0xde, 0xad}, {}}), `{"\\xdead","\\x"}`},
		{"nested", Array([][]int64{{1, 2}, {3, 4}}), "{{1,2},{3,4}}"},
		{"nested empty", Array([][]int64{{}, {}}), "{{},{}}"},
		{"nested null", Array([][]int64{nil}), "{NULL}"},
		{"generic null element", Array([]any{1, nil, "x"}), `{1,NULL,"x"}`},
		{"array type", Array([2]int{8, 9}), "{8,9}"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := tc.value.(driver.Valuer).Value()
			if err != nil {
				t.Fatalf("Value: %v", err)
			}
			if !reflect.DeepEqual(got, tc.want) {
				t.Errorf("Value() = %#v, want %#v", got, tc.want)
			}
		})
	}

	if _, err := Array(struct{}{}).Value(); err == nil {
		t.Error("Value() accepted a non-slice value")
	}
}

func TestTypedArrayScan(t *testing.T) {
	var ints Int64Array
	if err := ints.Scan(`{1,2,3}`); err != nil {
		t.Fatalf("Int64Array.Scan: %v", err)
	}
	if !reflect.DeepEqual(ints, Int64Array{1, 2, 3}) {
		t.Errorf("Int64Array = %v", ints)
	}

	var empty Int64Array
	if err := empty.Scan(`{}`); err != nil {
		t.Fatalf("Int64Array.Scan(empty): %v", err)
	}
	if empty == nil || len(empty) != 0 {
		t.Errorf("Int64Array from {} = %#v, want a non-nil empty slice", empty)
	}

	var nilInts Int64Array
	if err := nilInts.Scan(nil); err != nil {
		t.Fatalf("Int64Array.Scan(nil): %v", err)
	}
	if nilInts != nil {
		t.Errorf("Int64Array from NULL = %#v, want nil", nilInts)
	}

	var strings StringArray
	if err := strings.Scan(`{"a","b c","d\"e"}`); err != nil {
		t.Fatalf("StringArray.Scan: %v", err)
	}
	if !reflect.DeepEqual(strings, StringArray{"a", "b c", `d"e`}) {
		t.Errorf("StringArray = %#v", strings)
	}

	var emptyStrings StringArray
	if err := emptyStrings.Scan(`{"","a","NULL"}`); err != nil {
		t.Fatalf("StringArray.Scan with an empty element: %v", err)
	}
	if !reflect.DeepEqual(emptyStrings, StringArray{"", "a", "NULL"}) {
		t.Errorf("StringArray with an empty element = %#v, want \"\" and the literal NULL kept", emptyStrings)
	}

	var bools BoolArray
	if err := bools.Scan(`{t,f}`); err != nil {
		t.Fatalf("BoolArray.Scan: %v", err)
	}
	if !reflect.DeepEqual(bools, BoolArray{true, false}) {
		t.Errorf("BoolArray = %#v", bools)
	}

	var bytes ByteaArray
	if err := bytes.Scan(`{"\\xdead","abc",NULL,"a\\000b"}`); err != nil {
		t.Fatalf("ByteaArray.Scan: %v", err)
	}
	if len(bytes) != 4 || !reflect.DeepEqual(bytes[0], []byte{0xde, 0xad}) || string(bytes[1]) != "abc" ||
		bytes[2] != nil || !reflect.DeepEqual(bytes[3], []byte{'a', 0, 'b'}) {
		t.Errorf("ByteaArray = %#v", bytes)
	}

	var floats Float32Array
	if err := floats.Scan(`{0.5,-1.25}`); err != nil {
		t.Fatalf("Float32Array.Scan: %v", err)
	}
	if !reflect.DeepEqual(floats, Float32Array{0.5, -1.25}) {
		t.Errorf("Float32Array = %#v", floats)
	}
	var nilFloats Float32Array
	if err := nilFloats.Scan(nil); err != nil || nilFloats != nil {
		t.Errorf("Float32Array from NULL = %#v, %v; want nil", nilFloats, err)
	}

	var int32s Int32Array
	if err := int32s.Scan(`{-2147483648,0,2147483647}`); err != nil {
		t.Fatalf("Int32Array.Scan: %v", err)
	}
	if !reflect.DeepEqual(int32s, Int32Array{-2147483648, 0, 2147483647}) {
		t.Errorf("Int32Array = %#v", int32s)
	}
}

func TestArrayScanRejectsNullAndDimensions(t *testing.T) {
	var ints Int64Array
	if err := ints.Scan(`{1,NULL}`); err == nil || !strings.Contains(err.Error(), "NULL") {
		t.Errorf("NULL element error = %v", err)
	}
	if err := ints.Scan(`{{1},{2}}`); err == nil || !strings.Contains(err.Error(), "dimension") {
		t.Errorf("multidimensional error = %v", err)
	}
	if err := ints.Scan(`{1,`); err == nil {
		t.Error("truncated array was accepted")
	}
	if err := ints.Scan(42); err == nil || !strings.Contains(err.Error(), "cannot scan") {
		t.Errorf("non-array error = %v", err)
	}
	var floats Float32Array
	if err := floats.Scan(`{1,NULL}`); err == nil || !strings.Contains(err.Error(), "NULL") {
		t.Errorf("Float32Array accepted a NULL element: %v", err)
	}
	var int32s Int32Array
	if err := int32s.Scan(`{1,NULL}`); err == nil || !strings.Contains(err.Error(), "NULL") {
		t.Errorf("Int32Array accepted a NULL element: %v", err)
	}
	var strings StringArray
	if err := strings.Scan(`{NULL}`); err == nil {
		t.Error("StringArray accepted a NULL element")
	}
}

func TestGenericArrayScan(t *testing.T) {
	var nullable []sql.NullInt64
	if err := Array(&nullable).Scan(`{1,NULL,3}`); err != nil {
		t.Fatalf("Scan into []sql.NullInt64: %v", err)
	}
	if len(nullable) != 3 || nullable[0].Int64 != 1 || nullable[1].Valid || nullable[2].Int64 != 3 {
		t.Errorf("nullable = %#v", nullable)
	}

	var ints []int
	if err := Array(&ints).Scan(`{4,5}`); err != nil {
		t.Fatalf("Scan into []int: %v", err)
	}
	if !reflect.DeepEqual(ints, []int{4, 5}) {
		t.Errorf("ints = %#v", ints)
	}

	var strs []string
	if err := Array(&strs).Scan(`{"x","y"}`); err != nil {
		t.Fatalf("Scan into []string: %v", err)
	}
	if !reflect.DeepEqual(strs, []string{"x", "y"}) {
		t.Errorf("strs = %#v", strs)
	}

	var floats []float64
	if err := Array(&floats).Scan(`{1.25,2}`); err != nil {
		t.Fatalf("Scan into []float64: %v", err)
	}
	if !reflect.DeepEqual(floats, []float64{1.25, 2}) {
		t.Errorf("floats = %#v", floats)
	}

	var pointers []*int
	if err := Array(&pointers).Scan(`{7,NULL}`); err != nil {
		t.Fatalf("Scan into []*int: %v", err)
	}
	if len(pointers) != 2 || pointers[0] == nil || *pointers[0] != 7 || pointers[1] != nil {
		t.Errorf("pointers = %#v", pointers)
	}

	var nilSlice []int
	if err := Array(&nilSlice).Scan(nil); err != nil {
		t.Fatalf("Scan(nil): %v", err)
	}
	if nilSlice != nil {
		t.Errorf("nil array scanned into %#v", nilSlice)
	}

	var multidim []int
	if err := Array(&multidim).Scan(`{{1},{2}}`); err == nil || !strings.Contains(err.Error(), "dimension") {
		t.Errorf("multidimensional error = %v", err)
	}

	var fixed [2]int
	if err := Array(&fixed).Scan(`{9,10}`); err != nil {
		t.Fatalf("Scan into [2]int: %v", err)
	}
	if fixed != [2]int{9, 10} {
		t.Errorf("fixed = %#v", fixed)
	}
	if err := Array(&fixed).Scan(`{1,2,3}`); err == nil {
		t.Error("array length mismatch was accepted")
	}

	var notPointer []int
	if err := Array(notPointer).Scan(`{1}`); err == nil || !strings.Contains(err.Error(), "pointer") {
		t.Errorf("non-pointer destination error = %v", err)
	}
}

// semicolonElement scans one element and asks for the semicolon separator.
type semicolonElement string

func (s *semicolonElement) Scan(src any) error {
	*s = semicolonElement(src.([]byte))
	return nil
}

func (s semicolonElement) ArrayDelimiter() string { return ";" }

func TestGenericArrayUsesTheElementDelimiter(t *testing.T) {
	var elements []semicolonElement
	if err := Array(&elements).Scan(`{a;b c}`); err != nil {
		t.Fatalf("Scan with a custom delimiter: %v", err)
	}
	if !reflect.DeepEqual(elements, []semicolonElement{"a", "b c"}) {
		t.Errorf("elements = %#v", elements)
	}

	got, err := Array([]semicolonElement{"a", "b"}).(driver.Valuer).Value()
	if err != nil {
		t.Fatalf("Value: %v", err)
	}
	if got != `{"a";"b"}` {
		t.Errorf("Value() = %#v, want quoted elements with the semicolon", got)
	}
}

func TestArrayParametersReachTheServerAsText(t *testing.T) {
	server := newFakeServer(t, func(s *fakeSession) {
		s.completeStartup(nil)

		query, args := s.expectExtended()
		if query != "SELECT $1::int8[]" {
			s.fail("query = %q", query)
		}
		if len(args) != 1 || args[0].isNull || args[0].text != "{1,2,3}" {
			s.fail("bound parameters = %+v, want the array text", args)
		}
		s.sendParseComplete()
		s.sendBindComplete()
		s.sendRowDescription(fakeColumn{name: "array", oid: 1016})
		s.sendDataRow(`{1,2,3}`)
		s.sendCommandComplete("SELECT 1")
		s.sendReady(proto.TxnIdle)
	})

	var got []int64
	db := openTestDB(t, testDSN(server, ""))
	err := db.QueryRowContext(testContext(t), "SELECT $1::int8[]", Array([]int64{1, 2, 3})).Scan(Array(&got))
	if err != nil {
		t.Fatalf("QueryRowContext: %v", err)
	}
	if !reflect.DeepEqual(got, []int64{1, 2, 3}) {
		t.Errorf("scanned %#v", got)
	}
}

func TestArrayNullResultScansAsNil(t *testing.T) {
	server := newFakeServer(t, func(s *fakeSession) {
		s.completeStartup(nil)
		query, _ := s.expectExtended()
		if query != "SELECT $1::int8[]" {
			s.fail("query = %q", query)
		}
		s.sendParseComplete()
		s.sendBindComplete()
		s.sendRowDescription(fakeColumn{name: "array", oid: 1016})
		s.sendDataRow(nil)
		s.sendCommandComplete("SELECT 1")
		s.sendReady(proto.TxnIdle)
	})

	var got []int64
	db := openTestDB(t, testDSN(server, ""))
	err := db.QueryRowContext(testContext(t), "SELECT $1::int8[]", Array([]int64{1})).Scan(Array(&got))
	if err != nil {
		t.Fatalf("QueryRowContext: %v", err)
	}
	if got != nil {
		t.Errorf("NULL array scanned into %#v", got)
	}
}
