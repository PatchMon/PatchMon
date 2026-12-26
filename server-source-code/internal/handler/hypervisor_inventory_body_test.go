package handler

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/hypervisor"
	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtest"
)

func largeGuestList(t *testing.T, n int) string {
	t.Helper()
	var inv map[string]any
	if err := json.Unmarshal(hvFixture(t, "inventory.json"), &inv); err != nil {
		t.Fatal(err)
	}
	guests := make([]map[string]any, n)
	for i := range guests {
		guests[i] = map[string]any{"external_id": fmt.Sprint(100 + i), "kind": "vm", "name": fmt.Sprint("guest-", i), "state": "running", "macs": []string{fmt.Sprintf("bc:24:11:00:%02x:%02x", i>>8, i&255)}}
	}
	inv["guests"] = guests
	b, _ := json.Marshal(inv)
	if len(b) <= freeBody {
		t.Fatalf("a list of %d bytes needs no place", len(b))
	}
	return string(b)
}

func (l *hvLab) serve() *httptest.Server {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		l.router.ServeHTTP(w, r.WithContext(hostctx.WithDB(r.Context(), l.d)))
	}))
	l.t.Cleanup(srv.Close)
	return srv
}

type hvAnswer struct {
	status      int
	retry, body string
}

func (l *hvLab) send(url string, node hvHost, body string) (a hvAnswer) {
	req, _ := http.NewRequest(http.MethodPost, url+"/hosts/guests", strings.NewReader(body))
	req.Header.Set("X-API-ID", node.apiID)
	req.Header.Set("X-API-KEY", node.key)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		l.t.Error(err)
		return a
	}
	defer func() { _ = resp.Body.Close() }()
	var out json.RawMessage
	_ = json.NewDecoder(resp.Body).Decode(&out)
	return hvAnswer{resp.StatusCode, resp.Header.Get("Retry-After"), string(out)}
}

func TestHypervisorRefusedListsAreNotDecoded(t *testing.T) {
	l := newHVLab(t, pgtest.OpenEmpty(t))
	node := l.host("pve1")
	for _, tc := range []struct {
		name, body string
		status     int
	}{
		{"guests, numbers", filledBody(`{"guests":[`, `0`, `]}`, mib-100), http.StatusRequestEntityTooLarge},
		{"guests, objects", filledBody(`{"guests":[`, `{}`, `]}`, mib-100), http.StatusRequestEntityTooLarge},
		{"MAC addresses, numbers", filledBody(`{"guests":[{"macs":[`, `0`, `]}]}`, mib-100), http.StatusBadRequest},
		{"MAC addresses, texts", filledBody(`{"guests":[{"macs":[`, `""`, `]}]}`, mib-100), http.StatusBadRequest},
		{"storage, numbers", filledBody(`{"guests":[{"snapshot":{"storage":[`, `0`, `]}}]}`, mib-100), http.StatusBadRequest},
		{"storage, objects", filledBody(`{"guests":[{"snapshot":{"storage":[`, `{}`, `]}}]}`, mib-100), http.StatusBadRequest},
		{"unknown names", filledBody(`{"guests":[`, `{"a":0}`, `]}`, mib-100), http.StatusRequestEntityTooLarge},
		{"larger than 1 MiB", filledBody(`{"guests":[`, `0`, `]}`, mib+100), http.StatusRequestEntityTooLarge},
	} {
		l.now = l.now.Add(hypervisor.MinInventoryGap)
		var code int
		var out map[string]any
		got := allocated(func() { code, out = l.call(http.MethodPost, "/hosts/guests", []byte(tc.body), &node) })
		t.Logf("%s: %.1f MiB allocated", tc.name, float64(got)/mib)
		if code != tc.status || out["code"] != hypervisor.CodeInvalidInventory {
			t.Errorf("%s: %d %v, want %d", tc.name, code, out, tc.status)
		}
		if got > uint64(len(tc.body))+2*mib {
			t.Errorf("%s: refusing it allocated %d MiB", tc.name, got/mib)
		}
	}
	nothingLeftOver(t)
}

