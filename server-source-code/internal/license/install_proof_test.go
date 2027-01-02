package license

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
)

func proofClient(t *testing.T, h http.HandlerFunc) *client {
	t.Helper()
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	return newClient(Config{ServerURL: srv.URL, Online: true, ProductVersion: "2.2.0", allowLocalHTTP: true})
}

func TestInstallProofRequest(t *testing.T) {
	c := proofClient(t, func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		var in map[string]string
		if json.Unmarshal(body, &in) != nil || len(in) != 2 || in["install_id"] != "install-1" || in["audience"] != "patchmon-portal" {
			t.Errorf("body = %s", body)
		}
		if r.Method != http.MethodPost || r.URL.Path != "/v1/install-proofs" || r.Header.Get("Authorization") != "Bearer activation-token" || r.Header.Get("User-Agent") != "PatchMon/2.2.0" {
			t.Errorf("%s %s %v", r.Method, r.URL, r.Header)
		}
		_, _ = w.Write([]byte(`{"proof":"pmip1_abc","expires_at":"2026-12-21T23:30:00Z"}`))
	})
	if got, err := c.installProof(context.Background(), "activation-token", "install-1", ProofForPortal); err != nil || got != "pmip1_abc" {
		t.Errorf("proof = %q, %v", got, err)
	}
}

func TestInstallProofRefusals(t *testing.T) {
	for name, c := range map[string]struct {
		status int
		header string
		body   string
		code   string
		retry  time.Duration
	}{
		"unknown activation": {401, "", `{"code":"activation_unknown"}`, "activation_unknown", 0},
		"revoked":            {422, "", `{"code":"licence_inactive","reason":"revoked"}`, "licence_inactive", 0},
		"rate limited":       {429, "120", `{"code":"rate_limited"}`, "rate_limited", 2 * time.Minute},
		"empty proof":        {200, "", `{}`, "invalid_answer", 0},
	} {
		t.Run(name, func(t *testing.T) {
			cl := proofClient(t, func(w http.ResponseWriter, _ *http.Request) {
				if c.header != "" {
					w.Header().Set("Retry-After", c.header)
				}
				w.WriteHeader(c.status)
				_, _ = w.Write([]byte(c.body))
			})
			_, err := cl.installProof(context.Background(), "secret-token", "i", ProofForPortal)
			var pe *ProofError
			if !errors.As(err, &pe) || pe.Code != c.code || pe.RetryAfter != c.retry {
				t.Fatalf("err = %#v", err)
			}
			if strings.Contains(err.Error(), "secret-token") {
				t.Error("the error holds the token")
			}
		})
	}
	down := proofClient(t, func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(502) })
	if _, err := down.installProof(context.Background(), "t", "i", ProofForPortal); !errors.Is(err, ErrProofUnavailable) || !errors.Is(err, ErrProofServerError) {
		t.Errorf("502: %v", err)
	}
	gone := httptest.NewServer(http.NotFoundHandler())
	c := newClient(Config{ServerURL: gone.URL, Online: true, allowLocalHTTP: true})
	gone.Close()
	if _, err := c.installProof(context.Background(), "t", "i", ProofForPortal); !errors.Is(err, ErrProofUnavailable) || errors.Is(err, ErrProofServerError) {
		t.Errorf("no connection: %v", err)
	}
}

func TestProofBlocked(t *testing.T) {
	on := &Service{cfg: Config{ServerURL: "https://licence.example.test", Online: true}}
	off := &Service{cfg: Config{ServerURL: "https://licence.example.test"}}
	for name, c := range map[string]struct {
		s    *Service
		st   store.LicenseState
		want string
	}{
		"online":          {on, store.LicenseState{Source: SourceOnline, ActivationTokenEnc: "x"}, ""},
		"none":            {on, store.LicenseState{Source: SourceNone}, ProofNoLicence},
		"file":            {on, store.LicenseState{Source: SourceFile}, ProofOfflineLicence},
		"provisioned":     {on, store.LicenseState{Source: SourceProvisioned}, ProofOfflineLicence},
		"calls disabled":  {off, store.LicenseState{Source: SourceOnline, ActivationTokenEnc: "x"}, ProofOfflineLicence},
		"none, calls off": {off, store.LicenseState{Source: SourceNone}, ProofNoLicence},
	} {
		if got := c.s.proofBlocked(&c.st); got != c.want {
			t.Errorf("%s: %q, want %q", name, got, c.want)
		}
	}
}
