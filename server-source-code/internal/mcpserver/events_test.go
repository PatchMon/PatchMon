package mcpserver

import (
	"context"
	"fmt"
	"math/rand/v2"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/PatchMon/PatchMon/server-source-code/internal/middleware"
	"github.com/PatchMon/PatchMon/server-source-code/internal/notifications"
)

type recordedEvents struct {
	mu     sync.Mutex
	events []notifications.Event
	stored func() bool
	early  int
	full   bool
	asked  int
	taken  int
	// reserved is told about each place that is taken.
	reserved func(context.Context)
}

func (e *recordedEvents) Reserve(ctx context.Context) (func(context.Context, string, func(context.Context, string) notifications.Event), func(), bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.asked++
	if e.full {
		return func(context.Context, string, func(context.Context, string) notifications.Event) {}, func() {}, false
	}
	e.taken++
	if e.reserved != nil {
		e.reserved(ctx)
	}
	used := false
	give := func() {
		if !used {
			used = true
			e.taken--
		}
	}
	return func(ctx context.Context, _ string, build func(context.Context, string) notifications.Event) {
			e.mu.Lock()
			defer e.mu.Unlock()
			if e.stored != nil && !e.stored() {
				e.early++
			}
			e.events = append(e.events, build(ctx, "alice"))
			give()
		}, func() {
			e.mu.Lock()
			defer e.mu.Unlock()
			give()
		}, true
}

func (e *recordedEvents) take() []notifications.Event {
	e.mu.Lock()
	defer e.mu.Unlock()
	out := e.events
	e.events = nil
	return out
}

func (f *fixture) clientStored(id string) bool {
	var n int
	err := f.db.RawQueryRow(context.Background(), `SELECT count(*) FROM mcp_oauth_clients WHERE id = $1`, id).Scan(&n)
	return err == nil && n == 1
}

func (f *fixture) newMetadataClient() (*metadataHost, string, url.Values) {
	h := newMetadataHost(f.t)
	f.s.cimd = h.dialer(true)
	path := "/" + uuid.NewString() + "/client"
	id := h.set(path, "", nil, 0)
	h.set(path, metadataDoc(id), nil, 0)
	return h, id, f.metadataQuery(id, "http://127.0.0.1:43123/callback")
}

func (f *fixture) expireMetadata(id string) {
	f.t.Helper()
	if _, err := f.db.Exec(context.Background(), `UPDATE mcp_oauth_clients SET metadata_expires_at = now() - interval '1 minute' WHERE id = $1`, id); err != nil {
		f.t.Fatal(err)
	}
	f.s.cimdCache.forget()
}

func TestAMetadataClientRaisesOneEventWhenItIsAdded(t *testing.T) {
	f := newFixture(t)
	h, id, q := f.newMetadataClient()
	events := &recordedEvents{stored: func() bool { return f.clientStored(id) }}
	f.s.SetEvents(events)
	connect := func(want int) {
		t.Helper()
		if out := f.browser("GET", "/oauth/authorize?"+q.Encode(), nil); out.Code != want {
			t.Fatalf("%d %s", out.Code, out.Body)
		}
	}
	connect(200)
	got := events.take()
	if len(got) != 1 || events.early != 0 {
		t.Fatalf("%d events, %d before the client was stored", len(got), events.early)
	}
	page := f.browser("GET", "/oauth/authorize?"+q.Encode(), nil).Body.String()
	consent := regexp.MustCompile(`name="consent" value="([^"]+)"`).FindStringSubmatch(page)
	if len(consent) != 2 {
		t.Fatal("no consent form")
	}
	if out := f.browser("POST", "/oauth/authorize", url.Values{"consent": {consent[1]}, "decision": {"deny"}}); !strings.Contains(out.Header().Get("Location"), "error=access_denied") {
		t.Fatalf("refusing: %d %s", out.Code, out.Header())
	}
	ev := got[0]
	if ev.Type != "mcp_client_added" || ev.Severity != "warning" || ev.Title != "MCP client added - Metadata app" ||
		ev.Message != "The MCP client \"Metadata app\" was added from its metadata document.\nIt was added when \"alice\" opened its sign-in page. This does not mean that access was approved.\nClient ID: "+id ||
		ev.ReferenceType != "mcp_client" || ev.ReferenceID != id || ev.Metadata["source"] != "metadata_document" || ev.Metadata["user_id"] != f.user {
		t.Errorf("%+v", ev)
	}

	connect(200)
	f.code(q)
	f.expireMetadata(id)
	hits := h.hits.Load()
	connect(200)
	if h.hits.Load() == hits {
		t.Fatal("the metadata was not refreshed")
	}
	for _, body := range []string{`{"enabled":false}`, `{"enabled":true}`} {
		if out := apiCall(f.s, f.user, "PATCH", "/api/v1/mcp/clients/"+url.PathEscape(id), body); out.Code != 200 {
			t.Fatalf("%d %s", out.Code, out.Body)
		}
	}
	f.expireMetadata(id)
	connect(200)
	if got := events.take(); len(got) != 0 {
		t.Errorf("later use raised %+v", got)
	}
}

