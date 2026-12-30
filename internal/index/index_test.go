package index

import (
	"crypto/sha256"
	"encoding/binary"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/TrNgTien/vfs/internal/embed"
	"github.com/TrNgTien/vfs/internal/parser"
)

// repo creates a git-like repository and an empty data folder.
func repo(t *testing.T, files map[string]string) string {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	t.Setenv("USERPROFILE", os.Getenv("HOME"))
	loadedModel = nil
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	for name, body := range files {
		write(t, root, name, body)
	}
	return root
}

func write(t *testing.T, root, name, body string) {
	t.Helper()
	p := filepath.Join(root, name)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

// checkScan verifies that the index answers exactly like a full scan.
func checkScan(t *testing.T, dir string) []parser.FileResult {
	t.Helper()
	got, err := Scan(dir)
	if err != nil {
		t.Fatal(err)
	}
	want, err := parser.ExtractFromDirDetailed(dir)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("index differs from scan\n got: %+v\nwant: %+v", got, want)
	}
	return got
}

func suggest(t *testing.T, dir, query string) []string {
	t.Helper()
	found, err := Suggest(dir, query, 10)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, s := range found {
		out = append(out, s.Sig.FormatLine(filepath.ToSlash(s.RelPath)))
	}
	return out
}

func TestScanFollowsChanges(t *testing.T) {
	root := repo(t, map[string]string{
		"a.go":            "package a\n\nfunc One() {}\n",
		"sub/b.go":        "package b\n\n// Two adds.\nfunc two() {}\n",
		"sub-x/c.py":      "def three():\n    pass\n",
		"vendor/lib/v.go": "package v\n\nfunc Vendored() {}\n",
		"empty.go":        "package a\n",
	})
	checkScan(t, root)
	checkScan(t, filepath.Join(root, "sub"))
	checkScan(t, filepath.Join(root, "vendor", "lib")) // skipped from the root, but not when asked for
	checkScan(t, root)

	write(t, root, "a.go", "package a\n\nfunc Uno(x int) {}\n\nfunc Extra() {}\n") // edit
	checkScan(t, root)
	if got := suggest(t, root, "one"); len(got) != 0 {
		t.Errorf("suggested code that was removed: %v", got)
	}

	if err := os.Rename(filepath.Join(root, "sub", "b.go"), filepath.Join(root, "sub", "moved.go")); err != nil {
		t.Fatal(err)
	}
	checkScan(t, filepath.Join(root, "sub"))
	if err := os.Remove(filepath.Join(root, "a.go")); err != nil {
		t.Fatal(err)
	}
	checkScan(t, root)

	write(t, root, "sub/moved.go", "package b\n\nfunc broken( {\n") // parse error
	checkScan(t, root)
	write(t, root, "sub/moved.go", "package b\n\nfunc fixed() {}\n")
	checkScan(t, root)
}

func TestScanParsesOnlyChangedContent(t *testing.T) {
	root := repo(t, map[string]string{"a.go": "package a\n\nfunc One() {}\n"})
	checkScan(t, root)
	target, err := openTarget(root)
	if err != nil {
		t.Fatal(err)
	}
	symID := func() (id int64) {
		if err := target.db.QueryRow("SELECT id FROM sym").Scan(&id); err != nil {
			t.Fatal(err)
		}
		return id
	}
	// Mark the row: it survives as long as the file is not parsed again.
	if _, err := target.db.Exec("UPDATE sym SET id = 1000"); err != nil {
		t.Fatal(err)
	}
	later := time.Now().Add(time.Hour)
	if err := os.Chtimes(filepath.Join(root, "a.go"), later, later); err != nil {
		t.Fatal(err)
	}
	checkScan(t, root)
	if symID() != 1000 {
		t.Error("a touched file with the same content was parsed again")
	}
	write(t, root, "a.go", "package a\n\nfunc Two() {}\n")
	checkScan(t, root)
	if symID() == 1000 {
		t.Error("a changed file was not parsed again")
	}
}

// Folders such as "build" are skipped below the searched path, but searching
// from inside one works.
func TestScanFromFolderWithSkippedName(t *testing.T) {
	root := repo(t, map[string]string{"build/a.go": "package a\n\nfunc One() {}\n"})
	t.Chdir(filepath.Join(root, "build"))
	if got := checkScan(t, "."); len(got) != 1 {
		t.Errorf("got %d files, want 1", len(got))
	}
}

