package opengauss

import (
	"reflect"
	"testing"

	"github.com/cocosip/go-opengauss/internal/oid"
)

func TestStmtResultFormats(t *testing.T) {
	columns := []column{
		{name: "id", oid: oid.Int4},
		{name: "label", oid: oid.Text},
		{name: "raw", oid: oid.Bytea},
	}
	conn := &conn{config: &Config{PreparedBinaryResults: true}}
	stmt := &stmt{conn: conn, columns: columns}
	if got, want := stmt.resultFormats(), []int16{1, 0, 1}; !reflect.DeepEqual(got, want) {
		t.Errorf("resultFormats = %v, want %v", got, want)
	}
	conn.config.PreparedBinaryResults = false
	if got := stmt.resultFormats(); got != nil {
		t.Errorf("resultFormats with option off = %v, want nil", got)
	}
	conn.config.PreparedBinaryResults = true
	stmt.columns = []column{{name: "label", oid: oid.Text}}
	if got := stmt.resultFormats(); got != nil {
		t.Errorf("resultFormats with only text = %v, want nil", got)
	}
}
