// Package servertest starts whole servers with the engine of workspaces.
package servertest

import (
	"crypto/rand"
	"crypto/rsa"
	"encoding/base64"
	"encoding/json"
	"math/big"
	"net/http"
	"net/http/httptest"
	"os"
	"regexp"
	"testing"

	"golang.org/x/crypto/bcrypt"

	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtest"
)

func TestMain(m *testing.M) { os.Exit(pgtest.Main(m)) }

func bcryptHash(t *testing.T, password string, cost int) string {
	t.Helper()
	b, err := bcrypt.GenerateFromPassword([]byte(password), cost)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func jsonField(t *testing.T, rec *httptest.ResponseRecorder, name string) string {
	t.Helper()
	var out map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	v, _ := out[name].(string)
	if v == "" {
		t.Fatalf("no %s: %d %s", name, rec.Code, rec.Body)
	}
	return v
}

var scrubbers = []struct {
	re *regexp.Regexp
	to string
}{
	{regexp.MustCompile(`eyJ[\w-]+\.[\w-]+\.[\w-]+`), "JWT"},
	{regexp.MustCompile(`[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}`), "ID"},
	{regexp.MustCompile(`\d{4}-\d\d-\d\d[T ][\d:.]+(Z|[+-]\d\d:?\d\d)?`), "TIME"},
	{regexp.MustCompile(`http://127\.0\.0\.1:\d+`), "IDP"},
	{regexp.MustCompile(`[0-9a-f]{64}`), "HEX"},
	{regexp.MustCompile(`[A-Za-z0-9_-]{43}`), "RANDOM"},
	{regexp.MustCompile(`tfa:used:ID:\d+`), "tfa:used:ID:STEP"},
	{regexp.MustCompile(`"(remaining_seconds|retry_after|uptime_seconds|used_memory_bytes)":\d+`), `"$1":N`},
	{regexp.MustCompile(`"database":\{"response_ms":[\d.]+,"size_bytes":\d+\}`), `"database":FIGURES`},
	{regexp.MustCompile(`"response_ms":[\d.]+`), `"response_ms":N`},
}

func scrub(v string) string {
	for _, s := range scrubbers {
		v = s.re.ReplaceAllString(v, s.to)
	}
	return v
}

// newIdentityProvider answers what a server reads before it sends somebody there to sign in.
func newIdentityProvider(t *testing.T) *httptest.Server {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	answer := func(path string, body func() any) {
		mux.HandleFunc(path, func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(body())
		})
	}
	answer("/.well-known/openid-configuration", func() any {
		u := srv.URL
		return map[string]any{"issuer": u, "authorization_endpoint": u + "/authorize", "token_endpoint": u + "/token", "jwks_uri": u + "/jwks", "userinfo_endpoint": u + "/userinfo", "id_token_signing_alg_values_supported": []string{"RS256"}}
	})
	answer("/jwks", func() any {
		enc := base64.RawURLEncoding
		return map[string]any{"keys": []map[string]string{{"kty": "RSA", "kid": "k1", "use": "sig", "alg": "RS256", "n": enc.EncodeToString(key.N.Bytes()), "e": enc.EncodeToString(big.NewInt(int64(key.E)).Bytes())}}}
	})
	return srv
}
