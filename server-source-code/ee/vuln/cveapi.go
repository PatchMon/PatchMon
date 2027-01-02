package vuln

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
)

const (
	defaultCVEAPIURL = "https://api.cve.ms"
	maxMatchItems    = 200
	maxResponseBytes = 8 << 20
	maxErrorBytes    = 4 << 10
	maxVulnsPerItem  = 200
	maxSearchIDs     = 500

	codeLookupsExhausted = "lookups_exhausted"
)

var errResponseTooLarge = errors.New("cveapi response is over the size cap")

var errIDsUnsupported = errors.New("cveapi does not support the ids search filter")

var errNoCredentials = errors.New("no cveapi credentials: set CVEAPI_API_KEY or activate an online licence with the pmvas module")

type cveapiClient struct {
	base      string
	apiKey    string
	http      *http.Client
	respLimit int
	usage     func(ctx context.Context, h http.Header)
	coverage  coverageCache
}

// ServiceURL is the address of the CVE service this server uses.
func ServiceURL() string {
	if base := strings.TrimRight(strings.TrimSpace(os.Getenv("CVEAPI_URL")), "/"); base != "" {
		return base
	}
	return defaultCVEAPIURL
}

func newCVEAPIClient() *cveapiClient {
	return &cveapiClient{
		base:   ServiceURL(),
		apiKey: strings.TrimSpace(os.Getenv("CVEAPI_API_KEY")),
		http: &http.Client{Timeout: 60 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		}},
	}
}

type credential struct {
	header  string
	licence bool
}

// credential picks the licence document, else the API key; a context of PatchMon Cloud gets the process-wide key only in eedev builds.
func (c *cveapiClient) credential(licenceDoc, host string) (credential, error) {
	if licenceDoc != "" && strings.HasPrefix(c.base, "https://") {
		return credential{header: "PMLIC " + licenceDoc, licence: true}, nil
	}
	if c.apiKey != "" && (host == "" || contextsUseAPIKey || hostctx.ProcessMode() == hostctx.ModeWorkspaces) {
		return credential{header: "Bearer " + c.apiKey}, nil
	}
	return credential{}, errNoCredentials
}

type matchItem struct {
	Ref    string `json:"ref,omitempty"`
	PURL   string `json:"purl,omitempty"`
	CPE    string `json:"cpe,omitempty"`
	Vendor string `json:"vendor,omitempty"`
}

type matchVia struct {
	Package string `json:"package"`
	Binary  string `json:"binary,omitempty"`
}

type matchHit struct {
	VulnID        string          `json:"vuln_id"`
	MatchedRange  string          `json:"matched_range"`
	VersionCheck  string          `json:"version_check"`
	MatchedVia    matchVia        `json:"matched_via"`
	FixedVersions []string        `json:"fixed_versions"`
	Criteria      []string        `json:"criteria,omitempty"`
	RequiresOS    bool            `json:"requires_platform,omitempty"`
	Platforms     []string        `json:"platforms,omitempty"`
	Summary       json.RawMessage `json:"summary,omitempty"`
}

type matchResult struct {
	Ref             string     `json:"ref"`
	Status          string     `json:"status"`
	Message         string     `json:"message,omitempty"`
	Vulnerabilities []matchHit `json:"vulnerabilities"`
	Total           int        `json:"total_vulnerabilities"`
	Truncated       bool       `json:"truncated"`
	// CoverageGap names the sources that the CVE service lacks for the item.
	CoverageGap []string `json:"coverage_gap"`
}

type matchResponse struct {
	Results []matchResult `json:"results"`
}

type apiError struct {
	Status int
	Body   string
	full   []byte
	reset  string
}

func (e *apiError) Error() string {
	return fmt.Sprintf("cveapi returned %d: %s", e.Status, e.Body)
}

func (e *apiError) code() string {
	var body struct {
		Error string `json:"error"`
	}
	_ = json.Unmarshal(e.full, &body)
	return body.Error
}

func lookupsRefusal(err error) *apiError {
	var ae *apiError
	if errors.As(err, &ae) && ae.code() == codeLookupsExhausted {
		return ae
	}
	return nil
}

func tryAgainSoon(err error) bool {
	var ae *apiError
	return errors.As(err, &ae) && ae.Status == http.StatusTooManyRequests && ae.code() != codeLookupsExhausted
}

func (c *cveapiClient) fields(cred credential) []string {
	f := []string{"published", "cvss", "flags", "enrichment.epss", "enrichment.kev"}
	if !cred.licence {
		f = append(f, "summary")
	}
	return f
}

func (c *cveapiClient) match(ctx context.Context, cred credential, path string, items []matchItem) ([]matchResult, error) {
	body := map[string]any{
		"items":   items,
		"options": map[string]any{"max_vulns_per_item": maxVulnsPerItem, "fields": c.fields(cred)},
	}
	var out matchResponse
	if err := c.do(ctx, cred, http.MethodPost, path, body, &out); err != nil {
		return nil, err
	}
	return out.Results, nil
}

