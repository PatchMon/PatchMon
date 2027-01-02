package handler

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/PatchMon/PatchMon/server-source-code/internal/ai"
	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/models"
	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtest"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
	"github.com/PatchMon/PatchMon/server-source-code/internal/testnet"
)

type aiTransport func(*http.Request) (*http.Response, error)

func (f aiTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestAIErrorsShowAShortReason(t *testing.T) {
	const key = "AIzaFAKE-0123456789_abcdef"
	d := pgtest.OpenEmpty(t)
	enc := testEncryption(t)
	sealed, err := enc.Encrypt(" " + key + "\n")
	if err != nil {
		t.Fatal(err)
	}
	settings := store.NewSettingsStore(d)
	h := NewAIHandler(settings, ai.NewService(enc), enc, &hostctx.RedisResolver{})

	var logs bytes.Buffer
	prevLog, restore := slog.Default(), testnet.Stub(testnet.Current())
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug})))
	defer func() { slog.SetDefault(prevLog); restore() }()

	routes := map[string]struct {
		serve http.HandlerFunc
		body  string
	}{
		"test":     {h.TestConnection, `{}`},
		"assist":   {h.Assist, `{"question":"why?"}`},
		"complete": {h.Complete, `{"input":"systemctl rest"}`},
	}
	for provider, name := range map[string]string{"openrouter": "OpenRouter", "anthropic": "Anthropic Claude", "openai": "OpenAI", "gemini": "Google Gemini"} {
		if _, err := settings.Edit(t.Context(), func(_ *store.PermissionsStore, s *models.Settings) error {
			s.AiEnabled, s.AiProvider, s.AiModel, s.AiAPIKey = true, provider, nil, &sealed
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		for what, c := range map[string]struct {
			answer func(*http.Request) (*http.Response, error)
			want   string
			logged string
		}{
			"unreachable": {func(*http.Request) (*http.Response, error) {
				return nil, errors.New("dial tcp 10.1.2.3:443: connect: connection refused")
			}, name + " could not be reached. The server log has the details", "connection refused"},
			"too slow": {func(*http.Request) (*http.Response, error) {
				return nil, &net.OpError{Op: "read", Net: "tcp", Err: os.ErrDeadlineExceeded}
			}, name + " took too long to answer", "i/o timeout"},
			"refused": {func(r *http.Request) (*http.Response, error) {
				return &http.Response{StatusCode: http.StatusUnauthorized, Header: http.Header{}, Request: r,
					Body: io.NopCloser(strings.NewReader("Incorrect key " + key + " " + strings.Repeat("é", 2000)))}, nil
			}, name + " API error: 401 - Incorrect key [key] é", ""},
			"not the provider": {func(r *http.Request) (*http.Response, error) {
				return &http.Response{StatusCode: http.StatusOK, Header: http.Header{}, Request: r, Body: io.NopCloser(strings.NewReader("<html>Sign in</html>"))}, nil
			}, name + " sent an answer that PatchMon could not read. The server log has the details", "invalid character"},
		} {
			for route, rt := range routes {
				label := provider + ", " + what + ", " + route
				logs.Reset()
				testnet.Stub(aiTransport(func(r *http.Request) (*http.Response, error) {
					if strings.Contains(r.URL.String(), key) || r.URL.RawQuery != "" {
						t.Errorf("%s: the URL is %s", label, r.URL)
					}
					if h := r.Header.Get("Authorization") + r.Header.Get("X-Api-Key") + r.Header.Get("X-Goog-Api-Key"); strings.TrimPrefix(h, "Bearer ") != key {
						t.Errorf("%s: the key's header is %q", label, h)
					}
					return c.answer(r)
				}))
				rec := httptest.NewRecorder()
				rt.serve(rec, httptest.NewRequest(http.MethodPost, "/ai/"+route, strings.NewReader(rt.body)))
				raw := rec.Body.String()
				var body struct{ Error string }
				if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil || rec.Code < 400 {
					t.Fatalf("%s: %d %s", label, rec.Code, raw)
				}
				if !strings.Contains(body.Error, c.want) || !utf8.ValidString(raw) {
					t.Errorf("%s: %.300q, want %q", label, body.Error, c.want)
				}
				if n := utf8.RuneCountInString(body.Error); n > 600 {
					t.Errorf("%s: %d characters shown", label, n)
				}
				for _, unwanted := range []string{key, "10.1.2.3", "https://"} {
					if strings.Contains(raw, unwanted) {
						t.Errorf("%s: the answer holds %q", label, unwanted)
					}
				}
				if l := logs.String(); strings.Contains(l, key) || strings.Contains(l, "?") || !strings.Contains(l, c.logged) {
					t.Errorf("%s: the log says %.300q", label, l)
				}
			}
		}
	}
}

func TestAIKeyIsSavedWithoutSpaces(t *testing.T) {
	enc := testEncryption(t)
	settings := store.NewSettingsStore(pgtest.OpenEmpty(t))
	h := NewAIHandler(settings, ai.NewService(enc), enc, &hostctx.RedisResolver{})
	for _, sent := range []string{`" the-key\n"`, `"  "`} {
		rec := httptest.NewRecorder()
		h.UpdateSettings(rec, httptest.NewRequest(http.MethodPut, "/ai/settings", strings.NewReader(`{"ai_provider":"openai","ai_api_key":`+sent+`}`)))
		s, err := settings.GetFirst(t.Context())
		if err != nil || rec.Code != http.StatusOK || s.AiAPIKey == nil {
			t.Fatalf("%s: %d %s, %v", sent, rec.Code, rec.Body, err)
		}
		if got, err := enc.Decrypt(*s.AiAPIKey); err != nil || got != "the-key" {
			t.Errorf("after %s the key is %q, %v", sent, got, err)
		}
	}
}
