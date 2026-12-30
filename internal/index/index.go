// Package index remembers the symbols of a repository in a local SQLite
// database, so that unchanged files are not parsed again and searches without
// an exact match can be answered with ranked suggestions.
//
// The index is only a cache: it can be deleted at any time, and callers fall
// back to scanning the source when it returns an error.
package index

import (
	"bytes"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/TrNgTien/vfs/internal/parser"
	"github.com/TrNgTien/vfs/internal/parser/sig"
	"modernc.org/sqlite"
	_ "modernc.org/sqlite/vec" // vec_distance_cosine
)

// formatVersion identifies the table layout and the output of the parsers.
// Bump it when either changes: databases with another version are rebuilt.
const formatVersion = 1

const schema = `
DROP TABLE IF EXISTS vec;
DROP TABLE IF EXISTS sym;
DROP TABLE IF EXISTS file;
DROP TABLE IF EXISTS fts;
DROP TABLE IF EXISTS meta;
CREATE TABLE meta (model TEXT NOT NULL);
INSERT INTO meta VALUES ('');
CREATE TABLE file (
	id    INTEGER PRIMARY KEY,
	path  TEXT NOT NULL UNIQUE, -- relative to the repository root, with slashes
	mtime INTEGER NOT NULL,
	size  INTEGER NOT NULL,
	ctime INTEGER NOT NULL,
	inode INTEGER NOT NULL,
	hash  BLOB NOT NULL,
	lines INTEGER NOT NULL
);
CREATE TABLE sym (
	id          INTEGER PRIMARY KEY,
	file        INTEGER NOT NULL REFERENCES file(id) ON DELETE CASCADE,
	line        INTEGER NOT NULL,
	name        TEXT NOT NULL,
	text        TEXT NOT NULL,
	doc         TEXT NOT NULL,
	search_only INTEGER NOT NULL
);
CREATE INDEX sym_file ON sym(file);
-- Kept apart from sym so that listing symbols does not read the vectors.
CREATE TABLE vec (
	id INTEGER PRIMARY KEY REFERENCES sym(id) ON DELETE CASCADE,
	e  BLOB -- NULL when the model knows none of the words
);
CREATE VIRTUAL TABLE fts USING fts5(name, text, doc,
	content='', contentless_delete=1, tokenize='porter unicode61');
`

// Dir returns the folder where vfs keeps its data (~/.vfs).
func Dir() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".vfs"), nil
}

var (
	openMu sync.Mutex
	opened = map[string]*sql.DB{} // by database path, for the long-running MCP server
)

// target is a directory inside an indexed repository.
type target struct {
	db   *sql.DB
	path string // of the database
	dir  string // as given by the caller: which folders are skipped depends on it
	sub  string // dir relative to the repository root with a trailing slash, "" for the root
}

func openTarget(dir string) (*target, error) {
	real, err := filepath.Abs(dir)
	if err != nil {
		return nil, err
	}
	if real, err = filepath.EvalSymlinks(real); err != nil {
		return nil, err
	}
	root := repoRoot(real)
	sub, err := filepath.Rel(root, real)
	if err != nil {
		return nil, err
	}
	if sub = filepath.ToSlash(sub) + "/"; sub == "./" {
		sub = ""
	}

	data, err := Dir()
	if err != nil {
		return nil, err
	}
	// ponytail: databases of deleted repositories are never removed. Add a
	// cleanup by age if ~/.vfs/index grows too large.
	sum := sha256.Sum256([]byte(root))
	path := filepath.Join(data, "index", hex.EncodeToString(sum[:8])+".db")

	openMu.Lock()
	defer openMu.Unlock()
	db := opened[path]
	if db == nil {
		if db, err = openDB(path); err != nil {
			return nil, err
		}
		opened[path] = db
	}
	return &target{db: db, path: path, dir: dir, sub: sub}, nil
}

// discardIfCorrupt deletes a damaged database, so that the next call builds a
// new one, and returns err unchanged.
func (t *target) discardIfCorrupt(err error) error {
	if isCorrupt(err) {
		openMu.Lock()
		defer openMu.Unlock()
		if opened[t.path] == t.db {
			delete(opened, t.path)
			t.db.Close()
			removeDB(t.path)
		}
	}
	return err
}

// repoRoot returns the closest parent holding a .git entry, or dir itself, so
// that searches in different folders of a repository share one database.
func repoRoot(dir string) string {
	for d := dir; ; {
		if _, err := os.Stat(filepath.Join(d, ".git")); err == nil {
			return d
		}
		parent := filepath.Dir(d)
		if parent == d {
			return dir
		}
		d = parent
	}
}

