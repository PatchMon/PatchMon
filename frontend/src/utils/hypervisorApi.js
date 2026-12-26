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
};

export const hypervisorKeys = {
	link: (hostId) => ["hypervisor-link", hostId],
	guests: (hostId) => ["hypervisor-node-guests", hostId],
	search: (term, hostId) => ["hypervisor-guests", term, hostId],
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
			["hosts"],
		].map((queryKey) => queryClient.invalidateQueries({ queryKey })),
	);
