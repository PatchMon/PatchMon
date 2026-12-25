package commands

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"patchmon-agent/internal/client"
	"patchmon-agent/internal/config"
	"patchmon-agent/internal/hypervisor"
	"patchmon-agent/internal/privileged"
)

type fakeHypervisor struct {
	hypervisor.Provider
	err    error
	guests int
}

func (f fakeHypervisor) Describe(context.Context) (hypervisor.Description, error) {
	return hypervisor.Description{Platform: "proxmox", ClusterKey: "id:a", NodeName: "pve1"}, nil
}

func (f fakeHypervisor) List(context.Context, bool) ([]hypervisor.Guest, error) {
	return make([]hypervisor.Guest, f.guests), f.err
}

func useHypervisor(t *testing.T, p hypervisor.Provider, policy string) {
	t.Helper()
	prevProvider, prevPolicy := hypervisorProvider, loadHostPolicy
	t.Cleanup(func() { hypervisorProvider, loadHostPolicy = prevProvider, prevPolicy })
	hypervisorProvider = func(int) (hypervisor.Provider, error) {
		if p == nil {
			return nil, hypervisor.ErrNone
		}
		return p, nil
	}
	loadHostPolicy = func() (privileged.Policy, []string) { return privileged.ParsePolicy([]byte(policy)) }
}

func inventoryClient(t *testing.T, url string) *client.Client {
	t.Helper()
	dir := t.TempDir()
	creds := filepath.Join(dir, "credentials.yml")
	if err := os.WriteFile(creds, []byte("api_id: id\napi_key: key\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	m := config.New()
	m.SetConfigFile(filepath.Join(dir, "config.yml"))
	m.GetConfig().PatchmonServer = url
	m.GetConfig().CredentialsFile = creds
	if err := m.LoadCredentials(); err != nil {
		t.Fatal(err)
	}
	return client.New(m, logger)
}

func TestGuestInventoryIsSentAsTheContractSays(t *testing.T) {
	var body map[string]any
	status := http.StatusOK
	posts := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		posts++
		body = nil
		data, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(data, &body)
		if r.Method != http.MethodPost || r.URL.Path != "/api/v1/hosts/guests" || r.Header.Get("X-API-ID") != "id" || r.Header.Get("X-API-KEY") != "key" {
			t.Errorf("%s %s", r.Method, r.URL.Path)
		}
		w.WriteHeader(status)
	}))
	defer srv.Close()
	c := inventoryClient(t, srv.URL)
	local := privileged.Local{Handler: privilegedHandler}

	useHypervisor(t, fakeHypervisor{guests: 2}, "mode: full\n")
	if err := sendGuestInventory(context.Background(), local, c); err != nil {
		t.Fatal(err)
	}
	if g, _ := body["guests"].([]any); len(g) != 2 || body["inventory_allowed"] != true {
		t.Errorf("%v", body)
	}

	status = http.StatusNotFound
	var refused *client.GuestInventoryError
	if err := sendGuestInventory(context.Background(), local, c); !errors.As(err, &refused) || refused.Status != http.StatusNotFound {
		t.Errorf("an older server: %v", err)
	}
	status = http.StatusOK

	for _, policy := range []string{"allow_guest_inventory: false\n", "mode: report-only\n", "mode: security-only\n", "allow_guest_inventory: 3\n"} {
		useHypervisor(t, fakeHypervisor{guests: 2, err: errors.New("must not list")}, policy)
		if err := sendGuestInventory(context.Background(), local, c); err != nil {
			t.Fatalf("%q: %v", policy, err)
		}
		if g, ok := body["guests"].([]any); !ok || len(g) != 0 || body["inventory_allowed"] != false {
			t.Errorf("%q: %v", policy, body)
		}
	}

	before := posts
	for _, p := range []hypervisor.Provider{nil, fakeHypervisor{err: errors.New("boom")}, fakeHypervisor{guests: hypervisor.MaxGuests + 1}} {
		useHypervisor(t, p, "mode: full\n")
		if err := sendGuestInventory(context.Background(), local, c); err == nil {
			t.Errorf("%v: expected an error", p)
		}
	}
	if posts != before {
		t.Error("a list that failed or is too long must not be sent")
	}
}

