package license

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
)

// Refusal is a licence decision that refuses a request with 402.
type Refusal struct {
	Body map[string]any
}

func (r *Refusal) Error() string {
	if msg, ok := r.Body["error"].(string); ok {
		return msg
	}
	return "refused by licence"
}

// AsRefusal returns the Refusal inside err, if any.
func AsRefusal(err error) (*Refusal, bool) {
	var r *Refusal
	if errors.As(err, &r) {
		return r, true
	}
	return nil, false
}

// WriteRefusal writes a Refusal as a 402 response.
func WriteRefusal(w http.ResponseWriter, r *Refusal) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusPaymentRequired)
	_ = json.NewEncoder(w).Encode(r.Body)
}

func (s *Service) moduleRefusal(ctx context.Context, key string, state ModuleState) *Refusal {
	st := "unlicensed"
	if state == ModuleReadOnly {
		st = "read_only"
	}
	body := map[string]any{
		"error":  "module not available in your plan",
		"code":   "module_not_available",
		"module": key,
		"state":  st,
	}
	if s.cfg.UpgradeURL != "" && !inWorkspace(ctx) {
		body["upgrade_url"] = s.cfg.UpgradeURL
	}
	return &Refusal{Body: body}
}

// Refuse returns the 402 refusal for a module that is not active in the request's context, or nil.
func (s *Service) Refuse(ctx context.Context, key string) *Refusal {
	st := s.Has(ctx, key)
	if st == ModuleActive {
		return nil
	}
	return s.moduleRefusal(ctx, key, st)
}

func safeMethod(m string) bool {
	return m == http.MethodGet || m == http.MethodHead || m == http.MethodOptions
}

// RequireModule allows safe methods while the module is active or read-only, and other methods only while active.
func (s *Service) RequireModule(key string) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			st := s.Has(r.Context(), key)
			if st == ModuleActive || (st == ModuleReadOnly && safeMethod(r.Method)) {
				next.ServeHTTP(w, r)
				return
			}
			WriteRefusal(w, s.moduleRefusal(r.Context(), key, st))
		})
	}
}

// RequireActive allows a request only while the module is active.
func (s *Service) RequireActive(key string) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if st := s.Has(r.Context(), key); st != ModuleActive {
				WriteRefusal(w, s.moduleRefusal(r.Context(), key, st))
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}

// RequireReadable allows a request while the module is active or read-only, whatever the method.
func (s *Service) RequireReadable(key string) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			st := s.Has(r.Context(), key)
			if st == ModuleActive || st == ModuleReadOnly {
				next.ServeHTTP(w, r)
				return
			}
			WriteRefusal(w, s.moduleRefusal(r.Context(), key, st))
		})
	}
}
