package queue

import (
	"encoding/json"

	"github.com/hibiken/asynq"
)

// TypeVulnRestate brings the fix states of a host's CVEs in line with its last package report, without a lookup at the CVE service.
const TypeVulnRestate = "vuln_restate"

// VulnRestatePayload names the context and the host.
type VulnRestatePayload struct {
	Host   string `json:"host"`
	HostID string `json:"host_id"`
}

// NewVulnRestateTask returns a TypeVulnRestate task.
func NewVulnRestateTask(host, hostID string) (*asynq.Task, error) {
	b, err := json.Marshal(VulnRestatePayload{Host: host, HostID: hostID})
	if err != nil {
		return nil, err
	}
	return asynq.NewTask(TypeVulnRestate, b, asynq.Queue(QueueContextWork), asynq.MaxRetry(2)), nil
}
