package msp

import (
	"context"
	"fmt"
	"strings"

	"github.com/PatchMon/PatchMon/server-source-code/internal/clientscope"
	"github.com/jackc/pgx/v5"
)

const (
	currentClient = `NULLIF(current_setting('patchmon.client_id', true), '')`
	currentRole   = `NULLIF(current_setting('patchmon.client_role', true), '')`
	currentUser   = `NULLIF(current_setting('patchmon.user_id', true), '')`
	ownGroup      = `EXISTS (SELECT 1 FROM public.msp_client_groups g WHERE g.host_group_id = %s AND g.client_id = ` + currentClient + `)`
	ownUser       = `EXISTS (SELECT 1 FROM public.msp_client_users c WHERE c.user_id = %s AND c.client_id = ` + currentClient + `)`
	// A host in the groups of two clients is hidden from both.
	ownHost = `%[1]s IN (SELECT m.host_id FROM public.host_group_memberships m JOIN public.msp_client_groups g ON g.host_group_id = m.host_group_id
		GROUP BY m.host_id HAVING bool_and(g.client_id = ` + currentClient + `))`
	hidden = `FALSE`
	// anchored is always true. It makes every view depend on ViewAnchor.
	anchored = `NULL::` + clientscope.ViewAnchor + ` IS NULL`

	// clientPermissions are the only permissions a client user can hold; every other one reads as false.
	clientPermissions = `can_view_dashboard can_view_hosts can_view_packages`

	// Findings about accounts on the host can name the provider's staff.
	shownFindings = `('firewall', 'port', 'website', 'kernel', 'unmanaged')`
)

// actionPermissions are true only for a user who may act. No other permission can be.
func actionPermissions() map[string]string {
	out := map[string]string{}
	for _, p := range []string{"can_manage_patching", "can_reboot_hosts", "can_manage_hosts"} {
		out[p] = `(t.` + p + ` AND EXISTS (SELECT 1 FROM public.msp_client_users c WHERE c.user_id = ` + currentUser + ` AND c.client_id = ` + currentClient + ` AND c.may_act))`
	}
	return out
}

func on(rule, column string) string { return fmt.Sprintf(rule, column) }

// clientView is the only thing a client user's connection can read for its table.
type clientView struct {
	name string
	// where limits the rows of the table, which is called t.
	where string
	// with is a second source next to t, for where and computed.
	with string
	// show lists the columns with their real value. Every other column is blank, so a column added later stays hidden.
	show string
	// computed gives a column a value made from t instead of its own.
	computed map[string]string
	// query replaces the generated SELECT for a view that is not a filtered table.
	query string
	// optional views are skipped while their table does not exist.
	optional bool
}

func ownUserID(column string) string {
	return "CASE WHEN " + on(ownUser, "t."+column) + " THEN t." + column + " END"
}

