package accountlink

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/netguard"
)

const (
	metaPath         = "/meta"
	apiPath          = "/api/patchmon/v1"
	contractVersion  = 1
	callTimeout      = 10 * time.Second
	maxResponseBytes = 1 << 20

	grantAssertion = "urn:patchmon:grant-type:portal-assertion"
	grantRefresh   = "refresh_token"
)

// Error codes of the portal API that change what happens next.
const (
	codeInvalidGrant       = "invalid_grant"
	codeInvalidClient      = "invalid_client"
	codeInvalidToken       = "invalid_token"
	codeNotFound           = "not_found"
	codeAccessDenied       = "access_denied"
	codeProofRequired      = "proof_required"
	codeBillingRole        = "billing_role_required"
	codeInsufficientScope  = "insufficient_scope"
	codeInvalidScope       = "invalid_scope"
	codeUnsupportedGrant   = "unsupported_grant_type"
	codeRateLimited        = "rate_limited"
	codeLinkDisabled       = "link_disabled"
	codeCoverUnknown       = "cover_unknown"
	codeTemporarilyUnavail = "temporarily_unavailable"
	codeInvalidAnswer      = "invalid_answer"
)

var ErrUnavailable = errors.New("account link: the portal is not answering")

// APIError is a refusal by the portal. The portal's own description is dropped on purpose.
type APIError struct {
	Status     int
	Code       string
	Reason     string
	RetryAfter time.Duration
	Fields     []string
}

func (e *APIError) Error() string {
	return fmt.Sprintf("account link: portal answered %d %s", e.Status, e.Code)
}

func hasCode(err error, code string) bool {
	var ae *APIError
	return errors.As(err, &ae) && ae.Code == code
}

type client struct {
	base    string
	version string
	http    *http.Client
	files   *http.Client
	guard   *breakers
	links   *breakers
	onBug   func(ctx context.Context, route, code string)
}

func newClient(origin, version string, hc *http.Client, contexts func() int) *client {
	if hc == nil {
		hc = netguard.OperatorClient(callTimeout)
	}
	c := *hc
	c.Timeout = callTimeout
	c.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	files := c
	files.Timeout = 0
	return &client{base: origin + apiPath, version: version, http: &c, files: &files, guard: newBreakers(contexts), links: newBreakers(contexts)}
}

type credential struct {
	clientID string
	secret   string
}

func (c credential) apply(r *http.Request) { r.SetBasicAuth(c.clientID, c.secret) }

type bearer string

func (b bearer) apply(r *http.Request) { r.Header.Set("Authorization", "Bearer "+string(b)) }

type authoriser interface{ apply(*http.Request) }

func (c *client) postJSON(ctx context.Context, path string, auth authoriser, in, out any) error {
	b, err := json.Marshal(in)
	if err != nil {
		return err
	}
	return c.do(ctx, http.MethodPost, path, auth, "application/json", b, out)
}

func (c *client) postForm(ctx context.Context, path string, auth authoriser, form url.Values, out any) error {
	return c.do(ctx, http.MethodPost, path, auth, "application/x-www-form-urlencoded", []byte(form.Encode()), out)
}

func (c *client) get(ctx context.Context, path string, auth authoriser, out any) error {
	return c.do(ctx, http.MethodGet, path, auth, "", nil, out)
}

func (c *client) do(ctx context.Context, method, path string, auth authoriser, contentType string, body []byte, out any) error {
	req, err := http.NewRequestWithContext(ctx, method, c.base+path, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "PatchMon/"+c.version)
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	if auth != nil {
		auth.apply(req)
	}
	host, own := hostctx.TenantHostKey(ctx), path != metaPath
	guard := c.guard
	if path == portalLinksPath {
		if c.stopped(ctx) {
			return ErrUnavailable
		}
		guard = c.links
	}
	if !guard.allow(host, own) {
		return ErrUnavailable
	}
	result, err := c.send(req, out)
	guard.done(host, own, result)
	c.report(ctx, path, err)
	return err
}

// report notes a refusal that means this version of PatchMon asked for something wrong. It names the kind of route and nothing else.
func (c *client) report(ctx context.Context, path string, err error) {
	var ae *APIError
	if c.onBug == nil || !errors.As(err, &ae) || ae.Status < 400 {
		return
	}
	switch ae.Code {
	case codeInvalidRequest, codeInvalidScope, codeUnsupportedGrant:
		route, _, _ := strings.Cut(strings.TrimPrefix(path, "/"), "/")
		route, _, _ = strings.Cut(route, "?")
		c.onBug(ctx, route, ae.Code)
	}
}

