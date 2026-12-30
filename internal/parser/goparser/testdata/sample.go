package sample

import "errors"

// ErrMissing is returned when nothing matches.
var ErrMissing = errors.New("missing")

var hidden = "not listed"

// Color is a display color.
type Color int

const (
	// ColorRed is the default.
	ColorRed   Color = iota
	colorBlue
	apiKey = "do-not-store-me"
)

type Store[K comparable, V any] struct {
	items map[K]V
}

type reader interface{ Read() }

type Alias = Store[string, int]

// Get returns the stored value.
// The second line is not kept.
func (s *Store[K, V]) Get(key K) (V, error) {
	return s.items[key], nil
}

func mixColor(
	base float64,
) float64 {
	return base
}
