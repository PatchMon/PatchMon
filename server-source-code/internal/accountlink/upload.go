package accountlink

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/redis/go-redis/v9"

	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
)

const (
	maxFiles     = 10
	maxFileBytes = 20 << 20
	maxAllBytes  = 25 << 20
	maxDownload  = 21 << 20
	maxNameRunes = 150

	// MaxUploadBody leaves room for the text fields around 25 MB of files.
	MaxUploadBody = 26 << 20

	filesField = "files[]"

	codeInvalidRequest   = "invalid_request"
	codeValidationFailed = "validation_failed"
	codeTooLarge         = "too_large"
	codeConflict         = "idempotency_conflict"

	eventTicketCreated = "support_ticket_created"
	eventTicketReplied = "support_ticket_replied"
)

// partHeaderMax bounds the headers of one part. The standard reader alone would hold megabytes of them.
const (
	partHeaderMax = 16 << 10
	readAhead     = 8 << 10
)

// Form is a multipart upload that is read part by part and never stored.
type Form struct {
	parts *multipart.Reader
	src   *meteredReader
}

type meteredReader struct {
	src    io.Reader
	budget int
	metred bool
}

func (m *meteredReader) Read(p []byte) (int, error) {
	if m.metred {
		if m.budget <= 0 {
			return 0, errMalformed
		}
		p = p[:min(len(p), m.budget)]
	}
	n, err := m.src.Read(p)
	m.budget -= n
	return n, err
}

func NewForm(contentType string, body io.Reader) (*Form, error) {
	kind, params, err := mime.ParseMediaType(contentType)
	if err != nil || kind != "multipart/form-data" || params["boundary"] == "" {
		return nil, refuse(codeInvalidRequest)
	}
	src := &meteredReader{src: body}
	return &Form{parts: multipart.NewReader(src, params["boundary"]), src: src}, nil
}

// next returns the next part. The one before it must have been read to its end.
func (f *Form) next() (*multipart.Part, error) {
	f.src.metred, f.src.budget = true, partHeaderMax+readAhead
	defer func() { f.src.metred = false }()
	return f.parts.NextPart()
}

type textRule struct {
	name     string
	max      int
	required bool
	oneOf    []string
}

var (
	ticketFields = []textRule{
		{name: "subject", max: 250, required: true},
		{name: "description", max: 20_000, required: true},
		{name: "impact", max: 20, oneOf: []string{"single_user", "users_2_10", "department", "site", "company"}},
	}
	replyFields = []textRule{{name: "body", max: 20_000, required: true}}
)

func refuse(code string, fields ...string) error { return &APIError{Code: code, Fields: fields} }

// Actor is the signed-in user a change is made for.
type Actor struct {
	UserID    string
	IPAddress string
	UserAgent string
}

type CreatedTicket struct {
	Ticket  Ticket    `json:"ticket"`
	Support CoverView `json:"support"`
}

type CreatedReply struct {
	Message TicketMessage `json:"message"`
}

// CreateTicket streams the form to the portal. It is sent now or not at all: nothing is kept to send later.
func (s *Service) CreateTicket(t *Transfer, who Actor, key string, form *Form) (*CreatedTicket, error) {
	var a struct {
		Ticket  Ticket       `json:"ticket"`
		Support *coverAnswer `json:"support"`
	}
	tok, install, err := s.sendForm(t, who.UserID, "/tickets", key, ticketLimit, ticketFields, form, &a)
	if err != nil {
		return nil, err
	}
	ctx, cancel := afterwards(t.ctx)
	defer cancel()
	out := &CreatedTicket{Ticket: a.Ticket, Support: s.coverView(a.Support)}
	s.keepCover(ctx, install, tok.link.ClientID, out.Support)
	s.recordTicket(ctx, eventTicketCreated, who, tok, a.Ticket.Reference)
	return out, nil
}

func (s *Service) ReplyToTicket(t *Transfer, who Actor, reference, key string, form *Form) (*CreatedReply, error) {
	path, err := ticketPath(reference, "/replies")
	if err != nil {
		return nil, err
	}
	var out CreatedReply
	tok, _, err := s.sendForm(t, who.UserID, path, key, replyLimit, replyFields, form, &out)
	if err != nil {
		return nil, err
	}
	ctx, cancel := afterwards(t.ctx)
	defer cancel()
	out.Message = cleanMessages([]TicketMessage{out.Message})[0]
	s.recordTicket(ctx, eventTicketReplied, who, tok, reference)
	return &out, nil
}

