package registry

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
)

const maxCachedManifests = 512

// ErrNoPlatform is returned when a manifest list has no single entry for the wanted platform.
var ErrNoPlatform = errors.New("manifest list has no unique entry for the platform")

// Platform is the OS and CPU an image was built for.
type Platform struct {
	OS           string
	Architecture string
	Variant      string
}

type platformEntry struct {
	platform Platform
	digest   string
}

type manifestEntries struct {
	isList  bool
	entries []platformEntry
	err     error
}

var manifestCache = struct {
	sync.Mutex
	m map[string]manifestEntries
}{m: make(map[string]manifestEntries)}

// PlatformDigest returns the digest of the manifest for p inside the manifest list stored at digest.
// When digest names a single-platform manifest it is returned unchanged.
func (c *Client) PlatformDigest(ctx context.Context, ref Ref, digest string, p Platform) (string, error) {
	if ref.Host == "" || ref.Repository == "" || !digestRe.MatchString(digest) || p.OS == "" || p.Architecture == "" {
		return "", ErrNoDigest
	}
	if strings.EqualFold(p.Architecture, "arm") && p.Variant == "" {
		return "", ErrNoPlatform
	}
	key := ref.Host + "/" + ref.Repository + "@" + digest
	manifestCache.Lock()
	m, ok := manifestCache.m[key]
	manifestCache.Unlock()
	if !ok {
		var err error
		m, err = withSchemes(c, ref.Host, func(scheme string, insecure bool) (manifestEntries, error) {
			return c.fetchManifestEntries(ctx, scheme, insecure, ref, digest)
		})
		if errors.Is(err, ErrNoDigest) {
			m = manifestEntries{err: err}
		} else if err != nil {
			return "", err
		}
		manifestCache.Lock()
		if len(manifestCache.m) >= maxCachedManifests {
			clear(manifestCache.m)
		}
		manifestCache.m[key] = m
		manifestCache.Unlock()
	}
	if m.err != nil {
		return "", m.err
	}
	if !m.isList {
		return digest, nil
	}
	return matchPlatform(m.entries, p)
}

func (c *Client) fetchManifestEntries(ctx context.Context, scheme string, insecure bool, ref Ref, digest string) (manifestEntries, error) {
	resp, err := c.request(ctx, scheme, insecure, ref, digest, http.MethodGet)
	if err != nil {
		return manifestEntries{}, err
	}
	defer drain(resp, maxManifestBody)
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxManifestBody+1))
	if err != nil {
		return manifestEntries{}, fmt.Errorf("%w: reading manifest: %s", ErrUnreachable, redact(err))
	}
	if len(body) == 0 || len(body) > maxManifestBody {
		return manifestEntries{}, ErrNoDigest
	}
	sum := sha256.Sum256(body)
	if "sha256:"+hex.EncodeToString(sum[:]) != digest {
		return manifestEntries{}, ErrNoDigest
	}
	var doc struct {
		Manifests *[]struct {
			Digest   string `json:"digest"`
			Platform *struct {
				OS           string `json:"os"`
				Architecture string `json:"architecture"`
				Variant      string `json:"variant"`
			} `json:"platform"`
		} `json:"manifests"`
	}
	if err := json.Unmarshal(body, &doc); err != nil {
		return manifestEntries{}, ErrNoDigest
	}
	if doc.Manifests == nil {
		return manifestEntries{}, nil
	}
	out := manifestEntries{isList: true}
	for _, e := range *doc.Manifests {
		if e.Platform == nil || !digestRe.MatchString(e.Digest) {
			continue
		}
		out.entries = append(out.entries, platformEntry{
			platform: Platform{OS: e.Platform.OS, Architecture: e.Platform.Architecture, Variant: e.Platform.Variant},
			digest:   e.Digest,
		})
	}
	return out, nil
}

func matchPlatform(entries []platformEntry, want Platform) (string, error) {
	want = normalisePlatform(want)
	match := ""
	for _, e := range entries {
		if normalisePlatform(e.platform) != want {
			continue
		}
		if match != "" && match != e.digest {
			return "", ErrNoPlatform
		}
		match = e.digest
	}
	if match == "" {
		return "", ErrNoPlatform
	}
	return match, nil
}

func normalisePlatform(p Platform) Platform {
	p.OS = strings.ToLower(p.OS)
	p.Architecture = strings.ToLower(p.Architecture)
	p.Variant = strings.ToLower(p.Variant)
	if p.Variant == "" {
		switch p.Architecture {
		case "arm64":
			p.Variant = "v8"
		case "amd64":
			p.Variant = "v1"
		}
	}
	return p
}
