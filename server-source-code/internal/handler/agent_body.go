package handler

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strconv"
	"time"

	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/jsonlimit"
	"github.com/PatchMon/PatchMon/server-source-code/internal/middleware"
	"github.com/PatchMon/PatchMon/server-source-code/internal/models"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
)

const (
	maxReportPackageEntries = 40000
	maxComplianceResults    = 50000
	maxAgentItemEntries     = 5000
)

// The most entries an agent may send in each list, counted before the body is decoded. The body size does not bound memory:
// an entry of two bytes can take several hundred once decoded.
var (
	reportShape = jsonlimit.For[store.ReportPayload](map[string]int{
		"packages": maxReportPackageEntries, "packages.wuaCategories": 40000, "repositories": 10000,
		"networkInterfaces": 300000, "diskDetails": 100000, "dnsServers": 1000, "loadAverage": 100, "sections": 100,
	})
	pingShape = jsonlimit.For[models.PingRequest](map[string]int{
		"metrics.diskDetails": 20000, "metrics.loadAverage": 100,
	})
	complianceShape = jsonlimit.For[complianceScanPayload](map[string]int{
		"scans": 5000, "scans.results": maxComplianceResults, "results": maxComplianceResults,
	})
	dockerShape = jsonlimit.For[dockerPayloadReq](map[string]int{
		"containers": 10000, "containers.ports": 100000, "containers.labels": 200000,
		"images": 20000, "volumes": 20000, "volumes.labels": 100000, "volumes.options": 100000,
		"networks": 10000, "networks.labels": 100000, "networks.ipam": 100000, "updates": 20000, "collected": 100,
	})
	dockerImageChecksShape = jsonlimit.For[dockerImageChecksReq](map[string]int{"results": maxImageCheckResults})
	integrationStatusShape = jsonlimit.For[integrationStatusReq](map[string]int{
		"components": 5000, "scanner_info": 20000, "install_events": 20000,
	})
	// The final result of a patch run carries its whole output as one text.
	patchOutputShape = jsonlimit.For[patchOutputReq](map[string]int{"items": maxAgentItemEntries}).Text(8 << 20)
	patchItemsShape  = jsonlimit.For[patchItemsReq](map[string]int{"items": maxAgentItemEntries})
)

const (
	// freeBody and freeDecoded are what a request may hold without a place in a budget, so that check-ins of the default size never wait.
	freeBody    = 64 << 10
	freeDecoded = 512 << 10
	// maxAgentBody is the highest body limit that can be set.
	maxAgentBody = 32 << 20
	// While a request is handled, its text and its lists are each held several times: decoded, as hash input and as database rows.
	textCopies = 4
	listCopies = 5
)

// agentLane is the memory for one kind of agent request: the bodies that are arriving, and what they decode to until they are stored.
type agentLane struct {
	bodies, decoded *bodyBudget
}

var (
	reportLane = agentLane{newBodyBudget(2 * memoryUnit()), newBodyBudget(4 * memoryUnit())}
	// Scans and Docker data can take many seconds to store, so they must not share memory with host reports.
	scanLane = agentLane{newBodyBudget(4 * memoryUnit()), newBodyBudget(7 * memoryUnit())}

	// A patch result is one text and a few items. Older agents send it only once, so it must not wait for reports or scans.
	patchLane = agentLane{newBodyBudget(memoryUnit()), newBodyBudget(2 * memoryUnit())}

	// Agents give up after 30 seconds, and so does the API. Both waits of a request end agentBodyWork before that, but an upload that took
	// long to arrive still gets agentBodyLeast.
	agentBodyWait  = 20 * time.Second
	agentBodyWork  = 10 * time.Second
	agentBodyLeast = 5 * time.Second
	// A body that is still arriving after this time gives up its place to a request that has waited as long.
	agentBodySlow = 5 * time.Second
)

type countedBody struct {
	io.ReadCloser
	n int64
}

func (b *countedBody) Read(p []byte) (int, error) {
	n, err := b.ReadCloser.Read(p)
	b.n += int64(n)
	return n, err
}

func waitForMemory(r *http.Request, b *bodyBudget, size int64) (release func(), err error) {
	wait := cmp.Or(b.wait, agentBodyWait)
	if end, ok := r.Context().Deadline(); ok {
		wait = min(wait, max(time.Until(end)-agentBodyWork, agentBodyLeast))
	}
	ctx, cancel := context.WithTimeout(r.Context(), wait)
	defer cancel()
	return b.acquire(ctx, hostctx.TenantHostKey(r.Context()), size)
}