var clientViews = []clientView{
	{name: "hosts", where: on(ownHost, "t.id"), show: `id friendly_name hostname ip gateway_ip dns_servers network_interfaces primary_interface
		os_type os_version architecture kernel_version installed_kernel_version selinux_status cpu_cores cpu_model ram_installed swap_size
		load_average disk_details system_uptime boot_time needs_reboot reboot_reason status last_update last_full_report_at read_only_at report_rejected_at created_at updated_at
		api_id agent_version config_version auto_update agent_permissions agent_permissions_updated_at expected_platform package_manager
		awaiting_post_patch_report_run_id`},
	{name: "host_groups", where: on(ownGroup, "t.id"), show: "id name color created_at updated_at"},
	{name: "host_group_memberships", where: on(ownGroup, "t.host_group_id") + " AND " + on(ownHost, "t.host_id"), show: "id host_id host_group_id created_at"},
	{name: "host_packages", where: on(ownHost, "t.host_id"), show: `id host_id package_id current_version available_version needs_update is_security_update
		last_checked wua_guid wua_kb wua_severity wua_categories wua_description wua_support_url wua_revision_number wua_date_installed
		source_repository_id winget_id winget_pinned winget_store_app wua_browse_only wua_update_type homepage deprecated disabled
		deprecation_reason auto_updates installed_on_request category`},
	// Every host writes to the same package and repository rows, so what one client's machine reports must not show to
	// another: these columns come from the client's own installs.
	{name: "packages", where: "own.id = t.id", show: "id name",
		with: `(SELECT hp.package_id AS id, min(hp.last_checked) AS first_seen, max(hp.last_checked) AS last_seen,
			(array_agg(COALESCE(NULLIF(hp.available_version, ''), hp.current_version) ORDER BY hp.needs_update DESC, hp.last_checked DESC, hp.id))[1] AS version,
			CASE WHEN bool_or(hp.wua_guid IS NOT NULL) THEN 'Windows Update' WHEN bool_or(h.os_type ILIKE '%windows%') THEN 'Application' END AS category
			FROM public.host_packages hp JOIN public.hosts h ON h.id = hp.host_id WHERE ` + on(ownHost, "hp.host_id") + ` GROUP BY hp.package_id) own`,
		computed: map[string]string{"category": "own.category", "latest_version": "own.version", "created_at": "own.first_seen", "updated_at": "own.last_seen"}},
	{name: "mv_package_stats", query: `SELECT hp.package_id, count(*)::integer AS total_installs, count(*) FILTER (WHERE hp.needs_update)::integer AS updates_needed,
		count(*) FILTER (WHERE hp.needs_update AND hp.is_security_update)::integer AS security_updates
		FROM public.host_packages hp WHERE ` + anchored + ` AND ` + on(ownHost, "hp.host_id") + ` GROUP BY hp.package_id`},
	{name: "repositories", where: `EXISTS (SELECT 1 FROM public.host_repositories r WHERE r.repository_id = t.id AND ` + on(ownHost, "r.host_id") + `)`,
		show: "id"},
	{name: "patch_runs", where: on(ownHost, "t.host_id"), show: `id host_id job_id patch_type package_name package_names packages_affected package_versions
		status dry_run started_at completed_at scheduled_at dispatch_deadline created_at updated_at validation_run_id retried_as_run_id
		reboot_required reboot_policy windows_include_updates windows_include_apps macos_scope failure_cause declined_at approval_required_by_policy`,
		computed: map[string]string{
			"triggered_by_user_id":          ownUserID("triggered_by_user_id"),
			"approved_by_user_id":           ownUserID("approved_by_user_id"),
			"declined_by_user_id":           ownUserID("declined_by_user_id"),
			"requested_by_user_id_snapshot": ownUserID("requested_by_user_id_snapshot"),
		}},
	{name: "patch_run_items", where: on(ownHost, "t.host_id"), show: `id patch_run_id host_id kind identifier revision_number title kb status result_code hresult
		exit_code reboot_required download_bytes started_at completed_at created_at updated_at version`},
	{name: "update_history", where: on(ownHost, "t.host_id"), show: `id host_id packages_count security_count total_packages payload_size_kb execution_time
		timestamp status report_type sections_sent sections_unchanged agent_execution_ms`},
	{name: "users", where: on(ownUser, "t.id"), show: "id username first_name last_name is_active created_at updated_at"},
	{name: "role_permissions", where: currentClient + " IS NOT NULL AND t.role = " + currentRole,
		show: "id role created_at updated_at " + clientPermissions, computed: actionPermissions()},
	{name: "settings", where: currentClient + " IS NOT NULL", show: "id update_interval reboots_enabled created_at updated_at"},
	{name: "msp_clients", where: "t.id = " + currentClient, show: "id name created_at updated_at"},
	{name: "msp_client_users", where: on(ownUser, "t.user_id") + " AND t.user_id = " + currentUser, show: "user_id client_id role may_act created_at updated_at"},
	{name: "system_statistics", where: hidden},

	{name: "host_vulnerabilities", where: on(ownHost, "t.host_id"), show: `host_id cve_id package_name source_package installed_version fixed_version
		candidate_version source status exposed first_seen last_seen`},
	{name: "host_security_findings", where: on(ownHost, "t.host_id") + " AND t.kind IN " + shownFindings,
		show: "host_id kind ref severity title detail first_seen last_seen",
		computed: map[string]string{
			"data": "CASE WHEN jsonb_typeof(t.data) = 'object' THEN t.data - 'user' END",
		}},
	{name: "vuln_host_state", where: on(ownHost, "t.host_id"), show: `host_id risk cves critical high medium low kev fixable no_fix reboot exposed firewall_backend
		firewall_active reboot_required kernel_running kernel_candidate kernel_cves_running kernel_cves_candidate last_scan_at unconfirmed matched_at`,
		computed: map[string]string{
			"findings": `(SELECT count(*) FROM public.host_security_findings f WHERE f.host_id = t.host_id AND f.kind IN ` + shownFindings + `)`,
		}},
	{name: "vuln_cves", where: `EXISTS (SELECT 1 FROM public.host_vulnerabilities hv WHERE hv.cve_id = t.id AND ` + on(ownHost, "hv.host_id") + `)`,
		show: `id severity cvss cvss_vector epss epss_percentile kev kev_ransomware has_exploit remote published summary doc full_doc`},
	{name: "vuln_risk_history", where: on(ownHost, "t.host_id"), show: "day host_id risk critical high"},
	{name: "vuln_scan_requests", where: on(ownHost, "t.host_id"), show: "host_id day count"},
	{name: "vuln_inventories", where: on(ownHost, "t.host_id"), show: "host_id collected_at received_at agent_version",
		computed: map[string]string{
			// Accounts, firewall rule text, process owners and error text can name the provider's staff.
			"inventory": `jsonb_build_object('os', t.inventory->'os', 'kernel', t.inventory->'kernel', 'listening', t.inventory->'listening',
				'websites', t.inventory->'websites', 'firewall', CASE WHEN jsonb_typeof(t.inventory->'firewall') = 'object'
				THEN (t.inventory->'firewall') - 'rules' END, 'collector_errors', CASE WHEN jsonb_typeof(t.inventory->'collector_errors') = 'array'
				AND t.inventory->'collector_errors' <> '[]'::jsonb THEN '[{}]'::jsonb END)`,
		}},

	{name: "hypervisors", where: hidden, optional: true},
	{name: "hypervisor_guests", where: hidden, optional: true},
	{name: "host_hypervisor_links", where: hidden, optional: true},
}

