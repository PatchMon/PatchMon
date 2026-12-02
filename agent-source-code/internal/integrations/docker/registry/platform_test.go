package registry

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

func digestOf(body string) string {
	sum := sha256.Sum256([]byte(body))
	return "sha256:" + hex.EncodeToString(sum[:])
}

func fakeDigest(n int) string {
	return fmt.Sprintf("sha256:%064x", n)
}

func TestPlatformDigest(t *testing.T) {
	index := fmt.Sprintf(`{"schemaVersion":2,"mediaType":"application/vnd.oci.image.index.v1+json","manifests":[
		{"digest":%q,"platform":{"os":"linux","architecture":"amd64"}},
		{"digest":%q,"platform":{"os":"linux","architecture":"arm64","variant":"v8"}},
		{"digest":%q,"platform":{"os":"linux","architecture":"arm","variant":"v6"}},
		{"digest":%q,"platform":{"os":"linux","architecture":"arm","variant":"v7"}},
		{"digest":%q,"platform":{"os":"unknown","architecture":"unknown"}}]}`,
		fakeDigest(1), fakeDigest(2), fakeDigest(3), fakeDigest(4), fakeDigest(5))
	single := `{"schemaVersion":2,"mediaType":"application/vnd.oci.image.manifest.v1+json","config":{"digest":"sha256:x"}}`
	ambiguous := fmt.Sprintf(`{"manifests":[
		{"digest":%q,"platform":{"os":"windows","architecture":"amd64","os.version":"10.0.17763.1"}},
		{"digest":%q,"platform":{"os":"windows","architecture":"amd64","os.version":"10.0.20348.1"}}]}`,
		fakeDigest(6), fakeDigest(7))
	bodies := map[string]string{digestOf(index): index, digestOf(single): single, digestOf(ambiguous): ambiguous}
	tampered := fakeDigest(99)
	bodies[tampered] = index

	var gets atomic.Int32
	reg := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ref := r.URL.Path[strings.LastIndex(r.URL.Path, "/")+1:]
		body, ok := bodies[ref]
		if !ok {
			http.NotFound(w, r)
			return
		}
		gets.Add(1)
		_, _ = w.Write([]byte(body))
	}))
	defer reg.Close()
	c := newClient(reg, nil)
	ref := refFor(reg, "library/postgres", "17-alpine")
	ctx := context.Background()

	tests := []struct {
		name    string
		digest  string
		p       Platform
		want    string
		wantErr error
	}{
		{"amd64", digestOf(index), Platform{OS: "linux", Architecture: "amd64"}, fakeDigest(1), nil},
		{"arm64 without variant", digestOf(index), Platform{OS: "linux", Architecture: "arm64"}, fakeDigest(2), nil},
		{"arm v6", digestOf(index), Platform{OS: "linux", Architecture: "arm", Variant: "v6"}, fakeDigest(3), nil},
		{"arm v7", digestOf(index), Platform{OS: "linux", Architecture: "arm", Variant: "v7"}, fakeDigest(4), nil},
		{"arm without variant", digestOf(index), Platform{OS: "linux", Architecture: "arm"}, "", ErrNoPlatform},
		{"platform missing", digestOf(index), Platform{OS: "linux", Architecture: "s390x"}, "", ErrNoPlatform},
		{"single manifest", digestOf(single), Platform{OS: "linux", Architecture: "amd64"}, digestOf(single), nil},
		{"ambiguous entries", digestOf(ambiguous), Platform{OS: "windows", Architecture: "amd64"}, "", ErrNoPlatform},
		{"body does not match digest", tampered, Platform{OS: "linux", Architecture: "amd64"}, "", ErrNoDigest},
		{"deleted manifest list", fakeDigest(100), Platform{OS: "linux", Architecture: "amd64"}, "", ErrNotFound},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := c.PlatformDigest(ctx, ref, tt.digest, tt.p)
			if got != tt.want || !errors.Is(err, tt.wantErr) {
				t.Fatalf("PlatformDigest = %q, %v; want %q, %v", got, err, tt.want, tt.wantErr)
			}
		})
	}

	before := gets.Load()
	if _, err := c.PlatformDigest(ctx, ref, digestOf(index), Platform{OS: "linux", Architecture: "amd64"}); err != nil {
		t.Fatal(err)
	}
	if _, err := c.PlatformDigest(ctx, ref, tampered, Platform{OS: "linux", Architecture: "amd64"}); !errors.Is(err, ErrNoDigest) {
		t.Fatal(err)
	}
	if gets.Load() != before {
		t.Errorf("manifest list fetched again although its digest result is cached")
	}
}
