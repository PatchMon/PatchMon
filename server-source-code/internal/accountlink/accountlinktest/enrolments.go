package accountlinktest

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
)

// RightCode is the code in every email the stub sends.
const RightCode = "246813"

// Enrolment is what the stub knows of one request to join.
type Enrolment struct {
	ID, Client, User, Email, First, Last, Origin string
	// Status is code_sent, awaiting_owner, confirmed or ended.
	Status string
	tries  int
}

type answer struct {
	status int
	body   string
	times  int
}

// RefuseWith makes the next times calls to path answer with a whole body. The paths of an enrolment are /enrolments, and
// /enrolments/confirm, /enrolments/resend and /enrolments/cancel without its id.
func (p *Portal) RefuseWith(path string, status int, body string, times int) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.answers == nil {
		p.answers = map[string]*answer{}
	}
	p.answers[path] = &answer{status, body, times}
}

// Approve is the owner's yes to a user with that email.
func (p *Portal) Approve(user, email string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.approved == nil {
		p.approved = map[string]bool{}
	}
	p.approved[user+"|"+email] = true
}

// LoseConfirms makes the next n confirms take effect and then drops the connection.
func (p *Portal) LoseConfirms(n int) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.loseConfirms = n
}

// Enrolments lists every request to join, oldest first.
func (p *Portal) Enrolments() []Enrolment {
	p.mu.Lock()
	defer p.mu.Unlock()
	out := make([]Enrolment, len(p.enrolments))
	for i, e := range p.enrolments {
		out[i] = *e
	}
	return out
}

func enrolmentCall(method, path string) (id, kind string) {
	rest, ok := strings.CutPrefix(path, "/enrolments/")
	if !ok {
		return "", path
	}
	id, step, _ := strings.Cut(rest, "/")
	if step == "" && method == http.MethodDelete {
		step = "cancel"
	}
	return id, "/enrolments/" + step
}

func (p *Portal) enrol(w http.ResponseWriter, client, id, kind string, body map[string]string) {
	if kind == "/enrolments" {
		for _, e := range p.enrolments {
			if e.Client == client && e.User == body["user_ref"] && e.Status == "code_sent" {
				e.Status = "ended"
			}
		}
		p.n++
		e := &Enrolment{ID: fmt.Sprintf("enr_%026d", p.n), Client: client, User: body["user_ref"], Email: body["email"], First: body["first_name"],
			Last: body["last_name"], Origin: body["email_origin"], Status: "code_sent"}
		p.enrolments = append(p.enrolments, e)
		p.sent(w, e)
		return
	}
	var e *Enrolment
	for _, v := range p.enrolments {
		if v.ID == id && (kind == "/enrolments/cancel" || (v.Client == client && v.User == body["user_ref"])) {
			e = v
		}
	}
	if kind == "/enrolments/cancel" {
		if e != nil && (e.Status == "code_sent" || e.Status == "awaiting_owner") {
			e.Status = "ended"
		}
		w.WriteHeader(http.StatusNoContent)
		return
	}
	switch {
	case e == nil:
		refuseWith(w, http.StatusNotFound, "not_found", "")
	case e.Status != "code_sent":
		refuseWith(w, http.StatusGone, "code_invalid", "used")
	case kind == "/enrolments/resend":
		e.tries = 0
		p.sent(w, e)
	case e.tries >= 5:
		refuseWith(w, http.StatusGone, "code_invalid", "too_many_tries")
	case body["code"] != RightCode:
		e.tries++
		reason := "wrong_code"
		if e.tries >= 5 {
			reason = "too_many_tries"
		}
		refuseWith(w, http.StatusGone, "code_invalid", reason)
	case p.loseConfirms > 0:
		p.loseConfirms--
		p.decide(httptest.NewRecorder(), client, e)
		panic(http.ErrAbortHandler)
	default:
		p.decide(w, client, e)
	}
}

func (p *Portal) sent(w http.ResponseWriter, e *Enrolment) {
	_, host, _ := strings.Cut(e.Email, "@")
	w.WriteHeader(http.StatusAccepted)
	_, _ = fmt.Fprintf(w, `{"enrolment_id":%q,"expires_in":900,"sent_to":%q}`, e.ID, e.Email[:1]+"***@"+host)
}

func (p *Portal) decide(w http.ResponseWriter, client string, e *Enrolment) {
	for _, old := range p.enrolments {
		if old.User == e.User && old.Status == "awaiting_owner" {
			old.Status = "ended"
		}
	}
	vouched := e.Origin == "admin" || e.Origin == "sso_verified" || e.Origin == "portal"
	if !vouched && !p.approved[e.User+"|"+e.Email] {
		e.Status = "awaiting_owner"
		w.WriteHeader(http.StatusAccepted)
		_, _ = w.Write([]byte(`{"status":"awaiting_owner","expires_in":1209600}`))
		return
	}
	e.Status = "confirmed"
	for _, g := range p.grants {
		if g.client == client && g.user == e.User {
			g.ended = true
		}
	}
	scope := "plan tickets"
	if p.scope != "" {
		scope = p.scope
	}
	p.n++
	id := fmt.Sprintf("gr_%d", p.n)
	g := &grant{client: client, user: e.User, scope: scope, current: fmt.Sprintf("pmlr1_%d", p.n), access: fmt.Sprintf("pmla1_%d", p.n)}
	p.grants[id] = g
	_, _ = fmt.Fprintf(w, `{"access_token":%q,"token_type":"Bearer","expires_in":%d,"refresh_token":%q,"refresh_expires_in":5184000,"scope":%q,"grant_id":%q,"account":{"contact":{"email":%q}}}`,
		g.access, p.expiresIn, g.current, scope, id, e.Email)
}
