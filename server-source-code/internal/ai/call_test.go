package ai

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

var calls = map[string]func(context.Context, string, string, []Message, *callOptions) (string, error){
	"openrouter": callOpenRouter, "anthropic": callAnthropic, "openai": callOpenAI, "gemini": callGemini,
}

type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestEveryProviderHasACall(t *testing.T) {
	for id := range providers {
		if calls[id] == nil {
			t.Errorf("%s is not covered by the tests in this file", id)
		}
	}
}

func TestCallsHaveALimitAndEndWhenTheUserLeaves(t *testing.T) {
	defer func() { client.Transport = nil }()
	for id, call := range calls {
		var limit time.Duration
		client.Transport = roundTrip(func(r *http.Request) (*http.Response, error) {
			if d, ok := r.Context().Deadline(); ok {
				limit = time.Until(d)
			}
			select {
			case <-r.Context().Done():
				return nil, r.Context().Err()
			case <-time.After(200 * time.Millisecond):
				return &http.Response{StatusCode: http.StatusTeapot, Header: http.Header{}, Body: io.NopCloser(strings.NewReader("answered")), Request: r}, nil
			}
		})
		run := func(ctx context.Context) string {
			_, err := call(ctx, "key", "", []Message{{Role: "user", Content: "hi"}}, &callOptions{maxTokens: 100})
			if err == nil {
				t.Fatalf("%s: no error", id)
			}
			return err.Error()
		}

		left, leave := context.WithCancel(t.Context())
		time.AfterFunc(20*time.Millisecond, leave)
		if got := run(left); !strings.Contains(got, "could not be reached") {
			t.Errorf("%s: the user left, got %q", id, got)
		}
		if limit < callTimeout-5*time.Second || limit > callTimeout {
			t.Errorf("%s: the call may take %s, want %s", id, limit, callTimeout)
		}

		request, cancel := context.WithTimeout(t.Context(), 20*time.Millisecond)
		if got := run(request); !strings.Contains(got, "answered") {
			t.Errorf("%s: the request's own deadline ended the call: %q", id, got)
		}
		cancel()
	}
}

func TestProviderCallsDoNotFollowRedirects(t *testing.T) {
	followed := false
	other := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { followed = true }))
	defer other.Close()
	for id, call := range calls {
		withProviderServer(t, id, func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, other.URL, http.StatusTemporaryRedirect)
		})
		if _, err := call(t.Context(), "key", "", []Message{{Role: "user", Content: "hi"}}, &callOptions{maxTokens: 100}); err == nil || followed {
			t.Errorf("%s: followed %v, %v", id, followed, err)
		}
	}
}

func TestAnAnswerThatBreaksOffIsAnError(t *testing.T) {
	for id, call := range calls {
		withProviderServer(t, id, func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Length", "1000")
			_, _ = io.WriteString(w, `{"half`)
		})
		if _, err := call(t.Context(), "key", "", []Message{{Role: "user", Content: "hi"}}, &callOptions{maxTokens: 100}); err == nil || !strings.Contains(err.Error(), "could not be reached") {
			t.Errorf("%s: %v", id, err)
		}
	}
}
