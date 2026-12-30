package pyparser

import (
	"os"
	"reflect"
	"testing"

	"github.com/TrNgTien/vfs/internal/parser/sig"
)

func TestExtractSymbols(t *testing.T) {
	src, err := os.ReadFile("testdata/sample.py")
	if err != nil {
		t.Fatal(err)
	}
	got, err := ExtractSymbols("testdata/sample.py", src)
	if err != nil {
		t.Fatal(err)
	}
	want := []sig.Sig{
		{Line: 3, Text: "MAX_RETRIES = 3", Name: "MAX_RETRIES"},
		{Line: 4, Text: "_CACHE = ...", Name: "_CACHE", SearchOnly: true},
		{Line: 7, Text: "@retry(times=2) def fetch(url: str) -> bytes", Name: "fetch", Doc: "Fetches a page."},
		{Line: 16, Text: "async def _parse_header(raw)", Name: "_parse_header", SearchOnly: true},
		{Line: 20, Text: "class Client(Base)", Name: "Client", Doc: "Talks to the page service."},
		{Line: 23, Text: "def Client.__init__(self, url)", Name: "__init__", SearchOnly: true},
		{Line: 26, Text: "@property def Client.name(self) -> str", Name: "name", SearchOnly: true},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got:\n%+v\nwant:\n%+v", got, want)
	}
}
