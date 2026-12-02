package handler

import (
	"context"
	"log/slog"
	"net/http"
	"time"

	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/queue"
	chimw "github.com/go-chi/chi/v5/middleware"
)

const afterWriteEnqueueTimeout = 200 * time.Millisecond

type CalendarRebuildNotifier struct {
	queue queue.TaskEnqueuer
	log   *slog.Logger
}

func NewCalendarRebuildNotifier(q queue.TaskEnqueuer, log *slog.Logger) *CalendarRebuildNotifier {
	if log == nil {
		log = slog.Default()
	}
	return &CalendarRebuildNotifier{queue: q, log: log}
}

func (n *CalendarRebuildNotifier) Request(ctx context.Context) {
	if n == nil || n.queue == nil {
		return
	}
	host := hostctx.TenantHostKey(ctx)
	if err := queue.RequestCalendarRebuild(ctx, n.queue, host); err != nil {
		n.log.Warn("calendar: could not queue a rebuild", "context", host, "error", err)
	}
}

func (n *CalendarRebuildNotifier) requestWithin(ctx context.Context, limit time.Duration) {
	ctx, cancel := context.WithTimeout(ctx, limit)
	done := make(chan struct{})
	go func() {
		defer close(done)
		defer cancel()
		n.Request(ctx)
	}()
	t := time.NewTimer(limit)
	defer t.Stop()
	select {
	case <-done:
	case <-t.C:
	}
}

func (n *CalendarRebuildNotifier) AfterWrite(next http.Handler) http.Handler {
	if n == nil || n.queue == nil {
		return next
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodGet, http.MethodHead, http.MethodOptions:
			next.ServeHTTP(w, r)
			return
		}
		ww := chimw.NewWrapResponseWriter(w, r.ProtoMajor)
		next.ServeHTTP(ww, r)
		if s := ww.Status(); s == 0 || s < 400 {
			n.requestWithin(context.WithoutCancel(r.Context()), afterWriteEnqueueTimeout)
		}
	})
}
