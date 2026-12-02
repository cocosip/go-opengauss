package opengauss

import (
	"bytes"
	"database/sql"
	"database/sql/driver"
	"encoding/hex"
	"fmt"
	"reflect"
	"strconv"
)

var (
	byteSliceType    = reflect.TypeOf([]byte(nil))
	driverValuerType = reflect.TypeOf((*driver.Valuer)(nil)).Elem()
	sqlScannerType   = reflect.TypeOf((*sql.Scanner)(nil)).Elem()
)

// Array returns a driver.Valuer and sql.Scanner for a slice or array. It is the
// counterpart of lib/pq's pq.Array:
//
//	rows, err := db.QueryContext(ctx, `SELECT * FROM t WHERE id = ANY($1)`, opengauss.Array([]int64{235, 401}))
//
//	var ids []int64
//	err = db.QueryRowContext(ctx, `SELECT ARRAY[235, 401]::int8[]`).Scan(opengauss.Array(&ids))
//
// Encoding accepts []bool, []float32, []float64, []int32, []int64, []string,
// [][]byte and any other slice or array through GenericArray; a multidimensional
// value is written as nested braces. Scanning accepts one dimension: the typed
// slices decode their own elements, and GenericArray accepts a slice or array
// whose element type is a sql.Scanner (such as sql.NullInt64) or a primitive
// (string, integer, float, bool or []byte). A NULL element is reported as an
// error by the typed slices; use GenericArray with a nullable element type when
// the server may return one.
//
// A value implementing ArrayDelimiter overrides the "," separator, for example
// the semicolon that the box type uses.
func Array(a any) interface {
	driver.Valuer
	sql.Scanner
} {
	switch a := a.(type) {
	case []bool:
		return (*BoolArray)(&a)
	case []float32:
		return (*Float32Array)(&a)
	case []float64:
		return (*Float64Array)(&a)
	case []int32:
		return (*Int32Array)(&a)
	case []int64:
		return (*Int64Array)(&a)
	case []string:
		return (*StringArray)(&a)
	case [][]byte:
		return (*ByteaArray)(&a)
	case *[]bool:
		return (*BoolArray)(a)
	case *[]float32:
		return (*Float32Array)(a)
	case *[]float64:
		return (*Float64Array)(a)
	case *[]int32:
		return (*Int32Array)(a)
	case *[]int64:
		return (*Int64Array)(a)
	case *[]string:
		return (*StringArray)(a)
	case *[][]byte:
		return (*ByteaArray)(a)
	}
	return GenericArray{A: a}
}

// ArrayDelimiter may be implemented by an element type to override the
// separator between array elements. The comma is the default.
type ArrayDelimiter interface {
	ArrayDelimiter() string
}

// BoolArray is a one-dimensional bool array.
type BoolArray []bool

// Scan implements sql.Scanner.
func (a *BoolArray) Scan(src any) error {
	elems, err := scanArrayElements(src, ",")
	if err != nil {
		return err
	}
	if src == nil {
		*a = nil
		return nil
	}
	out := make(BoolArray, len(elems))
	for i, elem := range elems {
		if elem == nil {
			return fmt.Errorf("opengauss: BoolArray element %d is NULL", i)
		}
		value, err := strconv.ParseBool(string(elem))
		if err != nil {
			return fmt.Errorf("opengauss: BoolArray element %d: %w", i, err)
		}
		out[i] = value
	}
	*a = out
	return nil
}

// Value implements driver.Valuer.
func (a BoolArray) Value() (driver.Value, error) {
	if a == nil {
		return nil, nil
	}
	b := make([]byte, 0, 2+2*len(a))
	b = append(b, '{')
	for i, value := range a {
		if i > 0 {
			b = append(b, ',')
		}
		if value {
			b = append(b, 't')
		} else {
			b = append(b, 'f')
		}
	}
	return string(append(b, '}')), nil
}

// ByteaArray is a one-dimensional bytea array. A NULL element scans as nil.
type ByteaArray [][]byte

