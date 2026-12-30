package sig

import "fmt"

// Sig is a single extracted signature with its 1-based source line number.
type Sig struct {
	Line int
	Text string

	// Name is the bare symbol name and Doc the first line of its doc comment.
	// Both only help ranking; parsers that do not provide them leave them empty.
	Name string
	Doc  string

	// SearchOnly marks symbols that are not part of the exported API surface
	// (non-exported functions, methods, constants). They are returned by
	// filtered searches but left out of full listings.
	SearchOnly bool
}

// FormatLine returns "relPath:line: text" matching grep-style output.
func (s Sig) FormatLine(relPath string) string {
	return fmt.Sprintf("%s:%d: %s", relPath, s.Line, s.Text)
}
