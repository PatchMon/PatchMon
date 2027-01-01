import {
	cveDetailFixture,
	cvesFixture,
	summaryFixture,
} from "./fixtures/vulnerabilities";

const ID = "[^/]+";

// The server's list is clientRoutes in ee/msp/routes.go. A call outside this list fails the test that made it.
const OPEN_ROUTES = [
	"GET /auth/profile",
	"PUT /auth/profile",
	"GET /me/context",
	"PUT /auth/change-password",
	"POST /auth/heartbeat",
	"GET /auth/sessions",
	"DELETE /auth/sessions",
	`DELETE /auth/sessions/${ID}`,
	"GET /auth/trusted-devices",
	"DELETE /auth/trusted-devices",
	`DELETE /auth/trusted-devices/${ID}`,
	"GET /tfa/status",
	"GET /tfa/setup",
	"POST /tfa/verify-setup",
	"POST /tfa/disable",
	"POST /tfa/regenerate-backup-codes",
	"GET /user/preferences",
	"PATCH /user/preferences",
	"GET /dashboard-preferences",
	"PUT /dashboard-preferences",
	"GET /dashboard-preferences/defaults",
	"GET /dashboard-preferences/layout",
	"PUT /dashboard-preferences/layout",
	"GET /settings/public",
	"GET /permissions/user-permissions",
	"GET /dashboard/stats",
	"GET /dashboard/navigation-stats",
	"GET /dashboard/host-filter-options",
	"GET /dashboard/hosts",
	"GET /dashboard/hosts/facets",
	"GET /dashboard/host-counts",
	`GET /dashboard/hosts/${ID}`,
	"GET /dashboard/recent-collection",
	"GET /hosts/options",
	`GET /hosts/${ID}/next-activity`,
	"GET /ws/status",
	`GET /ws/status/(?!summary$)${ID}`,
	"GET /host-groups",
	"GET /packages",
	"GET /packages/categories/list",
	`GET /packages/${ID}`,
	`GET /packages/${ID}/hosts`,
	`GET /packages/${ID}/activity`,
	"GET /patching/dashboard",
	"GET /patching/runs",
	`GET /patching/runs/(?!(active|needs-you)$)${ID}`,
	"GET /vulnerabilities/summary",
	"GET /vulnerabilities/cves",
	`GET /vulnerabilities/cves/${ID}`,
	"GET /vulnerabilities/packages",
	"GET /vulnerabilities/hosts",
	`GET /vulnerabilities/hosts/${ID}`,
	"GET /vulnerabilities/findings",
	"GET /msp/me",
	"POST /patching/trigger",
	`POST /patching/runs/${ID}/(approve|decline|retry|stop)`,
	`POST /hosts/${ID}/reboot`,
].map((route) => new RegExp(`^${route}$`));

// Outside the session group, so client users reach them too.
const PUBLIC_ROUTES = [
	/^POST \/auth\/(login|signup|logout|refresh)$/,
	/^GET \/settings\/login-settings$/,
	/^GET \/auth\/(signup-enabled|(oidc|discord|portal)\/config)$/,
	/^GET \/community\/links$/,
];