const createAnchorSQL = `DO $$ BEGIN
	PERFORM pg_advisory_xact_lock(hashtextextended('` + clientscope.ViewAnchor + `', 0));
	IF to_regtype('` + clientscope.ViewAnchor + `') IS NULL THEN CREATE TYPE ` + clientscope.ViewAnchor + ` AS ENUM (); END IF;
END $$`

type tableColumn struct {
	name, typ, category string
	notNull             bool
}

// blank is a value the Go scan targets accept, or "" when the type has none and the column is left out.
func (c tableColumn) blank() string {
	if !c.notNull {
		return "NULL::" + c.typ
	}
	switch c.category {
	case "S":
		return "''::" + c.typ
	case "N":
		return "0::" + c.typ
	case "B":
		return "FALSE"
	case "D":
		return "'epoch'::" + c.typ
	case "A":
		return "'{}'::" + c.typ
	}
	switch c.typ {
	case "jsonb", "json":
		return "'{}'::" + c.typ
	case "bytea":
		return "''::bytea"
	}
	return ""
}

func (v clientView) sql(columns []tableColumn) (string, error) {
	name := pgx.Identifier{v.name}.Sanitize()
	if v.query != "" {
		return "CREATE TEMP VIEW " + name + " WITH (security_barrier) AS " + v.query, nil
	}
	shown := map[string]bool{}
	for _, c := range strings.Fields(v.show) {
		shown[c] = true
	}
	var out []string
	for _, c := range columns {
		quoted := pgx.Identifier{c.name}.Sanitize()
		value := c.blank()
		if expr, ok := v.computed[c.name]; ok {
			value = "(" + expr + ")::" + c.typ
		} else if shown[c.name] {
			value = "t." + quoted
			delete(shown, c.name)
		}
		if value != "" {
			out = append(out, value+" AS "+quoted)
		}
	}
	for c := range shown {
		return "", fmt.Errorf("client view %s: no column %s", v.name, c)
	}
	sql := "CREATE TEMP VIEW " + name + " WITH (security_barrier) AS SELECT " + strings.Join(out, ", ") + " FROM public." + name + " t"
	if v.with != "" {
		sql += ", " + v.with
	}
	sql += " WHERE " + anchored + " AND " + v.where
	if v.show != "" && v.with == "" {
		sql += " WITH CHECK OPTION"
	}
	return sql, nil
}

func readColumns(ctx context.Context, conn *pgx.Conn) (map[string][]tableColumn, error) {
	names := make([]string, 0, len(clientViews))
	for _, v := range clientViews {
		names = append(names, v.name)
	}
	rows, err := conn.Query(ctx, `
		SELECT c.relname, a.attname, format_type(a.atttypid, a.atttypmod), t.typcategory::text, a.attnotnull
		FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace
		JOIN pg_attribute a ON a.attrelid = c.oid AND a.attnum > 0 AND NOT a.attisdropped
		JOIN pg_type t ON t.oid = a.atttypid
		WHERE n.nspname = 'public' AND c.relkind IN ('r', 'p') AND c.relname = ANY($1)
		ORDER BY c.relname, a.attnum`, names)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string][]tableColumn{}
	for rows.Next() {
		var table string
		var c tableColumn
		if err := rows.Scan(&table, &c.name, &c.typ, &c.category, &c.notNull); err != nil {
			return nil, err
		}
		out[table] = append(out[table], c)
	}
	return out, rows.Err()
}

// createViews builds the views on a fresh connection. They end with it, unless the database crashes: the migration runner
// then drops them, which it only does while no session holds SessionLock.
func createViews(ctx context.Context, conn *pgx.Conn) error {
	if _, err := conn.Exec(ctx, `SELECT pg_advisory_lock_shared($1)`, clientscope.SessionLock); err != nil {
		return fmt.Errorf("take the client session lock: %w", err)
	}
	if _, err := conn.Exec(ctx, createAnchorSQL); err != nil {
		return fmt.Errorf("create the client view anchor: %w", err)
	}
	columns, err := readColumns(ctx, conn)
	if err != nil {
		return fmt.Errorf("read table columns: %w", err)
	}
	var batch strings.Builder
	for _, v := range clientViews {
		cols := columns[v.name]
		if len(cols) == 0 && v.query == "" {
			if v.optional {
				continue
			}
			return fmt.Errorf("client view %s: no such table", v.name)
		}
		sql, err := v.sql(cols)
		if err != nil {
			return err
		}
		batch.WriteString(sql + ";\nGRANT SELECT ON pg_temp." + pgx.Identifier{v.name}.Sanitize() + " TO " + pgx.Identifier{clientDBRole}.Sanitize() + ";\n")
	}
	if _, err := conn.Exec(ctx, batch.String()); err != nil {
		return fmt.Errorf("create client views: %w", err)
	}
	return nil
}
