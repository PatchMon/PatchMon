import { AxiosError } from "axios";
import api from "../../utils/api";

export const refuse = (status, code, extra = {}, headers = {}) => ({
	refused: { status, data: { error: "server text", code, ...extra }, headers },
});

export const LICENCE_ENDED = refuse(402, "module_not_available", {
	module: "msp",
	state: "read_only",
});

export const serve = (routes) => {
	const calls = [];
	api.defaults.adapter = async (config) => {
		const key = `${config.method.toUpperCase()} ${config.url}`;
		const sent = config.data ? JSON.parse(config.data) : undefined;
		calls.push({ key, sent, params: config.params });
		const route = routes[key];
		if (route === undefined) throw new Error(`No answer set for ${key}`);
		const answer =
			typeof route === "function" ? await route(sent, config.params) : route;
		const response = {
			status: 200,
			data: answer,
			headers: {},
			config,
			...answer?.refused,
		};
		if (response.status >= 400) {
			throw new AxiosError("refused", undefined, config, null, response);
		}
		return structuredClone({ ...response, config: undefined });
	};
	return {
		sent: (key) => calls.filter((c) => c.key === key).map((c) => c.sent),
		asked: (key) => calls.filter((c) => c.key === key).map((c) => c.params),
		count: (key) => calls.filter((c) => c.key === key).length,
	};
};

export const member = (over = {}) => ({
	membership_id: "m-1",
	joined_at: "2026-12-25T19:40:00Z",
	confirmed_at: "2026-12-25T19:41:00Z",
	confirmed_by_code: false,
	address: "https://patchmon.harbour-dental.example",
	new_address: null,
	ip: "203.0.113.20",
	answering: true,
	last_report_at: "2026-12-25T19:45:10Z",
	paused: null,
	same_server: false,
	client_count: null,
	...over,
	summary: {
		version: "2.2.0",
		licence: { state: "active", owner: "own" },
		hosts: { total: 22, active_30d: 24, outdated: 3, security: 1 },
		security_updates: 7,
		...over.summary,
	},
});

export const unconfirmed = (over = {}) =>
	member({
		confirmed_at: null,
		address: null,
		new_address: "https://patchmon.harbour-dental.example",
		...over,
	});

export const openCode = (over = {}) => ({
	created_at: "2026-12-25T19:30:00Z",
	expires_at: "2027-01-01T19:30:00Z",
	confirms_itself: false,
	...over,
});

export const client = (status, over = {}) => ({
	id: "c-1",
	name: "Harbour Dental",
	created_at: "2026-12-25T19:30:00Z",
	status,
	needs_attention: false,
	code: null,
	member: null,
	ended: null,
	provide_licence: false,
	reference: null,
	licence: null,
	...over,
});

export const family = (over = {}) => ({
	read_at: null,
	hosts: null,
	home_hosts: null,
	min_hosts: null,
	billed_hosts: null,
	pool: null,
	notice: null,
	...over,
});

export const ownServer = (clients = []) => ({
	summary: {
		version: "2.2.0",
		licence: { state: "active", owner: "own" },
		hosts: { total: 5, active_30d: 5, outdated: 1, security: 0 },
		security_updates: 0,
	},
	clients,
});

export const fleet = (clients, over = {}) => ({
	clients,
	totals: {
		clients: clients.length,
		members: 3,
		not_answering: 1,
		needs_attention: 2,
		hosts: 134,
		hosts_active_30d: 140,
		outdated: 21,
		security: 7,
	},
	home: { address: "https://patchmon.example-msp.example", usable: true },
	family: family(),
	own: ownServer(),
	...over,
});

export const clientRow = (name, hosts, over = {}) => ({
	name,
	hosts,
	active_30d: hosts + 1,
	outdated: 2,
	security: 1,
	...over,
});

export const HOME = {
	host: "patchmon.example-msp.example",
	name: "Example MSP",
	name_verified: false,
};

const SHARES = [
	"address",
	"install_id",
	"version",
	"licence",
	"host_counts",
	"outdated_hosts",
	"security_updates",
];

export const clientTotals = (over = {}) => ({
	enabled: false,
	clients: 3,
	problem: null,
	...over,
});

export const membership = (over = {}) => ({
	available: true,
	state: "none",
	home: null,
	joined_at: null,
	joined_with: null,
	reports: null,
	shares: SHARES,
	join_error: null,
	last: null,
	licence: null,
	client_totals: null,
	...over,
});

export const joined = (over = {}) =>
	membership({
		state: "joined",
		home: HOME,
		joined_at: "2026-12-25T19:40:00Z",
		joined_with: "page",
		reports: {
			last_ok_at: "2026-12-25T19:45:10Z",
			next_at: "2026-12-25T19:50:20Z",
			failures: 0,
			last_error: null,
		},
		client_totals: clientTotals(),
		...over,
	});

export const sharing = (over = {}) =>
	joined({
		shares: [...SHARES, "client_totals"],
		client_totals: clientTotals({ enabled: true, ...over }),
	});

export const lookupAnswer = (over = {}) => ({
	home: HOME,
	confirms_itself: false,
	licence_included: false,
	code_expires_at: "2027-01-01T19:40:00Z",
	shares: SHARES,
	...over,
});