func TestScanSymlinkedFolder(t *testing.T) {
	root := repo(t, map[string]string{"a.go": "package a\n\nfunc One() {}\n"})
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(root, link); err != nil {
		t.Skip(err)
	}
	checkScan(t, root)
	checkScan(t, link)
	target, err := openTarget(root)
	if err != nil {
		t.Fatal(err)
	}
	var n int
	if err := target.db.QueryRow("SELECT count(*) FROM file").Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 1 {
		t.Errorf("searching through a link left %d indexed files, want 1", n)
	}
	checkScan(t, link+string(filepath.Separator))
}

func TestScanSeesReplacedFiles(t *testing.T) {
	root := repo(t, map[string]string{
		"a.go":      "package a\n\nfunc Alpha() {}\n",
		"b.go":      "package a\n\nfunc Bravo() {}\n",
		"x/one.go":  "package x\n\nfunc Uno() {}\n",
		"x/two.go":  "package x\n\nfunc Dos() {}\n",
		"secret.go": "package a\n\nfunc Hidden() {}\n",
	})
	link := filepath.Join(root, "link.go")
	if err := os.Symlink(filepath.Join(root, "x", "one.go"), link); err != nil {
		t.Skip(err)
	}
	when := time.Now().Add(-time.Hour)
	for _, f := range []string{"a.go", "b.go", "x/one.go", "x/two.go"} {
		if err := os.Chtimes(filepath.Join(root, f), when, when); err != nil {
			t.Fatal(err)
		}
	}
	checkScan(t, root)

	// Same size and modification time, different content.
	if err := os.Rename(filepath.Join(root, "b.go"), filepath.Join(root, "a.go")); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(link); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(root, "x", "two.go"), link); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(filepath.Join(root, "secret.go"), 0); err != nil {
		t.Fatal(err)
	}
	checkScan(t, root)
}

func TestDamagedAndOutdatedDatabasesAreRebuilt(t *testing.T) {
	root := repo(t, map[string]string{"a.go": "package a\n\nfunc One() {}\n"})
	checkScan(t, root)
	target, err := openTarget(root)
	if err != nil {
		t.Fatal(err)
	}
	reopen := func() {
		opened[target.path].Close()
		delete(opened, target.path)
	}

	if _, err := target.db.Exec("UPDATE sym SET text = 'stale'; PRAGMA user_version = 0"); err != nil {
		t.Fatal(err)
	}
	reopen()
	checkScan(t, root)

	reopen()
	removeDB(target.path)
	if err := os.WriteFile(target.path, []byte(strings.Repeat("not a database ", 500)), 0o600); err != nil {
		t.Fatal(err)
	}
	checkScan(t, root)
}

func TestParallelProcesses(t *testing.T) {
	files := map[string]string{}
	for i := range 30 {
		files[fmt.Sprintf("f%d.go", i)] = fmt.Sprintf("package a\n\nfunc F%d() {}\n", i)
	}
	root := repo(t, files)
	first, err := openTarget(root)
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for i := range 6 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			// A separate handle behaves like a separate process.
			db, err := tryOpen(first.path)
			if err != nil {
				t.Error(err)
				return
			}
			defer db.Close()
			own := *first
			own.db = db
			for j := range 5 {
				p := filepath.Join(root, fmt.Sprintf("f%d.go", i))
				if err := os.WriteFile(p, fmt.Appendf(nil, "package a\n\nfunc F%d_%d() {}\n", i, j), 0o644); err != nil {
					t.Error(err)
				}
				if _, err := own.scan(); err != nil {
					t.Error(err)
				}
			}
		}()
	}
	wg.Wait()
	checkScan(t, root)
	var orphans int
	if err := first.db.QueryRow("SELECT count(*) FROM fts WHERE rowid NOT IN (SELECT id FROM sym)").Scan(&orphans); err != nil {
		t.Fatal(err)
	}
	if orphans != 0 {
		t.Errorf("%d full-text entries without a symbol", orphans)
	}
}

func TestDataIsPrivate(t *testing.T) {
	root := repo(t, map[string]string{"a.go": "package a\n\nfunc One() {}\n"})
	checkScan(t, root)
	target, err := openTarget(root)
	if err != nil {
		t.Fatal(err)
	}
	for path, want := range map[string]os.FileMode{
		filepath.Dir(target.path): 0o700, target.path: 0o600, target.path + "-wal": 0o600,
	} {
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		if got := info.Mode().Perm(); got != want {
			t.Errorf("%s has mode %o, want %o", path, got, want)
		}
	}
}