func afterwards(ctx context.Context) (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.WithoutCancel(ctx), callTimeout+waitLimit)
}

func (s *Service) recordTicket(ctx context.Context, event string, who Actor, tok *personToken, reference string) {
	s.ticketsChanged(ctx, tok.link.GrantID)
	if s.audit == nil {
		return
	}
	meta := map[string]any{}
	if ValidTicketReference(reference) {
		meta["reference"] = reference
	}
	if err := s.audit.Record(ctx, store.AuditEntry{Event: event, ActorUserID: who.UserID, IPAddress: who.IPAddress, UserAgent: who.UserAgent, Success: true, Metadata: meta}); err != nil {
		s.logWarn(ctx, "support ticket audit not written", err)
	}
}

func (s *Service) sendForm(t *Transfer, userID, path, key string, most sendLimit, rules []textRule, form *Form, out any) (*personToken, string, error) {
	_, install, err := s.linkFor(t.ctx, userID, ScopeTickets)
	if err != nil {
		return nil, "", err
	}
	if s.client.stopped(t.ctx) {
		return nil, "", ErrUnavailable
	}
	texts, file, err := readTexts(form, rules)
	if err != nil {
		return nil, "", s.transferError(t, err)
	}
	tok, err := s.tokenFor(t.ctx, userID, "", transferMargin)
	if err != nil {
		return nil, "", err
	}

	if err := s.heldBack(t.ctx, tok.link.GrantID); err != nil {
		return nil, "", err
	}
	if err := s.countSend(t.ctx, userID, key, most); err != nil {
		return nil, "", err
	}

	pr, pw := io.Pipe()
	mw := multipart.NewWriter(pw)
	copied := make(chan error, 1)
	go func() {
		err := errors.New("upload not finished")
		defer func() {
			if p := recover(); p != nil {
				err = fmt.Errorf("panic: %v", p)
			}
			_ = pw.CloseWithError(err)
			copied <- err
		}()
		if err = writeForm(mw, rules, texts, form, file); err == nil {
			t.allSent()
		}
	}()
	resp, err := s.client.transfer(t.ctx, http.MethodPost, path, tok.access, mw.FormDataContentType(), key, pr)
	answered := err == nil
	if answered {
		// Closing the pipe before the answer is read would tear down the connection that carries it.
		_, err = decodeAnswer(resp, out)
		_ = resp.Body.Close()
		s.client.report(t.ctx, path, err)
	}
	_ = pr.CloseWithError(errStopped)
	var copyErr error
	select {
	case copyErr = <-copied:
	default:
		if !t.uploaded() {
			t.stopReading()
		}
		copyErr = <-copied
	}
	if err == nil {
		return tok, install, nil
	}
	if !hasAnswer(err) || hasCode(err, codeConflict) {
		after, cancel := afterwards(t.ctx)
		s.ticketsChanged(after, tok.link.GrantID)
		cancel()
	}
	if copyErr != nil && !errors.Is(copyErr, errStopped) && !hasAnswer(err) {
		return nil, "", s.transferError(t, copyErr)
	}
	if !answered || t.TimedOut() {
		return nil, "", s.transferError(t, err)
	}
	return nil, "", s.settleTransfer(t, tok, err)
}

func hasAnswer(err error) bool {
	var ae *APIError
	return errors.As(err, &ae) && ae.Code != codeInvalidAnswer
}

type sendLimit struct {
	name string
	max  int
}

var (
	ticketLimit = sendLimit{name: "ticket", max: 10}
	replyLimit  = sendLimit{name: "reply", max: 30}
)

const sendWindow = time.Hour

// A key that was counted is not counted again, so a retry after a lost answer always goes through.
var countSendScript = redis.NewScript(`
if redis.call("EXISTS", KEYS[1]) == 1 then return 0 end
local n = tonumber(redis.call("GET", KEYS[2]) or "0")
if n >= tonumber(ARGV[1]) then return math.max(redis.call("PTTL", KEYS[2]), 1) end
redis.call("INCR", KEYS[2])
if n == 0 then redis.call("PEXPIRE", KEYS[2], ARGV[2]) end
redis.call("SET", KEYS[1], "1", "PX", ARGV[3])
return 0`)