// lookupUsage is cveapi's report of the licence's monthly lookup pool, from the X-Lookups-* headers.
type lookupUsage struct {
	Used     string `json:"used"`
	Included string `json:"included"`
	Reset    string `json:"reset"`
}

func usageFrom(h http.Header) *lookupUsage {
	if h == nil || h.Get("X-Lookups-Used") == "" {
		return nil
	}
	return &lookupUsage{Used: h.Get("X-Lookups-Used"), Included: h.Get("X-Lookups-Included"), Reset: h.Get("X-Lookups-Reset")}
}

func (c *cveapiClient) vuln(ctx context.Context, cred credential, id string) (json.RawMessage, *lookupUsage, error) {
	var out json.RawMessage
	h, err := c.doH(ctx, cred, http.MethodGet, "/v1/vuln/"+url.PathEscape(id), nil, &out)
	if err != nil {
		if lookupsRefusal(err) != nil {
			return nil, usageFrom(h), errLookupsExhausted
		}
		return nil, usageFrom(h), err
	}
	return out, usageFrom(h), nil
}

// searchID returns the projection of one CVE through /v1/search, or nil when cveapi does not know it.
func (c *cveapiClient) searchID(ctx context.Context, cred credential, id string) (json.RawMessage, error) {
	body := map[string]any{"id_prefix": id, "limit": 2, "fields": append([]string{"id"}, c.fields(cred)...)}
	var out struct {
		Results []json.RawMessage `json:"results"`
	}
	if err := c.do(ctx, cred, http.MethodPost, "/v1/search", body, &out); err != nil {
		return nil, err
	}
	for _, r := range out.Results {
		var head struct {
			ID string `json:"id"`
		}
		if json.Unmarshal(r, &head) == nil && head.ID == id {
			return r, nil
		}
	}
	return nil, nil
}

// searchIDs returns the projection of each CVE id cveapi knows, keyed by id, through one /v1/search request.
func (c *cveapiClient) searchIDs(ctx context.Context, cred credential, ids []string) (map[string]json.RawMessage, error) {
	body := map[string]any{"ids": ids, "fields": append([]string{"id"}, c.fields(cred)...)}
	var out struct {
		Results []json.RawMessage `json:"results"`
	}
	if err := c.do(ctx, cred, http.MethodPost, "/v1/search", body, &out); err != nil {
		if idsRejected(err) {
			return nil, errIDsUnsupported
		}
		return nil, err
	}
	want := make(map[string]bool, len(ids))
	for _, id := range ids {
		want[id] = true
	}
	docs := make(map[string]json.RawMessage, len(out.Results))
	for _, r := range out.Results {
		var head struct {
			ID string `json:"id"`
		}
		if json.Unmarshal(r, &head) == nil && want[head.ID] {
			docs[head.ID] = r
		}
	}
	return docs, nil
}

// idsRejected matches the 400 a cveapi without the ids filter gives for the unknown body field.
func idsRejected(err error) bool {
	var ae *apiError
	if !errors.As(err, &ae) || ae.Status != http.StatusBadRequest {
		return false
	}
	var body struct {
		Error   string `json:"error"`
		Field   string `json:"field"`
		Message string `json:"message"`
	}
	if json.Unmarshal([]byte(ae.Body), &body) != nil || body.Error != "invalid_request" {
		return false
	}
	return body.Field == "body" && strings.Contains(body.Message, `unknown field "ids"`)
}

func (c *cveapiClient) do(ctx context.Context, cred credential, method, path string, in, out any) error {
	_, err := c.doH(ctx, cred, method, path, in, out)
	return err
}

func (c *cveapiClient) doH(ctx context.Context, cred credential, method, path string, in, out any) (http.Header, error) {
	var rdr io.Reader
	if in != nil {
		b, err := json.Marshal(in)
		if err != nil {
			return nil, err
		}
		rdr = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.base+path, rdr)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", cred.header)
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "PatchMon-Server")
	if in != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	if c.usage != nil && resp.Header.Get("X-Lookups-Used") != "" {
		c.usage(ctx, resp.Header)
	}
	limit := c.respLimit
	if limit <= 0 {
		limit = maxResponseBytes
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, int64(limit)+1))
	if err != nil {
		return nil, err
	}
	if len(raw) > limit {
		return resp.Header, fmt.Errorf("%w (%d bytes)", errResponseTooLarge, limit)
	}
	if resp.StatusCode/100 != 2 {
		kept := bytes.Clone(raw[:min(len(raw), maxErrorBytes)])
		return resp.Header, &apiError{Status: resp.StatusCode, Body: string(kept[:min(len(kept), 300)]), full: kept, reset: resp.Header.Get("X-Lookups-Reset")}
	}
	return resp.Header, json.Unmarshal(raw, out)
}
