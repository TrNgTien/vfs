package main

import (
	"fmt"
	"os"
	"sort"
	"strings"

	"github.com/TrNgTien/vfs/internal/index"
	"github.com/TrNgTien/vfs/internal/parser"
	"github.com/spf13/cobra"
)

const maxSuggestions = 10

var noIndex bool

func addNoIndexFlag(cmd *cobra.Command) {
	cmd.Flags().BoolVar(&noIndex, "no-index", false, "parse every file again instead of using the index in ~/.vfs/index (also turns off suggestions)")
}

// scanDir returns the symbols below dir, from the index when possible.
// canSuggest tells whether the index is up to date and has symbols to suggest.
func scanDir(dir string) (results []parser.FileResult, canSuggest bool, err error) {
	if !noIndex {
		results, err := index.Scan(dir)
		if err == nil {
			return results, len(results) > 0, nil
		}
		fmt.Fprintf(os.Stderr, "vfs: warning: index not available, scanning instead: %v\n", err)
	}
	results, err = parser.ExtractFromDirDetailed(dir)
	return results, false, err
}

// searchLines formats results as signature lines, keeping those that contain
// pattern (case-insensitive). Exported symbols match on the whole line, path
// included, and come first. SearchOnly symbols follow, and match only on their
// signature, so a pattern that hits a path does not list every private helper.
// An empty pattern lists exported symbols only.
func searchLines(results []parser.FileResult, pattern string) []string {
	pattern = strings.ToLower(pattern)
	var lines, private []string
	for _, r := range results {
		for _, s := range r.Sigs {
			line := s.FormatLine(r.RelPath)
			switch {
			case !s.SearchOnly:
				if strings.Contains(strings.ToLower(line), pattern) {
					lines = append(lines, line)
				}
			case pattern != "" && strings.Contains(strings.ToLower(s.Text), pattern):
				private = append(private, line)
			}
		}
	}
	return append(lines, private...)
}

// suggestLines returns a heading and the symbols most related to a pattern
// that matched nothing in dirs, or nil when there are none. dirs are those
// for which scanDir reported canSuggest.
func suggestLines(dirs []string, pattern string) []string {
	var all []index.Suggestion
	for _, dir := range dirs {
		found, err := index.Suggest(dir, pattern, maxSuggestions)
		if err != nil {
			fmt.Fprintf(os.Stderr, "vfs: warning: no suggestions: %v\n", err)
			continue
		}
		all = append(all, found...)
	}
	if len(all) == 0 {
		return nil
	}
	sort.SliceStable(all, func(i, j int) bool { return all[i].Score > all[j].Score })
	lines := []string{fmt.Sprintf("# no exact match for %q; related symbols, best first:", pattern)}
	for _, s := range all[:min(len(all), maxSuggestions)] {
		lines = append(lines, s.Sig.FormatLine(s.RelPath))
	}
	return lines
}
