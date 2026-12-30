package tsparser

import (
	"os"
	"reflect"
	"testing"

	"github.com/TrNgTien/vfs/internal/parser/sig"
)

func TestExtractSymbols(t *testing.T) {
	src, err := os.ReadFile("testdata/sample.ts")
	if err != nil {
		t.Fatal(err)
	}
	got, err := ExtractSymbols("testdata/sample.ts", src, LangTS)
	if err != nil {
		t.Fatal(err)
	}
	want := []sig.Sig{
		{Line: 3, Text: "const API_KEY", Name: "API_KEY", SearchOnly: true},
		{Line: 6, Text: "function verifyPassword(user: User, password: string): boolean", Name: "verifyPassword", Doc: "Checks the password of a user.", SearchOnly: true},
		{Line: 10, Text: "const loadPage = async (req: Request) => { ... }", Name: "loadPage", SearchOnly: true},
		{Line: 14, Text: "export const createPage = (req: Request) => { ... }", Name: "createPage"},
		{Line: 19, Text: "export class PageClient extends Client { ... }", Name: "PageClient", Doc: "Talks to the page service."},
		{Line: 21, Text: "PageClient: async cancel(id: string): Promise<void> { ... }", Name: "cancel", Doc: "Cancels a request.", SearchOnly: true},
		{Line: 26, Text: "interface PageState { ... }", Name: "PageState", SearchOnly: true},
		{Line: 30, Text: "export function main()", Name: "main"},
		{Line: 32, Text: "exports.legacyHandler = function (req, res) { ... }", Name: "legacyHandler", SearchOnly: true},
		{Line: 36, Text: "const sign = (body: string, { salt }: Options) => { ... }", Name: "sign", SearchOnly: true},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got:\n%+v\nwant:\n%+v", got, want)
	}
}
