package parser

import (
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"testing"
)

func TestWalkSourcesSkipsGitIgnored(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip(err)
	}
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	root := t.TempDir()
	for name, body := range map[string]string{
		".gitignore":           "env/\n.copies/\n*.local.go\n",
		"a.go":                 "",
		"a.local.go":           "",
		"tracked.local.go":     "", // ignored by pattern, but committed
		"env/lib/x.py":         "",
		"sub/.copies/w/a.go":   "",
		"sub/b.go":             "",
		"sub/env.go":           "",
		"new/not_added_yet.go": "",
	} {
		p := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	check := func(when, dir string, want ...string) {
		t.Helper()
		var got []string
		if err := WalkSources(filepath.Join(root, dir), func(_, rel string, _ fs.DirEntry, _ *Extractor) {
			got = append(got, filepath.ToSlash(rel))
		}); err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("%s: got %q, want %q", when, got, want)
		}
	}

	check("not a repository", "", "a.go", "a.local.go", "env/lib/x.py", "new/not_added_yet.go",
		"sub/.copies/w/a.go", "sub/b.go", "sub/env.go", "tracked.local.go")

	for _, args := range [][]string{{"init", "-q"}, {"add", "-f", "a.go", "tracked.local.go", "sub/b.go"}} {
		if out, err := exec.Command("git", append([]string{"-C", root}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	check("repository", "", "a.go", "new/not_added_yet.go", "sub/b.go", "sub/env.go", "tracked.local.go")
	check("subfolder", "sub", "b.go", "env.go")
	check("ignored folder asked for", "env", "lib/x.py")
	check("inside an ignored folder", "sub/.copies/w", "a.go")
}
