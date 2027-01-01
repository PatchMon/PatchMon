import { useMutation, useQueryClient } from "@tanstack/react-query";
import { useToast } from "../../contexts/ToastContext";
import { vulnActionsQuery } from "../../queries/pageQueries";
import { actionRows } from "./actionRows";
import { invalidateVulnData, vulnAPI } from "./vulnApi";

const MAX_NAMES = 40;

const keyOfInstall = (hostId, name) => JSON.stringify([hostId, name]);

const isOffered = (i) => i.status === "fixable";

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
			const entries = [...hosts.values()];
			const packagesByHost = Object.fromEntries(
				entries.map((e) => [e.host.id, [...e.names].sort()]),
			);
			return {
				presetHosts: entries.map(({ host: h }) => ({
					id: h.id,
					hostname: h.hostname,
					friendly_name: h.hostname,
				})),
				packageNames: [...new Set(Object.values(packagesByHost).flat())].sort(),
				packagesByHost: entries.length > 1 ? packagesByHost : undefined,
			};
		},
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
export const buildInstallTarget = (installs, kernelRows, hostId = null) => {
	const out = collect();
	const kernelHosts = new Set();
	for (const i of installs) {
		if (!isOffered(i) || (hostId && i.host_id !== hostId)) continue;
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
	rows.some((r) => !r.isKernel && r.fleetHosts !== 1);

const installsOf = (names) =>
	vulnAPI.getInstalls(names.length <= MAX_NAMES ? names : []);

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
				if (target.presetHosts.length > 0) {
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
					await installsOf([
						...new Set(rows.filter((r) => !r.isKernel).map((r) => r.name)),
					]),
				);
			}),
		patchPackages: (names, hostId) =>
			start(async () => {
				const wanted = new Set(names);
				const installs = (await installsOf(names)).filter((i) =>
					wanted.has(i.name),
				);
				return buildInstallTarget(
					installs,
					await kernelRowsFor(installs),
					hostId,
				);
			}),
		patchCve: (id, options) =>
			start(async () => {
				const installs = await vulnAPI.getAllAffected(id);
				return buildInstallTarget(
					installs,
					await kernelRowsFor(installs),
					options?.hostId,
				);
			}, options),
	};
};
