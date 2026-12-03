package ai

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/PatchMon/PatchMon/server-source-code/internal/models"
	"github.com/PatchMon/PatchMon/server-source-code/internal/util"
)

func strPtr(s string) *string { return &s }

func TestValidateBaseURL(t *testing.T) {
	cases := []struct {
		in, want string
		ok       bool
	}{
		{"http://localhost:8080/v1", "http://localhost:8080/v1", true},
		{"  https://ai.example.internal/v1/  ", "https://ai.example.internal/v1", true},
		{"http://192.168.1.20:11434/v1", "http://192.168.1.20:11434/v1", true},
		{"http://[::1]:8080", "http://[::1]:8080", true},
		{"", "", false},
		{"localhost:8080", "", false},
		{"ftp://host/v1", "", false},
		{"file:///etc/passwd", "", false},
		{"http://", "", false},
		{"http://user:pass@host/v1", "", false},
		{"http://host/v1?key=x", "", false},
		{"http://host/v1#frag", "", false},
	}
	for _, c := range cases {
		got, err := ValidateBaseURL(c.in)
		if (err == nil) != c.ok {
			t.Errorf("ValidateBaseURL(%q) err = %v, want ok=%v", c.in, err, c.ok)
			continue
		}
		if got != c.want {
			t.Errorf("ValidateBaseURL(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

func TestReady(t *testing.T) {
	cases := []struct {
		name                 string
		s                    models.Settings
		keyValid, keyInvalid bool
		want                 bool
	}{
		{"built-in with key", models.Settings{AiProvider: "openai"}, true, false, true},
		{"built-in without key", models.Settings{AiProvider: "openai"}, false, false, false},
		{"custom without key", models.Settings{AiProvider: ProviderCustom, AiBaseURL: strPtr("http://h/v1"), AiModel: strPtr("llama3")}, false, false, true},
		{"custom without url", models.Settings{AiProvider: ProviderCustom, AiModel: strPtr("llama3")}, false, false, false},
		{"custom without model", models.Settings{AiProvider: ProviderCustom, AiBaseURL: strPtr("http://h/v1")}, false, false, false},
		{"custom with undecryptable key", models.Settings{AiProvider: ProviderCustom, AiBaseURL: strPtr("http://h/v1"), AiModel: strPtr("llama3")}, false, true, false},
	}
	for _, c := range cases {
		if got := Ready(&c.s, c.keyValid, c.keyInvalid); got != c.want {
			t.Errorf("%s: Ready = %v, want %v", c.name, got, c.want)
		}
	}
}

func TestResolveModelKeepsCustomModel(t *testing.T) {
	if got := ResolveModel(ProviderCustom, "llama3.1:8b"); got != "llama3.1:8b" {
		t.Fatalf("got %q", got)
	}
	if got := ResolveModel(ProviderCustom, ""); got != "" {
		t.Fatalf("got %q, want empty", got)
	}
}

func TestCallCustomRequest(t *testing.T) {
	for _, key := range []string{"", "sk-local"} {
		var gotPath, gotAuth string
		var gotBody map[string]interface{}
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			gotPath = r.URL.Path
			gotAuth = r.Header.Get("Authorization")
			_ = json.NewDecoder(r.Body).Decode(&gotBody)
			_, _ = io.WriteString(w, `{"choices":[{"message":{"content":"ls -la"},"finish_reason":"stop"}]}`)
		}))
		got, err := callCustom(srv.URL+"/v1/", key, "llama3", []Message{{Role: "user", Content: "hi"}}, &callOptions{maxTokens: 100, temperature: 0.2})
		srv.Close()
		if err != nil {
			t.Fatal(err)
		}
		if got != "ls -la" {
			t.Errorf("got %q", got)
		}
		if gotPath != "/v1/chat/completions" {
			t.Errorf("path = %q", gotPath)
		}
		wantAuth := ""
		if key != "" {
			wantAuth = "Bearer " + key
		}
		if gotAuth != wantAuth {
			t.Errorf("key %q: Authorization = %q, want %q", key, gotAuth, wantAuth)
		}
		if gotBody["model"] != "llama3" {
			t.Errorf("model = %v", gotBody["model"])
		}
	}
}

func TestCallCustomTruncatesErrorBody(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = io.WriteString(w, strings.Repeat("x", 5000))
	}))
	defer srv.Close()
	_, err := callCustom(srv.URL, "", "m", nil, &callOptions{maxTokens: 10})
	if err == nil {
		t.Fatal("expected error")
	}
	if len(err.Error()) > maxCustomErrorBody+100 {
		t.Fatalf("error is %d bytes, want it capped", len(err.Error()))
	}
}

func TestCallCustomRejectsMissingConfig(t *testing.T) {
	if _, err := callCustom("", "", "m", nil, &callOptions{}); err == nil {
		t.Error("want error for missing base URL")
	}
	if _, err := callCustom("http://localhost:1", "", "", nil, &callOptions{}); err == nil {
		t.Error("want error for missing model")
	}
}

func TestCallAICustomWithoutKey(t *testing.T) {
	t.Setenv("AI_ENCRYPTION_KEY", "")
	t.Setenv("SESSION_SECRET", "test-secret")
	enc, err := util.NewEncryption()
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "" {
			t.Errorf("unexpected Authorization header")
		}
		_, _ = io.WriteString(w, `{"choices":[{"message":{"content":"Connection successful!"}}]}`)
	}))
	defer srv.Close()
	s := &models.Settings{AiProvider: ProviderCustom, AiBaseURL: strPtr(srv.URL), AiModel: strPtr("llama3")}
	got, err := NewService(enc).GetAssistance(s, "ping", "", nil)
	if err != nil {
		t.Fatal(err)
	}
	if got != "Connection successful!" {
		t.Fatalf("got %q", got)
	}
}