func openDB(path string) (*sql.DB, error) {
	db, err := tryOpen(path)
	if !isCorrupt(err) {
		return db, err
	}
	removeDB(path)
	return tryOpen(path)
}

func removeDB(path string) {
	for _, suffix := range []string{"", "-wal", "-shm"} {
		os.Remove(path + suffix)
	}
}

func tryOpen(path string) (*sql.DB, error) {
	// Signatures of private code are stored here: keep them to this user.
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	f.Close()

	p := filepath.ToSlash(path)
	if !strings.HasPrefix(p, "/") {
		p = "/" + p // C:/... on Windows
	}
	dsn := url.URL{Scheme: "file", Path: p, RawQuery: "_txlock=immediate" +
		"&_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)" +
		"&_pragma=synchronous(NORMAL)&_pragma=foreign_keys(1)"}
	db, err := sql.Open("sqlite", dsn.String())
	if err != nil {
		return nil, err
	}
	if err := migrate(db); err != nil {
		db.Close()
		return nil, err
	}
	return db, nil
}

func migrate(db *sql.DB) error {
	var version int
	if err := db.QueryRow("PRAGMA user_version").Scan(&version); err != nil {
		return err
	}
	if version == formatVersion {
		return nil
	}
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	// Another process may have done it while this one waited for the lock.
	if err := tx.QueryRow("PRAGMA user_version").Scan(&version); err != nil {
		return err
	}
	if version == formatVersion {
		return nil
	}
	if _, err := tx.Exec(schema + fmt.Sprintf("PRAGMA user_version = %d;", formatVersion)); err != nil {
		return err
	}
	return tx.Commit()
}

func isCorrupt(err error) bool {
	const sqliteCorrupt, sqliteNotADB = 11, 26
	var e *sqlite.Error
	if !errors.As(err, &e) {
		return false
	}
	code := e.Code() & 0xff
	return code == sqliteCorrupt || code == sqliteNotADB
}

// source is a source file found on disk.
type source struct {
	path, rel, key string // absolute, relative to the target, relative to the root
	stat           fileStat
	ext            *parser.Extractor
}

// fileStat tells whether a file may have changed without reading it.
type fileStat struct{ mtime, size, ctime, inode int64 }

// Scan returns the same results as parser.ExtractFromDirDetailed, but parses
// only the files that changed since the last call.
func Scan(dir string) ([]parser.FileResult, error) {
	t, err := openTarget(dir)
	if err != nil {
		return nil, err
	}
	results, err := t.scan()
	return results, t.discardIfCorrupt(err)
}

func (t *target) scan() ([]parser.FileResult, error) {
	var sources []source
	err := parser.WalkSources(t.dir, func(path, rel string, d fs.DirEntry, ext *parser.Extractor) {
		// Stat follows symlinks, like reading the file does.
		info, err := os.Stat(path)
		if err != nil {
			parser.WarnFunc(path, err)
			return
		}
		stat := fileStat{mtime: info.ModTime().UnixNano(), size: info.Size()}
		stat.ctime, stat.inode = changeID(info)
		sources = append(sources, source{
			path: path, rel: rel, key: t.sub + filepath.ToSlash(rel), stat: stat, ext: ext,
		})
	})
	if err != nil || len(sources) == 0 {
		// Nothing found may also mean that dir is a link or has a skipped name,
		// so entries stored for the real folder are left alone.
		return nil, err
	}

	if err := t.refresh(sources); err != nil {
		return nil, fmt.Errorf("updating index: %w", err)
	}
	return t.load(sources)
}

// under returns a condition on file.path, and its arguments, selecting the
// files below the target.
func (t *target) under() (string, []any) {
	if t.sub == "" {
		return "1", nil
	}
	// '0' is the character after '/', which makes this a range on the index.
	return "file.path >= ? AND file.path < ?", []any{t.sub, strings.TrimSuffix(t.sub, "/") + "0"}
}

type fileState struct {
	id   int64
	stat fileStat
	hash []byte
}

