package handler

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/jsonlimit"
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
		"networkInterfaces": 100000, "diskDetails": 100000, "dnsServers": 1000, "loadAverage": 100, "sections": 100,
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
	patchOutputShape = jsonlimit.For[patchOutputReq](map[string]int{"items": maxAgentItemEntries})
	patchItemsShape  = jsonlimit.For[patchItemsReq](map[string]int{"items": maxAgentItemEntries})
)

// decodeAgentBody reads an agent's request body into v once every list in it is within its limit. An empty body is io.EOF.
func decodeAgentBody[T any](r *http.Request, shape *jsonlimit.Shape[T], v *T) error {
	raw, err := io.ReadAll(r.Body)
	if err != nil {
		return err
	}
	if len(bytes.TrimSpace(raw)) == 0 {
		return io.EOF
	}
	return shape.Decode(raw, v)
}

// agentBodyRefusal is the answer to an agent whose body decodeAgentBody did not accept.
func agentBodyRefusal(err error) (status int, message string) {
	var size *http.MaxBytesError
	var list *jsonlimit.LimitError
	switch {
	case errors.As(err, &size):
		return http.StatusRequestEntityTooLarge, fmt.Sprintf("The request is larger than %s, the most the server accepts here.", formatBytesEnv(size.Limit))
	case errors.As(err, &list):
		return http.StatusRequestEntityTooLarge, fmt.Sprintf("The request holds more than %d entries in %s, the most the server accepts.", list.Max, list.List)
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
	if err := reports.InsertActivityRow(r.Context(), store.AgentActivityInsert{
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
