import api, { LARGE_DOWNLOAD_TIMEOUT_MS } from "../../../utils/api";

const CLIENTS = "/fleet/clients";
const MEMBERSHIP = "/fleet-membership";
const CONTACTS_HOME = { timeout: 30 * 1000 };

const body = (res) => res.data;
const clientPath = (id) => `${CLIENTS}/${encodeURIComponent(id)}`;

export const fleetAPI = {
	list: () => api.get(CLIENTS).then(body),
	get: (id) => api.get(clientPath(id)).then(body),
	csv: () =>
		api.get(`${CLIENTS}.csv`, {
			responseType: "blob",
			timeout: LARGE_DOWNLOAD_TIMEOUT_MS,
		}),
	clientTotals: (params) =>
		api.get("/fleet/client-totals", { params }).then(body),
	create: (data) => api.post(CLIENTS, data).then(body),
	rename: (id, name) => api.put(clientPath(id), { name }).then(body),
	newCode: (id, data) => api.post(`${clientPath(id)}/code`, data).then(body),
	cancelCode: (id) => api.delete(`${clientPath(id)}/code`).then(body),
	confirm: (id, seen) => api.post(`${clientPath(id)}/confirm`, seen).then(body),
	notOurs: (id, membershipId) =>
		api
			.post(`${clientPath(id)}/not-ours`, { membership_id: membershipId })
			.then(body),
	resume: (id, membershipId) =>
		api
			.post(`${clientPath(id)}/resume`, { membership_id: membershipId })
			.then(body),
	remove: (id) => api.delete(clientPath(id)).then(body),
};

export const membershipAPI = {
	get: () => api.get(MEMBERSHIP).then(body),
	lookup: (code) =>
		api.post(`${MEMBERSHIP}/lookup`, { code }, CONTACTS_HOME).then(body),
	join: ({ code, licenceIncluded }) =>
		api
			.post(
				`${MEMBERSHIP}/join`,
				{ code, licence_included: licenceIncluded },
				CONTACTS_HOME,
			)
			.then(body),
	shareClientTotals: (enabled) =>
		api.put(`${MEMBERSHIP}/client-totals`, { enabled }).then(body),
	leave: () =>
		api.post(`${MEMBERSHIP}/leave`, undefined, CONTACTS_HOME).then(body),
};

export const fleetClientsQuery = {
	queryKey: ["fleet", "clients"],
	queryFn: fleetAPI.list,
	staleTime: 10 * 1000,
};

// Under the list's key, so every refresh of the list renews them.
export const serverClientsQuery = (id) => ({
	queryKey: [...fleetClientsQuery.queryKey, "rows", id],
	queryFn: () => fleetAPI.get(id),
	staleTime: 30 * 1000,
});

export const clientTotalsQuery = (params) => ({
	queryKey: [...fleetClientsQuery.queryKey, "totals", params],
	queryFn: () => fleetAPI.clientTotals(params),
	staleTime: 0,
});

export const fleetMembershipQuery = {
	queryKey: ["fleet", "membership"],
	queryFn: membershipAPI.get,
	staleTime: 10 * 1000,
};
