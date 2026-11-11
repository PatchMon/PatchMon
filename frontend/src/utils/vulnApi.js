import api from "./api";

const BASE = "/vulnerabilities";

export const asItems = (data) => {
	if (Array.isArray(data)) return data;
	if (Array.isArray(data?.items)) return data.items;
	return [];
};

const clean = (params = {}) =>
	Object.fromEntries(
		Object.entries(params).filter(
			([, v]) => v !== undefined && v !== null && v !== "" && v !== "all",
		),
	);

export const vulnAPI = {
	getSummary: () => api.get(`${BASE}/summary`).then((res) => res.data),
	getActions: () => api.get(`${BASE}/actions`).then((res) => asItems(res.data)),
	getCves: (params = {}) =>
		api.get(`${BASE}/cves`, { params: clean(params) }).then((res) => res.data),
	getCve: (id, { full = false } = {}) =>
		api
			.get(`${BASE}/cves/${encodeURIComponent(id)}`, {
				params: full ? { full: 1 } : {},
			})
			.then((res) => res.data),
	getPackages: () =>
		api.get(`${BASE}/packages`).then((res) => asItems(res.data)),
	getHosts: () => api.get(`${BASE}/hosts`).then((res) => asItems(res.data)),
	getHost: (hostId) =>
		api
			.get(`${BASE}/hosts/${encodeURIComponent(hostId)}`)
			.then((res) => res.data),
	getFindings: (kind) =>
		api
			.get(`${BASE}/findings`, { params: clean({ kind }) })
			.then((res) => asItems(res.data)),
	getScans: () => api.get(`${BASE}/scans`).then((res) => asItems(res.data)),
	scan: (body) => api.post(`${BASE}/scan`, body).then((res) => res.data),
};

export const VULN_KEY = "vulnerabilities";

export const vulnKeys = {
	all: [VULN_KEY],
	summary: [VULN_KEY, "summary"],
	actions: [VULN_KEY, "actions"],
	cves: (params) => [VULN_KEY, "cves", params],
	cve: (id, full) => [VULN_KEY, "cve", id, full ? "full" : "stored"],
	packages: [VULN_KEY, "packages"],
	hosts: [VULN_KEY, "hosts"],
	host: (hostId) => [VULN_KEY, "host", hostId],
	findings: (kind) => [VULN_KEY, "findings", kind],
	scans: [VULN_KEY, "scans"],
};
