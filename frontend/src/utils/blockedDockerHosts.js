import { dashboardAPI, dockerAPI } from "./api";

const HOSTS_PER_PAGE = 500;
const DOCKER_HOSTS_PER_PAGE = 1000;

const monitoredHosts = async () => {
	const hosts = [];
	for (let offset = 0; ; offset += HOSTS_PER_PAGE) {
		const { data } = await dashboardAPI.getHosts({
			fIntegrations: "docker",
			sort: "friendly_name",
			order: "asc",
			limit: HOSTS_PER_PAGE,
			offset,
		});
		hosts.push(...data.items);
		if (data.items.length < HOSTS_PER_PAGE) return hosts;
	}
};

const idsWithDockerData = async () => {
	const ids = new Set();
	for (let page = 1; ; page++) {
		const { data } = await dockerAPI.getHosts({
			page,
			limit: DOCKER_HOSTS_PER_PAGE,
		});
		for (const host of data.hosts) ids.add(host.id);
		if (page >= data.pagination.totalPages) return ids;
	}
};

const isBlocked = (host) =>
	host.docker_enabled === true &&
	host.agent_permissions?.allow_docker_socket === false;

export const findBlockedDockerHosts = async () => {
	const blocked = new Map(
		(await monitoredHosts()).filter(isBlocked).map((host) => [host.id, host]),
	);
	if (blocked.size === 0) return [];
	const known = await idsWithDockerData();
	return [...blocked.values()]
		.filter((host) => known.has(host.id))
		.map((host) => ({
			id: host.id,
			name: host.friendly_name || host.hostname || host.id,
			reportOnly: host.agent_permissions.mode === "report-only",
		}));
};
