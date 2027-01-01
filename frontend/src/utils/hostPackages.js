import { packagesAPI } from "./api";

const PAGE_SIZE = 500;
const MAX_PAGES = 10;

export const fetchHostPackages = async (hostId, filter) => {
	const rows = [];
	for (let page = 1; page <= MAX_PAGES; page++) {
		const res = await packagesAPI.getAll({
			host: hostId,
			...filter,
			limit: PAGE_SIZE,
			page,
			sort: "name",
			order: "asc",
		});
		const data = res.data || {};
		rows.push(...(data.packages || []));
		if (page >= (data.pagination?.pages || 1)) break;
	}
	return rows;
};