func (t *target) refresh(sources []source) error {
	cond, args := t.under()
	rows, err := t.db.Query("SELECT id, path, mtime, size, ctime, inode, hash FROM file WHERE "+cond, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	known := map[string]fileState{}
	for rows.Next() {
		var path string
		var f fileState
		if err := rows.Scan(&f.id, &path, &f.stat.mtime, &f.stat.size, &f.stat.ctime, &f.stat.inode, &f.hash); err != nil {
			return err
		}
		known[path] = f
	}
	if err := rows.Err(); err != nil {
		return err
	}

	// Read and parse before taking the write lock.
	type update struct {
		source
		id    int64 // set when the content is the same
		hash  []byte
		lines int
		sigs  []sig.Sig
	}
	var updates []update
	for _, s := range sources {
		old, ok := known[s.key]
		delete(known, s.key)
		// Without an inode, a replaced file can look unchanged: read it to be sure.
		if ok && s.stat.inode != 0 && old.stat == s.stat {
			continue
		}
		raw, err := os.ReadFile(s.path)
		if err != nil {
			parser.WarnFunc(s.path, err)
			if ok {
				known[s.key] = old // unreadable now: forget it, as a scan would
			}
			continue
		}
		sum := sha256.Sum256(raw)
		u := update{source: s, hash: sum[:], lines: bytes.Count(raw, []byte{'\n'})}
		u.stat.size = int64(len(raw))
		if ok && bytes.Equal(old.hash, u.hash) {
			if old.stat == u.stat {
				continue
			}
			u.id = old.id
		} else if u.sigs, err = s.ext.Extract(s.path, raw); err != nil {
			// Stored without symbols, so it is not parsed again until it changes.
			parser.WarnFunc(s.path, err)
			u.sigs = nil
		}
		updates = append(updates, u)
	}
	if len(updates) == 0 && len(known) == 0 {
		return nil
	}

	tx, err := t.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()

	for path := range known {
		if err := forget(tx, path); err != nil {
			return err
		}
	}
	addSym, err := tx.Prepare("INSERT INTO sym (file, line, name, text, doc, search_only) VALUES (?, ?, ?, ?, ?, ?)")
	if err != nil {
		return err
	}
	defer addSym.Close()
	addFTS, err := tx.Prepare("INSERT INTO fts (rowid, name, text, doc) VALUES (?, ?, ?, ?)")
	if err != nil {
		return err
	}
	defer addFTS.Close()

	for _, u := range updates {
		if u.id != 0 {
			// The hash guards against another process having replaced the row.
			if _, err := tx.Exec("UPDATE file SET mtime = ?, size = ?, ctime = ?, inode = ? WHERE id = ? AND hash = ?",
				u.stat.mtime, u.stat.size, u.stat.ctime, u.stat.inode, u.id, u.hash); err != nil {
				return err
			}
			continue
		}
		if err := forget(tx, u.key); err != nil {
			return err
		}
		res, err := tx.Exec("INSERT INTO file (path, mtime, size, ctime, inode, hash, lines) VALUES (?, ?, ?, ?, ?, ?, ?)",
			u.key, u.stat.mtime, u.stat.size, u.stat.ctime, u.stat.inode, u.hash, u.lines)
		if err != nil {
			return err
		}
		file, err := res.LastInsertId()
		if err != nil {
			return err
		}
		for _, s := range u.sigs {
			res, err := addSym.Exec(file, s.Line, s.Name, s.Text, s.Doc, s.SearchOnly)
			if err != nil {
				return err
			}
			id, err := res.LastInsertId()
			if err != nil {
				return err
			}
			if _, err := addFTS.Exec(id, splitWords(s.Name), splitWords(s.Text), s.Doc); err != nil {
				return err
			}
		}
	}
	return tx.Commit()
}

func forget(tx *sql.Tx, path string) error {
	if _, err := tx.Exec("DELETE FROM fts WHERE rowid IN (SELECT sym.id FROM sym JOIN file ON file.id = sym.file WHERE file.path = ?)", path); err != nil {
		return err
	}
	_, err := tx.Exec("DELETE FROM file WHERE path = ?", path)
	return err
}

// load returns the stored symbols of sources, in the same order.
func (t *target) load(sources []source) ([]parser.FileResult, error) {
	cond, args := t.under()
	rows, err := t.db.Query(`SELECT file.path, file.size, file.lines, sym.line, sym.name, sym.text, sym.doc, sym.search_only
		FROM file JOIN sym ON sym.file = file.id WHERE `+cond+" ORDER BY sym.id", args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	byPath := map[string]*parser.FileResult{}
	for rows.Next() {
		var path string
		var r parser.FileResult
		var s sig.Sig
		if err := rows.Scan(&path, &r.RawBytes, &r.RawLines, &s.Line, &s.Name, &s.Text, &s.Doc, &s.SearchOnly); err != nil {
			return nil, err
		}
		if byPath[path] == nil {
			byPath[path] = &r
		}
		byPath[path].Sigs = append(byPath[path].Sigs, s)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	var results []parser.FileResult
	for _, s := range sources {
		if r := byPath[s.key]; r != nil {
			r.RelPath = s.rel
			results = append(results, *r)
		}
	}
	return results, nil
}