const ACTION_PERMISSION_OF = [
	[/^POST \/patching\//, "can_manage_patching"],
	[/^POST \/hosts\//, "can_reboot_hosts"],
];

const PERMISSION_OF = [
	[/^\/dashboard\/(stats|navigation-stats)$/, "can_view_dashboard"],
	[/^\/(packages|dashboard\/package)/, "can_view_packages"],
	[
		/^\/(hosts|host-groups|ws|patching|vulnerabilities|dashboard\/(host|recent-collection))/,
		"can_view_hosts",
	],
];

export const CLIENT_USER = {
	id: "u-client",
	username: "sam",
	email: "sam@coastline.example",
	first_name: "Sam",
	last_name: "Shore",
	role: "patchmon_msp_client",
	has_password: true,
};

export const VIEW_ALL = {
	can_view_dashboard: true,
	can_view_hosts: true,
	can_view_packages: true,
};
export const MAY_ACT = {
	...VIEW_ALL,
	can_manage_patching: true,
	can_reboot_hosts: true,
};

const STAFF_TEXT = "STAFF ONLY TEXT";
export const MENU_OUTDATED_COUNT = 8642;

export const hostRow = {
	id: "h1",
	api_id: "api-1",
	friendly_name: "coastline-web",
	hostname: "web.coastline.example",
	ip: "10.0.0.4",
	os_type: "ubuntu",
	os_version: "24.04",
	status: "active",
	effectiveStatus: "active",
	agent_version: "2.2.0",
	notes: STAFF_TEXT,
	docker_enabled: true,
	compliance_enabled: true,
	needs_reboot: true,
	last_update: "2026-12-25T18:00:00Z",
	host_group_memberships: [
		{ host_groups: { id: "g1", name: "Coastline servers", color: "#123456" } },
	],
	updatesCount: 3,
	securityUpdatesCount: 1,
	totalPackagesCount: 240,
};

export const hostDetail = {
	...hostRow,
	stats: { total_packages: 240, outdated_packages: 3, security_updates: 1 },
	architecture: "amd64",
	kernel_version: "6.8.0-50",
	network_interfaces: [
		{
			name: "eth0",
			status: "up",
			addresses: [{ address: "10.0.0.4", family: "inet", netmask: "/24" }],
		},
	],
	dns_servers: ["10.0.0.1"],
	disk_details: [{ name: "sda", size: "40 GB", mountpoint: "/", usage: 41 }],
	load_average: [0.1, 0.2, 0.3],
	host_packages: [
		{
			id: "hp1",
			package_id: "p1",
			current_version: "3.0.1",
			available_version: "3.0.2",
			needs_update: true,
			is_security_update: true,
			packages: { name: "openssl" },
		},
		{
			id: "hp2",
			package_id: "p2",
			current_version: "1.0",
			needs_update: false,
			packages: { name: "bash" },
		},
	],
};

export const run = (over = {}) => ({
	id: "r1",
	host_id: "h1",
	patch_type: "patch_all",
	status: "completed",
	hosts: { friendly_name: "coastline-web" },
	created_at: "2026-12-24T01:00:00Z",
	started_at: "2026-12-24T01:00:00Z",
	completed_at: "2026-12-24T01:05:00Z",
	packages_affected: ["openssl", "curl"],
	package_ids: { openssl: "p1" },
	reboot_required: true,
	policy_name: STAFF_TEXT,
	shell_output: "",
	error_message: null,
	items: [],
	...over,
});

export const pkg = {
	id: "p1",
	name: "openssl",
	latest_version: "3.0.2",
	stats: { totalInstalls: 1, updatesNeeded: 1, securityUpdates: 1 },
	packageHosts: [{ hostId: "h1", needsUpdate: true, currentVersion: "3.0.1" }],
	description: null,
	sourceRepos: [{ repoId: "repo1", repoName: "", repoUrl: "", repoType: "" }],
};

const cards = [
	"totalHosts",
	"quickStats",
	"totalUsers",
	"totalRepos",
	"totalHostGroups",
	"complianceStats",
	"osDistributionBar",
	"packageTrends",
	"complianceHostStatus",
	"recentUsers",
	"recentCollection",
	"patchingPendingApproval",
	"patchingActivePolicies",
	"patchingRecentRuns",
	"alertStatusBoxes",
	"recentAlerts",
].map((cardId, order) => ({ cardId, enabled: true, order, col_span: 1 }));

export const vulnHost = {
	host_id: "h1",
	hostname: "web-01",
	risk: 40,
	critical: 1,
	high: 2,
	kev: 0,
	fixable: 2,
	scanned: true,
	last_scan_at: "2026-12-25T03:00:00Z",
	limit_reason: "host_limit",
	limit_value: 5,
};

const answers = (state) => ({
	"/auth/profile": { user: state.user },
	"/me/context": { tenant: { modules: "*", multi_context: false } },
	"/permissions/user-permissions": state.permissions,
	"/msp/me": {
		client_name: "Coastline Cars",
		modules: { pmvas: state.pmvas },
	},
	"/settings/public": { timezone: "Europe/London", update_interval: 60 },
	"/settings/login-settings": { hasAdminUsers: true },
	"/auth/oidc/config": { enabled: false },
	"/auth/discord/config": { enabled: false },
	"/auth/portal/config": { enabled: false },
	"/auth/signup-enabled": { signupEnabled: false },
	"/user/preferences": {},
	"/tfa/status": { enabled: false },
	"/auth/sessions": { sessions: [] },
	"/auth/trusted-devices": { devices: [] },
	"/dashboard-preferences": [],
	"/dashboard-preferences/defaults": cards,
	"/dashboard-preferences/layout": { stats_columns: 6, charts_columns: 4 },
	"/dashboard/stats": {
		cards: {
			totalHosts: state.hosts.length,
			hostsNeedingUpdates: 1,
			upToDateHosts: 0,
			totalOutdatedPackages: 3,
			securityUpdates: 1,
			erroredHosts: 0,
			offlineHosts: 0,
			hostsNeedingReboot: 1,
			totalUsers: 7,
			totalRepos: 9,
			totalHostGroups: 1,
		},
		charts: {
			osDistribution: [{ name: "Ubuntu 24.04", os_type: "ubuntu", count: 1 }],
			updateStatusDistribution: [],
			packageUpdateDistribution: [],
		},
		lastUpdated: "2026-12-25T18:00:00Z",
	},
	"/dashboard/navigation-stats": {
		cards: { totalHosts: 1, totalOutdatedPackages: MENU_OUTDATED_COUNT },
		lastUpdated: "2026-12-25T18:00:00Z",
	},
	"/dashboard/host-filter-options": {
		osDistribution: [{ os_type: "ubuntu", os_version: "24.04", count: 1 }],
	},
	"/dashboard/hosts": {
		items: state.hosts,
		total: state.hosts.length,
		limit: 50,
		offset: 0,
	},
	"/dashboard/hosts/facets": { values: [], distinct: 0 },
	"/dashboard/host-counts": {
		total: state.hosts.length,
		needsUpdates: 1,
		needsReboot: 1,
	},
	"/dashboard/hosts/h1": hostDetail,
	"/dashboard/recent-collection": state.hosts,
	"/hosts/options": state.hosts,
	"/hosts/h1/next-activity": {
		kind: "window",
		starts_at: "2099-01-04T02:00:00Z",
		ends_at: "2099-01-04T04:00:00Z",
		not_before: true,
		needs_approval: false,
	},
	"/ws/status": { data: { "api-1": { connected: true, secure: true } } },
	"/ws/status/api-1": { data: { connected: true, secure: true } },
	"/host-groups": [{ id: "g1", name: "Coastline servers", color: "#123456" }],
	"/packages": {
		packages: [pkg],
		pagination: { total: 1, pages: 1 },
		totalInstalls: 1,
	},
	"/packages/categories/list": ["libs"],
	"/packages/p1": pkg,
	"/packages/p1/hosts": {
		hosts: [
			{
				hostId: "h1",
				friendlyName: "coastline-web",
				currentVersion: "3.0.1",
				needsUpdate: true,
			},
		],
		pagination: { total: 1, pages: 1 },
	},
	"/packages/p1/activity": { activities: [] },
	"/patching/dashboard": {
		summary: { total_runs: 3, completed: 1, failed: 0 },
		run_groups: {},
		recent_runs: [run()],
		active_runs: [],
	},
	"/patching/runs": {
		runs: [
			run(),
			run({ id: "r2", status: "validated", approval: { can_approve: true } }),
			run({ id: "r3", status: "pending_validation", completed_at: null }),
			run({ id: "r4", status: "pending_approval", completed_at: null }),
		],
		pagination: { total: 4, pages: 1 },
	},
	"/patching/runs/r1": run({
		shell_output: STAFF_TEXT,
		error_message: STAFF_TEXT,
		items: [
			{
				id: "i1",
				kind: "windows_update",
				identifier: "KB1",
				title: "Update one",
				status: "failed",
				message: STAFF_TEXT,
			},
		],
	}),
	"/patching/runs/r9": run({ id: "r9", status: "running", completed_at: null }),
	"/vulnerabilities/summary": summaryFixture,
	"/vulnerabilities/cves": cvesFixture,
	"/vulnerabilities/cves/CVE-2026-0001": cveDetailFixture,
	"/vulnerabilities/packages": [],
	"/vulnerabilities/hosts": [vulnHost],
	"/vulnerabilities/hosts/h1": {
		host: vulnHost,
		vulnerabilities: [
			{
				cve_id: "CVE-2026-0001",
				package: "openssl",
				severity: "critical",
				status: "fixable",
			},
		],
		findings: [],
	},
	"/vulnerabilities/findings": [],
});

export const HIDDEN_TEXT = STAFF_TEXT;

export const createMspServer = (options = {}) => {
	const state = {
		user: CLIENT_USER,
		permissions: VIEW_ALL,
		pmvas: true,
		hosts: [hostRow],
		licensed: true,
		assigned: true,
		...options,
	};
	const calls = [];
	const refused = [];

	const answer = (method, url, body, params) => {
		const { host, pathname, searchParams } = new URL(url, "http://localhost");
		if (host !== "localhost") return { status: 404, data: {} };
		const path = pathname.replace(/^\/api\/v1/, "");
		const route = `${method.toUpperCase()} ${path}`;
		calls.push(route);
		const custom = state.answer?.(route, body, {
			...Object.fromEntries(searchParams),
			...params,
		});
		if (custom) return custom;
		if (PUBLIC_ROUTES.some((open) => open.test(route))) {
			return {
				status: 200,
				data: answers(state)[path] ?? { user: state.user },
			};
		}
		if (state.user.role === CLIENT_USER.role) {
			if (!state.assigned) {
				return {
					status: 403,
					data: {
						code: "msp_not_assigned",
						error: "Your account has no access yet",
					},
				};
			}
			if (!state.licensed) {
				return { status: 403, data: { code: "msp_not_licensed", error: "no" } };
			}
			const needed =
				ACTION_PERMISSION_OF.find(([pattern]) => pattern.test(route)) ??
				PERMISSION_OF.find(([pattern]) => pattern.test(path));
			if (
				!OPEN_ROUTES.some((open) => open.test(route)) ||
				(needed && state.permissions[needed[1]] !== true)
			) {
				refused.push(route);
				return { status: 403, data: { code: "client_scope", error: "no" } };
			}
		}
		const data = answers(state)[path];
		return data === undefined
			? { status: 404, data: { error: `No answer for ${route}` } }
			: { status: 200, data };
	};

	return { state, calls, refused, answer };
};
