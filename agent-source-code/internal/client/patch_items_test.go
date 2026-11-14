package client

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"patchmon-agent/pkg/models"
)

func TestPatchItemsSurviveAnUnreachableServer(t *testing.T) {
	var online atomic.Bool
	var mu sync.Mutex
	var finals []map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !online.Load() {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		if strings.HasSuffix(r.URL.Path, "/output") {
			var body map[string]any
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Error(err)
			}
			mu.Lock()
			finals = append(finals, body)
			mu.Unlock()
		}
	}))
	defer srv.Close()
	c := newTestClient(t, srv.URL)
	c.client.SetRetryCount(0)

	pending := models.PatchRunItem{Kind: "wua", ID: "u1", Status: "pending"}
	if err := c.SendPatchRunItems(context.Background(), "items-run", []models.PatchRunItem{pending, {Kind: "winget", ID: "a1", Status: "pending"}}); err == nil {
		t.Fatal("expected unavailable backend")
	}
	installed := models.PatchRunItem{Kind: "wua", ID: "u1", Status: "installed_pending_reboot", RebootRequired: true}
	_ = c.SendPatchRunItems(context.Background(), "items-run", []models.PatchRunItem{installed})
	if err := c.SendPatchFinal(context.Background(), "items-run", "completed", "out", "", nil); err == nil {
		t.Fatal("expected unavailable backend")
	}

	fresh := newTestClient(t, srv.URL)
	fresh.patchStateDir = c.patchStateDir
	fresh.client.SetRetryCount(0)
	online.Store(true)
	if n, err := fresh.FlushPatchResults(context.Background()); err != nil || n != 1 {
		t.Fatalf("replay: %d %v", n, err)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(finals) != 1 {
		t.Fatalf("finals: %v", finals)
	}
	items, _ := finals[0]["items"].([]any)
	if len(items) != 2 {
		t.Fatalf("the replayed final carries the run's items: %v", finals[0])
	}
	first, _ := items[0].(map[string]any)
	if first["id"] != "u1" || first["status"] != "installed_pending_reboot" {
		t.Errorf("an item keeps its latest result: %v", first)
	}
	if got := takePatchItems("items-run"); len(got) != 0 {
		t.Errorf("items are released once the final is written: %v", got)
	}
}

func TestPatchItemsForTheFinalStayWithinTheSizeCap(t *testing.T) {
	long := strings.Repeat("x", 4000)
	var items []models.PatchRunItem
	for i := range 400 {
		items = append(items, models.PatchRunItem{Kind: "wua", ID: strings.Repeat("i", i%50+1), Status: "failed", Message: long})
	}
	kept := itemsForFinal(items)
	if len(kept) != len(items) || len([]rune(kept[0].Message)) != patchFinalItemMessageCap || itemsSize(kept) > patchFinalItemsMaxBytes {
		t.Errorf("long messages are trimmed to fit: %d items, message %d", len(kept), len([]rune(kept[0].Message)))
	}
	if items[0].Message != long {
		t.Error("trimming does not change the caller's items")
	}
	huge := strings.Repeat("y", patchFinalItemsMaxBytes)
	if got := itemsForFinal([]models.PatchRunItem{{Kind: "wua", ID: "u", Status: "failed", Title: huge}}); got != nil {
		t.Errorf("items that cannot fit are left out: %d", len(got))
	}
}

func TestAFinalRefusedForItsSizeIsResentWithoutItems(t *testing.T) {
	var mu sync.Mutex
	var bodies []map[string]any
	var online atomic.Bool
	online.Store(true)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasSuffix(r.URL.Path, "/output") {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		mu.Lock()
		bodies = append(bodies, body)
		mu.Unlock()
		switch {
		case body["items"] != nil:
			w.WriteHeader(http.StatusRequestEntityTooLarge)
		case !online.Load():
			w.WriteHeader(http.StatusServiceUnavailable)
		}
	}))
	defer srv.Close()
	c := newTestClient(t, srv.URL)
	c.client.SetRetryCount(0)

	_ = c.SendPatchRunItems(context.Background(), "big-run", []models.PatchRunItem{{Kind: "wua", ID: "u1", Status: "installed"}})
	if err := c.SendPatchFinal(context.Background(), "big-run", "completed", "out", "", nil); err != nil {
		t.Fatalf("the final goes through without its items: %v", err)
	}
	mu.Lock()
	if len(bodies) != 2 || bodies[0]["items"] == nil || bodies[1]["items"] != nil || bodies[1]["stage"] != "completed" {
		t.Errorf("bodies %v", bodies)
	}
	bodies = nil
	mu.Unlock()

	online.Store(false)
	_ = c.SendPatchRunItems(context.Background(), "big-run-2", []models.PatchRunItem{{Kind: "wua", ID: "u2", Status: "installed"}})
	if err := c.SendPatchFinal(context.Background(), "big-run-2", "completed", "out", "", nil); err == nil {
		t.Fatal("expected unavailable backend")
	}
	online.Store(true)
	if n, err := c.FlushPatchResults(context.Background()); err != nil || n != 1 {
		t.Fatalf("the kept result is delivered without its items: %d %v", n, err)
	}
	mu.Lock()
	defer mu.Unlock()
	last := bodies[len(bodies)-1]
	if last["items"] != nil || last["stage"] != "completed" {
		t.Errorf("last body %v", last)
	}
}

func TestAReplayedFinalRefusedForItsSizeKeepsTheResult(t *testing.T) {
	var mu sync.Mutex
	var bodies []map[string]any
	var online atomic.Bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !online.Load() {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		mu.Lock()
		bodies = append(bodies, body)
		mu.Unlock()
		if body["items"] != nil {
			w.WriteHeader(http.StatusBadRequest)
		}
	}))
	defer srv.Close()
	c := newTestClient(t, srv.URL)
	c.client.SetRetryCount(0)
	_ = c.SendPatchRunItems(context.Background(), "replay-run", []models.PatchRunItem{{Kind: "wua", ID: "u3", Status: "installed"}})
	if err := c.SendPatchFinal(context.Background(), "replay-run", "failed", "out", "boom", nil); err == nil {
		t.Fatal("expected unavailable backend")
	}
	online.Store(true)
	if n, err := c.FlushPatchResults(context.Background()); err == nil || n != 0 {
		t.Fatalf("first replay is refused for its items: %d %v", n, err)
	}
	if n, err := c.FlushPatchResults(context.Background()); err != nil || n != 1 {
		t.Fatalf("the next replay delivers the result without items: %d %v", n, err)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(bodies) != 2 || bodies[1]["items"] != nil || bodies[1]["error_message"] != "boom" {
		t.Errorf("bodies %v", bodies)
	}
}
