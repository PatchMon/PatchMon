package middleware

import "net/http"

// maxAgentID is far above the 25 characters of the API IDs this server creates.
const maxAgentID = 128

// ShortAgentID refuses a request whose X-API-ID cannot be one of ours, before the value becomes part of a key or a query.
func ShortAgentID(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if len(r.Header.Get("X-API-ID")) > maxAgentID {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"error":"Invalid API credentials"}`))
			return
		}
		next.ServeHTTP(w, r)
	})
}