// Scan implements sql.Scanner.
func (a *ByteaArray) Scan(src any) error {
	elems, err := scanArrayElements(src, ",")
	if err != nil {
		return err
	}
	if src == nil {
		*a = nil
		return nil
	}
	out := make(ByteaArray, len(elems))
	for i, elem := range elems {
		if elem == nil {
			continue
		}
		value, err := parseByteaText(elem)
		if err != nil {
			return fmt.Errorf("opengauss: ByteaArray element %d: %w", i, err)
		}
		out[i] = value
	}
	*a = out
	return nil
}

// Value implements driver.Valuer. Each element is written in the bytea hex form.
func (a ByteaArray) Value() (driver.Value, error) {
	if a == nil {
		return nil, nil
	}
	b := make([]byte, 0, 2+7*len(a))
	b = append(b, '{')
	for i, value := range a {
		if i > 0 {
			b = append(b, ',')
		}
		b = append(b, '"', '\\', '\\', 'x')
		b = append(b, hex.EncodeToString(value)...)
		b = append(b, '"')
	}
	return string(append(b, '}')), nil
}

// Float32Array is a one-dimensional float4 array.
type Float32Array []float32

// Scan implements sql.Scanner.
func (a *Float32Array) Scan(src any) error {
	elems, err := scanArrayElements(src, ",")
	if err != nil {
		return err
	}
	if src == nil {
		*a = nil
		return nil
	}
	out := make(Float32Array, len(elems))
	for i, elem := range elems {
		if elem == nil {
			return fmt.Errorf("opengauss: Float32Array element %d is NULL", i)
		}
		value, err := strconv.ParseFloat(string(elem), 32)
		if err != nil {
			return fmt.Errorf("opengauss: Float32Array element %d: %w", i, err)
		}
		out[i] = float32(value)
	}
	*a = out
	return nil
}

// Value implements driver.Valuer.
func (a Float32Array) Value() (driver.Value, error) {
	if a == nil {
		return nil, nil
	}
	b := make([]byte, 0, 2+len(a)*8)
	b = append(b, '{')
	for i, value := range a {
		if i > 0 {
			b = append(b, ',')
		}
		b = strconv.AppendFloat(b, float64(value), 'f', -1, 32)
	}
	return string(append(b, '}')), nil
}

// Float64Array is a one-dimensional float8 array.
type Float64Array []float64

// Scan implements sql.Scanner.
func (a *Float64Array) Scan(src any) error {
	elems, err := scanArrayElements(src, ",")
	if err != nil {
		return err
	}
	if src == nil {
		*a = nil
		return nil
	}
	out := make(Float64Array, len(elems))
	for i, elem := range elems {
		if elem == nil {
			return fmt.Errorf("opengauss: Float64Array element %d is NULL", i)
		}
		value, err := strconv.ParseFloat(string(elem), 64)
		if err != nil {
			return fmt.Errorf("opengauss: Float64Array element %d: %w", i, err)
		}
		out[i] = value
	}
	*a = out
	return nil
}

// Value implements driver.Valuer.
func (a Float64Array) Value() (driver.Value, error) {
	if a == nil {
		return nil, nil
	}
	b := make([]byte, 0, 2+len(a)*8)
	b = append(b, '{')
	for i, value := range a {
		if i > 0 {
			b = append(b, ',')
		}
		b = strconv.AppendFloat(b, value, 'f', -1, 64)
	}
	return string(append(b, '}')), nil
}

// Int32Array is a one-dimensional int2 or int4 array.
type Int32Array []int32

// Scan implements sql.Scanner.
func (a *Int32Array) Scan(src any) error {
	elems, err := scanArrayElements(src, ",")
	if err != nil {
		return err
	}
	if src == nil {
		*a = nil
		return nil
	}
	out := make(Int32Array, len(elems))
	for i, elem := range elems {
		if elem == nil {
			return fmt.Errorf("opengauss: Int32Array element %d is NULL", i)
		}
		value, err := strconv.ParseInt(string(elem), 10, 32)
		if err != nil {
			return fmt.Errorf("opengauss: Int32Array element %d: %w", i, err)
		}
		out[i] = int32(value)
	}
	*a = out
	return nil
}

