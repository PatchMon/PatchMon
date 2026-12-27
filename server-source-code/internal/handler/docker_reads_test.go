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

	"github.com/alicebob/miniredis/v2"
	"github.com/google/uuid"
	"github.com/gorilla/websocket"
	"github.com/redis/go-redis/v9"

	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/sshproxy"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
)

func newDockerReadFixture(t *testing.T) *readFixture {
	f := newReadFixture(t)
	h := NewDockerHandler(store.NewDockerStore(f.d), nil)
	f.mux.Get("/docker/hosts/{id}", h.GetHostDockerDetail)
	f.mux.Get("/docker/containers", h.ListContainers)
	f.mux.Get("/docker/images", h.ListImages)
	f.mux.Get("/docker/images/{id}", h.GetImage)
	f.mux.Get("/docker/volumes", h.ListVolumes)
	f.mux.Get("/docker/networks", h.ListNetworks)
	return f
}

func (f *readFixture) containers(hostID, imageID string, n, labels int) {
	f.exec(`INSERT INTO docker_containers (id, host_id, container_id, name, image_id, image_name, status, created_at, updated_at, labels, ports)
		SELECT gen_random_uuid(), $1, repeat('a', 58) || n, 'svc-' || n, NULLIF($2, ''), 'registry.example.org/team/app', 'running', NOW(), NOW(), jsonb_build_object('note', repeat('<', $4)), '{"80/tcp": "0.0.0.0:8080"}'
		FROM generate_series(1, $3) n`, hostID, imageID, n, labels)
}

func (f *readFixture) dockerRows(n int) string {
	hostID, imageID := f.host("[]"), uuid.NewString()
	f.exec(`INSERT INTO docker_images (id, repository, tag, image_id, created_at, updated_at) SELECT CASE WHEN n = 1 THEN $1 ELSE gen_random_uuid()::text END, 'registry.example.org/team/app' || n, '1', 'sha256:' || n || $1, NOW(), NOW() FROM generate_series(1, $2) n`, imageID, n)
	f.exec(`INSERT INTO docker_host_images (host_id, image_id, last_seen) SELECT $1, id, NOW() FROM docker_images ON CONFLICT DO NOTHING`, hostID)
	f.exec(`INSERT INTO docker_volumes (id, host_id, volume_id, name, driver, created_at, updated_at, labels, options) SELECT gen_random_uuid(), $1, 'v' || n, 'v' || n, 'local', NOW(), NOW(), jsonb_build_object('x', repeat('<', 900)), jsonb_build_object('x', repeat('<', 900)) FROM generate_series(1, $2) n`, hostID, n)
	f.exec(`INSERT INTO docker_networks (id, host_id, network_id, name, driver, updated_at, labels, ipam) SELECT gen_random_uuid(), $1, 'n' || n, 'n' || n, 'bridge', NOW(), jsonb_build_object('x', repeat('<', 900)), jsonb_build_object('x', repeat('<', 900)) FROM generate_series(1, $2) n`, hostID, n)
	f.containers(hostID, imageID, n, 900)
	return imageID
}

func TestDockerReadsTakeAPlace(t *testing.T) {
	f := newDockerReadFixture(t)
	f.dockerRows(2000)
	large := f.host("[]")
	f.containers(large, "", 70, 60_000)
	paths := map[string]string{"/docker/hosts/" + large: "containers"}
	for _, list := range []string{"containers", "images", "volumes", "networks"} {
		paths["/docker/"+list+"?limit=100000"] = list
	}
	for path, list := range paths {
		shrinkReadLane(t, 1<<40, time.Second, time.Minute)
		out := &discardedAnswer{h: http.Header{}}
		live := int64(peakHeap(func() { f.ServeHTTP(out, httptest.NewRequest(http.MethodGet, path, nil)) }))
		t.Logf("%s: %d, answer %.1f MiB, asked for %.1f MiB, took %.1f MiB", path, out.code, float64(out.n)/mib, float64(out.place)/mib, float64(live)/mib)
		if out.code != http.StatusOK || out.place < 4*mib || live > out.place*3/2+3*mib {
			t.Errorf("%s: %d, it asked for %.1f MiB", path, out.code, float64(out.place)/mib)
		}
		if list != "containers" || strings.Contains(path, "limit") {
			rec := f.get(path)
			if n := strings.Count(rec.Body.String(), `"last_checked"`); n != store.MaxDockerPage || !strings.Contains(rec.Body.String(), `"limit":1000,`) {
				t.Errorf("%s: %d rows", path, n)
			}
		}
	}

	shrinkReadLane(t, 16*mib, 100*time.Millisecond, time.Minute)
	release, err := readLane.acquire(context.Background(), "", 16*mib)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	if rec := f.get("/docker/hosts/" + large); rec.Code != http.StatusServiceUnavailable || rec.Header().Get("Retry-After") != "5" {
		t.Errorf("a large host without a place: %d", rec.Code)
	}
	for _, path := range []string{"/docker/hosts/" + f.host("[]"), "/docker/containers", "/docker/containers?limit=0", "/docker/containers?limit=-5"} {
		if rec := f.get(path); rec.Code != http.StatusOK {
			t.Errorf("%s: %d", path, rec.Code)
		}
	}
	if rec := f.get("/docker/hosts/" + uuid.NewString()); rec.Code == http.StatusOK {
		t.Errorf("no such host: %d", rec.Code)
	}
}

func TestTheImagePageLeavesLargeLabelsOut(t *testing.T) {
	f := newDockerReadFixture(t)
	image := f.dockerRows(1)
	f.containers(f.host("[]"), image, 90, 60_000)
	var rec *httptest.ResponseRecorder
	live := peakHeap(func() { rec = f.get("/docker/images/" + image) })
	if n := strings.Count(rec.Body.String(), `"container_id"`); rec.Code != http.StatusOK || n != 91 || live > 4*mib {
		t.Errorf("%d, %d containers, %d MiB", rec.Code, n, live/mib)
	}
}

