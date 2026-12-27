package handler

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/PatchMon/PatchMon/server-source-code/internal/config"
	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/context/hostctxtest"
	"github.com/PatchMon/PatchMon/server-source-code/internal/models"
	"github.com/PatchMon/PatchMon/server-source-code/internal/netguard"
	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtest"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
	"github.com/PatchMon/PatchMon/server-source-code/internal/testnet"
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
	t.Cleanup(testnet.Stub(c))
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

func TestPrivateDestinationsInEachContext(t *testing.T) {
	d := pgtest.OpenEmpty(t)
	t.Setenv("PATCHMON_SSH_KNOWN_HOSTS", filepath.Join(t.TempDir(), "known_hosts"))
	sshPort := startTestSSHServer(t, make(chan ptySize, 8))
	netguard.Configure(false, false)
	defer netguard.Configure(false, true)
	inEveryKind(t, func(t *testing.T, kind hostctx.Kind, ctx context.Context) {
		allowed := kind != hostctx.KindWorkspace
		h := NewNotificationsHandler(d, testEncryption(t), nil, nil, nil, nil, nil)
		call := func(fn http.HandlerFunc, id, body string) (int, string) {
			rctx := chi.NewRouteContext()
			rctx.URLParams.Add("id", id)
			rec := httptest.NewRecorder()
			fn(rec, httptest.NewRequest(http.MethodPost, "/", strings.NewReader(body)).WithContext(context.WithValue(ctx, chi.RouteCtxKey, rctx)))
			return rec.Code, rec.Body.String()
		}
		destination := func(channel, config string) string {
			return `{"channel_type":"` + channel + `","display_name":"d","config":` + config + `}`
		}
		saved := map[string]string{}
		for channel, config := range map[string]string{
			"webhook": `{"url":"https://93.184.216.34/x"}`, "ntfy": `{"server_url":"https://93.184.216.34","topic":"t"}`, "email": `{"smtp_host":"93.184.216.34","from":"a@example.test","to":"b@example.test"}`,
		} {
			code, body := call(h.CreateDestination, "", destination(channel, config))
			var out struct{ ID string }
			if err := json.Unmarshal([]byte(body), &out); code != http.StatusCreated || err != nil {
				t.Fatalf("public %s: %d %s", channel, code, body)
			}
			saved[channel] = out.ID
			private := destination(channel, strings.Replace(config, "93.184.216.34", "10.0.0.5", 1))
			if code, body := call(h.CreateDestination, "", private); (code == http.StatusCreated) != allowed || !allowed && code != http.StatusBadRequest {
				t.Errorf("new private %s: %d %s", channel, code, body)
			}
			if code, body := call(h.UpdateDestination, out.ID, private); (code == http.StatusOK) != allowed || !allowed && code != http.StatusBadRequest {
				t.Errorf("changed to a private %s: %d %s", channel, code, body)
			}
		}
		const relay = `{"smtp_host":"127.0.0.1","smtp_port":2525,"from":"a@example.test","to":"b@example.test","tls_mode":"none"}`
		if code, body := call(h.TestSMTP, saved["email"], relay); code != http.StatusOK || strings.Contains(body, "does not connect to this address") == allowed {
			t.Errorf("mail test to the server itself: %d %s", code, body)
		}
		ip := "127.0.0.1"
		if typ, msg := directConnectIn(ctx, t, &models.Host{ID: "host-1", IP: &ip}, sshPort); (typ == "connected") != allowed || !allowed && msg != sshBlockedMessage {
			t.Errorf("SSH to the server itself: %s %s", typ, msg)
		}
	})
}

func TestSettingsThatEndPasswordSignIn(t *testing.T) {
	inEveryKind(t, func(t *testing.T, kind hostctx.Kind, ctx context.Context) {
		h := &AuthHandler{cfg: &config.Config{OidcEnabled: true, OidcDisableLocalAuth: true}}
		off, _ := h.localAuthDecision(ctx)
		if want := kind != hostctx.KindWorkspace; off != want || h.localAuthConfiguredOff(ctx) != want {
			t.Errorf("password sign-in is off: %v %v", off, h.localAuthConfiguredOff(ctx))
		}
	})
}

func TestAWorkspaceHasNoPortalSignIn(t *testing.T) {
	cfg := &config.Config{PortalHandoffPublicKeys: "k", PortalHandoffIssuer: "https://portal.example.test", PortalHandoffURL: "https://portal.example.test/x"}
	entry, err := hostctxtest.Workspaces(t, hostctxtest.NewSource(hostctx.Workspace{ID: "a", Address: "acme.example.test", State: hostctx.WorkspaceActive, DatabaseURL: "postgresql://u:p@db/a"}), nil).JobEntry("acme.example.test")
	if err != nil || entry == nil {
		t.Fatal(err)
	}
	if portalHandoffEntry(hostctx.WithEntry(context.Background(), entry), cfg) != nil {
		t.Error("a workspace accepts people from the client portal")
	}
}

func TestOnlyPeopleInAWorkspaceAreToldSoAtSignIn(t *testing.T) {
	inEveryKind(t, func(t *testing.T, kind hostctx.Kind, ctx context.Context) {
		told, there := (&AuthHandler{}).buildUserResponse(ctx, &models.User{ID: "u1"})["workspace"]
		if there != (kind == hostctx.KindWorkspace) || (there && told != true) {
			t.Errorf("workspace: %v %v", told, there)
		}
	})
}
