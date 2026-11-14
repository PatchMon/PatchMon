package queue

import (
	"encoding/json"
	"slices"

	"github.com/hibiken/asynq"
)

// TypePolicyVulnScan asks the agents of hosts whose CVE scanning a policy change may have turned on to scan.
const TypePolicyVulnScan = "policy_vuln_scan"

// PolicyVulnScanChunk caps the host IDs in one task.
const PolicyVulnScanChunk = 500

// PolicyVulnScanPayload names the context and the hosts whose CVE scanning was off before the change,
// plus who made it, for the audit row the worker writes.
type PolicyVulnScanPayload struct {
	Host      string   `json:"host"`
	HostIDs   []string `json:"host_ids"`
	ActorID   string   `json:"actor_id,omitempty"`
	IPAddress string   `json:"ip_address,omitempty"`
	UserAgent string   `json:"user_agent,omitempty"`
	RequestID string   `json:"request_id,omitempty"`
}

// NewPolicyVulnScanTasks splits p into tasks of at most PolicyVulnScanChunk hosts.
func NewPolicyVulnScanTasks(p PolicyVulnScanPayload) ([]*asynq.Task, error) {
	var tasks []*asynq.Task
	for chunk := range slices.Chunk(p.HostIDs, PolicyVulnScanChunk) {
		part := p
		part.HostIDs = chunk
		b, err := json.Marshal(part)
		if err != nil {
			return nil, err
		}
		tasks = append(tasks, asynq.NewTask(TypePolicyVulnScan, b, asynq.Queue(QueueAgentCommands), asynq.MaxRetry(3)))
	}
	return tasks, nil
}

// HasModuleTask reports whether a module registered a handler for typ.
func HasModuleTask(typ string) bool {
	for _, t := range moduleTasks {
		if t.Type == typ {
			return true
		}
	}
	return false
}