func TestHypervisorGuestListsWaitForMemory(t *testing.T) {
	l := newHVLab(t, pgtest.OpenEmpty(t))
	node, other, url := l.host("pve1"), l.host("pve2"), l.serve().URL
	large, small := largeGuestList(t, 1000), string(hvFixture(t, "inventory.json"))
	shrinkBudgets(t, 8*mib, 16*mib, 300*time.Millisecond)
	for name, b := range map[string]*bodyBudget{"bodies": reportLane.bodies, "decoded": reportLane.decoded} {
		l.now = l.now.Add(hypervisor.MinInventoryGap)
		release := mustAcquire(t, b, "", b.limit)
		if got := l.send(url, node, large); got.status != http.StatusServiceUnavailable || got.retry != "30" {
			t.Errorf("%s in use: %+v", name, got)
		}
		if got := l.send(url, other, small); got.status != http.StatusOK {
			t.Errorf("%s in use, a small list: %+v", name, got)
		}
		release()
		l.now = l.now.Add(hypervisor.MinInventoryGap)
		if got := l.send(url, node, large); got.status != http.StatusOK {
			t.Errorf("%s free again: %+v", name, got)
		}
		nothingLeftOver(t)
	}
}

func TestHypervisorGuestListHoldsItsMemoryUntilItIsStored(t *testing.T) {
	d, ctx := pgtest.OpenEmpty(t), context.Background()
	l := newHVLab(t, d)
	node, url := l.host("pve1"), l.serve().URL
	shrinkBudgets(t, 8*mib, 16*mib, 5*time.Second)
	held, err := d.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = held.Rollback(ctx) }()
	if _, err := held.Exec(ctx, `LOCK TABLE hypervisor_guests IN ACCESS EXCLUSIVE MODE`); err != nil {
		t.Fatal(err)
	}
	stored := make(chan hvAnswer, 1)
	go func() { stored <- l.send(url, node, largeGuestList(t, 1000)) }()
	waiting := false
	for end := time.Now().Add(5 * time.Second); !waiting && time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
		if err := d.RawQueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM pg_locks WHERE NOT granted AND relation = 'hypervisor_guests'::regclass)`).Scan(&waiting); err != nil {
			t.Fatal(err)
		}
	}
	reportLane.decoded.mu.Lock()
	used := reportLane.decoded.used
	reportLane.decoded.mu.Unlock()
	if !waiting || used <= freeDecoded {
		t.Errorf("waiting to be stored: %v, holding %d bytes", waiting, used)
	}
	_ = held.Rollback(ctx)
	if got := <-stored; got.status != http.StatusOK {
		t.Errorf("after the wait: %+v", got)
	}
	nothingLeftOver(t)
}

func TestHypervisorSlowNodeGivesItsPlaceBack(t *testing.T) {
	l := newHVLab(t, pgtest.OpenEmpty(t))
	node, url, body := l.host("pve1"), l.serve().URL, largeGuestList(t, 1000)
	shrinkBudgets(t, 8*mib, 16*mib, 5*time.Second)
	old := inventoryReadLimit
	inventoryReadLimit = 300 * time.Millisecond
	t.Cleanup(func() { inventoryReadLimit = old })

	conn, err := net.Dial("tcp", strings.TrimPrefix(url, "http://"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close() }()
	if _, err = fmt.Fprintf(conn, "POST /hosts/guests HTTP/1.1\r\nHost: x\r\nX-API-ID: %s\r\nX-API-KEY: %s\r\nContent-Length: %d\r\n\r\n%s", node.apiID, node.key, len(body), body[:len(body)-1000]); err != nil {
		t.Fatal(err)
	}
	_ = conn.SetReadDeadline(time.Now().Add(5 * time.Second))
	resp, err := http.ReadResponse(bufio.NewReader(conn), nil)
	if err != nil {
		t.Fatalf("a list that stopped halfway: %v", err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusServiceUnavailable || resp.Header.Get("Retry-After") != "30" {
		t.Errorf("a list that stopped halfway: %d, Retry-After %q", resp.StatusCode, resp.Header.Get("Retry-After"))
	}
	nothingLeftOver(t)

	for name, b := range map[string]*bodyBudget{"for its body": reportLane.bodies, "to be decoded": reportLane.decoded} {
		l.now = l.now.Add(hypervisor.MinInventoryGap)
		release := mustAcquire(t, b, "", b.limit)
		time.AfterFunc(3*inventoryReadLimit, release)
		if got := l.send(url, node, body); got.status != http.StatusOK {
			t.Errorf("a list that waited for memory %s: %+v", name, got)
		}
	}
	nothingLeftOver(t)
}
