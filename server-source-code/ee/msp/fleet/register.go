// Package fleet lets a client's PatchMon (a member) join an MSP's PatchMon (its home) and report a small summary to it.
package fleet

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/PatchMon/PatchMon/server-source-code/internal/handler"
	"github.com/PatchMon/PatchMon/server-source-code/internal/jsonlimit"
	"github.com/PatchMon/PatchMon/server-source-code/internal/license"
	"github.com/PatchMon/PatchMon/server-source-code/internal/queue"
	"github.com/PatchMon/PatchMon/server-source-code/internal/server"
	"github.com/PatchMon/PatchMon/server-source-code/internal/util"
	"github.com/go-chi/chi/v5"
	"github.com/hibiken/asynq"
)

// Module is the licence module a home needs. A member needs none.
const Module = "msp"

// EnvJoinCode names the variable that joins a fleet on first start.
const EnvJoinCode = "PATCHMON_FLEET_JOIN"

type module struct {
	net    network
	portal portal
	now    func() time.Time
	// registryAllowed lets a fleet run next to a context registry; only tests set it.
	registryAllowed bool
	busy            sync.Map
}

// available is the one check that decides where Fleet may run.
func (m *module) available(multiContext bool) bool {
	return !multiContext || m.registryAllowed
}

func envJoinCode() string { return strings.TrimSpace(os.Getenv(EnvJoinCode)) }

// Register installs the fleet routes and the report job.
func Register(lic *license.Service) {
	m := &module{portal: newPortal(), now: func() time.Time { return time.Now().UTC() }}
	m.register(lic, hostctx.ProcessMode() == hostctx.ModeCloud)
}

func (m *module) register(lic *license.Service, multiContext bool) {
	license.RegisterFleet(license.Fleet{JoinedOn: joinedOn, Joined: inFleet})
	for _, t := range m.tasks(lic, multiContext) {
		queue.RegisterModuleTask(t)
	}
	server.RegisterModuleRoutes(server.ModuleRoutes{
		Agent: func(r chi.Router, d server.ModuleDeps) { m.api(d).publicRoutes(r) },
		User: func(r chi.Router, d server.ModuleDeps) {
			a := m.api(d)
			a.homeRoutes(r)
			a.memberRoutes(r)
		},
	})
}

func (m *module) tasks(lic *license.Service, multiContext bool) []queue.ModuleTask {
	if multiContext && envJoinCode() != "" {
		slog.Warn(EnvJoinCode + " is ignored on a server with a context registry")
	}
	if !m.available(multiContext) {
		return nil
	}
	return []queue.ModuleTask{{
		Type:   taskSweep,
		Queue:  queueFleet,
		Weight: 1,
		Cron:   "* * * * *",
		Unique: 2 * time.Minute,
		Handler: func(o queue.MuxOpts) asynq.Handler {
			return m.sweeper(o, lic, envJoinCode())
		},
	}, {
		Type:  taskSend,
		Queue: queueFleet,
		Handler: func(o queue.MuxOpts) asynq.Handler {
			return &sender{worker: m.worker(o, lic), envCode: envJoinCode()}
		},
	}, {
		Type:  taskSync,
		Queue: queueFleet,
		Handler: func(o queue.MuxOpts) asynq.Handler {
			return &syncer{worker: m.worker(o, lic)}
		},
	}}
}

type api struct {
	m   *module
	d   server.ModuleDeps
	enc *util.Encryption
}

func (m *module) api(d server.ModuleDeps) *api {
	enc, _ := util.NewEncryption()
	if d.Log == nil {
		d.Log = slog.Default()
	}
	return &api{m: m, d: d, enc: enc}
}

func (a *api) db(r *http.Request) *database.DB { return a.d.DB.DB(r.Context()) }

// serves also refuses a request without a registered context, which would otherwise reach the default database.
func (a *api) serves(ctx context.Context) bool {
	return a.m.available(a.d.MultiContext) && (!a.d.MultiContext || hostctx.EntryFromContext(ctx) != nil) && hostctx.KindOf(ctx) != hostctx.KindWorkspace
}

func (a *api) requireServed(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !a.serves(r.Context()) {
			fleetUnavailable(w)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func fleetUnavailable(w http.ResponseWriter) {
	writeError(w, http.StatusNotFound, "fleet_unavailable", "Fleet is not available on this server")
}

type apiError struct {
	status int
	code   string
	text   string
	home   string
}

func (e *apiError) Error() string { return e.text }

func writeError(w http.ResponseWriter, status int, code, text string) {
	handler.JSON(w, status, map[string]string{"error": text, "code": code})
}

func (a *api) unavailable(w http.ResponseWriter, r *http.Request, err error) {
	if !errors.Is(err, context.Canceled) {
		a.d.Log.Error("fleet: request failed", "path", r.URL.Path, "context", hostctx.TenantHostKey(r.Context()), "error", err)
	}
	w.Header().Set("Retry-After", "30")
	writeError(w, http.StatusServiceUnavailable, "unavailable", "Service temporarily unavailable")
}

func (a *api) answer(w http.ResponseWriter, r *http.Request, status int, out any, err error) {
	w.Header().Set("Cache-Control", "no-store")
	if e, ok := errors.AsType[*apiError](err); ok {
		body := map[string]string{"error": e.text, "code": e.code}
		if e.home != "" {
			body["home_host"] = e.home
		}
		handler.JSON(w, e.status, body)
		return
	}
	if err != nil {
		a.unavailable(w, r, err)
		return
	}
	handler.JSON(w, status, out)
}

var errInvalidRequest = &apiError{status: http.StatusBadRequest, code: "invalid_request", text: "Invalid request body"}

func readBody(w http.ResponseWriter, r *http.Request, v any) error {
	r.Body = http.MaxBytesReader(w, r.Body, smallBodyLimit)
	dec := jsonlimit.NewDecoder(r)
	dec.DisallowUnknownFields()
	if decodeOne(dec, v) != nil {
		return errInvalidRequest
	}
	return nil
}
