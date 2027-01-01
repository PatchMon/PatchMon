// Package vuln is the CVE threat map module: agent vulnerability inventory, CVE matching through cveapi, findings and the prescriptive action plan.
package vuln

import (
	"context"
	"net/http"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/license"
	"github.com/PatchMon/PatchMon/server-source-code/internal/middleware"
	"github.com/PatchMon/PatchMon/server-source-code/internal/queue"
	"github.com/PatchMon/PatchMon/server-source-code/internal/server"
	"github.com/go-chi/chi/v5"
	"github.com/hibiken/asynq"
)

// Module is the licence module key of CVE scanning.
const Module = "pmvas"

// Register installs the module's routes and matching task.
func Register(lic *license.Service) {
	client := newCVEAPIClient()
	if lic != nil {
		client.usage = func(ctx context.Context, h http.Header) {
			_ = lic.RecordPoolUsage(ctx, "pmvas_lookups_month", h)
		}
	}
	queue.RegisterModuleTask(queue.ModuleTask{
		Type:   taskMatch,
		Queue:  queueVuln,
		Pool:   queue.PoolSlow,
		Weight: 1,
		Handler: func(o queue.MuxOpts) asynq.Handler {
			return &matcher{defaultDB: o.DB, poolCache: o.PoolCache, lic: lic, api: client, queue: o.QueueClient, log: o.Log}
		},
	})
	queue.RegisterModuleTask(queue.ModuleTask{
		Type:   taskFeedSweep,
		Queue:  queueVulnFeed,
		Pool:   queue.PoolSlow,
		Weight: 1,
		Cron:   "* * * * *",
		Unique: 55 * time.Second,
		Handler: func(o queue.MuxOpts) asynq.Handler {
			return &feedSweeper{defaultDB: o.DB, poolCache: o.PoolCache, lic: lic, api: client, queue: o.QueueClient, log: o.Log, now: func() time.Time { return time.Now().UTC() }}
		},
	})
	queue.RegisterModuleTask(queue.ModuleTask{
		Type:  taskFeedPoll,
		Queue: queueVulnFeed,
		Pool:  queue.PoolSlow,
		Handler: func(o queue.MuxOpts) asynq.Handler {
			return &feedWorker{defaultDB: o.DB, poolCache: o.PoolCache, lic: lic, api: client, queue: o.QueueClient, emit: o.Emit, log: o.Log}
		},
	})
	queue.RegisterModuleTask(queue.ModuleTask{
		Type:  queue.TypePolicyVulnScan,
		Queue: queue.QueueContextWork,
		Handler: func(o queue.MuxOpts) asynq.Handler {
			return &policyScanWorker{o: o, lic: lic}
		},
	})
	queue.RegisterModuleTask(queue.ModuleTask{
		Type:    queue.TypeVulnRestate,
		Queue:   queue.QueueContextWork,
		Handler: func(o queue.MuxOpts) asynq.Handler { return &restateWorker{o: o} },
	})
	queue.RegisterModuleTask(queue.ModuleTask{
		Type:    taskRestateSweep,
		Queue:   queue.QueueContextWork,
		Cron:    "*/2 * * * *",
		Unique:  90 * time.Second,
		Handler: func(o queue.MuxOpts) asynq.Handler { return &restateSweeper{o: o} },
	})
	server.RegisterModuleRoutes(server.ModuleRoutes{
		Agent: func(r chi.Router, d server.ModuleDeps) {
			a := &api{d: d, cve: client}
			r.With(d.AgentLimit).Post("/hosts/vuln-inventory", a.ingest)
		},
		User: func(r chi.Router, d server.ModuleDeps) {
			a := &api{d: d, cve: client}
			view := middleware.RequirePermission("can_view_hosts", d.Permissions)
			manage := middleware.RequirePermission("can_manage_hosts", d.Permissions)
			r.Route("/vulnerabilities", func(r chi.Router) {
				if d.License != nil {
					r.Use(d.License.RequireModule(Module))
				}
				r.With(view).Get("/summary", a.summary)
				r.With(view).Get("/actions", a.actions)
				r.With(view).Get("/cves", a.listCVEs)
				r.With(view).Get("/cves/{id}", a.getCVE)
				r.With(view).Get("/packages", a.listPackages)
				r.With(view).Get("/installs", a.listInstalls)
				r.With(view).Get("/hosts", a.listHosts)
				r.With(view).Get("/hosts/{hostId}", a.getHost)
				r.With(view).Get("/hosts/{hostId}/scan", a.hostScan)
				r.With(view).Get("/findings", a.listFindings)
				r.With(view).Get("/findings/server-names", a.listServerNames)
				r.With(view).Get("/scans", a.listScans)
				r.With(manage).Post("/scan", a.triggerScan)
			})
		},
		APIModule: Module,
		API: func(r server.APIRoutes, d server.ModuleDeps) {
			a := &api{d: d, cve: client}
			a.mountScoped(r)
		},
	})
}
