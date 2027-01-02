import {
	Box,
	Container,
	GitBranch,
	Layers,
	Package,
	Server,
	User,
} from "lucide-react";

const withSearch = (path, query, extra = {}) => {
	const params = new URLSearchParams({ ...extra, search: query });
	return `${path}?${params.toString()}`;
};

export const SEARCH_TYPES = [
	{
		type: "host",
		icon: Server,
		color: "text-blue-500",
		label: "Hosts",
		route: (id) => `/hosts/${id}`,
		seeAll: (q) => withSearch("/hosts", q),
	},
	{
		type: "package",
		icon: Package,
		color: "text-green-500",
		label: "Packages",
		route: (id) => `/packages/${id}`,
		seeAll: (q) => withSearch("/packages", q),
	},
	{
		type: "repository",
		icon: GitBranch,
		color: "text-purple-500",
		label: "Repositories",
		route: (id) => `/repositories/${id}`,
		seeAll: (q) => withSearch("/repositories", q),
	},
	{
		type: "host_group",
		icon: Layers,
		color: "text-teal-500",
		label: "Host Groups",
		route: () => "/settings/host-groups",
		seeAll: (q) => withSearch("/settings/host-groups", q),
	},
	{
		type: "user",
		icon: User,
		color: "text-orange-500",
		label: "Users",
		route: () => "/settings/users",
		seeAll: (q) => withSearch("/settings/users", q),
	},
	{
		type: "docker_container",
		icon: Container,
		color: "text-cyan-500",
		label: "Docker Containers",
		route: (id) => `/docker/containers/${id}`,
		seeAll: (q) => withSearch("/docker", q, { tab: "containers" }),
	},
	{
		type: "docker_image",
		icon: Box,
		color: "text-indigo-500",
		label: "Docker Images",
		route: (id) => `/docker/images/${id}`,
		seeAll: (q) => withSearch("/docker", q, { tab: "images" }),
	},
];

export const groupSearchResponse = (data) => {
	const results = Array.isArray(data) ? data : (data?.results ?? []);
	const totals = Array.isArray(data) ? null : (data?.totals ?? null);
	const groups = [];
	for (const config of SEARCH_TYPES) {
		const items = results.filter((r) => r.type === config.type);
		if (!items.length) continue;
		const total = totals?.[config.type] ?? items.length;
		groups.push({ config, items, total });
	}
	return groups;
};

export const flattenGroups = (groups, query) => {
	const entries = [];
	for (const { config, items, total } of groups) {
		for (const item of items) {
			entries.push({
				key: `${item.type}-${item.id}`,
				kind: "result",
				item,
				config,
				to: config.route(item.id),
			});
		}
		entries.push({
			key: `${config.type}-all`,
			kind: "all",
			config,
			total,
			to: config.seeAll(query.trim()),
		});
	}
	return entries;
};

export const isMacPlatform = () =>
	typeof navigator !== "undefined" &&
	/Mac|iPhone|iPad/.test(navigator.platform || navigator.userAgent || "");
