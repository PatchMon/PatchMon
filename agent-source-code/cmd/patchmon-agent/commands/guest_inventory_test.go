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

	"github.com/sirupsen/logrus"
	"github.com/sirupsen/logrus/hooks/test"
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
	if _, err := sendGuestInventory(context.Background(), local, c); err != nil {
		t.Fatal(err)
	}
	if g, _ := body["guests"].([]any); len(g) != 2 || body["inventory_allowed"] != true {
		t.Errorf("%v", body)
	}

	status = http.StatusNotFound
	var refused *client.GuestInventoryError
	if _, err := sendGuestInventory(context.Background(), local, c); !errors.As(err, &refused) || refused.Status != http.StatusNotFound {
		t.Errorf("an older server: %v", err)
	}
	status = http.StatusOK

	for _, policy := range []string{"allow_guest_inventory: false\n", "mode: report-only\n", "mode: security-only\n", "allow_guest_inventory: 3\n"} {
		useHypervisor(t, fakeHypervisor{guests: 2, err: errors.New("must not list")}, policy)
		if _, err := sendGuestInventory(context.Background(), local, c); err != nil {
			t.Fatalf("%q: %v", policy, err)
		}
		if g, ok := body["guests"].([]any); !ok || len(g) != 0 || body["inventory_allowed"] != false {
			t.Errorf("%q: %v", policy, body)
		}
	}

	before := posts
	for _, p := range []hypervisor.Provider{nil, fakeHypervisor{err: errors.New("boom")}, fakeHypervisor{guests: hypervisor.MaxGuests + 1}} {
		useHypervisor(t, p, "mode: full\n")
		if _, err := sendGuestInventory(context.Background(), local, c); err == nil {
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
		guestInventoryLoop(stop, wake, 50*time.Millisecond, 0, 0, func(woken bool) time.Duration { sent <- woken; return 0 })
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

func TestGuestInventoryLoopWaitsAsLongAsTheServerAsks(t *testing.T) {
	const asked = 300 * time.Millisecond
	type call struct {
		woken bool
		at    time.Time
	}
	stop, wake, calls := make(chan struct{}), make(chan struct{}, 1), make(chan call, 10)
	defer close(stop)
	go guestInventoryLoop(stop, wake, time.Hour, 0, 0, func(woken bool) time.Duration {
		calls <- call{woken, time.Now()}
		return asked
	})
	wake <- struct{}{}
	next := func() call {
		select {
		case c := <-calls:
			return c
		case <-time.After(10 * time.Second):
			t.Fatal("nothing sent")
			return call{}
		}
	}
	first := next()
	second := next()
	if second.woken || second.at.Sub(first.at) < asked {
		t.Errorf("without a wake: %+v after %s", second, second.at.Sub(first.at))
	}
	wake <- struct{}{}
	if third := next(); !third.woken || third.at.Sub(second.at) < asked {
		t.Errorf("a wake came before the time the server asked for: %+v after %s", third, third.at.Sub(second.at))
	}
}

func TestABusyServerGetsAFreshListAfterItsWait(t *testing.T) {
	status, header, bodies := http.StatusOK, "", []string{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		bodies = append(bodies, string(b))
		if header != "" {
			w.Header().Set("Retry-After", header)
		}
		w.WriteHeader(status)
	}))
	defer srv.Close()
	c := inventoryClient(t, srv.URL)
	hook := test.NewLocal(logger)
	t.Cleanup(func() { logger.ReplaceHooks(logrus.LevelHooks{}) })
	marker, isNode := filepath.Join(t.TempDir(), "guest-list-sent"), true
	start := func() *guestReporter {
		return &guestReporter{
			marker: marker,
			isNode: func() bool { return isNode },
			send: func(ctx context.Context) (*hypervisor.Inventory, error) {
				return sendGuestInventory(ctx, privileged.Local{Handler: privilegedHandler}, c)
			},
			sendGone: c.SendNotAHypervisor,
		}
	}
	guests := 0
	report := func(r *guestReporter) (wait time.Duration, warnings int) {
		t.Helper()
		guests++
		useHypervisor(t, fakeHypervisor{guests: guests}, "mode: full\n")
		before := len(bodies)
		hook.Reset()
		wait = r.report(false)
		if len(bodies) != before+1 {
			t.Errorf("%d requests, want one", len(bodies)-before)
		}
		if isNode && strings.Count(bodies[len(bodies)-1], "external_id") != guests {
			t.Errorf("the list sent is not the one of now: %s", bodies[len(bodies)-1])
		}
		for _, e := range hook.AllEntries() {
			if e.Level <= logrus.WarnLevel {
				warnings++
			}
		}
		return wait, warnings
	}

	r := start()
	if wait, _ := report(r); wait != 0 {
		t.Fatalf("an accepted list: %s", wait)
	}

	status, header = http.StatusTooManyRequests, "10"
	r = start()
	if wait, warnings := report(r); wait < 10*time.Second || wait > 20*time.Second || warnings != 0 {
		t.Errorf("a list too soon after a restart: %s, %d warnings", wait, warnings)
	}

	status, header = http.StatusServiceUnavailable, "60"
	for i, want := range []int{1, 0, 0} {
		if wait, warnings := report(r); wait < time.Minute || wait > 90*time.Second || warnings != want {
			t.Errorf("answer %d in a row: %s, %d warnings, want %d", i+2, wait, warnings, want)
		}
	}
	status, header = http.StatusOK, ""
	if wait, _ := report(r); wait != 0 || r.deferred != 0 {
		t.Errorf("after an accepted list: %s, %d", wait, r.deferred)
	}

	for _, c := range []struct {
		status   int
		header   string
		min, max time.Duration
	}{
		{http.StatusServiceUnavailable, "0", 10 * time.Second, 20 * time.Second},
		{http.StatusServiceUnavailable, "999999999999", 10 * time.Minute, 10*time.Minute + 30*time.Second},
		{http.StatusServiceUnavailable, "99999999999999999999999", 10 * time.Minute, 10*time.Minute + 30*time.Second},
		{http.StatusServiceUnavailable, "", 0, 0},
		{http.StatusServiceUnavailable, "-5", 0, 0},
		{http.StatusServiceUnavailable, "soon", 0, 0},
		{http.StatusInternalServerError, "60", 0, 0},
	} {
		status, header = c.status, c.header
		wait, warnings := report(start())
		if wait < c.min || wait > c.max || wait >= guestInventoryInterval || (warnings > 0) != (c.max == 0) {
			t.Errorf("%d with Retry-After %q: %s, %d warnings", c.status, c.header, wait, warnings)
		}
	}

	isNode, status, header = false, http.StatusServiceUnavailable, "60"
	if wait, warnings := report(start()); wait < time.Minute || wait > 90*time.Second || warnings != 0 {
		t.Errorf("the removal: %s, %d warnings", wait, warnings)
	}
	if _, err := os.Stat(marker); err != nil {
		t.Errorf("the removal must be sent again: %v", err)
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
		send: func(ctx context.Context) (*hypervisor.Inventory, error) {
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

func TestAListWithUnknownStatesIsSentAgainAFewTimes(t *testing.T) {
	var states []string
	var sendErr error
	asked := 0
	r := &guestReporter{
		marker: filepath.Join(t.TempDir(), "guest-list-sent"),
		isNode: func() bool { return true },
		send: func(context.Context) (*hypervisor.Inventory, error) {
			if sendErr != nil {
				return nil, sendErr
			}
			inv := &hypervisor.Inventory{}
			for _, s := range states {
				inv.Guests = append(inv.Guests, hypervisor.Guest{State: s})
			}
			return inv, nil
		},
		sendAgain: func(after time.Duration) {
			asked++
			if after < time.Minute || after > 2*time.Minute {
				t.Errorf("sent again after %s", after)
			}
		},
	}
	report := func() bool {
		before := asked
		if wait := r.report(false); wait != 0 {
			t.Errorf("held back for %s", wait)
		}
		return asked > before
	}
	afterBoot, settled := []string{"unknown", "unknown"}, []string{"running", "stopped", "paused"}
	for round := range 2 {
		states = afterBoot
		for i, want := range []bool{true, true, true, false, false} {
			if got := report(); got != want {
				t.Errorf("round %d, list %d: sent again %t, want %t", round, i+1, got, want)
			}
		}
		states = settled
		if report() {
			t.Errorf("round %d: every state is known", round)
		}
	}
	states = []string{"running", "unknown"}
	if !report() {
		t.Error("one unknown state is enough")
	}
	states = nil
	if report() {
		t.Error("a list without guests has nothing to wait for")
	}
	states, sendErr = afterBoot, errors.New("boom")
	if report() {
		t.Error("a list that was not sent is not followed by another")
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
