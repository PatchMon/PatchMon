package queue

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	"github.com/hibiken/asynq"
)

const (
	hostJobsInspectPageSize = 100
	hostJobsInspectMaxPages = 5
)

// HostQueueData is the result of GetHostJobs for a host.
type HostQueueData struct {
	Waiting    int
	Active     int
	Delayed    int
	Failed     int
	JobHistory []HostJobRow
}

// HostJobRow matches the frontend job history shape.
type HostJobRow struct {
	ID            string      `json:"id"`
	JobID         string      `json:"job_id"`
	JobName       string      `json:"job_name"`
	QueueName     *string     `json:"queue_name,omitempty"`
	Status        string      `json:"status"`
	AttemptNumber int         `json:"attempt_number"`
	ErrorMessage  *string     `json:"error_message,omitempty"`
	Output        interface{} `json:"output,omitempty"`
	CreatedAt     *time.Time  `json:"created_at,omitempty"`
	UpdatedAt     *time.Time  `json:"updated_at,omitempty"`
	CompletedAt   *time.Time  `json:"completed_at,omitempty"`
}

// GetHostJobs returns queue stats and live job list for a host.
// It inspects queues that can contain host-targeted jobs and filters tasks by
// api_id or hostId in the task payload. Caller should merge with DB job_history
// for full history.
func GetHostJobs(ctx context.Context, inspector *asynq.Inspector, hostID, apiID string, limit int) (*HostQueueData, error) {
	if limit <= 0 {
		limit = 20
	}
	if limit > 100 {
		limit = 100
	}

	data := &HostQueueData{JobHistory: []HostJobRow{}}

	queueNames := []string{
		QueueAgentCommands,
		QueueCompliance,
		QueuePatching,
		QueueScheduledReports,
	}

	// Helper to filter tasks by api_id / host_id in payload.
	filterByApiID := func(tasks []*asynq.TaskInfo) ([]*asynq.TaskInfo, int) {
		var out []*asynq.TaskInfo
		for _, t := range tasks {
			var p struct {
				ApiID       string `json:"api_id"`
				HostID      string `json:"hostId"`
				HostIDSnake string `json:"host_id"`
			}
			if err := json.Unmarshal(t.Payload, &p); err != nil {
				continue
			}
			if (apiID != "" && p.ApiID == apiID) || (hostID != "" && (p.HostID == hostID || p.HostIDSnake == hostID)) {
				out = append(out, t)
			}
		}
		return out, len(out)
	}
	listAll := func(fetch func(int) ([]*asynq.TaskInfo, error)) []*asynq.TaskInfo {
		var out []*asynq.TaskInfo
		for page := 1; page <= hostJobsInspectMaxPages; page++ {
			if ctx.Err() != nil {
				return out
			}
			tasks, err := fetch(page)
			if err != nil {
				return out
			}
			out = append(out, tasks...)
			if len(tasks) < hostJobsInspectPageSize {
				return out
			}
		}
		return out
	}

	// Build job history: live jobs first (active, waiting, delayed, retry, completed), then we'll merge with DB
	liveJobIDs := make(map[string]bool)
	rows := []HostJobRow{}

	appendTask := func(queueName string, t *asynq.TaskInfo, state string) {
		if liveJobIDs[t.ID] {
			return
		}
		liveJobIDs[t.ID] = true
		var createdAt time.Time
		switch state {
		case "completed":
			createdAt = t.CompletedAt
		case "failed":
			if !t.LastFailedAt.IsZero() {
				createdAt = t.LastFailedAt
			}
		case "delayed":
			if !t.NextProcessAt.IsZero() {
				createdAt = t.NextProcessAt
			}
		}
		if createdAt.IsZero() {
			createdAt = time.Now()
		}
		attempt := t.Retried + 1
		if attempt < 1 {
			attempt = 1
		}
		var errMsg *string
		if t.LastErr != "" {
			msg := DisplayTaskError(t.LastErr)
			errMsg = &msg
		}
		row := HostJobRow{
			ID:            t.ID,
			JobID:         t.ID,
			JobName:       t.Type,
			Status:        state,
			AttemptNumber: attempt,
			ErrorMessage:  errMsg,
			CreatedAt:     &createdAt,
		}
		qn := queueName
		row.QueueName = &qn
		if state == "completed" && !t.CompletedAt.IsZero() {
			row.CompletedAt = &t.CompletedAt
		}
		rows = append(rows, row)
	}

	for _, queueName := range queueNames {
		pending := listAll(func(page int) ([]*asynq.TaskInfo, error) {
			return inspector.ListPendingTasks(queueName, asynq.Page(page), asynq.PageSize(hostJobsInspectPageSize))
		})
		active := listAll(func(page int) ([]*asynq.TaskInfo, error) {
			return inspector.ListActiveTasks(queueName, asynq.Page(page), asynq.PageSize(hostJobsInspectPageSize))
		})
		scheduled := listAll(func(page int) ([]*asynq.TaskInfo, error) {
			return inspector.ListScheduledTasks(queueName, asynq.Page(page), asynq.PageSize(hostJobsInspectPageSize))
		})
		retry := listAll(func(page int) ([]*asynq.TaskInfo, error) {
			return inspector.ListRetryTasks(queueName, asynq.Page(page), asynq.PageSize(hostJobsInspectPageSize))
		})
		completed, _ := inspector.ListCompletedTasks(queueName, asynq.PageSize(limit))

		hostPending, n1 := filterByApiID(pending)
		hostActive, n2 := filterByApiID(active)
		hostScheduled, n3 := filterByApiID(scheduled)
		hostRetry, _ := filterByApiID(retry)
		hostCompleted, _ := filterByApiID(completed)

		data.Waiting += n1
		data.Active += n2
		data.Delayed += n3
		for _, t := range hostRetry {
			if retryTaskState(t) == "delayed" {
				data.Delayed++
			} else {
				data.Failed++
			}
		}

		for _, t := range hostActive {
			appendTask(queueName, t, "active")
		}
		for _, t := range hostPending {
			appendTask(queueName, t, "waiting")
		}
		for _, t := range hostScheduled {
			appendTask(queueName, t, "delayed")
		}
		for _, t := range hostRetry {
			appendTask(queueName, t, retryTaskState(t))
		}
		for _, t := range hostCompleted {
			appendTask(queueName, t, "completed")
		}
	}

	// Trim to limit
	if len(rows) > limit {
		rows = rows[:limit]
	}
	data.JobHistory = rows
	return data, nil
}

