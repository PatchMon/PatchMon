-- name: ListJobHistoryByApiID :many
SELECT id, job_id, queue_name, job_name, host_id, api_id, status, attempt_number, error_message, output, created_at, updated_at, completed_at
FROM job_history
WHERE api_id = $1
ORDER BY created_at DESC
LIMIT $2;

-- name: InsertJobHistory :exec
INSERT INTO job_history (id, job_id, queue_name, job_name, host_id, api_id, status, attempt_number, created_at, updated_at)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, NOW(), NOW());

-- Task IDs recur across runs, so only the newest row for a job_id is the current run.
-- name: UpdateJobHistoryCompleted :exec
UPDATE job_history
SET status = 'completed', error_message = NULL, completed_at = NOW(), updated_at = NOW()
WHERE id = (
    SELECT jh.id FROM job_history jh WHERE jh.job_id = $1 ORDER BY jh.created_at DESC LIMIT 1
);

-- name: UpdateJobHistoryFailed :exec
UPDATE job_history
SET status = 'failed', error_message = $2, completed_at = NOW(), updated_at = NOW()
WHERE id = (
    SELECT jh.id FROM job_history jh WHERE jh.job_id = $1 ORDER BY jh.created_at DESC LIMIT 1
);

-- name: UpdateJobHistoryDelayed :exec
UPDATE job_history
SET status = 'delayed', updated_at = NOW()
WHERE id = (
    SELECT jh.id FROM job_history jh WHERE jh.job_id = $1 ORDER BY jh.created_at DESC LIMIT 1
);

-- name: ResumeDelayedJobHistory :exec
UPDATE job_history
SET status = 'active', attempt_number = $2, updated_at = NOW()
WHERE status = 'delayed' AND id = (
    SELECT jh.id FROM job_history jh WHERE jh.job_id = $1 ORDER BY jh.created_at DESC LIMIT 1
);

-- name: FailUnfinishedJobHistory :exec
UPDATE job_history
SET status = 'failed', error_message = $2, completed_at = NOW(), updated_at = NOW()
WHERE status IN ('active', 'delayed') AND id = (
    SELECT jh.id FROM job_history jh WHERE jh.job_id = $1 ORDER BY jh.created_at DESC LIMIT 1
);

-- name: FailUnansweredJobHistory :execrows
UPDATE job_history
SET status = 'failed', error_message = sqlc.arg(error_message), completed_at = NOW(), updated_at = NOW()
WHERE job_name = sqlc.arg(job_name) AND status IN ('active', 'delayed')
  AND updated_at < NOW() - make_interval(secs => sqlc.arg(after_seconds)::double precision);

-- name: HostHasJobHistory :one
SELECT EXISTS (SELECT 1 FROM job_history WHERE host_id = $1 AND job_name = $2)::bool;

-- name: HostHasRecentCompletedJob :one
SELECT EXISTS (
    SELECT 1 FROM job_history
    WHERE host_id = $1 AND job_name = $2 AND status = 'completed'
      AND created_at > NOW() - make_interval(secs => 2 * sqlc.arg(within_seconds)::double precision)
      AND completed_at > NOW() - make_interval(secs => sqlc.arg(within_seconds)::double precision)
)::bool;
