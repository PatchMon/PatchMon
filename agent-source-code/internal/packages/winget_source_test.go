package packages

import (
	"io"
	"reflect"
	"strings"
	"testing"

	"github.com/sirupsen/logrus"
)

func TestWingetSourceFor(t *testing.T) {
	quiet := logrus.New()
	quiet.SetOutput(io.Discard)
	parse := NewWindowsManager(quiet).parseWingetTable
	table := func(source string) string {
		return "Name      Id                  Version Available Source\n" +
			"-------------------------------------------------------------\n" +
			"Notepad++ Notepad++.Notepad++ 8.9.8.1 8.9.9.1   " + source + "\n"
	}
	cases := []struct {
		name, output, want string
	}{
		{"private source", table("Winget-Repo"), "Winget-Repo"},
		{"winget source", table("winget"), "winget"},
		{"msstore", table("msstore"), "winget"},
		{"no source column", "Name      Id                  Version\n---------------------------------\nNotepad++ Notepad++.Notepad++ 8.9.8.1\n", "winget"},
		{"option-like source", table("-x"), "winget"},
		{"other id", strings.ReplaceAll(table("Winget-Repo"), "Notepad++.Notepad++", "Other.App          "), "winget"},
		{"no output", "", "winget"},
	}
	for _, c := range cases {
		if got := wingetSourceFor(parse(c.output), "notepad++.notepad++"); got != c.want {
			t.Errorf("%s: got %q, want %q", c.name, got, c.want)
		}
	}
	if got, want := wingetSourceArgs("Notepad++.Notepad++"), []string{"list", "--id", "Notepad++.Notepad++", "--exact", "--accept-source-agreements", "--disable-interactivity"}; !reflect.DeepEqual(got, want) {
		t.Errorf("source lookup args = %q", got)
	}
}

func TestRunUpgradesFromTheAppsOwnSource(t *testing.T) {
	g := &fakeWinget{
		codes:   map[string]uint32{"Notepad++.Notepad++": 0, "7zip.7zip": 0},
		sources: map[string]string{"Notepad++.Notepad++": "Winget-Repo"},
	}
	rec := &recorder{}
	res := runFake(WindowsPatchRequest{Targets: []WindowsPatchTarget{
		{Kind: WindowsTargetWinget, ID: "Notepad++.Notepad++"},
		{Kind: WindowsTargetWinget, ID: "7zip.7zip"},
	}}, rec, &fakeWUA{}, g)

	if npp := upgradeCallsFor(g, "Notepad++.Notepad++"); len(npp) != 1 || !reflect.DeepEqual(npp[0], wingetUpgradeArgs("Notepad++.Notepad++", "Winget-Repo")) {
		t.Errorf("notepad++ calls = %q", npp)
	}
	if zip := upgradeCallsFor(g, "7zip.7zip"); len(zip) != 1 || !reflect.DeepEqual(zip[0], wingetUpgradeArgs("7zip.7zip", "winget")) {
		t.Errorf("7zip calls = %q", zip)
	}
	if want := []string{"Winget-Repo", "winget"}; !reflect.DeepEqual(g.checkedSrc, want) || !reflect.DeepEqual(g.archSrc, want) {
		t.Errorf("checks used sources %q and %q, want %q", g.checkedSrc, g.archSrc, want)
	}
	if !strings.Contains(rec.output(), "using winget source Winget-Repo") {
		t.Error("the run log must name a non-default source")
	}
	for _, id := range []string{"Notepad++.Notepad++", "7zip.7zip"} {
		if it := itemByID(res, id); it.Status != itemInstalled {
			t.Errorf("%s = %+v", id, it)
		}
	}
}
