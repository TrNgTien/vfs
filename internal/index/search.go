package index

import (
	"database/sql"
	"encoding/binary"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"unicode"

	"github.com/TrNgTien/vfs/internal/embed"
	"github.com/TrNgTien/vfs/internal/parser/sig"
)

const (
	// candidates is how many results each ranking contributes.
	candidates = 50
	// rrfK damps the weight of the top ranks in reciprocal rank fusion; 60 is
	// the value commonly used.
	rrfK = 60
	// minSimilarity drops vector matches that are only the least bad ones.
	minSimilarity = 0.35
)

// Suggestion is a symbol related to a query that matched nothing exactly.
type Suggestion struct {
	RelPath string // relative to the searched directory
	Sig     sig.Sig
	Score   float64
}

// Suggest ranks the symbols below dir by how well they relate to query, best
// first. It uses the state left by the last Scan of dir, so call it only after
// one that returned symbols. Full-text matches are
// fused with vector matches when the embedding model has been downloaded.
func Suggest(dir, query string, limit int) ([]Suggestion, error) {
	terms := strings.Fields(strings.ToLower(splitWords(query)))
	if len(terms) == 0 {
		return nil, nil
	}
	t, err := openTarget(dir)
	if err != nil {
		return nil, err
	}

	found := map[int64]*Suggestion{}
	add := func(ids []int64) {
		for rank, id := range ids {
			if found[id] == nil {
				found[id] = &Suggestion{}
			}
			found[id].Score += 1 / float64(rrfK+rank+1)
		}
	}
	byText, err := t.matchText(terms)
	if err != nil {
		return nil, fmt.Errorf("full-text search: %w", err)
	}
	add(byText)
	if m := model(); m != nil {
		byVector, err := t.matchVector(m, strings.Join(terms, " "))
		if err != nil {
			return nil, fmt.Errorf("vector search: %w", err)
		}
		add(byVector)
	}

	all := make([]Suggestion, 0, len(found))
	for id, s := range found {
		var path string
		err := t.db.QueryRow(`SELECT file.path, sym.line, sym.name, sym.text, sym.doc, sym.search_only
			FROM sym JOIN file ON file.id = sym.file WHERE sym.id = ?`, id).
			Scan(&path, &s.Sig.Line, &s.Sig.Name, &s.Sig.Text, &s.Sig.Doc, &s.Sig.SearchOnly)
		if err == sql.ErrNoRows {
			continue // replaced by another process meanwhile
		}
		if err != nil {
			return nil, err
		}
		s.RelPath = filepath.FromSlash(strings.TrimPrefix(path, t.sub))
		all = append(all, *s)
	}
	sort.Slice(all, func(i, j int) bool {
		a, b := all[i], all[j]
		if a.Score != b.Score {
			return a.Score > b.Score
		}
		if a.RelPath != b.RelPath {
			return a.RelPath < b.RelPath
		}
		return a.Sig.Line < b.Sig.Line
	})

	// Copies of the same code (worktrees, vendored files) would fill the list.
	var out []Suggestion
	seen := map[string]bool{}
	for _, s := range all {
		if len(out) == limit {
			break
		}
		if !seen[s.Sig.Text] {
			seen[s.Sig.Text] = true
			out = append(out, s)
		}
	}
	return out, nil
}

