package accountlink

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

func example(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", "portal", name+".json"))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// sameKeys fails when the portal's example and our type differ in any key or value.
func sameKeys(t *testing.T, name string, raw []byte, into any) {
	t.Helper()
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if err := d.Decode(into); err != nil {
		t.Errorf("%s: %v", name, err)
		return
	}
	back, err := json.Marshal(into)
	if err != nil {
		t.Fatal(err)
	}
	var want, got any
	if json.Unmarshal(raw, &want) != nil || json.Unmarshal(back, &got) != nil || !reflect.DeepEqual(want, got) {
		t.Errorf("%s:\n%s\nread as\n%s", name, raw, back)
	}
}

func TestPortalExamplesMatchOurTypes(t *testing.T) {
	type cover struct {
		Cover
		AsOf time.Time `json:"as_of"`
	}
	var list struct {
		Tickets []Ticket `json:"tickets"`
		Page    int      `json:"page"`
		PerPage int      `json:"per_page"`
		Total   int      `json:"total"`
		Support cover    `json:"support"`
	}
	sameKeys(t, "tickets", example(t, "tickets.response"), &list)
	sameKeys(t, "ticket", example(t, "ticket.response"), &TicketDetail{})
	sameKeys(t, "reply", example(t, "reply.response"), &CreatedReply{})
	var made struct {
		Ticket  Ticket `json:"ticket"`
		Support cover  `json:"support"`
	}
	sameKeys(t, "tickets-create", example(t, "tickets-create.response"), &made)
	for _, name := range []string{"server-support.response", "server-support-unlimited.response"} {
		var srv struct {
			Status     string    `json:"status"`
			Deployment string    `json:"deployment"`
			Company    string    `json:"company"`
			ProofDueAt time.Time `json:"proof_due_at"`
			Support    cover     `json:"support"`
		}
		sameKeys(t, name, example(t, name), &srv)
	}
}

func TestPortalExamplesThroughTheClient(t *testing.T) {
	f := newTicketFixture(t)
	block := func(name string) string {
		var v struct {
			Support json.RawMessage `json:"support"`
		}
		if err := json.Unmarshal(example(t, name), &v); err != nil {
			t.Fatal(err)
		}
		return string(v.Support)
	}
	for name, want := range map[string]string{
		"server-support.response":           `"unlimited":false,"allowed":6,"used":2,"over":0`,
		"server-support-unlimited.response": `"unlimited":true,"allowed":null,"used":2,"over":null`,
		"server-support-unknown.response":   `"unknown":true`,
	} {
		f.advance(6 * time.Minute)
		f.portal.SetSupport(readNow(f, block(name)))
		v, err := f.s.Cover(f.a)
		if err != nil || !strings.Contains(asJSON(t, v), want) {
			t.Errorf("%s: %s, %v", name, asJSON(t, v), err)
		}
	}
	f.link(f.a, "u1")
	f.portal.SetTickets(readNow(f, string(example(t, "tickets.response"))))
	l, err := f.s.Tickets(f.a, f.who(f.a, "u1"), TicketQuery{})
	if err != nil || l.Total != 1 || l.Tickets[0].Subject != "Agent offline" || *l.Support.Allowed != 6 {
		t.Errorf("%+v, %v", l, err)
	}
}

func TestPortalErrorExamples(t *testing.T) {
	files, err := filepath.Glob(filepath.Join("testdata", "portal", "error-*.json"))
	if err != nil || len(files) < 20 {
		t.Fatalf("%d examples, %v", len(files), err)
	}
	for _, file := range files {
		name := strings.TrimSuffix(strings.TrimPrefix(filepath.Base(file), "error-"), ".json")
		status, code, _ := strings.Cut(name, "-")
		code = strings.ReplaceAll(code, "-", "_")
		reason := ""
		if v, ok := strings.CutPrefix(code, "code_invalid_"); ok {
			code, reason = "code_invalid", v
		} else if code == "declined" || code == "full_contact" || code == "joins_closed" {
			code, reason = "access_denied", code
		}
		raw := example(t, "error-"+name)
		var shape struct {
			Error       string              `json:"error"`
			Description *string             `json:"error_description"`
			Reason      *string             `json:"reason"`
			Fields      map[string][]string `json:"fields"`
			RetryAfter  *int                `json:"retry_after"`
		}
		sameKeys(t, name, raw, &shape)
		c := stubClient(t, func(w http.ResponseWriter, _ *http.Request) {
			n := map[string]int{"400": 400, "401": 401, "403": 403, "404": 404, "409": 409, "410": 410, "413": 413, "422": 422, "429": 429, "500": 500, "503": 503}[status]
			w.WriteHeader(n)
			_, _ = w.Write(raw)
		})
		_, err := c.tickets(t.Context(), "x", TicketQuery{State: "open", Page: 1, PerPage: 20})
		if status == "500" {
			if !errors.Is(err, ErrUnavailable) {
				t.Errorf("%s: %v", name, err)
			}
			continue
		}
		var ae *APIError
		if !errors.As(err, &ae) || ae.Code != code || shape.Error != code {
			t.Errorf("%s: %#v", name, err)
			continue
		}
		if (reason != "" || code == "access_denied") && ae.Reason != reason {
			t.Errorf("%s: reason %q, want %q", name, ae.Reason, reason)
		}
		if shape.RetryAfter != nil && ae.RetryAfter != time.Duration(*shape.RetryAfter)*time.Second {
			t.Errorf("%s: retry after %v", name, ae.RetryAfter)
		}
	}
}

func TestFieldNamesFromThePortal(t *testing.T) {
	rec := httptest.NewRecorder()
	rec.WriteHeader(422)
	_, _ = rec.WriteString(`{"error":"validation_failed","fields":{"files.0":["x"],"files":["y"],"subject":["secret text"],"proof":["z"]}}`)
	_, err := decodeAnswer(rec.Result(), nil)
	var ae *APIError
	if !errors.As(err, &ae) || !reflect.DeepEqual(ae.Fields, []string{"subject", "files"}) {
		t.Errorf("%#v", err)
	}
	for _, none := range []string{`[]`, `null`, `{}`, `["subject"]`, `"subject"`} {
		rec := httptest.NewRecorder()
		rec.WriteHeader(422)
		_, _ = rec.WriteString(`{"error":"validation_failed","fields":` + none + `}`)
		_, err := decodeAnswer(rec.Result(), nil)
		if !errors.As(err, &ae) || ae.Code != "validation_failed" || len(ae.Fields) != 0 {
			t.Errorf("fields %s: %#v", none, err)
		}
	}
}
