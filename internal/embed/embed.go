// Package embed turns short pieces of code into vectors with a small static
// embedding model (Model2Vec): the vector of a text is the average of its
// token vectors, so no inference runtime is needed.
package embed

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode"
)

// ID names the pinned model. Vectors made by different models cannot be
// compared, so it must change whenever revision does.
const ID = "potion-code-16M-v2@e9d2a44c"

const (
	baseURL  = "https://huggingface.co/minishlab/potion-code-16M-v2/resolve/"
	revision = "e9d2a44ca6a05ac6685f3b23709ea57eb7352d5b"

	weightsFile = "model.safetensors"
	vocabFile   = "tokenizer.json"
)

var checksums = map[string]string{
	weightsFile: "75cf7a6c2171b230ad19b1e7d8e0b1aee86da5a02af8e7cacedd9921d227623c",
	vocabFile:   "107bbdcbad4bff1d299b7a4c3a2fb17c52890688b7dd0e4c9deab79d3c4f3d45",
}

// Model is a loaded embedding model. It is safe for concurrent use.
type Model struct {
	vocab map[string]int
	data  []byte // half-precision floats, one row of dim per token
	dim   int
}

func modelDir(dataDir string) string {
	return filepath.Join(dataDir, "models", ID)
}

// Load reads the model stored by Pull. The error satisfies os.IsNotExist when
// it has not been downloaded.
func Load(dataDir string) (*Model, error) {
	dir := modelDir(dataDir)
	weights, err := os.ReadFile(filepath.Join(dir, weightsFile))
	if err != nil {
		return nil, err
	}
	tokenizer, err := os.ReadFile(filepath.Join(dir, vocabFile))
	if err != nil {
		return nil, err
	}
	return parse(weights, tokenizer)
}

func parse(weights, tokenizer []byte) (*Model, error) {
	var tok struct {
		Model struct {
			Vocab map[string]int `json:"vocab"`
		} `json:"model"`
	}
	if err := json.Unmarshal(tokenizer, &tok); err != nil {
		return nil, fmt.Errorf("reading tokenizer: %w", err)
	}

	// safetensors: 8-byte header length, JSON header, then raw tensor data.
	if len(weights) < 8 {
		return nil, fmt.Errorf("model file is truncated")
	}
	n := binary.LittleEndian.Uint64(weights)
	body := weights[8:]
	if n > uint64(len(body)) {
		return nil, fmt.Errorf("model file is truncated")
	}
	var header struct {
		Embeddings struct {
			Dtype   string `json:"dtype"`
			Shape   []int  `json:"shape"`
			Offsets [2]int `json:"data_offsets"`
		} `json:"embeddings"`
	}
	if err := json.Unmarshal(body[:n], &header); err != nil {
		return nil, fmt.Errorf("reading model header: %w", err)
	}
	e, data := header.Embeddings, body[n:]
	if e.Dtype != "F16" || len(e.Shape) != 2 || e.Offsets[0] < 0 || e.Offsets[1] > len(data) ||
		e.Offsets[1]-e.Offsets[0] != e.Shape[0]*e.Shape[1]*2 {
		return nil, fmt.Errorf("unsupported model layout")
	}
	for token, id := range tok.Model.Vocab {
		if id < 0 || id >= e.Shape[0] {
			return nil, fmt.Errorf("token %q is outside the model", token)
		}
	}
	return &Model{vocab: tok.Model.Vocab, data: data[e.Offsets[0]:e.Offsets[1]], dim: e.Shape[1]}, nil
}

// Embed returns the unit-length vector of text, or nil when the model knows
// none of its words.
func (m *Model) Embed(text string) []float32 {
	v := make([]float32, m.dim)
	known := false
	for _, w := range words(text) {
		for _, id := range m.pieces(w) {
			known = true
			row := m.data[id*m.dim*2:]
			for i := range v {
				v[i] += float16(binary.LittleEndian.Uint16(row[i*2:]))
			}
		}
	}
	if !known {
		return nil
	}
	var sum float64
	for _, x := range v {
		sum += float64(x) * float64(x)
	}
	if sum == 0 {
		return nil
	}
	norm := float32(math.Sqrt(sum))
	for i := range v {
		v[i] /= norm
	}
	return v
}

// words lower-cases text and splits it into runs of letters and digits, and
// single punctuation characters.
// ponytail: accents are kept, while the original tokenizer strips them, so
// accented words are unknown to the model. Strip them if comments in other
// languages need to rank well.
func words(text string) []string {
	var out []string
	start := -1
	text = strings.ToLower(text)
	for i, r := range text {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			if start < 0 {
				start = i
			}
			continue
		}
		if start >= 0 {
			out = append(out, text[start:i])
			start = -1
		}
		if !unicode.IsSpace(r) {
			out = append(out, string(r))
		}
	}
	if start >= 0 {
		out = append(out, text[start:])
	}
	return out
}

// pieces splits a word into the longest known vocabulary entries (WordPiece).
// A word that cannot be covered completely yields nothing.
func (m *Model) pieces(word string) []int {
	const maxWord = 100 // same limit as the original tokenizer
	if len(word) > maxWord {
		return nil
	}
	var ids []int
	for start := 0; start < len(word); {
		prefix := ""
		if start > 0 {
			prefix = "##"
		}
		end := len(word)
		for ; end > start; end-- {
			if id, ok := m.vocab[prefix+word[start:end]]; ok {
				ids = append(ids, id)
				break
			}
		}
		if end == start {
			return nil
		}
		start = end
	}
	return ids
}

func float16(h uint16) float32 {
	exp, frac := h>>10&0x1f, h&0x3ff
	var v float32
	if exp == 0 {
		v = float32(frac) / (1 << 24)
	} else {
		v = math.Float32frombits(uint32(exp+112)<<23 | uint32(frac)<<13)
	}
	if h>>15 != 0 {
		return -v
	}
	return v
}

// Pull downloads the pinned model into dataDir and verifies its checksums.
// It returns the folder the model is stored in.
func Pull(dataDir string) (string, error) {
	return pull(dataDir, baseURL+revision+"/")
}

func pull(dataDir, url string) (string, error) {
	dir := modelDir(dataDir)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	for name, sum := range checksums {
		if err := download(url+name, filepath.Join(dir, name), sum); err != nil {
			return "", fmt.Errorf("downloading %s: %w", name, err)
		}
	}
	return dir, nil
}

func download(url, dst, wantSum string) error {
	client := http.Client{Timeout: 10 * time.Minute}
	resp, err := client.Get(url)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("server answered %s", resp.Status)
	}

	tmp, err := os.CreateTemp(filepath.Dir(dst), ".download-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	defer tmp.Close()

	const maxSize = 100 << 20
	hash := sha256.New()
	if _, err := io.Copy(io.MultiWriter(tmp, hash), io.LimitReader(resp.Body, maxSize)); err != nil {
		return err
	}
	if got := hex.EncodeToString(hash.Sum(nil)); got != wantSum {
		return fmt.Errorf("checksum mismatch: got %s, want %s", got, wantSum)
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), dst)
}
