package handler

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/config"
	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/context/hostctxtest"
	"github.com/PatchMon/PatchMon/server-source-code/internal/models"
	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtest"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
)

// inEveryKind runs check as a plain install, in a Cloud context, on main and in a workspace.
func inEveryKind(t *testing.T, check func(t *testing.T, kind hostctx.Kind, ctx context.Context)) {
	t.Helper()
	bg := context.Background()
	entry := hostctx.WithEntry(bg, &hostctx.Entry{ID: "a", Host: "acme.example.test"})
	run := func(kind hostctx.Kind, ctx context.Context) {
		t.Run(kind.String(), func(t *testing.T) {
			if got := hostctx.KindOf(ctx); got != kind {
				t.Fatalf("the test runs as %s", got)
			}
			check(t, kind, ctx)
		})
	}
	run(hostctx.KindPlain, bg)
	run(hostctx.KindCloud, entry)
	ws := hostctxtest.Workspaces(t, hostctxtest.NewSource(), nil)
	run(hostctx.KindMain, hostctx.WithMain(bg, ws))
	run(hostctx.KindWorkspace, entry)
}

type countedRequests struct{ seen chan string }

func (c countedRequests) RoundTrip(r *http.Request) (*http.Response, error) {
	c.seen <- r.URL.Host
	return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader("")), Request: r}, nil
}

func TestNewUsersOfAWorkspaceAreNeverSubscribed(t *testing.T) {
	d := pgtest.OpenEmpty(t)
	users := store.NewUsersStore(d)
	u := &models.User{ID: "u1", Username: "ana", Email: "ana@example.test", Role: "user", IsActive: true}
	if err := users.Create(context.Background(), u); err != nil {
		t.Fatal(err)
	}
	c := countedRequests{make(chan string, 10)}
	old := http.DefaultTransport
	http.DefaultTransport = c
	t.Cleanup(func() { http.DefaultTransport = old })
	inEveryKind(t, func(t *testing.T, kind hostctx.Kind, ctx context.Context) {
		AutoSubscribeIfHosted(ctx, false, users, nil, u)
		AutoSubscribeIfHosted(ctx, true, users, slog.New(slog.DiscardHandler), u)
		subscribed := false
		select {
		case <-c.seen:
			subscribed = true
		case <-time.After(300 * time.Millisecond):
		}
		if subscribed == (kind == hostctx.KindWorkspace) || len(c.seen) != 0 {
			t.Errorf("subscribed %v, and %d more", subscribed, len(c.seen))
		}
	})
}

func TestServerJobsInTheCalendar(t *testing.T) {
	inEveryKind(t, func(t *testing.T, kind hostctx.Kind, ctx context.Context) {
		for _, managed := range []bool{false, true} {
			h := &CalendarHandler{cfg: &config.Config{AdminMode: managed}}
			hidden := h.env(httptest.NewRequest(http.MethodGet, "/", nil).WithContext(ctx), nil).AdminMode
			if want := managed || kind == hostctx.KindWorkspace; hidden != want {
				t.Errorf("ADMIN_MODE %v: hidden %v", managed, hidden)
			}
		}
	})
}

func TestOnlyWhoRunsTheServerSeesANewerAgent(t *testing.T) {
	now := time.Now()
	inEveryKind(t, func(t *testing.T, kind hostctx.Kind, ctx context.Context) {
		h := &AgentVersionHandler{log: slog.New(slog.DiscardHandler), currentVersion: "2.2.0", upstreamVersion: "9.9.9", lastChecked: &now}
		pages := map[string]http.HandlerFunc{"info": h.GetVersionInfo}
		want := "true update-available 9.9.9"
		if kind == hostctx.KindWorkspace {
			pages["check"], want = h.CheckForUpdates, "false up-to-date 2.2.0"
		}
		for name, page := range pages {
			rec := httptest.NewRecorder()
			page(rec, httptest.NewRequest(http.MethodGet, "/", nil).WithContext(ctx))
			var out struct {
				HasUpdate                                     bool
				UpdateStatus, UpstreamVersion, CurrentVersion string
			}
			if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
				t.Fatal(err)
			}
			got := strings.Join([]string{map[bool]string{true: "true", false: "false"}[out.HasUpdate], out.UpdateStatus, out.UpstreamVersion}, " ")
			if got != want || out.CurrentVersion != "2.2.0" {
				t.Errorf("%s: %s, want %s", name, rec.Body, want)
			}
		}
	})
}