func (s *Service) countSend(ctx context.Context, userID, key string, most sendLimit) error {
	rdb := s.rdb(ctx)
	if rdb == nil {
		return ErrUnavailable
	}
	sum := sha256.Sum256([]byte(key))
	base := "acctlink:sends:" + most.name + ":" + userID
	wait, err := countSendScript.Run(ctx, rdb, []string{hostctx.TenantKey(ctx, base+":"+hex.EncodeToString(sum[:])), hostctx.TenantKey(ctx, base)},
		most.max, sendWindow.Milliseconds(), (24 * time.Hour).Milliseconds()).Int64()
	if err != nil {
		return ErrUnavailable
	}
	if wait > 0 {
		return &APIError{Code: codeRateLimited, RetryAfter: time.Duration(wait) * time.Millisecond}
	}
	return nil
}

var errStopped = errors.New("account link: the portal answered before the upload ended")

func (s *Service) transferError(t *Transfer, err error) error {
	var ae *APIError
	var large *http.MaxBytesError
	switch {
	case t.TimedOut():
		return ErrTransferTimeout
	case errors.As(err, &ae):
		return ae
	case errors.As(err, &large):
		return refuse(codeTooLarge, "files")
	case t.ctx.Err() != nil:
		return context.Canceled
	case errors.Is(err, errMalformed):
		return refuse(codeInvalidRequest)
	}
	return ErrUnavailable
}

// settleTransfer handles a refusal that asks for a new proof or token. The body is gone, so the person sends it again with the same key.
func (s *Service) settleTransfer(t *Transfer, tok *personToken, err error) error {
	ctx, cancel := afterwards(t.ctx)
	defer cancel()
	switch {
	case hasCode(err, codeProofRequired):
		if perr := s.proveFor(ctx, tok); perr != nil {
			return perr
		}
		return ErrUnavailable
	case hasCode(err, codeInvalidToken):
		if _, terr := s.token(ctx, tok.link.UserID, tok.access); terr != nil {
			return terr
		}
		return ErrUnavailable
	}
	var ae *APIError
	if errors.As(err, &ae) && ae.Code == codeTooLarge {
		return refuse(codeTooLarge, "files")
	}
	return s.settle(ctx, tok, ScopeTickets, err)
}

var errMalformed = errors.New("account link: the form cannot be read")

func malformed(err error) error {
	var large *http.MaxBytesError
	if errors.As(err, &large) {
		return err
	}
	return fmt.Errorf("%w: %w", errMalformed, err)
}

// readTexts reads the text fields, which come first, and stops at the first file.
func readTexts(form *Form, rules []textRule) (map[string]string, *multipart.Part, error) {
	texts := map[string]string{}
	var file *multipart.Part
	for {
		part, err := form.next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, nil, malformed(err)
		}
		if part.FormName() == filesField {
			file = part
			break
		}
		i := slices.IndexFunc(rules, func(r textRule) bool { return r.name == part.FormName() })
		if i < 0 || part.FileName() != "" {
			return nil, nil, refuse(codeInvalidRequest)
		}
		if _, twice := texts[rules[i].name]; twice {
			return nil, nil, refuse(codeInvalidRequest)
		}
		limit := int64(rules[i].max*utf8.UTFMax*2 + 1)
		b, err := io.ReadAll(io.LimitReader(part, limit))
		if err != nil {
			return nil, nil, malformed(err)
		}
		if _, err := io.Copy(io.Discard, part); err != nil {
			return nil, nil, malformed(err)
		}
		texts[rules[i].name] = strings.ReplaceAll(string(b), "\r\n", "\n")
	}
	var bad []string
	for _, r := range rules {
		v, given := texts[r.name]
		switch {
		case strings.TrimSpace(v) == "":
			delete(texts, r.name)
			if r.required {
				bad = append(bad, r.name)
			}
		case given && (!utf8.ValidString(v) || utf8.RuneCountInString(v) > r.max || (r.oneOf != nil && !slices.Contains(r.oneOf, v))):
			bad = append(bad, r.name)
		}
	}
	if len(bad) > 0 {
		return nil, nil, refuse(codeValidationFailed, bad...)
	}
	return texts, file, nil
}

