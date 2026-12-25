const drop = (object, keys, how) => {
	const out = { ...object };
	for (const key of keys) {
		if (how === "null") out[key] = null;
		else delete out[key];
	}
	return out;
};

export const guestWithoutNames = (guest, how) => ({
	...drop(guest, ["name"], how),
	...("node" in guest && { node: nodeWithoutNames(guest.node, how) }),
	...("host" in guest && { host: guest.host && {} }),
});

export const nodeWithoutNames = (node, how) =>
	node && {
		...drop(node, ["host_id", "name"], how),
		cluster_name: null,
	};

export const linkWithoutNames = (link, how) => ({
	...link,
	node: nodeWithoutNames(link.node, how),
	guest: link.guest && guestWithoutNames(link.guest, how),
	candidates: link.candidates.map((guest) => guestWithoutNames(guest, how)),
});
