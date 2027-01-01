package queue

import (
	"encoding/json"
	"time"

	"github.com/hibiken/asynq"
)

// TypeVulnRestate brings the fix states of a host's CVEs in line with its last package report, without a lookup at the CVE service.
const TypeVulnRestate = "vuln_restate"

// vulnRestateUnique bounds how long a lost task can keep another one of its host out.
const vulnRestateUnique = 10 * time.Minute

// VulnRestatePayload names the context and the host.
type VulnRestatePayload struct {
	Host   string `json:"host"`
	HostID string `json:"host_id"`
}

// NewVulnRestateTask returns a TypeVulnRestate task. Only one per host waits or runs: queueing another gives asynq.ErrDuplicateTask.
func NewVulnRestateTask(host, hostID string) (*asynq.Task, error) {
	b, err := json.Marshal(VulnRestatePayload{Host: host, HostID: hostID})
	if err != nil {
		return nil, err
	}
	return asynq.NewTask(TypeVulnRestate, b, asynq.Queue(QueueContextWork), asynq.MaxRetry(2), asynq.Unique(vulnRestateUnique)), nil
}
