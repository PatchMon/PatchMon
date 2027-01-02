import { useMutation, useQueryClient } from "@tanstack/react-query";
import { useToast } from "../../contexts/ToastContext";
import { vulnActionsQuery } from "../../queries/pageQueries";
import { actionRows } from "./actionRows";
import { invalidateVulnData, vulnAPI } from "./vulnApi";

export const MAX_RUN_PACKAGES = 100;
export const MAX_RUN_HOSTS = 500;

const keyOfInstall = (hostId, name) => JSON.stringify([hostId, name]);

const isOffered = (i) => i.status === "fixable" && i.can_patch !== false;

const collect = () => {
	const hosts = new Map();
	return {
		add: (host, names) => {
			if (names.length === 0) return;
			const entry = hosts.get(host.id) ?? { host, names: new Set() };
			for (const n of names) entry.names.add(n);
			hosts.set(host.id, entry);
		},
		target: () => {
			const all = [...hosts.values()];
			const entries = all.filter((e) => e.names.size <= MAX_RUN_PACKAGES);
			const preset = ({ host: h }) => ({
				id: h.id,
				hostname: h.hostname,
				friendly_name: h.hostname,
			});
			const packagesByHost = Object.fromEntries(
				entries.map((e) => [e.host.id, [...e.names].sort()]),
			);
			return {
				presetHosts: entries.map(preset),
				packageNames: [...new Set(Object.values(packagesByHost).flat())].sort(),
				packagesByHost: entries.length > 1 ? packagesByHost : undefined,
				tooMany: all
					.filter((e) => e.names.size > MAX_RUN_PACKAGES)
					.map((e) => ({ ...preset(e), packages: e.names.size })),
			};
		},
	};
};

export const narrowTarget = (target, ids) => {
	const presetHosts = target.presetHosts.filter((h) => ids.has(h.id));
	if (target.patchAll) return { ...target, presetHosts };
	const packagesByHost = Object.fromEntries(
		presetHosts.map((h) => [
			h.id,
			target.packagesByHost?.[h.id] ?? target.packageNames,
		]),
	);
	return {
		...target,
		presetHosts,
		packageNames: [...new Set(Object.values(packagesByHost).flat())].sort(),
		packagesByHost: presetHosts.length > 1 ? packagesByHost : undefined,
	};
};

export const buildPatchTarget = (rows, installs = null) => {
	const offered = new Map();
	for (const i of installs ?? []) {
		if (i.source !== "package" || !isOffered(i)) continue;
		const key = keyOfInstall(i.host_id, i.name);
		offered.set(key, [...(offered.get(key) ?? []), i.package]);
	}
	const out = collect();
	for (const row of rows) {
		const exact = installs !== null && !row.isKernel;
		for (const h of row.hosts) {
			out.add(
				h,
				exact
					? (offered.get(keyOfInstall(h.id, row.name)) ?? [])
					: row.packages,
			);
		}
	}
	return out.target();
};

// The kernel is updated through the packages of its action, not through the package that is running.
export const buildInstallTarget = (installs, kernelRows) => {
	const out = collect();
	const kernelHosts = new Set();
	for (const i of installs) {
		if (!isOffered(i)) continue;
		if (i.source === "package")
			out.add({ id: i.host_id, hostname: i.hostname }, [i.package]);
		if (i.source === "kernel") kernelHosts.add(i.host_id);
	}
	for (const row of kernelRows) {
		for (const h of row.hosts) {
			if (kernelHosts.has(h.id)) out.add(h, row.packages);
		}
	}
	return out.target();
};

const needsInstalls = (rows) =>
	rows.some((r) => !r.isKernel && r.hosts.length !== 1);

export const usePatchTargets = (onPatch) => {
	const toast = useToast();
	const queryClient = useQueryClient();
	const mutation = useMutation({ mutationFn: (load) => load() });

	const kernelRowsFor = async (installs) =>
		installs.some((i) => i.source === "kernel" && isOffered(i))
			? actionRows(await queryClient.ensureQueryData(vulnActionsQuery)).filter(
					(r) => r.isKernel && r.canPatch,
				)
			: [];

	const start = (load, options) =>
		mutation.mutate(load, {
			onSuccess: (target) => {
				if (options?.isWanted?.() === false) return;
				if (target.presetHosts.length + target.tooMany.length > 0) {
					options?.onReady?.();
					onPatch(target);
					return;
				}
				toast.info("PatchMon has no update to install for this right now.");
				invalidateVulnData(queryClient);
			},
			onError: () =>
				toast.error("Could not load the packages to patch. Try again."),
		});

	return {
		isPending: mutation.isPending,
		patchRows: (rows) =>
			start(async () => {
				if (!needsInstalls(rows)) return buildPatchTarget(rows);
				return buildPatchTarget(
					rows,
					await vulnAPI.getInstalls([
						...new Set(rows.filter((r) => !r.isKernel).map((r) => r.name)),
					]),
				);
			}),
		patchPackages: (names) =>
			start(async () => {
				const installs = await vulnAPI.getInstalls(names);
				return buildInstallTarget(installs, await kernelRowsFor(installs));
			}),
		patchCve: (id, { scope, ...options } = {}) =>
			start(async () => {
				const installs = await vulnAPI.getAllAffected(id, scope);
				return buildInstallTarget(installs, await kernelRowsFor(installs));
			}, options),
	};
};
