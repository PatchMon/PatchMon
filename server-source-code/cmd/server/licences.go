package main

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"strings"
)

// licencesCommand prints the licence texts that the web build carries. LICENSE-ENTERPRISE exists only in the published source.
func licencesCommand(files fs.FS, stdout, stderr io.Writer) int {
	var texts []string
	for _, name := range []string{"LICENSE", "LICENSE-ENTERPRISE", "THIRD-PARTY-NOTICES"} {
		text, err := fs.ReadFile(files, "static/frontend/dist/licence-texts/"+name+".txt")
		if errors.Is(err, fs.ErrNotExist) && name == "LICENSE-ENTERPRISE" {
			continue
		}
		if err != nil {
			_, _ = fmt.Fprintf(stderr, "this build has no licence text %s: %v\n", name, err)
			return 1
		}
		texts = append(texts, string(text))
	}
	if _, err := io.WriteString(stdout, strings.Join(texts, "\n"+strings.Repeat("=", 80)+"\n\n")); err != nil {
		_, _ = fmt.Fprintln(stderr, err)
		return 1
	}
	return 0
}
