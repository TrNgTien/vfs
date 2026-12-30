package parser

import (
	"bytes"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/TrNgTien/vfs/internal/parser/sig"
)

var skipDirs = map[string]bool{
	"vendor":       true,
	"node_modules": true,
	".git":         true,
	"testdata":     true,
	"dist":         true,
	"build":        true,
	".next":        true,
	"__pycache__":  true,
	".venv":        true,
	"venv":         true,
	".tox":         true,
	".terraform":   true,
	"target":       true,
	".dart_tool":   true,
	".pub-cache":   true,
}

// ExtractFromFile parses a single file and returns its signatures,
// including SearchOnly ones.
// Parse errors are logged as warnings and the file is skipped (returns nil, nil).
func ExtractFromFile(filePath string) ([]sig.Sig, error) {
	name := filepath.Base(filePath)
	ext := FindExtractor(name)
	if ext == nil {
		return nil, nil
	}

	src, err := os.ReadFile(filePath)
	if err != nil {
		WarnFunc(filePath, err)
		return nil, nil
	}

	sigs, err := ext.Extract(filePath, src)
	if err != nil {
		WarnFunc(filePath, err)
		return nil, nil
	}
	return sigs, nil
}

// ExtractFromDir recursively walks root and returns formatted exported signature lines.
func ExtractFromDir(root string) ([]string, error) {
	results, err := ExtractFromDirDetailed(root)
	if err != nil {
		return nil, err
	}
	var all []string
	for _, r := range Exported(results) {
		for _, s := range r.Sigs {
			all = append(all, s.FormatLine(r.RelPath))
		}
	}
	return all, nil
}

// WarnFunc is called when a file is skipped due to a read or parse error.
// Defaults to printing to stderr. Override in tests.
var WarnFunc = func(path string, err error) {
	fmt.Fprintf(os.Stderr, "vfs: warning: %s: %v (skipped)\n", path, err)
}

// gitIgnored returns the files and folders below root that git ignores, as
// slash-separated paths relative to root. It returns nil when root is not in a
// git repository, when git is not installed, and when root itself is ignored:
// then the caller asked for that folder.
func gitIgnored(root string) map[string]bool {
	// core.fsmonitor can name a program to run: never take it from the repository.
	out, err := exec.Command("git", "-c", "core.fsmonitor=false", "-C", root, "ls-files",
		"--others", "--ignored", "--exclude-standard", "--directory", "-z").Output()
	if err != nil {
		return nil
	}
	ignored := map[string]bool{}
	for _, p := range strings.Split(string(out), "\x00") {
		if p == "./" {
			return nil
		}
		ignored[strings.TrimSuffix(p, "/")] = true
	}
	return ignored
}

// WalkSources calls fn for every parseable source file under root that git does
// not ignore, in lexical order, with its path relative to root.
func WalkSources(root string, fn func(path, rel string, d fs.DirEntry, ext *Extractor)) error {
	ignored := gitIgnored(root)
	return filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			WarnFunc(path, err)
			return nil
		}

		rel, _ := filepath.Rel(root, path)
		skip := ignored[filepath.ToSlash(rel)]
		if d.IsDir() {
			if skip || skipDirs[d.Name()] {
				return filepath.SkipDir
			}
			return nil
		}

		ext := FindExtractor(d.Name())
		if skip || ext == nil {
			return nil
		}

		if rel == "" {
			rel = path
		}
		fn(path, rel, d, ext)
		return nil
	})
}

// ExtractFromDirDetailed returns per-file results with raw source sizes,
// including SearchOnly symbols. Parse errors are logged as warnings; the
// offending file is skipped.
func ExtractFromDirDetailed(root string) ([]FileResult, error) {
	var results []FileResult

	err := WalkSources(root, func(path, rel string, _ fs.DirEntry, ext *Extractor) {
		raw, readErr := os.ReadFile(path)
		if readErr != nil {
			WarnFunc(path, readErr)
			return
		}

		sigs, parseErr := ext.Extract(path, raw)
		if parseErr != nil {
			WarnFunc(path, parseErr)
			return
		}
		if len(sigs) == 0 {
			return
		}

		results = append(results, FileResult{
			RelPath:  rel,
			Sigs:     sigs,
			RawBytes: int64(len(raw)),
			RawLines: bytes.Count(raw, []byte{'\n'}),
		})
	})

	return results, err
}

// CountSourceFiles counts all parseable source files under root.
func CountSourceFiles(root string) int {
	count := 0
	countWalk(root, &count)
	return count
}

func countWalk(dir string, count *int) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	for _, e := range entries {
		if e.IsDir() {
			if skipDirs[e.Name()] {
				continue
			}
			countWalk(filepath.Join(dir, e.Name()), count)
			continue
		}
		if FindExtractor(e.Name()) != nil {
			*count++
		}
	}
}