func writeForm(mw *multipart.Writer, rules []textRule, texts map[string]string, form *Form, file *multipart.Part) error {
	for _, r := range rules {
		if v, ok := texts[r.name]; ok {
			if err := mw.WriteField(r.name, v); err != nil {
				return err
			}
		}
	}
	count, total := 0, int64(0)
	for file != nil {
		if file.FormName() != filesField || file.FileName() == "" {
			return refuse(codeInvalidRequest)
		}
		if count++; count > maxFiles {
			return refuse(codeTooLarge, "files")
		}
		dst, err := mw.CreateFormFile(filesField, CleanFileName(file.FileName()))
		if err != nil {
			return err
		}
		n, err := io.Copy(dst, io.LimitReader(file, maxFileBytes+1))
		if err != nil {
			return malformed(err)
		}
		if total += n; n > maxFileBytes || total > maxAllBytes {
			return refuse(codeTooLarge, "files")
		}
		if file, err = form.next(); err != nil && !errors.Is(err, io.EOF) {
			return malformed(err)
		}
	}
	return mw.Close()
}

// CleanFileName keeps the last path element without control, formatting or reserved characters.
func CleanFileName(v string) string {
	if i := strings.LastIndexAny(v, `/\`); i >= 0 {
		v = v[i+1:]
	}
	v = strings.Map(func(r rune) rune {
		if r == utf8.RuneError || unicode.In(r, unicode.C, unicode.Zl, unicode.Zp) || strings.ContainsRune(`"<>|:*?;%`, r) {
			return '_'
		}
		return r
	}, v)
	if runes := []rune(v); len(runes) > maxNameRunes {
		ext := ""
		if i := slices.Index(runes[len(runes)-10:], '.'); i >= 0 {
			ext = string(runes[len(runes)-10+i:])
		}
		v = string(runes[:maxNameRunes-utf8.RuneCountInString(ext)]) + ext
	}
	if v = strings.Trim(v, ". "); v == "" {
		return "file"
	}
	return v
}

func (c *client) transfer(ctx context.Context, method, path, access, contentType, key string, body io.Reader) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, method, c.base+path, body)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "*/*")
	req.Header.Set("User-Agent", "PatchMon/"+c.version)
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	if key != "" {
		req.Header.Set("Idempotency-Key", key)
	}
	bearer(access).apply(req)
	return c.files.Do(req)
}

// Attachment is one file on its way from the portal.
type Attachment struct {
	Name string
	Size int64
	Body io.ReadCloser
}

// Attachment opens a file of the user's own ticket. The name comes from the ticket, never from the answer's headers.
func (s *Service) Attachment(t *Transfer, userID, reference, id string) (*Attachment, error) {
	path, err := ticketPath(reference, "/attachments/"+id)
	if err != nil || !ValidAttachmentID(id) {
		return nil, refuse(codeNotFound)
	}
	d, err := s.Ticket(t.ctx, userID, reference)
	if err != nil {
		return nil, err
	}
	name := ""
	for _, m := range d.Messages {
		for _, a := range m.Attachments {
			if a.ID == id {
				name = CleanFileName(a.Name)
			}
		}
	}
	if name == "" {
		return nil, refuse(codeNotFound)
	}
	if s.client.stopped(t.ctx) {
		return nil, ErrUnavailable
	}
	tok, err := s.tokenFor(t.ctx, userID, "", transferMargin)
	if err != nil {
		return nil, err
	}
	resp, err := s.client.transfer(t.ctx, http.MethodGet, path, tok.access, "", "", nil)
	if err != nil {
		return nil, s.transferError(t, ErrUnavailable)
	}
	if resp.StatusCode != http.StatusOK {
		defer func() { _ = resp.Body.Close() }()
		_, err := decodeAnswer(resp, nil)
		if err == nil {
			err = ErrUnavailable
		}
		return nil, s.settleTransfer(t, tok, err)
	}
	if resp.ContentLength > maxDownload {
		_ = resp.Body.Close()
		return nil, ErrFileTooLarge
	}
	return &Attachment{Name: name, Size: resp.ContentLength, Body: &limitedBody{body: resp.Body, left: maxDownload}}, nil
}

// ErrFileTooLarge means the portal offered a file above the download limit.
var ErrFileTooLarge = errors.New("account link: the file is larger than allowed")

type limitedBody struct {
	body io.ReadCloser
	left int64
}

func (l *limitedBody) Read(p []byte) (int, error) {
	n, err := l.body.Read(p)
	if l.left -= int64(n); l.left < 0 {
		return 0, ErrFileTooLarge
	}
	return n, err
}

func (l *limitedBody) Close() error { return l.body.Close() }

func (c *client) stopped(ctx context.Context) bool {
	return c.guard.stopped(hostctx.TenantHostKey(ctx))
}

func (b *breakers) stopped(host string) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	now := b.now()
	own := b.contexts[host]
	return (b.shared.open && now.Before(b.shared.until)) || (own != nil && own.open && now.Before(own.until))
}
