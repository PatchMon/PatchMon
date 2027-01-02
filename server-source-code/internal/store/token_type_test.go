package store

import "testing"

func TestTokenIntegrationType(t *testing.T) {
	for metadata, want := range map[string]string{
		``:                                 "",
		`null`:                             "",
		`[]`:                               "",
		`not json`:                         "",
		`{}`:                               "",
		`{"integration_type":null}`:        "",
		`{"integration_type":7}`:           "",
		`{"integration_type":["api"]}`:     "",
		`{"integration_type":"api"}`:       "api",
		`{"Integration_Type":"api"}`:       "api",
		`{"integration_type":"terraform"}`: "terraform",
	} {
		if got := TokenIntegrationType([]byte(metadata)); got != want {
			t.Errorf("%s: got %q, want %q", metadata, got, want)
		}
	}
}
