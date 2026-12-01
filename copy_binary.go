package opengauss

import (
	"bytes"
	"database/sql/driver"
	"encoding/binary"
	"errors"
	"fmt"
	"math"
)

// copyBinarySignature starts every COPY ... TO STDOUT binary stream.
var copyBinarySignature = []byte("PGCOPY\n\xff\r\n\x00")

// copyBinaryHeaderLen is the signature, the flags and the extension length.
const copyBinaryHeaderLen = 11 + 4 + 4

// copyBinaryHeader builds the header that starts a binary COPY stream: the
// PGCOPY signature, a zero flags word and an empty extension area.
func copyBinaryHeader() []byte {
	buf := append([]byte(nil), copyBinarySignature...)
	buf = binary.BigEndian.AppendUint32(buf, 0)
	buf = binary.BigEndian.AppendUint32(buf, 0)
	return buf
}

// copyBinaryTrailer ends the tuples of a binary COPY stream. A field count of
// -1 is the trailer; the stream then ends with CopyDone.
func copyBinaryTrailer() []byte {
	return binary.BigEndian.AppendUint16(nil, 0xffff)
}

// appendCopyBinaryTuple renders one binary COPY tuple: a field count, then each
// field as a length-prefixed value with -1 for NULL. The COPY protocol carries
// no type OIDs, so a value must already be the field's binary representation as
// []byte or string; the driver cannot encode a Go int or float without guessing
// the column's SQL type.
func appendCopyBinaryTuple(dest []byte, args []driver.NamedValue) ([]byte, error) {
	if len(args) > math.MaxInt16 {
		return nil, fmt.Errorf("opengauss: a COPY binary row has %d fields, more than the protocol allows", len(args))
	}
	dest = binary.BigEndian.AppendUint16(dest, uint16(len(args)))
	for i, arg := range args {
		if arg.Value == nil {
			dest = binary.BigEndian.AppendUint32(dest, 0xffffffff)
			continue
		}
		var data []byte
		switch value := arg.Value.(type) {
		case []byte:
			data = value
		case string:
			data = []byte(value)
		default:
			return nil, fmt.Errorf("opengauss: COPY column %d: binary format needs the field's raw bytes as []byte or string, got %T", i+1, arg.Value)
		}
		if len(data) > math.MaxInt32 {
			return nil, fmt.Errorf("opengauss: COPY column %d is too large for a binary field: %d bytes", i+1, len(data))
		}
		dest = binary.BigEndian.AppendUint32(dest, uint32(len(data)))
		dest = append(dest, data...)
	}
	return dest, nil
}

// consumeCopyBinaryHeader reports the size of the stream header, whose flags
// must be zero and whose extension area is skipped. ok is false when the buffer
// does not hold the whole header yet.
func consumeCopyBinaryHeader(buf []byte) (consumed int, ok bool, err error) {
	if len(buf) < copyBinaryHeaderLen {
		return 0, false, nil
	}
	if !bytes.Equal(buf[:len(copyBinarySignature)], copyBinarySignature) {
		return 0, false, errors.New("opengauss: the COPY ... TO STDOUT binary stream has an unknown signature")
	}
	flags := int32(binary.BigEndian.Uint32(buf[len(copyBinarySignature):]))
	if flags != 0 {
		return 0, false, fmt.Errorf("opengauss: the COPY ... TO STDOUT binary stream sets unsupported flags %#x", uint32(flags))
	}
	extension := int32(binary.BigEndian.Uint32(buf[len(copyBinarySignature)+4:]))
	if extension < 0 {
		return 0, false, errors.New("opengauss: the COPY ... TO STDOUT binary stream has a negative header length")
	}
	total := copyBinaryHeaderLen + int(extension)
	if len(buf) < total {
		return 0, false, nil
	}
	return total, true, nil
}

// parseCopyBinaryTuple reads one tuple: a field count, then every field as a
// length-prefixed value with -1 for NULL. A field count of -1 is the trailer,
// which is reported through ended. ok is false when the buffer does not hold a
// whole tuple yet; the length prefixes are walked first, so a partial tuple
// allocates nothing before the next frame arrives.
func parseCopyBinaryTuple(buf []byte, columns int) (fields []copyField, consumed int, ended bool, ok bool, err error) {
	if len(buf) < 2 {
		return nil, 0, false, false, nil
	}
	count := int16(binary.BigEndian.Uint16(buf[:2]))
	if count == -1 {
		return nil, 2, true, true, nil
	}
	if count < 0 {
		return nil, 0, false, false, fmt.Errorf("opengauss: the COPY ... TO STDOUT binary stream has an invalid field count %d", count)
	}
	if int(count) != columns {
		return nil, 0, false, false, fmt.Errorf("opengauss: a COPY ... TO STDOUT binary row has %d fields but the stream announced %d columns", count, columns)
	}
	i := 2
	for field := 0; field < int(count); field++ {
		if len(buf)-i < 4 {
			return nil, 0, false, false, nil
		}
		length := int32(binary.BigEndian.Uint32(buf[i:]))
		i += 4
		if length == -1 {
			continue
		}
		if length < 0 {
			return nil, 0, false, false, fmt.Errorf("opengauss: the COPY ... TO STDOUT binary stream has an invalid field length %d", length)
		}
		if int64(length) > int64(len(buf)-i) {
			return nil, 0, false, false, nil
		}
		i += int(length)
	}
	// The whole tuple is present, so the fields can point into the buffer.
	fields = make([]copyField, int(count))
	i = 2
	for field := 0; field < int(count); field++ {
		length := int32(binary.BigEndian.Uint32(buf[i:]))
		i += 4
		if length == -1 {
			fields[field] = copyField{null: true}
			continue
		}
		fields[field] = copyField{value: buf[i : i+int(length)]}
		i += int(length)
	}
	return fields, i, false, true, nil
}