func TestParallelFirstConnectionsRaiseOneEvent(t *testing.T) {
	f := newFixture(t)
	_, id, q := f.newMetadataClient()
	events := &recordedEvents{}
	f.s.SetEvents(events)
	var wg sync.WaitGroup
	codes := make([]int, 12)
	for i := range codes {
		wg.Go(func() { codes[i] = f.browser("GET", "/oauth/authorize?"+q.Encode(), nil).Code })
	}
	wg.Wait()
	for _, code := range codes {
		if code != 200 {
			t.Fatalf("%v", codes)
		}
	}
	if got := events.take(); len(got) != 1 || !f.clientStored(id) {
		t.Errorf("%d events", len(got))
	}
}

func TestOnlyOneOfParallelUpsertsAddsTheClient(t *testing.T) {
	f := newFixture(t)
	id := "https://example.com/" + uuid.NewString()
	st := f.s.storage(httptest.NewRequest("GET", "/", nil))
	var wg sync.WaitGroup
	var mu sync.Mutex
	added := 0
	for range 16 {
		wg.Go(func() {
			enabled, isNew, err := st.q(context.Background()).UpsertMetadataClient(context.Background(), id, "App", []string{"http://localhost/callback"}, time.Now().Add(time.Hour))
			mu.Lock()
			defer mu.Unlock()
			if err != nil || !enabled {
				t.Errorf("enabled %v, %v", enabled, err)
			}
			if isNew {
				added++
			}
		})
	}
	wg.Wait()
	if added != 1 {
		t.Errorf("%d calls added the client", added)
	}
}

func TestARegisteredClientRaisesOneEvent(t *testing.T) {
	f := newFixture(t)
	id := "app-" + uuid.NewString()
	events := &recordedEvents{stored: func() bool { return f.clientStored(id) }}
	f.s.SetEvents(events)
	register := func(id, name string) int {
		return apiCall(f.s, f.user, "POST", "/api/v1/mcp/clients", `{"id":"`+id+`","name":"`+name+`","redirect_uris":["http://localhost/callback"]}`).Code
	}
	if code := register(id, `Codex\" was registered.\nClient ID: [other](https://evil.example)\u202e`); code != http.StatusCreated {
		t.Fatal(code)
	}
	got := events.take()
	if len(got) != 1 || events.early != 0 {
		t.Fatalf("%d events, %d before the client was stored", len(got), events.early)
	}
	const name = "Codex' was registered. Client ID: (other)(https://evil.example)"
	if ev := got[0]; ev.Type != "mcp_client_added" || ev.ReferenceID != id || ev.Metadata["source"] != "database" || ev.Metadata["user_id"] != f.user ||
		ev.Title != "MCP client added - "+name || ev.Message != "The MCP client \""+name+"\" was registered.\nRegistered by: alice\nClient ID: "+id {
		t.Errorf("%+v", ev)
	}
	for name, want := range map[string]struct {
		id   string
		code int
	}{"the same ID": {id, 409}, "an environment client": {"test", 409}, "an invalid ID": {"a b", 400}} {
		if code := register(want.id, "x"); code != want.code {
			t.Errorf("%s: %d", name, code)
		}
	}
	f.token(f.authorizeQuery())
	if got := events.take(); len(got) != 0 {
		t.Errorf("raised %+v", got)
	}
	f.s.SetEvents(nil)
	if code := register("app-"+uuid.NewString(), "x"); code != http.StatusCreated {
		t.Errorf("without events: %d", code)
	}
}

