package handler

import (
	"context"
	"net/http"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/clientscope"
	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
)

const windowTimeFormat = "Mon 2 Jan 2006 at 15:04 MST"

// clientWindow is the maintenance window that the client user in ctx has to keep to on a host, or nil.
func (h *PatchingHandler) clientWindow(ctx context.Context, hostID string) (*selectedWindow, error) {
	s, client := clientscope.From(ctx)
	if !client || s.OutsideWindow {
		return nil, nil
	}
	if normal := clientscope.Normal(ctx); normal != nil {
		ctx = hostctx.WithDB(ctx, normal)
	}
	w, err := h.maintenanceWindow(ctx, hostID, time.Now())
	if err != nil || !w.restricted {
		return nil, err
	}
	return w, nil
}

// ClientWindowEnd returns when the window closes in which a client user may change a host now, nil without one, or the refusal.
func (h *PatchingHandler) ClientWindowEnd(ctx context.Context, hostID string) (*time.Time, *runRequestError) {
	w, err := h.clientWindow(ctx, hostID)
	switch {
	case err != nil:
		h.log.Error("patching: failed to read the window a client user keeps to", "host_id", hostID, "error", err)
		return nil, serverRunError("Failed to check the host's maintenance window")
	case w == nil:
		return nil, nil
	case !w.open:
		return nil, &runRequestError{Status: http.StatusConflict, Body: map[string]interface{}{"error": w.closedForClient(), "code": "outside_window", "maintenance_window": w.clientView()}}
	}
	return &w.end, nil
}

// ClientWindow is what a client user is told about the window they keep to, or nil.
func (h *PatchingHandler) ClientWindow(ctx context.Context, hostID string) map[string]interface{} {
	w, err := h.clientWindow(ctx, hostID)
	if err != nil {
		h.log.Warn("patching: could not show a client user the host's maintenance window", "host_id", hostID, "error", err)
	}
	if err != nil || w == nil {
		return nil
	}
	return w.clientView()
}

// ClosedWindow says why a client user's waiting run or reboot may not go to a host now, or "". delay is how long the host
// waits after it, and ctx carries the context's database.
func (h *PatchingHandler) ClosedWindow(ctx context.Context, hostID string, delay time.Duration) (string, error) {
	now := time.Now()
	w, err := h.maintenanceWindow(ctx, hostID, now)
	switch {
	case err != nil || !w.restricted:
		return "", err
	case !w.open:
		return w.closedForClient(), nil
	case now.Add(delay).After(w.end):
		return "The host's maintenance window ends before this would happen, on " + w.end.In(w.loc).Format(windowTimeFormat), nil
	}
	return "", nil
}

func windowEndsFirst(end time.Time) *runRequestError {
	return &runRequestError{Status: http.StatusConflict, Body: map[string]interface{}{"error": "This would start after the host's maintenance window ends", "code": "window_ends_first", "window_end": end.UTC().Format(time.RFC3339)}}
}

func (w *selectedWindow) closedForClient() string {
	text := "The host's maintenance window is closed"
	if w.known {
		text += ". It opens on " + w.start.In(w.loc).Format(windowTimeFormat)
	}
	return text
}

func (w *selectedWindow) clientView() map[string]interface{} {
	out := map[string]interface{}{"open": w.open, "opens_at": nil, "closes_at": nil}
	if w.known {
		out["opens_at"], out["closes_at"] = w.start.UTC().Format(time.RFC3339), w.end.UTC().Format(time.RFC3339)
	}
	return out
}
