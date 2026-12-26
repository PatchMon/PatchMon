import api from "../../../utils/api";

const BASE = "/msp/workspaces";
const at = (id, action = "") => `${BASE}/${encodeURIComponent(id)}${action}`;
const workspace = (res) => res.data.workspace;
const SLOW = { timeout: 2 * 60 * 1000 };

export const workspacesAPI = {
	list: () =>
		api.get(BASE).then(
			(res) => res.data,
			(error) => {
				if (error?.response?.status === 404) return null;
				throw error;
			},
		),
	get: (id) => api.get(at(id)).then(workspace),
	startCheck: (address) =>
		api
			.post(`${BASE}/address-checks`, { address }, SLOW)
			.then((res) => res.data.check),
	getCheck: (id) =>
		api
			.get(`${BASE}/address-checks/${encodeURIComponent(id)}`)
			.then((res) => res.data.check),
	create: (body) => api.post(BASE, body, SLOW).then((res) => res.data),
	continueCreation: (id) =>
		api.post(at(id, "/continue"), undefined, SLOW).then((res) => res.data),
	firstPassword: (id) =>
		api.post(at(id, "/first-password")).then((res) => res.data),
	suspend: (id) =>
		api.post(at(id, "/suspend"), undefined, SLOW).then(workspace),
	resume: (id) => api.post(at(id, "/resume"), undefined, SLOW).then(workspace),
	release: (id) =>
		api.post(at(id, "/release"), undefined, SLOW).then(workspace),
	remove: (id, confirm) =>
		api.delete(at(id), { ...SLOW, data: { confirm } }).then(workspace),
};

const RUNNING_MS = 2 * 1000;
const isRunning = (entry) => entry?.creation?.running === true;

export const workspacesQuery = {
	queryKey: ["msp", "workspaces"],
	queryFn: workspacesAPI.list,
	refetchInterval: ({ state }) =>
		state.data?.workspaces?.some(isRunning) ? RUNNING_MS : false,
};

export const workspaceQuery = (id) => ({
	queryKey: ["msp", "workspaces", id],
	queryFn: () => workspacesAPI.get(id),
	refetchInterval: ({ state }) => (isRunning(state.data) ? RUNNING_MS : false),
});

export const addressCheckQuery = (check) => ({
	queryKey: ["msp", "address-check", check.id],
	queryFn: () => workspacesAPI.getCheck(check.id),
	enabled: check.state === "waiting",
	retry: false,
	refetchInterval: ({ state }) =>
		state.data?.state === "passed" || state.error?.response?.status === 404
			? false
			: RUNNING_MS,
});
