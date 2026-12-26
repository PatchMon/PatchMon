import api from "../../../utils/api";

const BASE = "/msp/workspaces";
const at = (id, action = "") => `${BASE}/${encodeURIComponent(id)}${action}`;
const workspace = (res) => res.data.workspace;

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
	continueCreation: (id) =>
		api.post(at(id, "/continue")).then((res) => res.data),
	firstPassword: (id) =>
		api.post(at(id, "/first-password")).then((res) => res.data),
	suspend: (id) => api.post(at(id, "/suspend")).then(workspace),
	resume: (id) => api.post(at(id, "/resume")).then(workspace),
	release: (id) => api.post(at(id, "/release")).then(workspace),
	remove: (id, confirm) =>
		api.delete(at(id), { data: { confirm } }).then(workspace),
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
