package handler

import (
	"testing"

	"github.com/PatchMon/PatchMon/server-source-code/internal/models"
)

func sp(s string) *string { return &s }

func TestApplyAIEndpointKeyHandling(t *testing.T) {
	cases := []struct {
		name          string
		start         models.Settings
		provider, url *string
		wantKey       bool
		wantURL       string
	}{
		{"switch between built-ins drops key", models.Settings{AiProvider: "openai", AiAPIKey: sp("k")}, sp("openrouter"), nil, false, ""},
		{"same provider keeps key", models.Settings{AiProvider: "openai", AiAPIKey: sp("k")}, sp("openai"), nil, true, ""},
		{"switch to custom drops key", models.Settings{AiProvider: "openai", AiAPIKey: sp("k")}, sp("custom"), nil, false, ""},
		{"switch from custom drops key", models.Settings{AiProvider: "custom", AiBaseURL: sp("http://h/v1"), AiAPIKey: sp("k")}, sp("openai"), nil, false, "http://h/v1"},
		{"new custom URL drops key", models.Settings{AiProvider: "custom", AiBaseURL: sp("http://h/v1"), AiAPIKey: sp("k")}, nil, sp("http://evil/v1"), false, "http://evil/v1"},
		{"same custom URL keeps key", models.Settings{AiProvider: "custom", AiBaseURL: sp("http://h/v1"), AiAPIKey: sp("k")}, nil, sp("http://h/v1/"), true, "http://h/v1"},
		{"URL change on built-in keeps key", models.Settings{AiProvider: "openai", AiAPIKey: sp("k")}, nil, sp("http://h/v1"), true, "http://h/v1"},
		{"unset provider is openrouter", models.Settings{AiProvider: "", AiAPIKey: sp("k")}, sp("openrouter"), nil, true, ""},
		{"unknown provider ignored", models.Settings{AiProvider: "openai", AiAPIKey: sp("k")}, sp("bogus"), nil, true, ""},
	}
	for _, c := range cases {
		s := c.start
		if err := applyAIEndpoint(&s, c.provider, c.url); err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		if (s.AiAPIKey != nil) != c.wantKey {
			t.Errorf("%s: key kept = %v, want %v", c.name, s.AiAPIKey != nil, c.wantKey)
		}
		gotURL := ""
		if s.AiBaseURL != nil {
			gotURL = *s.AiBaseURL
		}
		if gotURL != c.wantURL {
			t.Errorf("%s: base URL = %q, want %q", c.name, gotURL, c.wantURL)
		}
	}
}

func TestApplyAIEndpointRejectsBadURL(t *testing.T) {
	s := models.Settings{AiProvider: "custom", AiBaseURL: sp("http://h/v1"), AiAPIKey: sp("k")}
	if err := applyAIEndpoint(&s, nil, sp("javascript:alert(1)")); err == nil {
		t.Fatal("want error")
	}
	if s.AiAPIKey == nil || *s.AiBaseURL != "http://h/v1" {
		t.Fatal("settings changed despite error")
	}
}

func TestApplySettingsUpdateAIBaseURL(t *testing.T) {
	s := &models.Settings{AiProvider: "openai", AiAPIKey: sp("old")}
	req := map[string]interface{}{"ai_provider": "custom", "ai_base_url": "http://localhost:8080/v1", "ai_api_key": "new"}
	if err := applySettingsUpdate(s, req, nil); err != nil {
		t.Fatal(err)
	}
	if s.AiProvider != "custom" || s.AiBaseURL == nil || *s.AiBaseURL != "http://localhost:8080/v1" {
		t.Fatalf("provider=%q url=%v", s.AiProvider, s.AiBaseURL)
	}
	if s.AiAPIKey == nil || *s.AiAPIKey != "new" {
		t.Fatalf("key sent with the change should be kept, got %v", s.AiAPIKey)
	}
	if err := applySettingsUpdate(s, map[string]interface{}{"ai_base_url": "nope"}, nil); err == nil {
		t.Fatal("want error for invalid URL")
	}
}
