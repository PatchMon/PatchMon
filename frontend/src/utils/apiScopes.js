import { humaniseIdentifier } from "./humanise";

const RISKY = [
	["patching", "run", "start patching"],
	["reboot", "run", "reboot hosts"],
	["host", "delete", "delete hosts"],
];

const RETIRED = { host: ["put", "patch", "update"] };

const isRetired = (resource, action) =>
	Boolean(RETIRED[resource]?.includes(action));

export const hasScope = (scopes, resource, action) =>
	Array.isArray(scopes?.[resource]) && scopes[resource].includes(action);

export const toggleScope = (scopes, resource, action) => {
	const held = Array.isArray(scopes?.[resource]) ? scopes[resource] : [];
	const next = held.includes(action)
		? held.filter((a) => a !== action)
		: [...held, action];
	const { [resource]: _dropped, ...rest } = scopes ?? {};
	return next.length > 0 ? { ...rest, [resource]: next } : rest;
};

export const hasAnyScope = (scopes) =>
	Object.values(scopes ?? {}).some((a) => Array.isArray(a) && a.length > 0);

export const canCreateHosts = (scopes) => hasScope(scopes, "host", "create");

export const canStartRuns = (scopes) => hasScope(scopes, "patching", "run");

export const canPatchOrReboot = (scopes) =>
	canStartRuns(scopes) || hasScope(scopes, "reboot", "run");

export const isReadAction = (action) => action.key === "get";

export const isRefusedByLimit = (action) =>
	action.works_with_group_limit === false;

export const readCatalogue = (data) => {
	if (!Array.isArray(data?.resources))
		throw new Error("The server did not send a list of permissions.");
	return data.resources
		.map((resource) => ({
			...resource,
			actions: (resource.actions ?? []).filter(
				(action) => !isRetired(resource.key, action.key),
			),
		}))
		.filter((resource) => resource.actions.length > 0);
};

export const refusalReason = (resource, action) => {
	if (!resource.available)
		return resource.reason || "Not available on this server.";
	if (!action.available)
		return action.reason || "Not available on this server.";
	if (!action.grantable)
		return action.reason || "Your role does not allow giving this permission.";
	return null;
};

export const withAllReads = (scopes, catalogue) =>
	catalogue.reduce(
		(all, resource) =>
			resource.actions.reduce(
				(acc, action) =>
					isReadAction(action) &&
					!refusalReason(resource, action) &&
					!hasScope(acc, resource.key, action.key)
						? toggleScope(acc, resource.key, action.key)
						: acc,
				all,
			),
		scopes ?? {},
	);

const inOrderOf = (known, key) => {
	const at = known?.findIndex((entry) => entry.key === key) ?? -1;
	return at < 0 ? Number.MAX_SAFE_INTEGER : at;
};

export const orderedScopes = (scopes, catalogue) =>
	Object.entries(scopes ?? {})
		.sort(([a], [b]) => inOrderOf(catalogue, a) - inOrderOf(catalogue, b))
		.map(([key, held]) => {
			const actions = catalogue?.find((r) => r.key === key)?.actions;
			return [
				key,
				Array.isArray(held)
					? [...held].sort(
							(a, b) => inOrderOf(actions, a) - inOrderOf(actions, b),
						)
					: held,
			];
		});

export const describeScopes = (scopes, catalogue) => {
	const used = [];
	const unused = [];
	for (const [key, held] of orderedScopes(scopes, catalogue)) {
		if (!Array.isArray(held)) continue;
		const resource = catalogue?.find((r) => r.key === key);
		const label = resource?.label ?? humaniseIdentifier(key);
		const actions = [];
		for (const actionKey of held) {
			const action = resource?.actions.find((a) => a.key === actionKey);
			const actionLabel = action?.label ?? humaniseIdentifier(actionKey);
			if (isRetired(key, actionKey) || (catalogue && !action))
				unused.push({
					resource: key,
					action: actionKey,
					label: `${label} (${actionLabel.toLowerCase()})`,
				});
			else actions.push({ key: actionKey, label: actionLabel });
		}
		if (actions.length > 0) used.push({ key, label, actions });
	}
	return { used, unused };
};

export const listInWords = (items) =>
	items.length < 2
		? items.join("")
		: `${items.slice(0, -1).join(", ")} and ${items.at(-1)}`;

export const riskyAbilities = (scopes) =>
	RISKY.filter(([resource, action]) => hasScope(scopes, resource, action)).map(
		([, , words]) => words,
	);

export const resolveGroups = (ids, groupsQuery) => {
	const byId = new Map((groupsQuery.data ?? []).map((g) => [g.id, g.name]));
	const settled =
		groupsQuery.data !== undefined &&
		!groupsQuery.isFetching &&
		!groupsQuery.isError;
	return (ids ?? []).map((id) => ({
		id,
		name: byId.get(id) ?? null,
		deleted: settled && !byId.has(id),
	}));
};

export const widensLimit = (storedIds, sentIds) =>
	storedIds?.length > 0 &&
	(sentIds.length === 0 || sentIds.some((id) => !storedIds.includes(id)));

export const reachesNoHost = (groups) =>
	groups.length > 0 && groups.every((g) => g.deleted);