// Value implements driver.Valuer.
func (a Int32Array) Value() (driver.Value, error) {
	if a == nil {
		return nil, nil
	}
	b := make([]byte, 0, 2+len(a)*8)
	b = append(b, '{')
	for i, value := range a {
		if i > 0 {
			b = append(b, ',')
		}
		b = strconv.AppendInt(b, int64(value), 10)
	}
	return string(append(b, '}')), nil
}

// Int64Array is a one-dimensional int8 array.
type Int64Array []int64

// Scan implements sql.Scanner.
func (a *Int64Array) Scan(src any) error {
	elems, err := scanArrayElements(src, ",")
	if err != nil {
		return err
	}
	if src == nil {
		*a = nil
		return nil
	}
	out := make(Int64Array, len(elems))
	for i, elem := range elems {
		if elem == nil {
			return fmt.Errorf("opengauss: Int64Array element %d is NULL", i)
		}
		value, err := strconv.ParseInt(string(elem), 10, 64)
		if err != nil {
			return fmt.Errorf("opengauss: Int64Array element %d: %w", i, err)
		}
		out[i] = value
	}
	*a = out
	return nil
}

// Value implements driver.Valuer.
func (a Int64Array) Value() (driver.Value, error) {
	if a == nil {
		return nil, nil
	}
	b := make([]byte, 0, 2+len(a)*8)
	b = append(b, '{')
	for i, value := range a {
		if i > 0 {
			b = append(b, ',')
		}
		b = strconv.AppendInt(b, value, 10)
	}
	return string(append(b, '}')), nil
}

// StringArray is a one-dimensional text, varchar or char array.
type StringArray []string

// Scan implements sql.Scanner.
func (a *StringArray) Scan(src any) error {
	elems, err := scanArrayElements(src, ",")
	if err != nil {
		return err
	}
	if src == nil {
		*a = nil
		return nil
	}
	out := make(StringArray, len(elems))
	for i, elem := range elems {
		if elem == nil {
			return fmt.Errorf("opengauss: StringArray element %d is NULL", i)
		}
		out[i] = string(elem)
	}
	*a = out
	return nil
}

// Value implements driver.Valuer.
func (a StringArray) Value() (driver.Value, error) {
	if a == nil {
		return nil, nil
	}
	b := make([]byte, 0, 2+len(a)*4)
	b = append(b, '{')
	for i, value := range a {
		if i > 0 {
			b = append(b, ',')
		}
		b = appendQuotedArrayElement(b, []byte(value))
	}
	return string(append(b, '}')), nil
}

// GenericArray implements driver.Valuer and sql.Scanner for a slice or array of
// any element type. See Array.
type GenericArray struct{ A any }

// Scan implements sql.Scanner.
func (a GenericArray) Scan(src any) error {
	destination := reflect.ValueOf(a.A)
	if destination.Kind() != reflect.Pointer || destination.IsNil() {
		return fmt.Errorf("opengauss: array destination %T is not a non-nil pointer to a slice or array", a.A)
	}
	dv := destination.Elem()
	switch dv.Kind() {
	case reflect.Slice:
	case reflect.Array:
	default:
		return fmt.Errorf("opengauss: array destination %T is not a pointer to a slice or array", a.A)
	}

	if src == nil {
		if dv.Kind() != reflect.Slice {
			return fmt.Errorf("opengauss: cannot scan a NULL array into %s", dv.Type())
		}
		dv.Set(reflect.Zero(dv.Type()))
		return nil
	}

	delimiter := ","
	if ad, ok := reflect.Zero(dv.Type().Elem()).Interface().(ArrayDelimiter); ok {
		delimiter = ad.ArrayDelimiter()
	}
	text, err := arrayTextBytes(src)
	if err != nil {
		return err
	}
	dims, elems, err := parseArrayText(text, delimiter)
	if err != nil {
		return err
	}
	if len(dims) > 1 {
		return fmt.Errorf("opengauss: scanning a %d-dimensional array into %s is not supported", len(dims), dv.Type())
	}

	values := reflect.MakeSlice(reflect.SliceOf(dv.Type().Elem()), len(elems), len(elems))
	for i, elem := range elems {
		if err := assignArrayElement(elem, values.Index(i)); err != nil {
			return fmt.Errorf("opengauss: array element %d: %w", i, err)
		}
	}
	if dv.Kind() == reflect.Slice {
		dv.Set(values)
		return nil
	}
	if dv.Len() != len(elems) {
		return fmt.Errorf("opengauss: cannot scan %d array elements into %s", len(elems), dv.Type())
	}
	for i := range elems {
		dv.Index(i).Set(values.Index(i))
	}
	return nil
}

