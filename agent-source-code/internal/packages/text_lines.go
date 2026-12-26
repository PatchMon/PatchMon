package packages

import (
	"iter"
	"strings"
)

// textLines yields the lines of output without their line ends. Not bufio.Scanner: it stops at a line
// over 64 KB, and everything after that line would be missing from the report.
func textLines(output string) iter.Seq[string] {
	return func(yield func(string) bool) {
		for line := range strings.Lines(output) {
			if !yield(strings.TrimSuffix(strings.TrimSuffix(line, "\n"), "\r")) {
				return
			}
		}
	}
}
