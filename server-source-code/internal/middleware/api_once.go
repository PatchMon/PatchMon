package middleware

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"maps"
	"net/http"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/redis/go-redis/v9"

	"github.com/PatchMon/PatchMon/server-source-code/internal/apiscope"
	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/jsonlimit"
)

const (
	idempotencyHeader = "Idempotency-Key"
	idempotencyKeyMax = 200
	idempotencyFor    = 24 * time.Hour
	// idempotencyKept is how many bytes of answers Redis keeps for one credential.
	idempotencyKept = 32 << 20
	// idempotencyWork is how long the work of a request may go on when its client has gone away.
	idempotencyWork = 5 * time.Minute
	// idempotencyUnknown is how long after its start a request without an answer counts as ended. Its work must have run out of
	// time by then, or a new key would start the same work beside it.
	idempotencyUnknown = idempotencyWork + time.Minute
	// idempotencyWait is how long a request waits for the first one with its key.
	idempotencyWait = 10 * time.Second
)

// keptAnswer is what Redis holds for an idempotency key. Without Done the first request is still at work, or ended without an answer.
type keptAnswer struct {
	Request string         `json:"request"`
	Began   time.Time      `json:"began"`
	Done    bool           `json:"done"`
	Status  int            `json:"status,omitempty"`
	Body    []byte         `json:"body,omitempty"`
	Notes   map[string]any `json:"notes,omitempty"`
}

type onceAnswer struct {
	header http.Header
	status int
	body   bytes.Buffer
}

func (a *onceAnswer) Header() http.Header { return a.header }

func (a *onceAnswer) WriteHeader(code int) {
	if a.status == 0 {
		a.status = code
	}
}

func (a *onceAnswer) Write(b []byte) (int, error) {
	a.WriteHeader(http.StatusOK)
	return a.body.Write(b)
}

func onceRefusal(w http.ResponseWriter, status int, code, message string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]string{"error": message, "code": code})
}

// Once does the work of a request with an Idempotency-Key header once: for 24 hours the same request with the same key gets the first
// answer. Only an answer below 400 is kept. A key whose request never ended stays taken, because its work may have been done.
func (a *ApiRoutes) Once(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		sent := r.Header.Values(idempotencyHeader)
		if len(sent) == 0 {
			next(w, r)
			return
		}
		if len(sent) > 1 || strings.TrimSpace(sent[0]) == "" || len(sent[0]) > idempotencyKeyMax {
			onceRefusal(w, http.StatusBadRequest, "idempotency_key_invalid", "Idempotency-Key must have 1 to 200 characters")
			return
		}
		body, err := jsonlimit.ReadAll(r)
		if err != nil {
			apiError(w, http.StatusBadRequest, "The request body could not be read")
			return
		}
		r.Body = io.NopCloser(bytes.NewReader(body))
		token, rdb := GetApiToken(r.Context()), a.redis.RDB(r.Context())
		if token == nil || rdb == nil {
			(&apiRefusal{status: http.StatusServiceUnavailable, err: errors.New("no Redis")}).write(w)
			return
		}
		key := hostctx.TenantKey(r.Context(), "api-idempotency:"+token.ID+":"+digest(r.Method, chi.RouteContext(r.Context()).RoutePattern(), sent[0]))
		used := hostctx.TenantKey(r.Context(), "api-idempotency-size:"+token.ID)
		mark := keptAnswer{Request: digest(r.URL.Path, string(body)), Began: time.Now().UTC()}

		kept, refusal := takeKey(r.Context(), rdb, key, used, mark)
		switch {
		case refusal != nil:
			refusal.write(w)
		case kept == nil:
			a.keepAnswer(w, r, rdb, key, used, mark, next)
		case kept.Request != mark.Request:
			onceRefusal(w, http.StatusConflict, "idempotency_key_reused", "This Idempotency-Key was used for another request")
		case !kept.Done && kept.old():
			onceRefusal(w, http.StatusConflict, "idempotency_outcome_unknown", "The first request with this Idempotency-Key ended without an answer, so what it started is not known. Look at the runs and reboots that this API key started, then use a new key if you still need the work")
		case !kept.Done:
			w.Header().Set("Retry-After", "10")
			onceRefusal(w, http.StatusConflict, "idempotency_key_in_use", "The first request with this Idempotency-Key is still at work. Try again shortly")
		default:
			maps.Copy(apiscope.Notes(r.Context()), kept.Notes)
			apiscope.Note(r.Context(), "idempotent_replay", true)
			w.Header().Set("Content-Type", "application/json")
			w.Header().Set("Idempotent-Replayed", "true")
			w.WriteHeader(kept.Status)
			_, _ = w.Write(kept.Body)
		}
	}
}

