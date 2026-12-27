-- name: ListComplianceResultsByScan :many
SELECT cr.id, cr.scan_id, cr.rule_id, cr.status, cr.finding, cr.actual, cr.expected, cr.remediation, cr.created_at,
       crules.rule_ref, crules.title, crules.description, crules.rationale, crules.severity, crules.section, crules.remediation as rule_remediation
FROM compliance_results cr
JOIN compliance_rules crules ON crules.id = cr.rule_id
WHERE cr.scan_id = $1
  AND (sqlc.narg('status_filter')::text IS NULL OR cr.status = sqlc.narg('status_filter'))
  AND (sqlc.narg('severity_filter')::text IS NULL OR crules.severity = sqlc.narg('severity_filter'))
ORDER BY
  CASE cr.status
    WHEN 'fail' THEN 1 WHEN 'failed' THEN 1 WHEN 'failure' THEN 1
    WHEN 'warn' THEN 2 WHEN 'warning' THEN 2 WHEN 'warned' THEN 2
    WHEN 'pass' THEN 3 WHEN 'passed' THEN 3
    ELSE 4
  END,
  CASE COALESCE(crules.severity, 'unknown')
    WHEN 'critical' THEN 1 WHEN 'high' THEN 2 WHEN 'medium' THEN 3 WHEN 'low' THEN 4
    ELSE 5
  END,
  crules.rule_ref,
  cr.id
LIMIT $2 OFFSET $3;

-- name: GetComplianceResultsReadSize :one
-- How many bytes of text the same page of ListComplianceResultsByScan has. Keep the filters and the order alike.
SELECT COALESCE(SUM(size), 0)::bigint FROM (
SELECT COALESCE(octet_length(cr.finding), 0) + COALESCE(octet_length(cr.actual), 0) + COALESCE(octet_length(cr.expected), 0) + COALESCE(octet_length(cr.remediation), 0)
    + octet_length(crules.title) + COALESCE(octet_length(crules.description), 0) + COALESCE(octet_length(crules.rationale), 0) + COALESCE(octet_length(crules.remediation), 0) AS size
FROM compliance_results cr
JOIN compliance_rules crules ON crules.id = cr.rule_id
WHERE cr.scan_id = $1
  AND (sqlc.narg('status_filter')::text IS NULL OR cr.status = sqlc.narg('status_filter'))
  AND (sqlc.narg('severity_filter')::text IS NULL OR crules.severity = sqlc.narg('severity_filter'))
ORDER BY
  CASE cr.status
    WHEN 'fail' THEN 1 WHEN 'failed' THEN 1 WHEN 'failure' THEN 1
    WHEN 'warn' THEN 2 WHEN 'warning' THEN 2 WHEN 'warned' THEN 2
    WHEN 'pass' THEN 3 WHEN 'passed' THEN 3
    ELSE 4
  END,
  CASE COALESCE(crules.severity, 'unknown')
    WHEN 'critical' THEN 1 WHEN 'high' THEN 2 WHEN 'medium' THEN 3 WHEN 'low' THEN 4
    ELSE 5
  END,
  crules.rule_ref,
  cr.id
LIMIT $2 OFFSET $3
) page;

-- name: CountComplianceResultsByScan :one
SELECT COUNT(*)
FROM compliance_results cr
JOIN compliance_rules crules ON crules.id = cr.rule_id
WHERE cr.scan_id = $1
  AND (sqlc.narg('status_filter')::text IS NULL OR cr.status = sqlc.narg('status_filter'))
  AND (sqlc.narg('severity_filter')::text IS NULL OR crules.severity = sqlc.narg('severity_filter'));

-- name: GetComplianceResultSeverityBreakdown :many
SELECT crules.severity, COUNT(*)::int as count
FROM compliance_results cr
JOIN compliance_rules crules ON crules.id = cr.rule_id
WHERE cr.scan_id = $1 AND cr.status IN ('fail', 'failed', 'failure')
GROUP BY crules.severity;

-- name: GetComplianceResultSeverityBreakdownForScans :many
SELECT COALESCE(crules.severity, 'unknown')::text as severity, COUNT(*)::int as count
FROM compliance_results cr
JOIN compliance_rules crules ON crules.id = cr.rule_id
WHERE cr.scan_id = ANY($1::text[]) AND cr.status IN ('fail', 'failed', 'failure')
GROUP BY crules.severity;

