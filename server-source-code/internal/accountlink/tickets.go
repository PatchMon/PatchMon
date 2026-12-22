package accountlink

import (
	"context"
	"crypto/rand"
	"fmt"
	"net/url"
	"regexp"
	"strconv"
	"time"

	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
)

const (
	ticketsFresh = time.Minute
	ticketsStale = time.Hour
	keyTickets   = "acctlink:tickets:"
	keySent      = "acctlink:sent:"

	MaxTicketPage     = 100
	MaxTicketsPerPage = 50
	TicketsPerPage    = 20
	cachedTicketPages = 10
)

var (
	ticketReference = regexp.MustCompile(`^T-(\d{4}-\d{4}|\d{6,18})$`)
	attachmentID    = regexp.MustCompile(`^\d{1,18}$`)
)

// ValidTicketReference and ValidAttachmentID guard every address built from a request: the person's token must reach no other endpoint.
func ValidTicketReference(v string) bool { return ticketReference.MatchString(v) }

func ValidAttachmentID(v string) bool { return attachmentID.MatchString(v) }

func ticketPath(reference, rest string) (string, error) {
	if !ValidTicketReference(reference) {
		return "", &APIError{Code: codeNotFound}
	}
	return "/tickets/" + url.PathEscape(reference) + rest, nil
}

type Ticket struct {
	Reference string `json:"reference"`
	Subject   string `json:"subject"`
	Status    string `json:"status"`
	CreatedAt string `json:"created_at"`
	UpdatedAt string `json:"updated_at"`
	CanReply  bool   `json:"can_reply"`
}

type TicketMessage struct {
	ID          string             `json:"id"`
	From        string             `json:"from"`
	Author      string             `json:"author"`
	Text        string             `json:"text"`
	SentAt      string             `json:"sent_at"`
	Attachments []TicketAttachment `json:"attachments"`
}

type TicketAttachment struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Size int64  `json:"size"`
}

type TicketDetail struct {
	Ticket   Ticket          `json:"ticket"`
	Messages []TicketMessage `json:"messages"`
}

type TicketQuery struct {
	State   string
	Page    int
	PerPage int
}

type TicketList struct {
	Tickets []Ticket  `json:"tickets"`
	Page    int       `json:"page"`
	PerPage int       `json:"per_page"`
	Total   int       `json:"total"`
	Support CoverView `json:"support"`
	AsOf    time.Time `json:"as_of"`
	Stale   bool      `json:"stale"`
}

type ticketsAnswer struct {
	Tickets []Ticket     `json:"tickets"`
	Total   int          `json:"total"`
	Support *coverAnswer `json:"support"`
}

func (c *client) tickets(ctx context.Context, access string, q TicketQuery) (ticketsAnswer, error) {
	var out ticketsAnswer
	form := url.Values{"page": {strconv.Itoa(q.Page)}, "per_page": {strconv.Itoa(q.PerPage)}, "state": {q.State}}
	err := c.get(ctx, "/tickets?"+form.Encode(), bearer(access), &out)
	return out, err
}

func (c *client) ticket(ctx context.Context, access, reference string) (*TicketDetail, error) {
	path, err := ticketPath(reference, "")
	if err != nil {
		return nil, err
	}
	var out TicketDetail
	if err := c.get(ctx, path, bearer(access), &out); err != nil {
		return nil, err
	}
	out.Messages = cleanMessages(out.Messages)
	return &out, nil
}

func cleanMessages(in []TicketMessage) []TicketMessage {
	if in == nil {
		return []TicketMessage{}
	}
	for i := range in {
		if in[i].Attachments == nil {
			in[i].Attachments = []TicketAttachment{}
		}
	}
	return in
}

