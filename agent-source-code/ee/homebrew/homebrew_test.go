package homebrew

import (
	"os"
	"reflect"
	"testing"
)

func TestParseTapInfoFixture(t *testing.T) {
	data, err := os.ReadFile("../../internal/homebrew/testdata/tap_info.json")
	if err != nil {
		t.Fatal(err)
	}
	got, err := ParseTapInfo(data)
	if err != nil {
		t.Fatal(err)
	}
	want := []Tap{
		{Name: "homebrew/cask", Remote: "https://formulae.brew.sh/api/", Official: true},
		{Name: "homebrew/core", Remote: "https://formulae.brew.sh/api/", Official: true},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v", got)
	}
}

func TestParseTapInfoThirdParty(t *testing.T) {
	data := []byte(`[
		{"name": "acme/tools", "remote": "https://github.com/acme/homebrew-tools", "installed": true, "official": false},
		{"name": "stale/tap", "installed": false, "official": false}
	]`)
	got, err := ParseTapInfo(data)
	if err != nil {
		t.Fatal(err)
	}
	if want := []Tap{{Name: "acme/tools", Remote: "https://github.com/acme/homebrew-tools"}}; !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v", got)
	}
	if _, err := ParseTapInfo([]byte("{")); err == nil {
		t.Error("expected error")
	}
}