func (k *keptAnswer) old() bool { return time.Since(k.Began) >= idempotencyUnknown }

// takeKey takes an idempotency key that is free. Otherwise it returns what is kept for it, and waits for the answer of an equal
// request that is still at work.
func takeKey(ctx context.Context, rdb *redis.Client, key, used string, mark keptAnswer) (*keptAnswer, *apiRefusal) {
	outage := func(err error) (*keptAnswer, *apiRefusal) {
		return nil, &apiRefusal{status: http.StatusServiceUnavailable, err: err}
	}
	raw, err := json.Marshal(mark)
	if err != nil {
		return outage(err)
	}
	size, err := rdb.Get(ctx, used).Int64()
	if err != nil && !errors.Is(err, redis.Nil) {
		return outage(err)
	}
	for end := time.Now().Add(idempotencyWait); ; {
		if size < idempotencyKept {
			free, err := rdb.SetNX(ctx, key, raw, idempotencyFor).Result()
			if err != nil || free {
				if err != nil {
					return outage(err)
				}
				return nil, nil
			}
		}
		kept, err := readAnswer(ctx, rdb, key)
		if errors.Is(err, redis.Nil) {
			if size >= idempotencyKept {
				ttl, _ := rdb.TTL(ctx, used).Result()
				return nil, &apiRefusal{status: http.StatusTooManyRequests, retry: ttl}
			}
			continue
		}
		if err != nil {
			return outage(err)
		}
		if kept.Done || kept.Request != mark.Request || kept.old() || !time.Now().Before(end) {
			return kept, nil
		}
		select {
		case <-ctx.Done():
			return outage(ctx.Err())
		case <-time.After(100 * time.Millisecond):
		}
	}
}

// keepAnswer does the work, also when the client has gone away, and keeps a good answer. Work that ran out of time may have been done,
// so its key stays taken.
func (a *ApiRoutes) keepAnswer(w http.ResponseWriter, r *http.Request, rdb *redis.Client, key, used string, mark keptAnswer, next http.HandlerFunc) {
	ctx := context.WithoutCancel(r.Context())
	work, done := context.WithTimeout(ctx, idempotencyWork)
	defer done()
	got := &onceAnswer{header: http.Header{}}
	next(got, r.WithContext(work))
	if got.status == 0 {
		got.status = http.StatusOK
	}
	late, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	switch {
	case got.status < http.StatusBadRequest:
		if err := storeAnswer(late, rdb, key, used, keptAnswer{Request: mark.Request, Began: mark.Began, Done: true, Status: got.status, Body: got.body.Bytes(), Notes: apiscope.Notes(ctx)}); err != nil {
			logKept(r, err)
		}
	case work.Err() == nil:
		if err := rdb.Del(late, key).Err(); err != nil {
			logKept(r, err)
		}
	}
	maps.Copy(w.Header(), got.header)
	w.WriteHeader(got.status)
	_, _ = w.Write(got.body.Bytes())
}

func storeAnswer(ctx context.Context, rdb *redis.Client, key, used string, answer keptAnswer) error {
	var packed bytes.Buffer
	zip := gzip.NewWriter(&packed)
	if err := json.NewEncoder(zip).Encode(answer); err != nil {
		return err
	}
	if err := zip.Close(); err != nil {
		return err
	}
	_, err := rdb.TxPipelined(ctx, func(p redis.Pipeliner) error {
		p.Set(ctx, key, packed.Bytes(), idempotencyFor)
		p.SetNX(ctx, used, 0, idempotencyFor)
		p.IncrBy(ctx, used, int64(packed.Len()+len(key)+100))
		return nil
	})
	return err
}

func readAnswer(ctx context.Context, rdb *redis.Client, key string) (*keptAnswer, error) {
	raw, err := rdb.Get(ctx, key).Bytes()
	if err != nil {
		return nil, err
	}
	var from io.Reader = bytes.NewReader(raw)
	if !bytes.HasPrefix(raw, []byte("{")) {
		if from, err = gzip.NewReader(from); err != nil {
			return nil, err
		}
	}
	var kept keptAnswer
	return &kept, json.NewDecoder(from).Decode(&kept)
}

func digest(parts ...string) string {
	h := sha256.New()
	for _, p := range parts {
		sum := sha256.Sum256([]byte(p))
		h.Write(sum[:])
	}
	return hex.EncodeToString(h.Sum(nil))
}

func logKept(r *http.Request, err error) {
	slog.Error("scoped api: could not keep the answer of an idempotency key", "path", LogPath(r), "error", err)
}