// RunScanTaskInfo is a run_scan task with parsed payload, for active scans display.
type RunScanTaskInfo struct {
	ID          string
	HostID      string
	ApiID       string
	ProfileType string
	ProfileName string
	State       string // "pending", "active", "scheduled", "retry"
	StartedAt   time.Time
}

const (
	runScanListPageSize = 500
	runScanListMaxPages = 10
)

// ListRunScanTasks returns run_scan tasks from the compliance queue that have not finished: active, pending,
// scheduled, and retrying (an offline agent keeps its scan in the retry set).
func ListRunScanTasks(ctx context.Context, inspector *asynq.Inspector) ([]RunScanTaskInfo, error) {
	if inspector == nil {
		return nil, nil
	}
	var out []RunScanTaskInfo
	appendTask := func(t *asynq.TaskInfo, state string) {
		if t.Type != TypeRunScan {
			return
		}
		var p RunScanPayload
		if err := json.Unmarshal(t.Payload, &p); err != nil {
			return
		}
		startedAt := p.QueuedAt
		if startedAt.IsZero() && (state == "pending" || state == "active") {
			startedAt = t.NextProcessAt
		}
		if startedAt.IsZero() {
			startedAt = time.Now()
		}
		var profileName string
		switch p.ProfileType {
		case "openscap":
			profileName = "OpenSCAP"
		case "docker-bench":
			profileName = "Docker Bench"
		case "mscp":
			profileName = "mSCP (macOS)"
		default:
			profileName = p.ProfileType
		}
		out = append(out, RunScanTaskInfo{
			ID:          t.ID,
			HostID:      p.HostID,
			ApiID:       p.ApiID,
			ProfileType: p.ProfileType,
			ProfileName: profileName,
			State:       state,
			StartedAt:   startedAt,
		})
	}
	lists := []struct {
		state string
		list  func(string, ...asynq.ListOption) ([]*asynq.TaskInfo, error)
	}{
		{"active", inspector.ListActiveTasks},
		{"pending", inspector.ListPendingTasks},
		{"scheduled", inspector.ListScheduledTasks},
		{"retry", inspector.ListRetryTasks},
	}
	for _, l := range lists {
		for page := 1; page <= runScanListMaxPages; page++ {
			if ctx.Err() != nil {
				return out, ctx.Err()
			}
			tasks, err := l.list(QueueCompliance, asynq.Page(page), asynq.PageSize(runScanListPageSize))
			if err != nil {
				break
			}
			for _, t := range tasks {
				appendTask(t, l.state)
			}
			if len(tasks) < runScanListPageSize {
				break
			}
		}
	}
	return out, nil
}

// retryTaskState shows a task waiting out an expected condition, such as an
// offline agent, as delayed rather than failed.
func retryTaskState(t *asynq.TaskInfo) string {
	if IsRetryLaterError(t.LastErr) {
		return "delayed"
	}
	return "failed"
}

// IsRetryLaterError reports whether a task's last error was an expected wait.
func IsRetryLaterError(lastErr string) bool {
	return strings.HasSuffix(lastErr, ErrRetryLater.Error())
}

// DisplayTaskError drops the internal retry marker from a task's last error.
func DisplayTaskError(lastErr string) string {
	return strings.TrimSuffix(lastErr, ": "+ErrRetryLater.Error())
}