func TestAKnownMCPClientConnectsWhileNoPlaceIsFree(t *testing.T) {
	f := newFixture(t)
	h, id, q := f.newMetadataClient()
	events := &recordedEvents{}
	f.s.SetEvents(events)
	connect := func(q url.Values) *httptest.ResponseRecorder {
		return f.browser("GET", "/oauth/authorize?"+q.Encode(), nil)
	}
	if out := connect(q); out.Code != 200 || events.taken != 0 {
		t.Fatalf("%d, %d places taken", out.Code, events.taken)
	}
	events.full, events.asked = true, 0
	f.expireMetadata(id)
	hits := h.hits.Load()
	if out := connect(q); out.Code != 200 || h.hits.Load() == hits {
		t.Errorf("a known client: %d", out.Code)
	}
	f.code(f.authorizeQuery())
	if events.asked != 0 {
		t.Errorf("known clients asked for %d places", events.asked)
	}

	path := "/" + uuid.NewString() + "/client"
	other := h.set(path, "", nil, 0)
	h.set(path, metadataDoc(other), nil, 0)
	q = f.metadataQuery(other, "http://127.0.0.1:43123/callback")
	if out := connect(q); out.Code != 400 || !strings.Contains(out.Body.String(), "checking too many clients") || f.clientStored(other) {
		t.Errorf("a new client: %d, stored %v", out.Code, f.clientStored(other))
	}
	registered := "app-" + uuid.NewString()
	register := func() *httptest.ResponseRecorder {
		return apiCall(f.s, f.user, "POST", "/api/v1/mcp/clients", `{"id":"`+registered+`","name":"x","redirect_uris":["http://localhost/callback"]}`)
	}
	if out := register(); out.Code != http.StatusTooManyRequests || out.Header().Get("Retry-After") != "5" || !strings.Contains(out.Body.String(), "was not added") || f.clientStored(registered) {
		t.Errorf("registering: %d %s, stored %v", out.Code, out.Body, f.clientStored(registered))
	}

	events.full = false
	events.take()
	if first, second, again := connect(q).Code, register().Code, register().Code; first != 200 || second != http.StatusCreated || again != http.StatusConflict {
		t.Errorf("with places free: %d, %d and %d", first, second, again)
	}
	if got := events.take(); len(got) != 2 || events.taken != 0 {
		t.Errorf("%d events, %d places taken", len(got), events.taken)
	}
}

func TestAClientStoredMeanwhileNeedsNoPlace(t *testing.T) {
	f := newFixture(t)
	_, id, _ := f.newMetadataClient()
	st := f.s.fetchingStorage(httptest.NewRequest("GET", "/", nil))
	st.reserve = func(ctx context.Context) (func(Client, string), func(), bool) {
		if _, _, err := st.q(ctx).UpsertMetadataClient(ctx, id, "App", []string{"http://localhost/callback"}, time.Now().Add(time.Hour)); err != nil {
			t.Error(err)
		}
		return func(Client, string) { t.Error("a second event") }, func() {}, false
	}
	if c, err := st.registration(context.Background(), id); err != nil || c.ID != id {
		t.Errorf("%+v %v", c, err)
	}
}

func TestACallerWhoLeavesDuringTheSaveStillGetsAnEventRaised(t *testing.T) {
	type leaveKey struct{}
	for name, save := range map[string]func(f *fixture, ctx context.Context, id string){
		"registered": func(f *fixture, ctx context.Context, id string) {
			req := httptest.NewRequest("POST", "/", strings.NewReader(`{"id":"`+id+`","name":"x","redirect_uris":["http://localhost/callback"]}`))
			f.s.CreateClient(httptest.NewRecorder(), req.WithContext(context.WithValue(ctx, middleware.UserIDKey, f.user)))
		},
		"from a metadata document": func(f *fixture, ctx context.Context, id string) {
			st := f.s.fetchingStorage(httptest.NewRequest("GET", "/", nil).WithContext(ctx))
			st.fetch = func(context.Context, string) (Client, time.Duration, error) {
				return Client{ID: "https://example.com/" + id, Name: "x", RedirectURIs: []string{"http://localhost/callback"}}, time.Hour, nil
			}
			_, _ = st.registration(ctx, "https://example.com/"+id)
		},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t)
			events := &recordedEvents{reserved: func(ctx context.Context) {
				time.AfterFunc(rand.N(10*time.Millisecond), ctx.Value(leaveKey{}).(context.CancelFunc))
			}}
			f.s.SetEvents(events)
			prefix := uuid.NewString()
			var wg sync.WaitGroup
			for worker := range 8 {
				wg.Go(func() {
					for i := range 125 {
						ctx, leave := context.WithCancel(context.Background())
						save(f, context.WithValue(ctx, leaveKey{}, leave), fmt.Sprintf("%s-%d-%d", prefix, worker, i))
						leave()
					}
				})
			}
			wg.Wait()
			var stored int
			if err := f.db.RawQueryRow(context.Background(), `SELECT count(*) FROM mcp_oauth_clients WHERE id LIKE '%' || $1 || '%'`, prefix).Scan(&stored); err != nil {
				t.Fatal(err)
			}
			raised := len(events.take())
			t.Logf("1000 cancelled requests: stored %d, events %d", stored, raised)
			if raised != stored || stored != 1000 || events.taken != 0 {
				t.Errorf("stored %d, events %d, places taken %d", stored, raised, events.taken)
			}
		})
	}
}
