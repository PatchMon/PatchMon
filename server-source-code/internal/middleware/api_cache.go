package middleware

import (
	"context"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/apiscope"
	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
)

const (
	apiCacheFor        = 45 * time.Second
	apiCacheEntryMax   = 1 << 20
	apiCacheContextMax = 4 << 20
	apiCacheMax        = 32 << 20
)

// apiCacheKey holds the database itself, so that an address which gets another database cannot meet the answers of the old one.
type apiCacheKey struct {
	db            *database.DB
	context       string
	groups, query string
}

type apiCacheEntry struct {
	body  []byte
	size  int
	until time.Time
}

// apiCache keeps the answers of heavy reads for a short time. Equal requests at the same time are worked out once.
type apiCache struct {
	mu        sync.Mutex
	entries   map[apiCacheKey]apiCacheEntry
	busy      map[apiCacheKey]chan struct{}
	size      int
	ofContext map[string]int
	// writes counts the writes of each context, so that an answer whose read began before one of them is not kept.
	writes map[string]uint64
	now    func() time.Time
}

func newAPICache() *apiCache {
	return &apiCache{entries: map[apiCacheKey]apiCacheEntry{}, busy: map[apiCacheKey]chan struct{}{}, ofContext: map[string]int{}, writes: map[string]uint64{}, now: time.Now}
}

func cacheKeyFor(r *http.Request, d *database.DB) apiCacheKey {
	groups := "all hosts"
	if limit := apiscope.Groups(r.Context()); limit != nil {
		sorted := slices.Clone(limit)
		slices.Sort(sorted)
		groups = "groups " + strings.Join(sorted, " ")
	}
	return apiCacheKey{db: d, context: hostctx.TenantHostKey(r.Context()), groups: groups, query: r.URL.Path + "?" + r.URL.Query().Encode()}
}

// take returns a kept answer, or leave to call when the caller has worked it out. Both are nil when ctx ended first.
func (c *apiCache) take(ctx context.Context, k apiCacheKey) (body []byte, leave func(body []byte)) {
	for {
		c.mu.Lock()
		c.dropOld()
		if e, ok := c.entries[k]; ok {
			c.mu.Unlock()
			return e.body, nil
		}
		wait := c.busy[k]
		if wait == nil {
			done := make(chan struct{})
			c.busy[k] = done
			writes := c.writes[k.context]
			c.mu.Unlock()
			return nil, func(body []byte) {
				c.mu.Lock()
				defer c.mu.Unlock()
				delete(c.busy, k)
				close(done)
				if c.writes[k.context] == writes {
					c.keep(k, body)
				}
			}
		}
		c.mu.Unlock()
		select {
		case <-wait:
		case <-ctx.Done():
			return nil, nil
		}
	}
}

func (c *apiCache) keep(k apiCacheKey, body []byte) {
	size := len(body) + len(k.query) + len(k.groups) + len(k.context) + 200
	if body == nil || size > apiCacheEntryMax {
		return
	}
	if c.ofContext[k.context]+size > apiCacheContextMax || c.size+size > apiCacheMax {
		return
	}
	c.entries[k] = apiCacheEntry{body: body, size: size, until: c.now().Add(apiCacheFor)}
	c.size += size
	c.ofContext[k.context] += size
}

func (c *apiCache) dropOld() {
	now := c.now()
	for k, e := range c.entries {
		if !now.Before(e.until) {
			c.drop(k, e)
		}
	}
}

func (c *apiCache) drop(k apiCacheKey, e apiCacheEntry) {
	delete(c.entries, k)
	c.size -= e.size
	if c.ofContext[k.context] -= e.size; c.ofContext[k.context] <= 0 {
		delete(c.ofContext, k.context)
	}
}

// written drops the answers of the request's context after a write.
func (c *apiCache) written(ctx context.Context) {
	name := hostctx.TenantHostKey(ctx)
	c.mu.Lock()
	defer c.mu.Unlock()
	c.writes[name]++
	for k, e := range c.entries {
		if k.context == name {
			c.drop(k, e)
		}
	}
}

// serve answers r from the cache, or with next and keeps a good answer.
func (c *apiCache) serve(w http.ResponseWriter, r *http.Request, d *database.DB, next http.Handler) {
	body, leave := c.take(r.Context(), cacheKeyFor(r, d))
	if body != nil {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(body)
		return
	}
	if leave == nil {
		return
	}
	kept := &keepingWriter{ResponseWriter: w}
	defer func() { leave(kept.answer()) }()
	next.ServeHTTP(kept, r)
	kept.whole = true
}

// keepingWriter copies an answer of up to apiCacheEntryMax bytes.
type keepingWriter struct {
	http.ResponseWriter
	body   []byte
	status int
	whole  bool
	large  bool
}

func (k *keepingWriter) Unwrap() http.ResponseWriter { return k.ResponseWriter }

func (k *keepingWriter) WriteHeader(code int) {
	if k.status == 0 {
		k.status = code
	}
	k.ResponseWriter.WriteHeader(code)
}

func (k *keepingWriter) Write(b []byte) (int, error) {
	if k.status == 0 {
		k.status = http.StatusOK
	}
	if k.large = k.large || len(k.body)+len(b) > apiCacheEntryMax; k.large {
		k.body = nil
	} else {
		k.body = append(k.body, b...)
	}
	return k.ResponseWriter.Write(b)
}

func (k *keepingWriter) answer() []byte {
	if !k.whole || k.large || k.status != http.StatusOK || len(k.body) == 0 {
		return nil
	}
	return k.body
}