// Value implements driver.Valuer.
func (a GenericArray) Value() (driver.Value, error) {
	if a.A == nil {
		return nil, nil
	}
	rv := reflect.ValueOf(a.A)
	switch rv.Kind() {
	case reflect.Slice:
		if rv.IsNil() {
			return nil, nil
		}
	case reflect.Array:
	default:
		return nil, fmt.Errorf("opengauss: cannot encode %T as an array", a.A)
	}
	if rv.Len() == 0 {
		return "{}", nil
	}
	b, _, err := appendArrayText(nil, rv)
	if err != nil {
		return nil, err
	}
	return string(b), nil
}

// scanArrayElements decodes a one-dimensional array into its element texts. A
// NULL element is a nil entry and a NULL array returns nil elements.
func scanArrayElements(src any, delimiter string) ([][]byte, error) {
	if src == nil {
		return nil, nil
	}
	text, err := arrayTextBytes(src)
	if err != nil {
		return nil, err
	}
	dims, elems, err := parseArrayText(text, delimiter)
	if err != nil {
		return nil, err
	}
	if len(dims) > 1 {
		return nil, fmt.Errorf("opengauss: cannot scan a %d-dimensional array into a one-dimensional slice", len(dims))
	}
	return elems, nil
}

// arrayTextBytes returns the text form of an array value as the driver reports
// it, or an error for a value that cannot be one.
func arrayTextBytes(src any) ([]byte, error) {
	switch v := src.(type) {
	case string:
		return []byte(v), nil
	case []byte:
		return v, nil
	default:
		return nil, fmt.Errorf("opengauss: cannot scan %T as an array; use a string or []byte", src)
	}
}

// assignArrayElement stores one element text in destination. The element type
// may be a sql.Scanner or a primitive kind.
func assignArrayElement(src []byte, destination reflect.Value) error {
	typ := destination.Type()
	if reflect.PointerTo(typ).Implements(sqlScannerType) {
		if src == nil {
			return destination.Addr().Interface().(sql.Scanner).Scan(nil)
		}
		return destination.Addr().Interface().(sql.Scanner).Scan(src)
	}
	if typ.Kind() == reflect.Pointer {
		if src == nil {
			destination.Set(reflect.Zero(typ))
			return nil
		}
		pointer := reflect.New(typ.Elem())
		if err := assignArrayElement(src, pointer.Elem()); err != nil {
			return err
		}
		destination.Set(pointer)
		return nil
	}
	if src == nil {
		return fmt.Errorf("the element is NULL and %s cannot hold NULL", typ)
	}
	switch typ.Kind() {
	case reflect.String:
		destination.SetString(string(src))
	case reflect.Bool:
		value, err := strconv.ParseBool(string(src))
		if err != nil {
			return err
		}
		destination.SetBool(value)
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		value, err := strconv.ParseInt(string(src), 10, typ.Bits())
		if err != nil {
			return err
		}
		destination.SetInt(value)
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		value, err := strconv.ParseUint(string(src), 10, typ.Bits())
		if err != nil {
			return err
		}
		destination.SetUint(value)
	case reflect.Float32, reflect.Float64:
		value, err := strconv.ParseFloat(string(src), typ.Bits())
		if err != nil {
			return err
		}
		destination.SetFloat(value)
	case reflect.Slice:
		if typ != byteSliceType {
			return fmt.Errorf("%s is not a supported array element type", typ)
		}
		destination.SetBytes(src)
	default:
		return fmt.Errorf("%s is not a supported array element type", typ)
	}
	return nil
}

