const NOUNS = {
	driver: ["driver update", "driver updates"],
	optional: ["optional update", "optional updates"],
	feature_upgrade: ["feature upgrade", "feature upgrades"],
	store_app: ["Microsoft Store app update", "Microsoft Store app updates"],
	not_patchable: [
		"update PatchMon cannot install",
		"updates PatchMon cannot install",
	],
};

const counted = (reason, n) => `${n} ${NOUNS[reason][n === 1 ? 0 : 1]}`;

// Which updates count is decided by the server (store.patchAllLeftOut).
const entries = (leftOut) =>
	Object.keys(NOUNS)
		.map((reason) => [reason, Number(leftOut?.[reason]) || 0])
		.filter(([, n]) => n > 0);

export const leftOutLines = (leftOut, chooser = "Patch selected") =>
	entries(leftOut).map(([reason, n]) => {
		const one = n === 1;
		if (reason === "not_patchable") {
			return {
				reason,
				text: `${n} ${one ? "update isn't" : "updates aren't"} included, because PatchMon cannot install ${one ? "it" : "them"} on this host.`,
				choose: null,
			};
		}
		return {
			reason,
			text: `${counted(reason, n)} ${one ? "isn't" : "aren't"} included.`,
			choose: `Choose ${one ? "it" : "them"} with ${chooser}.`,
		};
	});

export const patchAllCount = (plan, scope = { updates: true, apps: true }) =>
	(scope.updates ? plan?.updates || 0 : 0) + (scope.apps ? plan?.apps || 0 : 0);

export const patchAllCountText = (plan, scope) => {
	const n = patchAllCount(plan, scope);
	if (n === 0) return "Nothing on this host is waiting for it now.";
	return `${n} ${n === 1 ? "update is" : "updates are"} waiting for it on this host now.`;
};

// What is left on a host that has nothing for Patch all, or null.
export const onlyLeftOut = (plan) => {
	const left = entries(plan?.left_out);
	if (left.length === 0 || patchAllCount(plan) > 0) return null;
	const parts = left.map(([reason, n]) => counted(reason, n));
	return {
		count: left.reduce((sum, [, n]) => sum + n, 0),
		text:
			parts.length === 1
				? parts[0]
				: `${parts.slice(0, -1).join(", ")} and ${parts.at(-1)}`,
	};
};

// Said where Patch all has nothing to install but updates are waiting; null otherwise.
export const patchAllHint = (plan, security = 0) => {
	if (!onlyLeftOut(plan)) return null;
	if (!security) return "This host is up to date with Patch all.";
	const one = security === 1;
	const choose = entries(plan.left_out).some(([r]) => r !== "not_patchable")
		? ` Choose ${one ? "it" : "them"} with Patch selected.`
		: "";
	return `Patch all installs none of the waiting updates; ${security} ${one ? "is a security update" : "are security updates"}.${choose}`;
};

export const chooseLeftOutPath = (hostId, reason) =>
	`/packages?${new URLSearchParams({ host: hostId, filter: "outdated", select: reason })}`;