// decodeAgentBody reads an agent's request body into v once every list in it is within its limit and there is memory for it.
// The caller always calls done, once it is finished with v. An empty body is io.EOF.
func decodeAgentBody[T any](r *http.Request, shape *jsonlimit.Shape[T], v *T) (done func(), err error) {
	return decodeInLane(r, reportLane, shape, v)
}

func decodeInLane[T any](r *http.Request, lane agentLane, shape *jsonlimit.Shape[T], v *T) (done func(), err error) {
	raw, release, err := readAgentBody(r, lane.bodies)
	defer release()
	if err != nil {
		return func() {}, err
	}
	if len(bytes.TrimSpace(raw)) == 0 {
		return func() {}, io.EOF
	}
	counts, err := shape.Count(raw)
	if err != nil {
		return func() {}, err
	}
	done = func() {}
	if size := textCopies*(int64(len(raw))+counts.Growth) + listCopies*shape.Size(counts); size > freeDecoded {
		if done, err = waitForMemory(r, lane.decoded, size); err != nil {
			return func() {}, err
		}
	}
	return done, shape.DecodeCounted(raw, counts, v)
}

// readAgentBody returns the whole body. The caller calls release when it is finished with raw.
func readAgentBody(r *http.Request, budget *bodyBudget) (raw []byte, release func(), err error) {
	release = func() {}
	declared := r.ContentLength
	var head bytes.Buffer
	if declared > 0 {
		head.Grow(int(min(declared, freeBody)) + bytes.MinRead)
	}
	if _, err := io.CopyN(&head, r.Body, freeBody); err != nil {
		if err == io.EOF {
			return head.Bytes(), release, nil
		}
		return nil, release, err
	}
	size := int64(maxAgentBody)
	if limit := middleware.BodyLimitOf(r.Context()); limit > 0 {
		size = min(size, limit)
	}
	if declared > 0 {
		size = min(size, declared)
	}
	if release, err = waitForMemory(r, budget, size); err != nil {
		return nil, func() {}, err
	}
	stop := budget.giveWay(hostctx.TenantHostKey(r.Context()), cmp.Or(budget.slow, agentBodySlow), func() { middleware.CutBody(r.Context()) })
	body := bytes.NewBuffer(make([]byte, 0, size+bytes.MinRead))
	_, _ = head.WriteTo(body)
	_, err = body.ReadFrom(r.Body)
	if stop() {
		err = errServerBusy
	}
	return body.Bytes(), release, err
}

const agentBusyRetryAfter = 30

// agentBodyRefusal is the answer to an agent whose body decodeAgentBody did not accept.
func agentBodyRefusal(w http.ResponseWriter, err error) (status int, message string) {
	var size *http.MaxBytesError
	var list *jsonlimit.LimitError
	var text *jsonlimit.TextError
	switch {
	case errors.Is(err, errServerBusy):
		w.Header().Set("Retry-After", strconv.Itoa(agentBusyRetryAfter))
		return http.StatusServiceUnavailable, "The server is busy with other large requests. Try again later."
	case errors.As(err, &size):
		return http.StatusRequestEntityTooLarge, fmt.Sprintf("The request is larger than %s, the most the server accepts here.", formatBytesEnv(size.Limit))
	case errors.As(err, &list):
		return http.StatusRequestEntityTooLarge, fmt.Sprintf("The request holds more than %d entries in %s, the most the server accepts.", list.Max, list.List)
	case errors.As(err, &text):
		where := ""
		if text.Text != "" {
			where = " in " + text.Text
		}
		return http.StatusRequestEntityTooLarge, fmt.Sprintf("The request holds a text%s that is longer than %s, the most the server accepts.", where, formatBytesEnv(int64(text.Max)))
	default:
		return http.StatusBadRequest, "Invalid JSON body"
	}
}

// recordRejectedActivity adds an error row to the host's Agent Activity feed. Without it a refused upload is
// invisible: the agent keeps checking in while no content lands.
func recordRejectedActivity(reports *store.ReportStore, r *http.Request, hostID, reportType string, sectionsSent []string, reason string, start time.Time) {
	if reports == nil {
		return
	}
	procSec := time.Since(start).Seconds()
	var payloadKb *float64
	if r.ContentLength > 0 {
		v := float64(r.ContentLength) / 1024.0
		payloadKb = &v
	}
	// A cut body ends the request's own context.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), 5*time.Second)
	defer cancel()
	if err := reports.InsertActivityRow(ctx, store.AgentActivityInsert{
		HostID:           hostID,
		ReportType:       reportType,
		SectionsSent:     sectionsSent,
		PayloadSizeKb:    payloadKb,
		ServerProcessing: &procSec,
		Status:           "error",
		ErrorMessage:     &reason,
	}); err != nil {
		slog.Warn("agent check-in: failed to record rejected-request activity row", "host_id", hostID, "error", err)
	}
}