// appendArrayText writes one array level: "{...}" in the server's text
// representation. It returns the delimiter that separates this level's
// elements, so a caller can reuse it between siblings.
func appendArrayText(b []byte, rv reflect.Value) ([]byte, string, error) {
	if rv.Len() == 0 {
		return append(b, '{', '}'), ",", nil
	}
	var delimiter string
	var err error
	b = append(b, '{')
	for i := 0; i < rv.Len(); i++ {
		if i > 0 {
			b = append(b, delimiter...)
		}
		b, delimiter, err = appendArrayElement(b, rv.Index(i))
		if err != nil {
			return b, delimiter, err
		}
	}
	return append(b, '}'), delimiter, nil
}

// appendArrayElement writes rv, recursing into a nested slice or array. A value
// converting to nil is written as NULL.
func appendArrayElement(b []byte, rv reflect.Value) ([]byte, string, error) {
	if rv.Kind() == reflect.Array || rv.Kind() == reflect.Slice {
		if rv.Kind() == reflect.Slice && rv.IsNil() {
			return append(b, "NULL"...), ",", nil
		}
		if rv.Type() != byteSliceType && !rv.Type().Implements(driverValuerType) {
			return appendArrayText(b, rv)
		}
	}

	delimiter := ","
	value := rv.Interface()
	if ad, ok := value.(ArrayDelimiter); ok {
		delimiter = ad.ArrayDelimiter()
	}
	converted, err := driver.DefaultParameterConverter.ConvertValue(value)
	if err != nil {
		return b, delimiter, err
	}
	switch v := converted.(type) {
	case nil:
		return append(b, "NULL"...), delimiter, nil
	case []byte:
		return appendQuotedArrayElement(b, v), delimiter, nil
	case string:
		return appendQuotedArrayElement(b, []byte(v)), delimiter, nil
	}
	text, err := encodeTextValue(converted)
	if err != nil {
		return b, delimiter, err
	}
	return append(b, text...), delimiter, nil
}

// appendQuotedArrayElement writes a quoted element, escaping everything the
// array text format requires.
func appendQuotedArrayElement(b, value []byte) []byte {
	b = append(b, '"')
	for _, c := range value {
		if c == '"' || c == '\\' {
			b = append(b, '\\')
		}
		b = append(b, c)
	}
	return append(b, '"')
}

// parseByteaText decodes a bytea value in the server's text form: either the
// "\x" hex form or the legacy backslash-escape form. It returns nil for NULL.
func parseByteaText(src []byte) ([]byte, error) {
	if len(src) >= 2 && src[0] == '\\' && src[1] == 'x' {
		if len(src)%2 != 0 {
			return nil, fmt.Errorf("invalid hex bytea value")
		}
		out := make([]byte, hex.DecodedLen(len(src)-2))
		if _, err := hex.Decode(out, src[2:]); err != nil {
			return nil, fmt.Errorf("invalid hex bytea value: %w", err)
		}
		return out, nil
	}
	out := make([]byte, 0, len(src))
	for i := 0; i < len(src); i++ {
		if src[i] != '\\' {
			out = append(out, src[i])
			continue
		}
		i++
		if i >= len(src) {
			return nil, fmt.Errorf("invalid bytea escape")
		}
		switch c := src[i]; {
		case c == '\\':
			out = append(out, '\\')
		case c >= '0' && c <= '3':
			if i+2 >= len(src) {
				return nil, fmt.Errorf("invalid bytea octal escape")
			}
			value := (c-'0')<<6 | (src[i+1]-'0')<<3 | (src[i+2] - '0')
			out = append(out, value)
			i += 2
		default:
			out = append(out, c)
		}
	}
	return out, nil
}