func (c *client) send(req *http.Request, out any) (outcome, error) {
	resp, err := c.http.Do(req)
	if err != nil {
		return failed(err)
	}
	defer func() { _ = resp.Body.Close() }()
	return decodeAnswer(resp, out)
}

func decodeAnswer(resp *http.Response, out any) (outcome, error) {
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes+1))
	if err != nil {
		return failed(err)
	}
	invalid := &APIError{Status: resp.StatusCode, Code: codeInvalidAnswer}
	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		if len(raw) > maxResponseBytes || (out != nil && json.Unmarshal(raw, out) != nil) {
			return outcomeAnswered, invalid
		}
		return outcomeAnswered, nil
	}
	if resp.StatusCode < 400 || len(raw) > maxResponseBytes {
		return outcomeAnswered, invalid
	}
	ae := parseError(resp, raw)
	if resp.StatusCode >= 500 {
		known := ae.Code == codeLinkDisabled || ae.Code == codeCoverUnknown || ae.Code == codeTemporarilyUnavail
		if known && resp.StatusCode == http.StatusServiceUnavailable {
			return outcomeAnswered, ae
		}
		return outcomeServerError, ErrUnavailable
	}
	return outcomeAnswered, ae
}

func failed(err error) (outcome, error) {
	if errors.Is(err, context.Canceled) {
		return outcomeIgnored, context.Canceled
	}
	return outcomeFailed, ErrUnavailable
}

func parseError(resp *http.Response, raw []byte) *APIError {
	var p struct {
		Error      string          `json:"error"`
		Reason     string          `json:"reason"`
		RetryAfter *int            `json:"retry_after"`
		Fields     json.RawMessage `json:"fields"`
	}
	ae := &APIError{Status: resp.StatusCode, Code: codeInvalidAnswer}
	if json.Unmarshal(raw, &p) == nil && p.Error != "" {
		ae.Code, ae.Reason = cleanCode(p.Error), cleanCode(p.Reason)
	}
	// PHP writes an empty object as [].
	var fields map[string]json.RawMessage
	_ = json.Unmarshal(p.Fields, &fields)
	for _, name := range []string{"subject", "description", "impact", "body", "files", "email", "first_name", "last_name"} {
		for given := range fields {
			if (given == name || strings.HasPrefix(given, name+".")) && !slices.Contains(ae.Fields, name) {
				ae.Fields = append(ae.Fields, name)
			}
		}
	}
	secs := 0
	if p.RetryAfter != nil {
		secs = *p.RetryAfter
	} else if v, err := strconv.Atoi(resp.Header.Get("Retry-After")); err == nil {
		secs = v
	}
	ae.RetryAfter = time.Duration(min(max(secs, 0), 24*60*60)) * time.Second
	return ae
}

func cleanCode(v string) string {
	if len(v) > 64 || strings.Trim(v, "abcdefghijklmnopqrstuvwxyz0123456789_") != "" {
		return codeInvalidAnswer
	}
	return v
}

type metaAnswer struct {
	Enabled  bool     `json:"enabled"`
	Contract int      `json:"contract"`
	Scopes   []string `json:"scopes"`
	// Screens is empty while signed-in portal links are switched off at the portal, also when their scope is still listed.
	Screens screenList `json:"screens"`
}

// screenList reads anything but a list of names as an empty one: it is only about portal links, and must not cost the rest of /meta.
type screenList []string

func (l *screenList) UnmarshalJSON(b []byte) error {
	var names []string
	if json.Unmarshal(b, &names) == nil {
		*l = names
	}
	return nil
}

func (c *client) meta(ctx context.Context) (metaAnswer, error) {
	var out metaAnswer
	err := c.get(ctx, metaPath, nil, &out)
	return out, err
}

type registerAnswer struct {
	ClientID     string     `json:"client_id"`
	ClientSecret string     `json:"client_secret"`
	Status       string     `json:"status"`
	Company      string     `json:"company"`
	ProofDueAt   *time.Time `json:"proof_due_at"`
}

