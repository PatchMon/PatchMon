package vuln

import (
	"context"
	"net/http"
	"strings"
	"sync"
	"time"

	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
)

const (
	coverageTTL     = 15 * time.Minute
	coverageRetry   = 5 * time.Minute
	coverageTimeout = 3 * time.Second
)

type coverageCache struct {
	mu      sync.Mutex
	missing []string
	until   time.Time
	asking  bool
}

// missingFamilies names the systems for which the CVE service says that it lacks every source. The answer is about the service, not about
// a context, so all contexts of the process share it. A page that finds another one asking gets the older answer.
func (c *cveapiClient) missingFamilies(ctx context.Context, cred credential) []string {
	c.coverage.mu.Lock()
	if c.coverage.asking || time.Now().Before(c.coverage.until) {
		defer c.coverage.mu.Unlock()
		return c.coverage.missing
	}
	c.coverage.asking = true
	c.coverage.mu.Unlock()

	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), coverageTimeout)
	defer cancel()
	var out struct {
		Families []struct {
			Family      string   `json:"family"`
			Ecosystems  []string `json:"ecosystems"`
			CoverageGap []string `json:"coverage_gap"`
		} `json:"families"`
	}
	err := c.do(ctx, cred, http.MethodGet, "/v1/match/ecosystems", nil, &out)

	c.coverage.mu.Lock()
	defer c.coverage.mu.Unlock()
	c.coverage.asking = false
	if err != nil {
		c.coverage.until = time.Now().Add(coverageRetry)
		return c.coverage.missing
	}
	c.coverage.missing, c.coverage.until = nil, time.Now().Add(coverageTTL)
	for _, f := range out.Families {
		if f.Family != "" && len(f.Ecosystems) == 0 && len(f.CoverageGap) > 0 {
			c.coverage.missing = append(c.coverage.missing, strings.ToLower(f.Family))
		}
	}
	return c.coverage.missing
}

func (a *api) lacksCoverage(ctx context.Context, osType string) bool {
	if a.cve == nil {
		return false
	}
	doc, host := "", hostctx.TenantHostKey(ctx)
	if a.d.License != nil {
		doc = a.d.License.OnlineDocument(ctx, host, Module)
	}
	cred, err := a.cve.credential(doc, host)
	if err != nil {
		return false
	}
	return namesFamily(osType, a.cve.missingFamilies(ctx, cred))
}

func namesFamily(osType string, families []string) bool {
	words := strings.ToLower(strings.TrimSpace(osType)) + " "
	for _, f := range families {
		if rest, ok := strings.CutPrefix(words, f); ok && rest != "" && strings.ContainsAny(rest[:1], " -_/") {
			return true
		}
	}
	return false
}
