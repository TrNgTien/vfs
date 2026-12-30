package main

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/TrNgTien/vfs/internal/parser"
	"github.com/TrNgTien/vfs/internal/parser/sig"
)

func TestSearchLines(t *testing.T) {
	results := []parser.FileResult{{RelPath: "handlers/page.go", Sigs: []sig.Sig{
		{Line: 1, Text: "func pageHelper()", SearchOnly: true},
		{Line: 2, Text: "func GetPage()"},
		{Line: 3, Text: "func Stop()"},
	}}}
	get, stop, helper := "handlers/page.go:2: func GetPage()", "handlers/page.go:3: func Stop()", "handlers/page.go:1: func pageHelper()"
	for pattern, want := range map[string][]string{
		"":         {get, stop},         // a listing has exported symbols only
		"GETPAGE":  {get},               // case-insensitive
		"helper":   {helper},            // non-exported symbols are found by name
		"handlers": {get, stop},         // a path match does not add non-exported ones
		"page":     {get, stop, helper}, // exported first
		"nope":     nil,
	} {
		if got := searchLines(results, pattern); !reflect.DeepEqual(got, want) {
			t.Errorf("searchLines(%q) = %q, want %q", pattern, got, want)
		}
	}
}

func TestSuggestionsNeedAnUpToDateIndex(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "a.go"), []byte("package a\n\nfunc CreateInvoice() {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	setHome := func(p string) {
		t.Setenv("HOME", p)
		t.Setenv("USERPROFILE", p)
	}

	// No usable data folder: results come from a plain scan.
	blocked := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(blocked, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	setHome(blocked)
	results, canSuggest, err := scanDir(dir)
	if err != nil || len(results) != 1 || canSuggest {
		t.Errorf("fallback: got %d results, canSuggest %v, error %v", len(results), canSuggest, err)
	}

	setHome(t.TempDir())
	results, canSuggest, err = scanDir(dir)
	if err != nil || len(results) != 1 || !canSuggest {
		t.Fatalf("index: got %d results, canSuggest %v, error %v", len(results), canSuggest, err)
	}
	got := suggestLines([]string{dir}, "invoiceCreate")
	if len(got) != 2 || !strings.HasPrefix(got[0], "# no exact match") || got[1] != "a.go:3: func CreateInvoice()" {
		t.Errorf("got %q", got)
	}
}