func (c *client) register(ctx context.Context, proof, returnOrigin string) (registerAnswer, error) {
	var out registerAnswer
	err := c.postJSON(ctx, "/servers", nil, map[string]string{"proof": proof, "return_origin": returnOrigin, "product_version": c.version}, &out)
	if err == nil && (out.ClientID == "" || out.ClientSecret == "" || out.Status != "active") {
		err = &APIError{Status: http.StatusCreated, Code: codeInvalidAnswer}
	}
	return out, err
}

type serverAnswer struct {
	Status     string       `json:"status"`
	Company    string       `json:"company"`
	ProofDueAt *time.Time   `json:"proof_due_at"`
	Support    *coverAnswer `json:"support"`
}

func (c *client) prove(ctx context.Context, cred credential, proof string) (serverAnswer, error) {
	var out serverAnswer
	err := c.postJSON(ctx, "/server/prove", cred, map[string]string{"proof": proof, "product_version": c.version}, &out)
	return out, err
}

func (c *client) server(ctx context.Context, cred credential) (serverAnswer, error) {
	var out serverAnswer
	err := c.get(ctx, "/server", cred, &out)
	return out, err
}

type tokenAnswer struct {
	AccessToken      string `json:"access_token"`
	ExpiresIn        int64  `json:"expires_in"`
	RefreshToken     string `json:"refresh_token"`
	RefreshExpiresIn int64  `json:"refresh_expires_in"`
	Scope            string `json:"scope"`
	GrantID          string `json:"grant_id"`
	Account          struct {
		Contact struct {
			Email string `json:"email"`
		} `json:"contact"`
	} `json:"account"`
}

func (a tokenAnswer) complete() bool {
	return a.AccessToken != "" && a.RefreshToken != "" && a.GrantID != "" && a.ExpiresIn > 0 && a.RefreshExpiresIn > 0
}

func (c *client) token(ctx context.Context, cred credential, form url.Values) (tokenAnswer, error) {
	var out tokenAnswer
	err := c.postForm(ctx, "/oauth/token", cred, form, &out)
	if err == nil && !out.complete() {
		err = &APIError{Status: http.StatusOK, Code: codeInvalidAnswer}
	}
	return out, err
}

func (c *client) exchange(ctx context.Context, cred credential, assertion, userRef string, scopes []string) (tokenAnswer, error) {
	return c.token(ctx, cred, url.Values{"grant_type": {grantAssertion}, "assertion": {assertion}, "user_ref": {userRef}, "scope": {strings.Join(scopes, " ")}})
}

func (c *client) refresh(ctx context.Context, cred credential, refreshToken string) (tokenAnswer, error) {
	return c.token(ctx, cred, url.Values{"grant_type": {grantRefresh}, "refresh_token": {refreshToken}})
}

func (c *client) revoke(ctx context.Context, cred credential, token string) error {
	return c.postForm(ctx, "/oauth/revoke", cred, url.Values{"token": {token}}, nil)
}

type Billing struct {
	Card        *BillingCard     `json:"card"`
	DirectDebit bool             `json:"direct_debit"`
	Plan        *BillingPlan     `json:"plan"`
	Invoices    []BillingInvoice `json:"invoices"`
	Page        int              `json:"page"`
	PerPage     int              `json:"per_page"`
	Total       int              `json:"total"`
}

type BillingCard struct {
	Brand    string `json:"brand"`
	Last4    string `json:"last4"`
	ExpMonth int    `json:"exp_month"`
	ExpYear  int    `json:"exp_year"`
	Status   string `json:"status"`
}

type BillingPlan struct {
	Name     string  `json:"name"`
	RenewsOn *string `json:"renews_on"`
	Cycle    *string `json:"cycle"`
}

// BillingInvoice is one invoice; amounts are in minor units.
type BillingInvoice struct {
	ID        string  `json:"id"`
	Number    string  `json:"number"`
	Status    string  `json:"status"`
	IssueDate *string `json:"issue_date"`
	DueDate   *string `json:"due_date"`
	Currency  string  `json:"currency"`
	Amount    int64   `json:"amount"`
	Mixed     bool    `json:"mixed"`
	Balance   *int64  `json:"balance"`
}

func (c *client) billing(ctx context.Context, access string, page int) (*Billing, error) {
	var out Billing
	if err := c.get(ctx, "/billing?page="+strconv.Itoa(page), bearer(access), &out); err != nil {
		return nil, err
	}
	if out.Invoices == nil {
		out.Invoices = []BillingInvoice{}
	}
	return &out, nil
}