func TestHelperListReadsThePolicyItChecked(t *testing.T) {
	useHypervisor(t, fakeHypervisor{guests: 1}, "mode: full\n")
	path := filepath.Join(t.TempDir(), "policy.yaml")
	if err := os.WriteFile(path, []byte("mode: ["), 0o600); err != nil {
		t.Fatal(err)
	}
	inv, err := collectGuestInventory(context.Background(), path)
	if err != nil || inv.InventoryAllowed || len(inv.Guests) != 0 {
		t.Errorf("an unreadable policy lists nothing: %+v %v", inv, err)
	}
	guestListRunning.Store(true)
	defer guestListRunning.Store(false)
	if _, err := collectGuestInventory(context.Background(), ""); err == nil {
		t.Error("a second list at the same time must be refused")
	}
}

func TestGuestInventoryLoop(t *testing.T) {
	stop, wake := make(chan struct{}), make(chan struct{}, 1)
	sent, done := make(chan bool, 10), make(chan struct{})
	go func() {
		guestInventoryLoop(stop, wake, 50*time.Millisecond, 0, 0, func(woken bool) { sent <- woken })
		close(done)
	}()
	receive := func() bool {
		select {
		case w := <-sent:
			return w
		case <-time.After(10 * time.Second):
			t.Fatal("nothing sent")
			return false
		}
	}
	if receive() {
		t.Fatal("the interval must send without a wake")
	}
	wake <- struct{}{}
	for range 100 {
		if receive() {
			break
		}
	}
	close(stop)
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("the loop did not stop")
	}
}

func TestGuestReporter(t *testing.T) {
	status, bodies := http.StatusOK, []string{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		bodies = append(bodies, string(b))
		w.WriteHeader(status)
	}))
	defer srv.Close()
	c := inventoryClient(t, srv.URL)
	useHypervisor(t, fakeHypervisor{guests: 1}, "mode: full\n")
	isNode := true
	r := &guestReporter{
		marker: filepath.Join(t.TempDir(), "guest-list-sent"),
		isNode: func() bool { return isNode },
		send: func(ctx context.Context) error {
			return sendGuestInventory(ctx, privileged.Local{Handler: privilegedHandler}, c)
		},
		sendGone: c.SendNotAHypervisor,
	}
	posts := func(woken bool) int {
		before := len(bodies)
		r.report(woken)
		return len(bodies) - before
	}

	// 405 is what the 2.2.0 router without this endpoint answers, because /hosts/{hostId} matches.
	for _, old := range []int{http.StatusMethodNotAllowed, http.StatusNotFound} {
		status = old
		if posts(true) != 1 || !r.unavailable || posts(false) != 0 || posts(true) != 1 {
			t.Errorf("%d: tried again without a new connection", old)
		}
	}
	isNode = false
	if posts(true) != 0 {
		t.Error("a host that never sent a list has nothing to close")
	}
	isNode, status = true, http.StatusOK
	if posts(true) != 1 {
		t.Error("the list was not sent")
	}
	isNode, r.goneAfter = false, time.Hour
	if posts(false) != 0 {
		t.Error("a short absence, such as a package upgrade, is not a removal")
	}
	r.goneAfter, status = 0, http.StatusServiceUnavailable
	restarted := &guestReporter{marker: r.marker, isNode: r.isNode, send: r.send, sendGone: r.sendGone}
	r = restarted
	if posts(false) == 0 {
		t.Error("the removal was not sent after a restart")
	}
	status = http.StatusOK
	if posts(false) != 1 || bodies[len(bodies)-1] != `{"hypervisor":false}` {
		t.Errorf("sent %q", bodies[len(bodies)-1])
	}
	if posts(false) != 0 {
		t.Error("the removal is sent until the server has it, then never again")
	}
}

func TestOnlyNodesReportTheGuestKeys(t *testing.T) {
	useHypervisor(t, nil, "mode: full\n")
	prev := isHypervisorNode
	t.Cleanup(func() { isHypervisorNode = prev })
	for _, node := range []bool{false, true} {
		isHypervisorNode = func() bool { return node }
		b, _ := json.Marshal(hostPermissions())
		if got := strings.Contains(string(b), "guest"); got != node {
			t.Errorf("node %t: %s", node, b)
		}
	}
}
