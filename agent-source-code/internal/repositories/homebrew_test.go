package repositories

import (
	"testing"

	"patchmon-agent/internal/homebrew"
)

func TestMacRepositories(t *testing.T) {
	taps := []homebrew.Tap{
		{Name: "homebrew/core", Remote: "https://formulae.brew.sh/api/", Official: true},
		{Name: "homebrew/cask", Remote: "https://formulae.brew.sh/api/", Official: true},
		{Name: "acme/tools", Remote: "http://git.example.com/acme/homebrew-tools"},
	}
	repos := macRepositories(taps, true, true)
	if len(repos) != 5 {
		t.Fatalf("got %d repos: %+v", len(repos), repos)
	}
	keys := map[string]bool{}
	byName := map[string]int{}
	for i, r := range repos {
		key := r.URL + "|" + r.Distribution + "|" + r.Components
		if keys[key] {
			t.Errorf("server would merge %q into another repository (key %q)", r.Name, key)
		}
		keys[key] = true
		byName[r.Name] = i
	}
	if r := repos[byName["homebrew/core"]]; r.RepoType != "homebrew-tap" || !r.IsSecure {
		t.Errorf("core: %+v", r)
	}
	if r := repos[byName["acme/tools"]]; r.IsSecure {
		t.Errorf("plain http tap must not be secure: %+v", r)
	}
	if r := repos[byName["Mac App Store"]]; r.RepoType != "app-store" || r.URL != "https://apps.apple.com" {
		t.Errorf("app store: %+v", r)
	}
	if r := repos[byName["Apple Software Update"]]; r.RepoType != "softwareupdate" || r.URL != "" {
		t.Errorf("softwareupdate: %+v", r)
	}

	if got := macRepositories(nil, false, false); len(got) != 0 {
		t.Errorf("no sources in use should report none: %+v", got)
	}
}
