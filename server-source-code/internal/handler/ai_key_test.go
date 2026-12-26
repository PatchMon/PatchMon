package handler

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/PatchMon/PatchMon/server-source-code/internal/middleware"
	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtest"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
)

func TestAnAIKeyIsRefusedWithoutItsProvider(t *testing.T) {
	d := pgtest.OpenEmpty(t)
	enc := testEncryption(t)
	settings := store.NewSettingsStore(d)
	superadmin := context.WithValue(context.Background(), middleware.UserRoleKey, "superadmin")
	if _, err := d.Exec(context.Background(), `UPDATE settings SET ai_provider = 'openai', ai_enabled = true, ai_api_key = 'stored'`); err != nil {
		t.Fatal(err)
	}
	for route, h := range map[string]http.HandlerFunc{
		"PUT /ai/settings": (&AIHandler{settings: settings, enc: enc}).UpdateSettings,
		"PUT /settings":    (&SettingsHandler{settings: settings, enc: enc}).Update,
	} {
		for _, body := range []string{`{"ai_api_key":"sk-new"}`, `{"ai_provider":"Anthropic","ai_api_key":"sk-new"}`, `{"ai_provider":"nobody"}`, `{"ai_provider":"","ai_api_key":"sk-new"}`} {
			rec := httptest.NewRecorder()
			h(rec, httptest.NewRequest(http.MethodPut, "/", strings.NewReader(body)).WithContext(superadmin))
			s, err := settings.GetFirst(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			if rec.Code != http.StatusBadRequest || s.AiProvider != "openai" || s.AiAPIKey == nil || *s.AiAPIKey != "stored" {
				t.Errorf("%s %s: %d, provider %s", route, body, rec.Code, s.AiProvider)
			}
		}
	}
}

func TestTheAIKeyBelongsToItsProvider(t *testing.T) {
	d := pgtest.OpenEmpty(t)
	enc := testEncryption(t)
	settings := store.NewSettingsStore(d)
	superadmin := context.WithValue(context.Background(), middleware.UserRoleKey, "superadmin")
	routes := map[string]http.HandlerFunc{
		"PUT /ai/settings": (&AIHandler{settings: settings, enc: enc}).UpdateSettings,
		"PUT /settings":    (&SettingsHandler{settings: settings, enc: enc}).Update,
	}
	cases := []struct {
		name, body, only string
		key              string
		enabled          bool
	}{
		{"another provider clears the key and switches AI off", `{"ai_provider":"openai","ai_model":"gpt-4o"}`, "", "", false},
		{"another provider cannot keep AI on without its key", `{"ai_provider":"openai","ai_enabled":true}`, "", "", false},
		{"another provider with its own key keeps AI on", `{"ai_provider":"openai","ai_api_key":"sk-new"}`, "", "sk-new", true},
		{"the same provider keeps the key", `{"ai_provider":"anthropic","ai_model":"claude-opus-5-5"}`, "", "sk-old", true},
		{"an empty key removes the stored one", `{"ai_api_key":""}`, "PUT /ai/settings", "", false},
	}
	for route, h := range routes {
		for _, tc := range cases {
			if tc.only != "" && tc.only != route {
				continue
			}
			t.Run(route+" "+tc.name, func(t *testing.T) {
				old, err := enc.Encrypt("sk-old")
				if err != nil {
					t.Fatal(err)
				}
				if _, err := d.Exec(context.Background(), `UPDATE settings SET ai_provider = 'anthropic', ai_enabled = true, ai_api_key = $1`, old); err != nil {
					t.Fatal(err)
				}
				rec := httptest.NewRecorder()
				h(rec, httptest.NewRequest(http.MethodPut, "/", strings.NewReader(tc.body)).WithContext(superadmin))
				if rec.Code != http.StatusOK {
					t.Fatalf("%d %s", rec.Code, rec.Body.String())
				}
				s, err := settings.GetFirst(context.Background())
				if err != nil {
					t.Fatal(err)
				}
				key := ""
				if s.AiAPIKey != nil {
					if key, err = enc.Decrypt(*s.AiAPIKey); err != nil {
						t.Fatal(err)
					}
				}
				if key != tc.key || s.AiEnabled != tc.enabled {
					t.Errorf("key %q enabled %v, want %q %v", key, s.AiEnabled, tc.key, tc.enabled)
				}
			})
		}
	}
}