// matchText returns symbols containing at least half of the terms, best first.
func (t *target) matchText(terms []string) ([]int64, error) {
	quoted := make([]string, len(terms))
	for i, term := range terms {
		quoted[i] = `"` + term + `"*` // terms hold only letters and digits
	}
	cond, args := t.under()
	rows, err := t.db.Query(`SELECT sym.id, sym.text, sym.doc
		FROM fts JOIN sym ON sym.id = fts.rowid JOIN file ON file.id = sym.file
		WHERE fts MATCH ? AND `+cond+`
		ORDER BY bm25(fts, 4, 1, 1), sym.id LIMIT ?`,
		append(append([]any{strings.Join(quoted, " OR ")}, args...), candidates*4)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []int64
	for rows.Next() && len(ids) < candidates {
		var id int64
		var text, doc string
		if err := rows.Scan(&id, &text, &doc); err != nil {
			return nil, err
		}
		if coverage(terms, strings.Fields(strings.ToLower(splitWords(text+" "+doc)))) >= 0.5 {
			ids = append(ids, id)
		}
	}
	return ids, rows.Err()
}

// coverage returns the share of terms that start a word.
func coverage(terms, words []string) float64 {
	n := 0
	for _, term := range terms {
		for _, w := range words {
			if strings.HasPrefix(w, term) {
				n++
				break
			}
		}
	}
	return float64(n) / float64(len(terms))
}

func (t *target) matchVector(m *embed.Model, query string) ([]int64, error) {
	q := m.Embed(query)
	if q == nil {
		return nil, nil
	}
	if err := t.embedMissing(m); err != nil {
		return nil, err
	}
	cond, args := t.under()
	// ponytail: compares every vector, about 20 ms for 40,000 symbols. Move to
	// a vec0 table if repositories get much larger.
	rows, err := t.db.Query(`SELECT vec.id, vec_distance_cosine(vec.e, ?) AS d
		FROM vec JOIN sym ON sym.id = vec.id JOIN file ON file.id = sym.file
		WHERE vec.e IS NOT NULL AND `+cond+`
		ORDER BY d, vec.id LIMIT ?`,
		append(append([]any{blob(q)}, args...), candidates)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []int64
	for rows.Next() {
		var id int64
		var distance float64
		if err := rows.Scan(&id, &distance); err != nil {
			return nil, err
		}
		if 1-distance < minSimilarity {
			break
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

// embedMissing adds vectors for symbols that have none yet.
func (t *target) embedMissing(m *embed.Model) error {
	const pending = `FROM sym LEFT JOIN vec ON vec.id = sym.id WHERE vec.id IS NULL`
	var stored string
	var missing bool
	if err := t.db.QueryRow("SELECT model, EXISTS (SELECT 1 "+pending+") FROM meta").Scan(&stored, &missing); err != nil {
		return err
	}
	if stored == embed.ID && !missing {
		return nil
	}

	tx, err := t.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if stored != embed.ID {
		if _, err := tx.Exec("DELETE FROM vec"); err != nil {
			return err
		}
		if _, err := tx.Exec("UPDATE meta SET model = ?", embed.ID); err != nil {
			return err
		}
	}
	rows, err := tx.Query("SELECT sym.id, sym.text, sym.doc " + pending)
	if err != nil {
		return err
	}
	defer rows.Close()
	type item struct {
		id   int64
		text string
	}
	var items []item
	for rows.Next() {
		var it item
		var doc string
		if err := rows.Scan(&it.id, &it.text, &doc); err != nil {
			return err
		}
		it.text = splitWords(it.text + " " + doc)
		items = append(items, it)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	insert, err := tx.Prepare("INSERT INTO vec (id, e) VALUES (?, ?)")
	if err != nil {
		return err
	}
	defer insert.Close()
	for _, it := range items {
		var e any
		if v := m.Embed(it.text); v != nil {
			e = blob(v)
		}
		if _, err := insert.Exec(it.id, e); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func blob(v []float32) []byte {
	b := make([]byte, 0, 4*len(v))
	for _, x := range v {
		b = binary.LittleEndian.AppendUint32(b, math.Float32bits(x))
	}
	return b
}

var (
	modelMu     sync.Mutex
	loadedModel *embed.Model
)

// model returns the embedding model, or nil when it is not available. Loading
// is retried, so a running server picks up a model downloaded later.
func model() *embed.Model {
	modelMu.Lock()
	defer modelMu.Unlock()
	if loadedModel == nil {
		dir, err := Dir()
		if err != nil {
			return nil
		}
		loadedModel, err = embed.Load(dir)
		if err != nil && !os.IsNotExist(err) {
			fmt.Fprintf(os.Stderr, "vfs: warning: embedding model not usable: %v\n", err)
		}
	}
	return loadedModel
}

// splitWords separates the words of identifiers with spaces, for example
// "parseHTTPRequest_v2" becomes "parse HTTP Request v2". Everything that is
// not a letter or digit is dropped.
func splitWords(s string) string {
	var b strings.Builder
	r := []rune(s)
	for i, c := range r {
		if !unicode.IsLetter(c) && !unicode.IsDigit(c) {
			b.WriteByte(' ')
			continue
		}
		if i > 0 && unicode.IsUpper(c) {
			afterLower := unicode.IsLower(r[i-1]) || unicode.IsDigit(r[i-1])
			endsAcronym := unicode.IsUpper(r[i-1]) && i+1 < len(r) && unicode.IsLower(r[i+1])
			if afterLower || endsAcronym {
				b.WriteByte(' ')
			}
		}
		b.WriteRune(c)
	}
	return b.String()
}
