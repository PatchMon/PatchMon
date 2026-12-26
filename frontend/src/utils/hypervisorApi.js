import api from "./api";

const id = encodeURIComponent;
const body = (res) => res.data;

export const hypervisorAPI = {
	getLink: (hostId) =>
		api.get(`/hosts/${id(hostId)}/hypervisor-link`).then(body),
	setLink: (hostId, guestId) =>
		api
			.put(`/hosts/${id(hostId)}/hypervisor-link`, { guest_id: guestId })
			.then(body),
	removeLink: (hostId) =>
		api.delete(`/hosts/${id(hostId)}/hypervisor-link`).then(body),
	detect: (hostId) =>
		api.post(`/hosts/${id(hostId)}/hypervisor-link/detect`).then(body),
	listNodeGuests: (hostId, params) =>
		api.get(`/hosts/${id(hostId)}/guests`, { params }).then(body),
	searchGuests: (params) =>
		api.get("/hypervisor-guests", { params }).then(body),
	verify: (hostId) =>
		api.post(`/hosts/${id(hostId)}/hypervisor-link/verify`).then(body),
	confirm: (hostId, guestId, externalId) =>
		api
			.post(`/hosts/${id(hostId)}/hypervisor-link/confirm`, {
				guest_id: guestId,
				external_id: externalId,
			})
			.then(body),
	verifyAll: (hostId) =>
		api.post(`/hosts/${id(hostId)}/guests/verify-all`).then(body),
	readiness: (request) => api.post("/policies/readiness", request).then(body),
	listSnapshots: (hostId) =>
		api
			.get(`/hosts/${id(hostId)}/guest-snapshots`)
			.then((res) => res.data?.snapshots ?? []),
	deleteSnapshot: (snapshotId) =>
		api.delete(`/guest-snapshots/${id(snapshotId)}`),
};

export const hypervisorKeys = {
	link: (hostId) => ["hypervisor-link", hostId],
	guests: (hostId) => ["hypervisor-node-guests", hostId],
	search: (term, hostId) => ["hypervisor-guests", term, hostId],
	readiness: (request) => ["snapshot-readiness", request],
	snapshots: (hostId) => ["guest-snapshots", hostId],
};

export const hypervisorLinkQuery = (hostId) => ({
	queryKey: hypervisorKeys.link(hostId),
	queryFn: () => hypervisorAPI.getLink(hostId),
	staleTime: 30 * 1000,
});

export const nodeSummaryQuery = (hostId) => ({
	queryKey: [...hypervisorKeys.guests(hostId), "summary"],
	queryFn: () => hypervisorAPI.listNodeGuests(hostId, { limit: 1 }),
	staleTime: 60 * 1000,
	retry: false,
});

export const invalidateHypervisor = (queryClient) =>
	Promise.all(
		[
			["hypervisor-link"],
			["hypervisor-node-guests"],
			["hypervisor-guests"],
			["snapshot-readiness"],
			["hosts"],
		].map((queryKey) => queryClient.invalidateQueries({ queryKey })),
	);

export const readinessQuery = (request) => ({
	queryKey: hypervisorKeys.readiness(request),
	queryFn: () => hypervisorAPI.readiness(request),
	staleTime: 30 * 1000,
});

export const isHostsNotReady = (error) =>
	error?.response?.status === 409 &&
	error.response.data?.code === "hosts_not_ready";
