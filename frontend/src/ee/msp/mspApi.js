import api, { adminUsersAPI } from "../../utils/api";
import { LICENSE_QUERY_KEY } from "../../utils/license";

const BASE = "/msp";
const id = encodeURIComponent;

export const mspAPI = {
	getMe: () => api.get(`${BASE}/me`).then((res) => res.data),
	getClients: () => api.get(`${BASE}/clients`).then((res) => res.data),
	createClient: (data) =>
		api.post(`${BASE}/clients`, data).then((res) => res.data),
	updateClient: (clientId, data) =>
		api.put(`${BASE}/clients/${id(clientId)}`, data).then((res) => res.data),
	deleteClient: (clientId) => api.delete(`${BASE}/clients/${id(clientId)}`),
	getClientUsers: () =>
		api.get(`${BASE}/client-users`).then((res) => res.data?.users ?? []),
	createClientUser: (clientId, data) =>
		api
			.post(`${BASE}/clients/${id(clientId)}/users`, data)
			.then((res) => res.data),
	setClientUser: (userId, data) =>
		api.put(`${BASE}/client-users/${id(userId)}`, data).then((res) => res.data),
	makeStaff: (userId, role) =>
		api.delete(`${BASE}/client-users/${id(userId)}`, { data: { role } }),
};

// Under "license" so signing out drops it: it belongs to one person.
export const mspMeQuery = (userId) => ({
	queryKey: [...LICENSE_QUERY_KEY, "msp-me", userId],
	queryFn: mspAPI.getMe,
	staleTime: 60 * 1000,
});

export const mspClientsQuery = {
	queryKey: ["msp", "clients"],
	queryFn: mspAPI.getClients,
	staleTime: 0,
};

export const usersQuery = {
	queryKey: ["users"],
	queryFn: () => adminUsersAPI.list().then((res) => res.data.data),
};

// Under "users" so every change to a user refreshes it.
export const mspClientUsersQuery = {
	queryKey: ["users", "msp-client-users"],
	queryFn: mspAPI.getClientUsers,
};
