package opengauss

import "testing"

func TestExportedQuoteHelpers(t *testing.T) {
	if got, want := QuoteIdentifier(`a"b`), `"a""b"`; got != want {
		t.Errorf("QuoteIdentifier = %s, want %s", got, want)
	}
	if got, want := QuoteLiteral(`a'b\c`), `E'a''b\\c'`; got != want {
		t.Errorf("QuoteLiteral = %s, want %s", got, want)
	}
}
