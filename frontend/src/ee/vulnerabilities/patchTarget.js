import { useMutation, useQueryClient } from "@tanstack/react-query";
import { useToast } from "../../contexts/ToastContext";
import { invalidateVulnData, vulnAPI } from "./vulnApi";

const MAX_NAMES = 40;

const keyOfInstall = (hostId, name) => JSON.stringify([hostId, name]);

export const buildPatchTarget = (rows, installs = null) => {
	const offered = new Map();
	for (const i of installs ?? []) {
		if (i.source !== "package" || i.status !== "fixable") continue;
		const key = keyOfInstall(i.host_id, i.name);
		offered.set(key, [...(offered.get(key) ?? []), i.package]);
	}
	const hosts = new Map();
	const packages = new Map();
	for (const row of rows) {
		const exact = installs !== null && !row.isKernel;
		for (const h of row.hosts) {
			const names = exact
				? (offered.get(keyOfInstall(h.id, row.name)) ?? [])
				: row.packages;
			if (names.length === 0) continue;
			hosts.set(h.id, h);
			const list = packages.get(h.id) ?? new Set();
			for (const n of names) list.add(n);
			packages.set(h.id, list);
		}
	}
	const packagesByHost = Object.fromEntries(
		[...packages].map(([id, names]) => [id, [...names].sort()]),
	);
	return {
		presetHosts: [...hosts.values()].map((h) => ({
			id: h.id,
			hostname: h.hostname,
			friendly_name: h.hostname,
		})),
		packageNames: [...new Set(Object.values(packagesByHost).flat())].sort(),
		packagesByHost: hosts.size > 1 ? packagesByHost : undefined,
	};
};

const needsInstalls = (rows) =>
	rows.some((r) => !r.isKernel && r.fleetHosts !== 1);

export const usePatchRows = (onPatch) => {
	const toast = useToast();
	const queryClient = useQueryClient();
	const mutation = useMutation({
		mutationFn: async (rows) => {
			if (!needsInstalls(rows)) return buildPatchTarget(rows);
			const names = [
				...new Set(rows.filter((r) => !r.isKernel).map((r) => r.name)),
			];
			return buildPatchTarget(
				rows,
				await vulnAPI.getInstalls(names.length <= MAX_NAMES ? names : []),
			);
		},
	});
	return {
		isPending: mutation.isPending,
		patch: (rows) =>
			mutation.mutate(rows, {
				onSuccess: (target) => {
					if (target.presetHosts.length > 0) {
						onPatch(target);
						return;
					}
					toast.info("These updates are already installed.");
					invalidateVulnData(queryClient);
				},
				onError: () =>
					toast.error("Could not load the packages to patch. Try again."),
			}),
	};
};
