package goparser

import (
	"os"
	"reflect"
	"testing"

	"github.com/TrNgTien/vfs/internal/parser/sig"
)

func TestExtractSymbols(t *testing.T) {
	src, err := os.ReadFile("testdata/sample.go")
	if err != nil {
		t.Fatal(err)
	}
	got, err := ExtractSymbols("testdata/sample.go", src)
	if err != nil {
		t.Fatal(err)
	}
	want := []sig.Sig{
		{Line: 6, Text: "var ErrMissing", Name: "ErrMissing", Doc: "ErrMissing is returned when nothing matches.", SearchOnly: true},
		{Line: 11, Text: "type Color int", Name: "Color", Doc: "Color is a display color."},
		{Line: 15, Text: "const ColorRed Color", Name: "ColorRed", Doc: "ColorRed is the default.", SearchOnly: true},
		{Line: 16, Text: "const colorBlue", Name: "colorBlue", SearchOnly: true},
		{Line: 17, Text: "const apiKey", Name: "apiKey", SearchOnly: true},
		{Line: 20, Text: "type Store[K comparable, V any] struct { ... }", Name: "Store"},
		{Line: 24, Text: "type reader interface { ... }", Name: "reader", SearchOnly: true},
		{Line: 26, Text: "type Alias = Store[string, int]", Name: "Alias"},
		{Line: 30, Text: "func (s *Store[K, V]) Get(key K) (V, error)", Name: "Get", Doc: "Get returns the stored value."},
		{Line: 34, Text: "func mixColor(\n\tbase float64,\n) float64", Name: "mixColor", SearchOnly: true},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got:\n%+v\nwant:\n%+v", got, want)
	}
}
