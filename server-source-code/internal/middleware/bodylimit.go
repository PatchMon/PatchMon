package middleware

import (
	"context"
	"io"
	"net/http"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/config"
	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
)

// BodyLimit returns middleware that limits the request body size.
func BodyLimit(limit int64) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if limit <= 0 {
				next.ServeHTTP(w, r)
				return
			}
			r.Body = http.MaxBytesReader(w, r.Body, limit)
			next.ServeHTTP(w, r)
		})
	}
}

type unlimitedBodyKey struct{}

type bodyLimitKey struct{}

type bodyLimit struct {
	bytes  int64
	w      http.ResponseWriter
	served []func()
}

// BodyLimitOf is the limit BodyLimitFor set for the request, or 0.
func BodyLimitOf(ctx context.Context) int64 {
	if limit, ok := ctx.Value(bodyLimitKey{}).(*bodyLimit); ok {
		return limit.bytes
	}
	return 0
}

// CutBody ends a read of the request body that waits for more. Only a request that went through BodyLimitFor can be cut, and it cannot be
// used after that except to answer it.
func CutBody(ctx context.Context) {
	if limit, ok := ctx.Value(bodyLimitKey{}).(*bodyLimit); ok {
		_ = http.NewResponseController(limit.w).SetReadDeadline(time.Now())
	}
}

// WhenServed calls f when the request's handler has returned. Only a request that went through BodyLimitFor can do that; WhenServed says
// whether this one did. It is called from the handler's own goroutine.
func WhenServed(ctx context.Context, f func()) bool {
	limit, ok := ctx.Value(bodyLimitKey{}).(*bodyLimit)
	if ok {
		limit.served = append(limit.served, f)
	}
	return ok
}

// BodyLimitFor limits the request body using the calling context's setting.
// MaxBytesReader composes rather than replaces, so rewrapping the stashed
// original is what lets a route limit raise, not just tighten, a group limit.
func BodyLimitFor(cfgResolver *hostctx.ConfigResolver, pick func(*config.ResolvedConfig) int64) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			resolved := cfgResolver.Resolve(r.Context())
			if resolved == nil {
				next.ServeHTTP(w, r)
				return
			}
			limit := pick(resolved)
			if limit <= 0 {
				next.ServeHTTP(w, r)
				return
			}
			body := r.Body
			if orig, ok := r.Context().Value(unlimitedBodyKey{}).(io.ReadCloser); ok {
				body = orig
			} else {
				r = r.WithContext(context.WithValue(r.Context(), unlimitedBodyKey{}, body))
			}
			request := &bodyLimit{bytes: limit, w: w}
			defer func() {
				for _, f := range request.served {
					f()
				}
			}()
			r = r.WithContext(context.WithValue(r.Context(), bodyLimitKey{}, request))
			r.Body = http.MaxBytesReader(w, body, limit)
			next.ServeHTTP(w, r)
		})
	}
}

// BodyLimitReader wraps r.Body with io.LimitReader. Use when you need a custom limit
// that differs from the default MaxBytesReader behavior (e.g. for streaming).
func BodyLimitReader(r *http.Request, limit int64) io.Reader {
	if limit <= 0 {
		return r.Body
	}
	return io.LimitReader(r.Body, limit)
}