func TestSuggestFullText(t *testing.T) {
	root := repo(t, map[string]string{
		"pay/bill.go":  "package pay\n\nfunc CreateInvoicePdf(id int) {}\n\n// refund gives money back\nfunc undo() {}\n",
		"copy/bill.go": "package pay\n\nfunc CreateInvoicePdf(id int) {}\n",
		"go.sum.go":    "package x\n\nfunc Sum() {}\n",
	})
	checkScan(t, root)

	got := suggest(t, root, "createPdfInvoice")
	if want := []string{"copy/bill.go:3: func CreateInvoicePdf(id int)"}; !reflect.DeepEqual(got, want) {
		t.Errorf("got %q, want %q (one line per distinct signature)", got, want)
	}
	if got := suggest(t, filepath.Join(root, "pay"), "createPdfInvoice"); !reflect.DeepEqual(got, []string{"bill.go:3: func CreateInvoicePdf(id int)"}) {
		t.Errorf("search in a subfolder: got %q", got)
	}
	if got := suggest(t, root, "refund"); len(got) != 1 {
		t.Errorf("doc comment not searched: got %q", got)
	}
	// One word in three is not enough to be related.
	if got := suggest(t, root, "taxSumKey"); len(got) != 0 {
		t.Errorf("weak match suggested: %q", got)
	}
	for _, q := range []string{"", "  ", `"*'`, "a|b", "NEAR(x y)", "x AND"} {
		if _, err := Suggest(root, q, 10); err != nil {
			t.Errorf("query %q: %v", q, err)
		}
	}
}

func TestSuggestWithVectors(t *testing.T) {
	root := repo(t, map[string]string{
		"a.go": "package a\n\nfunc collect() {}\n",
		"b.go": "package a\n\nfunc refund() {}\n",
	})
	checkScan(t, root)
	if got := suggest(t, root, "pickup"); len(got) != 0 {
		t.Fatalf("without a model: got %q", got)
	}

	// A two-dimensional model where "pickup" and "collect" mean the same.
	header := `{"embeddings":{"dtype":"F16","shape":[2,2],"data_offsets":[0,8]}}`
	weights := append(binary.LittleEndian.AppendUint64(nil, uint64(len(header))), header...)
	for _, v := range []uint16{0x3C00, 0, 0, 0x3C00} {
		weights = binary.LittleEndian.AppendUint16(weights, v)
	}
	dir := filepath.Join(os.Getenv("HOME"), ".vfs", "models", embed.ID)
	write(t, dir, "model.safetensors", string(weights))
	write(t, dir, "tokenizer.json", `{"model":{"vocab":{"pickup":0,"collect":0,"refund":1}}}`)

	want := []string{"a.go:3: func collect()"}
	if got := suggest(t, root, "pickup"); !reflect.DeepEqual(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
	// Vectors follow edits too.
	write(t, root, "a.go", "package a\n\nfunc other() {}\n")
	write(t, root, "c.go", "package a\n\nfunc collect() {}\n")
	checkScan(t, root)
	want = []string{"c.go:3: func collect()"}
	if got := suggest(t, root, "pickup"); !reflect.DeepEqual(got, want) {
		t.Errorf("after an edit: got %q, want %q", got, want)
	}
}

func TestSplitWords(t *testing.T) {
	for in, want := range map[string]string{
		"parseHTTPRequest_v2": "parse HTTP Request v2",
		"loadUserHomePage":    "load User Home Page",
		"ID":                  "ID",
		"giáVé":               "giá Vé",
	} {
		if got := splitWords(in); got != want {
			t.Errorf("splitWords(%q) = %q, want %q", in, got, want)
		}
	}
}

// Users keep their database when they upgrade vfs, so a parser change without
// a new formatVersion would keep serving the old output.
func TestFormatVersionMatchesParserOutput(t *testing.T) {
	const wantVersion, wantHash = 1, "dc74c0b61a93e7d5"

	files, err := filepath.Glob("../parser/*/testdata/*")
	if err != nil || len(files) == 0 {
		t.Fatalf("no samples found: %v", err)
	}
	h := sha256.New()
	for _, f := range files {
		sigs, err := parser.ExtractFromFile(f)
		if err != nil {
			t.Fatal(err)
		}
		fmt.Fprintf(h, "%s %+v\n", filepath.Base(f), sigs)
	}
	got := fmt.Sprintf("%x", h.Sum(nil))[:16]
	if got != wantHash || formatVersion != wantVersion {
		t.Errorf("parser output changed: bump formatVersion in index.go, then set wantVersion and wantHash = %q here", got)
	}
}
