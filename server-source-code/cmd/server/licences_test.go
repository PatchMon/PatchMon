package main

import (
	"bytes"
	"strings"
	"testing"
	"testing/fstest"
)

func TestLicencesPrintsWhatTheWebBuildCarries(t *testing.T) {
	const dir = "static/frontend/dist/licence-texts/"
	files := fstest.MapFS{
		dir + "LICENSE.txt":             {Data: []byte("core\n")},
		dir + "THIRD-PARTY-NOTICES.txt": {Data: []byte("others\n")},
	}
	line := "\n" + strings.Repeat("=", 80) + "\n\n"
	var out, errOut bytes.Buffer
	if code := licencesCommand(files, &out, &errOut); code != 0 || out.String() != "core\n"+line+"others\n" {
		t.Fatalf("code %d, printed %q, %q", code, out.String(), errOut.String())
	}
	out.Reset()
	files[dir+"LICENSE-ENTERPRISE.txt"] = &fstest.MapFile{Data: []byte("enterprise\n")}
	if code := licencesCommand(files, &out, &errOut); code != 0 || out.String() != "core\n"+line+"enterprise\n"+line+"others\n" {
		t.Fatalf("code %d, printed %q", code, out.String())
	}
	out.Reset()
	delete(files, dir+"THIRD-PARTY-NOTICES.txt")
	if code := licencesCommand(files, &out, &errOut); code != 1 || out.Len() != 0 || !strings.Contains(errOut.String(), "THIRD-PARTY-NOTICES") {
		t.Fatalf("code %d, printed %q, %q", code, out.String(), errOut.String())
	}
}
