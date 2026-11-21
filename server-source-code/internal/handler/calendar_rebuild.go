package handler

import (
	"context"
	"log/slog"
	"net/http"
	"time"

	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/queue"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
	chimw "github.com/go-chi/chi/v5/middleware"
)

type CalendarRebuildNotifier struct {
	store *store.CalendarStore
	queue queue.TaskEnqueuer
	log   *slog.Logger
}

func NewCalendarRebuildNotifier(s *store.CalendarStore, q queue.TaskEnqueuer, log *slog.Logger) *CalendarRebuildNotifier {
	if log == nil {
		log = slog.Default()
	}
	return &CalendarRebuildNotifier{store: s, queue: q, log: log}
}

func (n *CalendarRebuildNotifier) Request(ctx context.Context) {
	if n == nil || n.queue == nil {
		return
	}
	host := hostctx.TenantHostKey(ctx)
	if err := queue.RequestCalendarRebuild(ctx, hostctx.RedisFromContext(ctx), n.queue, host); err != nil {
		n.log.Warn("calendar: could not queue a rebuild", "context", host, "error", err)
	}
}

func (n *CalendarRebuildNotifier) Changed(ctx context.Context) {
	if n == nil || n.queue == nil || n.store == nil {
		return
	}
	pending, err := n.store.HasChanges(ctx)
	if err != nil {
		n.log.Warn("calendar: could not check for changes", "error", err)
		return
	}
	if pending {
		n.Request(ctx)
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
			ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), 10*time.Second)
			go func() {
				defer cancel()
				n.Changed(ctx)
			}()
		}
	})
}