func TestOpenTerminalsAreFewAndSmall(t *testing.T) {
	f := newReadFixture(t)
	id := f.host(`[{"name":"eth0","note":"` + strings.Repeat("x", 4*mib) + `","addresses":[{"address":"10.1.2.3/24"}]}]`)
	rc := redis.NewClient(&redis.Options{Addr: miniredis.RunT(t).Addr()})
	t.Cleanup(func() { _ = rc.Close() })
	users, sessions, conns := store.NewUsersStore(f.d), store.NewSessionsStore(f.d), NewTerminalConns()
	tickets := store.NewSshTicketStore(&hostctx.RedisResolver{Default: rc})
	user := seedEditUser(t, users, "admin")
	session := seedSession(t, f.d, user.ID)
	ws := NewSshTerminalWSHandler(tickets, store.NewHostsStore(f.d), users, sessions, store.NewPermissionsStore(f.d), nil, sshproxy.NewSessions(), slog.New(slog.NewTextHandler(io.Discard, nil))).WithTerminalConns(conns)
	mux := http.NewServeMux()
	mux.HandleFunc("/{context}/{hostId}", func(w http.ResponseWriter, r *http.Request) {
		name := r.PathValue("context")
		ws.ServeWS(w, r.WithContext(hostctx.WithEntry(r.Context(), &hostctx.Entry{ID: name, Host: name})))
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	open := func(name string) *websocket.Conn {
		t.Helper()
		ticket, err := tickets.CreateTicket(hostctx.WithEntry(f.ctx, &hostctx.Entry{ID: name, Host: name}), user.ID, session, id)
		if err != nil {
			t.Fatal(err)
		}
		c, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(srv.URL, "http")+"/"+name+"/"+id+"?ticket="+ticket, nil)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = c.Close() })
		return c
	}
	count := func(name string) int {
		return countOpen(conns, &hostctx.Entry{ID: name, Host: name}, user.ID)
	}
	first := open("a")
	live := peakHeap(func() {
		for range maxTerminals - 1 {
			open("a")
		}
		waitFor(t, "every terminal to be open", func() bool { return count("a") == maxTerminals })
	})
	if live > 32*mib {
		t.Errorf("%d terminals take %d MiB", maxTerminals, live/mib)
	}
	over := open("a")
	_ = over.SetReadDeadline(time.Now().Add(5 * time.Second))
	var msg struct{ Type, Message string }
	if err := over.ReadJSON(&msg); err != nil || msg.Type != "error" || !strings.HasPrefix(msg.Message, "50 terminals are open already") {
		t.Errorf("one more: %+v, %v", msg, err)
	}
	if _, _, err := over.ReadMessage(); !websocket.IsCloseError(err, websocket.ClosePolicyViolation) {
		t.Errorf("one more ends with %v", err)
	}
	open("b")
	waitFor(t, "a terminal of another context", func() bool { return count("b") == 1 })
	_ = first.Close()
	waitFor(t, "the closed terminal to give its place back", func() bool { return count("a") == maxTerminals-1 })
	open("a")
	waitFor(t, "a terminal in its place", func() bool { return count("a") == maxTerminals })
}

func TestTheDockerDashboardHasFewGroups(t *testing.T) {
	f := newListReadFixture(t)
	f.mux.Get("/docker/dashboard", NewDockerHandler(store.NewDockerStore(f.d), nil).Dashboard)
	hostID := uuid.NewString()
	f.exec(`INSERT INTO hosts (id, friendly_name, os_type, os_version, status, api_id, api_key, created_at, updated_at) VALUES ($1, 'h', 'debian', '12', 'active', $1, $1, NOW(), NOW())`, hostID)
	f.exec(`INSERT INTO docker_containers (id, host_id, container_id, name, image_name, status, created_at, updated_at)
		SELECT 'c' || n, $1, 'c' || n, 'c', 'i', CASE WHEN n <= 500 THEN 'running' WHEN n <= 700 THEN 'exited' ELSE 's' || n END, NOW(), NOW() FROM generate_series(1, 3000) n`, hostID)
	f.exec(`INSERT INTO docker_images (id, repository, tag, image_id, source, created_at, updated_at) SELECT 'i' || n, 'r' || n, '1', 'i' || n, CASE WHEN n <= 9 THEN 'docker-hub' ELSE 's' || n END, NOW(), NOW() FROM generate_series(1, 400) n`)
	f.exec(`INSERT INTO docker_host_images (host_id, image_id, last_seen) SELECT $1, id, NOW() FROM docker_images`, hostID)
	type group struct {
		Status, Source string
		Count          int `json:"_count"`
	}
	var out struct {
		Statuses []group `json:"containersByStatus"`
		Sources  []group `json:"imagesBySource"`
	}
	if err := json.Unmarshal(f.get("/docker/dashboard").Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	for name, c := range map[string]struct {
		groups []group
		total  int
		first  group
	}{
		"statuses": {out.Statuses, 3000, group{Status: "running", Count: 500}},
		"sources":  {out.Sources, 400, group{Source: "docker-hub", Count: 9}},
	} {
		total := 0
		for _, g := range c.groups {
			total += g.Count
		}
		if len(c.groups) != 51 || total != c.total || c.groups[0] != c.first || c.groups[50].Status+c.groups[50].Source != "other" {
			t.Errorf("%s: %d groups, %d in all, first %+v", name, len(c.groups), total, c.groups[0])
		}
	}
}