-- name: GetComplianceResultStatusBreakdown :many
SELECT cr.status, COUNT(*)::int as count
FROM compliance_results cr
WHERE cr.scan_id = $1
GROUP BY cr.status;

-- name: CreateComplianceResult :one
INSERT INTO compliance_results (id, scan_id, rule_id, status, finding, actual, expected, remediation, created_at)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, NOW())
RETURNING id, scan_id, rule_id, status, finding, actual, expected, remediation, created_at;

-- name: DeleteComplianceResultsByScan :exec
DELETE FROM compliance_results WHERE scan_id = $1;

-- name: GetTopFailingRulesFromScans :many
SELECT cr.rule_id, crules.title, crules.severity,
       cp.type as profile_type,
       COUNT(*)::int as fail_count
FROM compliance_results cr
JOIN compliance_rules crules ON crules.id = cr.rule_id
JOIN compliance_scans cs ON cs.id = cr.scan_id
JOIN compliance_profiles cp ON cp.id = cs.profile_id
WHERE cr.scan_id = ANY($1::text[])
  AND cr.status IN ('fail', 'failed', 'failure')
GROUP BY cr.rule_id, crules.title, crules.severity, cp.type
ORDER BY fail_count DESC
LIMIT 10;

-- name: GetTopWarningRulesFromScans :many
SELECT cr.rule_id, crules.title, crules.severity,
       cp.type as profile_type,
       COUNT(*)::int as warn_count
FROM compliance_results cr
JOIN compliance_rules crules ON crules.id = cr.rule_id
JOIN compliance_scans cs ON cs.id = cr.scan_id
JOIN compliance_profiles cp ON cp.id = cs.profile_id
WHERE cr.scan_id = ANY($1::text[])
  AND cr.status IN ('warn', 'warning', 'warned')
GROUP BY cr.rule_id, crules.title, crules.severity, cp.type
ORDER BY warn_count DESC
LIMIT 10;

-- name: GetRuleAggregationsFromScans :many
-- One row for each rule and type of profile, with the number of hosts.
SELECT cr.rule_id, crules.rule_ref, left(crules.title, 1000)::text AS title, crules.severity, crules.section,
       MIN(cs.profile_id)::text AS profile_id, cp.type as profile_type, MIN(cp.name)::text AS profile_name,
       COUNT(*)::int AS total_hosts,
       COUNT(*) FILTER (WHERE cr.status IN ('pass', 'passed'))::int AS hosts_passed,
       COUNT(*) FILTER (WHERE cr.status IN ('fail', 'failed', 'failure'))::int AS hosts_failed,
       COUNT(*) FILTER (WHERE cr.status IN ('warn', 'warning', 'warned'))::int AS hosts_warned
FROM compliance_results cr
JOIN compliance_rules crules ON crules.id = cr.rule_id
JOIN compliance_scans cs ON cs.id = cr.scan_id
JOIN compliance_profiles cp ON cp.id = cs.profile_id
WHERE cr.scan_id = ANY($1::text[])
  AND (sqlc.narg('severity_filter')::text IS NULL OR crules.severity = sqlc.narg('severity_filter'))
GROUP BY cr.rule_id, crules.id, cp.type
ORDER BY cr.rule_id;

-- name: CountComplianceWarningsBySection :many
SELECT COALESCE(crules.section, 'Unknown')::text AS section, COUNT(*)::int AS count
FROM compliance_results cr
JOIN compliance_rules crules ON crules.id = cr.rule_id
WHERE cr.scan_id = $1 AND cr.status = 'warn'
GROUP BY 1;

-- name: GetComplianceResultsForRuleFromScans :many
-- One row for each host, so the texts are cut here. The results of a scan have them whole.
SELECT cr.status, COALESCE(left(cr.finding, 4000), '')::text AS finding, COALESCE(left(cr.actual, 4000), '')::text AS actual,
       COALESCE(left(cr.expected, 4000), '')::text AS expected,
       cs.host_id, cs.completed_at,
       h.hostname, h.friendly_name, h.ip
FROM compliance_results cr
JOIN compliance_scans cs ON cs.id = cr.scan_id
JOIN hosts h ON h.id = cs.host_id
WHERE cr.rule_id = $1 AND cs.id = ANY($2::text[]);
