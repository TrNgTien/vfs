package embed

import (
	"encoding/binary"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"testing"
)

func testModel(t *testing.T) *Model {
	t.Helper()
	header := `{"embeddings":{"dtype":"F16","shape":[4,2],"data_offsets":[0,16]}}`
	weights := binary.LittleEndian.AppendUint64(nil, uint64(len(header)))
	weights = append(weights, header...)
	for _, v := range []uint16{0x3C00, 0, 0, 0x3C00, 0xC000, 0, 0x3800, 0x3800} { // 1,0  0,1  -2,0  .5,.5
		weights = binary.LittleEndian.AppendUint16(weights, v)
	}
	m, err := parse(weights, []byte(`{"model":{"vocab":{"drop":0,"##off":1,"neg":2,"(":3}}}`))
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func TestEmbed(t *testing.T) {
	m := testModel(t)
	half := float32(math.Sqrt(0.5))
	for text, want := range map[string][]float32{
		"Drop":     {1, 0},
		"dropoff":  {half, half},
		"neg":      {-1, 0},
		"(":        {half, half},
		"dropzone": nil, // only partly known: the whole word is unknown
		"":         nil,
	} {
		got := m.Embed(text)
		if len(got) != len(want) {
			t.Errorf("Embed(%q) = %v, want %v", text, got, want)
			continue
		}
		for i := range want {
			if math.Abs(float64(got[i]-want[i])) > 1e-6 {
				t.Errorf("Embed(%q) = %v, want %v", text, got, want)
			}
		}
	}
}

func TestWords(t *testing.T) {
	got := words("func Get(id int)\n// giá vé")
	want := []string{"func", "get", "(", "id", "int", ")", "/", "/", "giá", "vé"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestParseRejectsDamagedFiles(t *testing.T) {
	vocab := []byte(`{"model":{"vocab":{"a":0}}}`)
	header := func(h string) []byte {
		return append(binary.LittleEndian.AppendUint64(nil, uint64(len(h))), h...)
	}
	for name, weights := range map[string][]byte{
		"empty":          nil,
		"short header":   binary.LittleEndian.AppendUint64(nil, 1<<40),
		"missing data":   header(`{"embeddings":{"dtype":"F16","shape":[1,2],"data_offsets":[0,4]}}`),
		"other type":     append(header(`{"embeddings":{"dtype":"F32","shape":[1,1],"data_offsets":[0,4]}}`), 0, 0, 0, 0),
		"vocab too long": header(`{"embeddings":{"dtype":"F16","shape":[0,2],"data_offsets":[0,0]}}`),
	} {
		if _, err := parse(weights, vocab); err == nil {
			t.Errorf("%s: want an error", name)
		}
	}
}

func TestPullRejectsWrongContent(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Write([]byte("something else"))
	}))
	defer srv.Close()
	data := t.TempDir()
	if _, err := pull(data, srv.URL+"/"); err == nil {
		t.Fatal("want a checksum error")
	}
	entries, err := os.ReadDir(modelDir(data))
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Errorf("rejected download left %v behind", entries)
	}
}