// parseArrayText decodes the text form of an array into its dimensions and its
// flattened element list. A NULL element is a nil entry.
func parseArrayText(src []byte, delimiter string) ([]int, [][]byte, error) {
	if delimiter == "" {
		delimiter = ","
	}
	parser := arrayParser{src: src, delimiter: []byte(delimiter)}
	dims, err := parser.parseLevel()
	if err != nil {
		return nil, nil, err
	}
	if parser.i != len(src) {
		return nil, nil, fmt.Errorf("opengauss: unable to parse array: unexpected %q at offset %d", src[parser.i], parser.i)
	}
	return dims, parser.elems, nil
}

type arrayParser struct {
	src       []byte
	delimiter []byte
	i         int
	elems     [][]byte
}

func (p *arrayParser) parseLevel() ([]int, error) {
	if p.i >= len(p.src) || p.src[p.i] != '{' {
		return nil, fmt.Errorf("opengauss: unable to parse array: expected %q at offset %d", '{', p.i)
	}
	p.i++
	if p.i < len(p.src) && p.src[p.i] == '}' {
		p.i++
		return []int{0}, nil
	}

	var nested []int
	count := 0
	for {
		if p.i < len(p.src) && p.src[p.i] == '{' {
			inner, err := p.parseLevel()
			if err != nil {
				return nil, err
			}
			if nested == nil {
				nested = inner
			} else if !equalDimensions(nested, inner) {
				return nil, fmt.Errorf("opengauss: multidimensional array elements have mismatched dimensions")
			}
		} else {
			if nested != nil {
				return nil, fmt.Errorf("opengauss: unable to parse array: an array level mixes arrays and scalar elements")
			}
			element, err := p.parseElement()
			if err != nil {
				return nil, err
			}
			p.elems = append(p.elems, element)
		}
		count++

		if p.i < len(p.src) && p.src[p.i] == '}' {
			p.i++
			break
		}
		if !p.consumeDelimiter() {
			return nil, fmt.Errorf("opengauss: unable to parse array: expected %q or a delimiter at offset %d", '}', p.i)
		}
		if p.i < len(p.src) && p.src[p.i] == '}' {
			return nil, fmt.Errorf("opengauss: unable to parse array: empty element at offset %d", p.i)
		}
		if p.i >= len(p.src) {
			return nil, fmt.Errorf("opengauss: unable to parse array: unexpected end of input")
		}
	}

	if nested != nil {
		return append([]int{count}, nested...), nil
	}
	return []int{count}, nil
}

func (p *arrayParser) parseElement() ([]byte, error) {
	if p.i < len(p.src) && p.src[p.i] == '"' {
		p.i++
		// A quoted empty string is an empty element, not NULL.
		element := make([]byte, 0, 8)
		for p.i < len(p.src) {
			switch c := p.src[p.i]; c {
			case '\\':
				p.i++
				if p.i >= len(p.src) {
					return nil, fmt.Errorf("opengauss: unable to parse array: unterminated escape at offset %d", p.i)
				}
			case '"':
				p.i++
				return element, nil
			}
			element = append(element, p.src[p.i])
			p.i++
		}
		return nil, fmt.Errorf("opengauss: unable to parse array: unterminated quoted element")
	}

	start := p.i
	for p.i < len(p.src) && p.src[p.i] != '}' && !p.hasDelimiter() {
		p.i++
	}
	if p.i == start {
		return nil, fmt.Errorf("opengauss: unable to parse array: empty element at offset %d", start)
	}
	if bytes.Equal(p.src[start:p.i], []byte("NULL")) {
		return nil, nil
	}
	return p.src[start:p.i], nil
}

func (p *arrayParser) hasDelimiter() bool {
	return bytes.HasPrefix(p.src[p.i:], p.delimiter)
}

func (p *arrayParser) consumeDelimiter() bool {
	if !p.hasDelimiter() {
		return false
	}
	p.i += len(p.delimiter)
	return true
}

func equalDimensions(a, b []int) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}
