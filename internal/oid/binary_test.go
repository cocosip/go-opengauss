package oid

import (
	"bytes"
	"testing"
)

func TestDecodeBinary(t *testing.T) {
	tests := []struct {
		name   string
		oid    int32
		data   []byte
		want   any
		wantOK bool
	}{
		{"int2", Int2, []byte{0xff, 0xfe}, int64(-2), true},
		{"int4", Int4, []byte{0xff, 0xff, 0xff, 0xfd}, int64(-3), true},
		{"int8", Int8, []byte{0, 0, 0, 0, 0, 0, 0, 7}, int64(7), true},
		{"bytea", Bytea, []byte{0x00, 0xff}, []byte{0x00, 0xff}, true},
		{"uuid", UUID, []byte{
			0xa0, 0xee, 0xbc, 0x99, 0x9c, 0x0b, 0x4e, 0xf8,
			0xbb, 0x6d, 0x6b, 0xb9, 0xbd, 0x38, 0x0a, 0x11,
		}, "a0eebc99-9c0b-4ef8-bb6d-6bb9bd380a11", true},
		{"short int4", Int4, []byte{1}, nil, false},
		{"unsupported", Text, []byte("x"), nil, false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := DecodeBinary(tc.oid, tc.data)
			if tc.wantOK {
				if err != nil {
					t.Fatalf("DecodeBinary: %v", err)
				}
				switch want := tc.want.(type) {
				case []byte:
					if !bytes.Equal(got.([]byte), want) {
						t.Fatalf("DecodeBinary = %#v, want %#v", got, want)
					}
				default:
					if got != tc.want {
						t.Fatalf("DecodeBinary = %#v, want %#v", got, tc.want)
					}
				}
				return
			}
			if err == nil {
				t.Fatalf("DecodeBinary = %#v, want an error", got)
			}
		})
	}
}

func TestBinaryResultSupported(t *testing.T) {
	for _, typeOID := range []int32{Int2, Int4, Int8, Bytea, UUID} {
		if !BinaryResultSupported(typeOID) {
			t.Errorf("BinaryResultSupported(%d) = false, want true", typeOID)
		}
	}
	if BinaryResultSupported(Text) {
		t.Error("BinaryResultSupported(Text) = true, want false")
	}
}