// Tickets returns the user's own tickets for this context, the last known ones when the portal does not answer.
func (s *Service) Tickets(ctx context.Context, userID string, q TicketQuery) (*TicketList, error) {
	if q.PerPage == 0 {
		q.PerPage = TicketsPerPage
	}
	q.Page, q.PerPage = min(max(q.Page, 1), MaxTicketPage), min(max(q.PerPage, 1), MaxTicketsPerPage)
	switch q.State {
	case "":
		q.State = "open"
	case "open", "all":
	default:
		return nil, refuse(codeInvalidRequest)
	}
	l, install, err := s.linkFor(ctx, userID, ScopeTickets)
	if err != nil {
		return nil, err
	}
	field := fmt.Sprintf("%s|%d|%d", q.State, q.PerPage, q.Page)
	slot := cacheSlot{key: keyTickets + l.GrantID, field: field, row: grantRow(l.GrantID), kind: kindTickets, keep: ticketsStale}
	keep := q.PerPage == TicketsPerPage && q.Page <= cachedTicketPages
	var known *cached[TicketList]
	if keep {
		known = readCache[TicketList](ctx, s, install, slot)
		if known != nil && s.now().Sub(known.AsOf) < ticketsFresh {
			return &known.Value, nil
		}
	}
	sent := s.lastSent(ctx, l.GrantID)
	fetched, err := shared(ctx, s, "tickets|"+userID+"|"+field+"|"+sent, waitLimit, func(ctx context.Context) (*TicketList, error) {
		a, t, err := asPerson(ctx, s, userID, ScopeTickets, func(ctx context.Context, access string) (ticketsAnswer, error) {
			return s.client.tickets(ctx, access, q)
		})
		if err != nil {
			return nil, err
		}
		out := TicketList{Tickets: a.Tickets, Page: q.Page, PerPage: q.PerPage, Total: a.Total, Support: s.coverView(a.Support), AsOf: s.stamp()}
		if out.Tickets == nil {
			out.Tickets = []Ticket{}
		}
		s.keepCover(ctx, install, t.link.ClientID, out.Support)
		if keep && t.link.GrantID == l.GrantID && s.lastSent(ctx, l.GrantID) == sent {
			writeCache(ctx, s, install, slot, cached[TicketList]{AsOf: out.AsOf, Value: out})
		}
		return &out, nil
	})
	if err == nil {
		return fetched, nil
	}
	if known != nil && showsLastKnown(err) {
		known.Value.Stale, known.Value.Support.Stale = true, true
		if known.Value.Support.Cover != nil && s.coverTooOld(known.Value.Support.AsOf) {
			known.Value.Support = CoverView{Unknown: true, AsOf: s.stamp()}
		}
		return &known.Value, nil
	}
	return nil, err
}

// lastSent changes whenever the user's tickets may have changed, so that a list read before that is neither kept nor handed on.
func (s *Service) lastSent(ctx context.Context, grantID string) string {
	rdb := s.rdb(ctx)
	if rdb == nil {
		return ""
	}
	return rdb.Get(ctx, hostctx.TenantKey(ctx, keySent+grantID)).Val()
}

func (s *Service) ticketsChanged(ctx context.Context, grantID string) {
	if rdb := s.rdb(ctx); rdb != nil {
		rdb.Set(context.WithoutCancel(ctx), hostctx.TenantKey(ctx, keySent+grantID), rand.Text(), ticketsStale)
	}
	s.dropCache(ctx, keyTickets+grantID)
}

// Ticket returns one ticket with its messages. It is never cached.
func (s *Service) Ticket(ctx context.Context, userID, reference string) (*TicketDetail, error) {
	if !ValidTicketReference(reference) {
		return nil, &APIError{Code: codeNotFound}
	}
	if _, _, err := s.linkFor(ctx, userID, ScopeTickets); err != nil {
		return nil, err
	}
	return shared(ctx, s, "ticket|"+userID+"|"+reference, callTimeout+waitLimit, func(ctx context.Context) (*TicketDetail, error) {
		d, _, err := asPerson(ctx, s, userID, ScopeTickets, func(ctx context.Context, access string) (*TicketDetail, error) {
			return s.client.ticket(ctx, access, reference)
		})
		return d, err
	})
}
