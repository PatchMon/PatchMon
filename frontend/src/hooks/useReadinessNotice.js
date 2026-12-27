import { useQueryClient } from "@tanstack/react-query";
import { useCallback } from "react";
import { useToast } from "../contexts/ToastContext";
import { policiesListQuery } from "../queries/pageQueries";
import { hypervisorAPI } from "../utils/hypervisorApi";
import { notReadySentences, outcomeCounts } from "../utils/hypervisorText";
import { snapshotAction } from "../utils/policySettings";

const MAX_HOST_IDS = 1000;

const notReadyText = (report) =>
	`${notReadySentences(outcomeCounts(report)).join(" ")} PatchMon cannot take a snapshot first. The Policy tab of each host says why.`;

const UNCHECKED =
	"PatchMon could not check whether these hosts are ready for a snapshot. Their Policy tab shows it.";

export const useReadinessNotice = () => {
	const toast = useToast();
	const queryClient = useQueryClient();
	return useCallback(
		async (request) => {
			queryClient.invalidateQueries({ queryKey: ["snapshot-readiness"] });
			try {
				const report = await hypervisorAPI.readiness(
					request.host_ids
						? { ...request, host_ids: request.host_ids.slice(0, MAX_HOST_IDS) }
						: request,
				);
				if (!report?.total) return;
				toast.warning(notReadyText(report));
			} catch (err) {
				if (err?.response?.status === 403) return;
				toast.warning(UNCHECKED);
			}
		},
		[queryClient, toast],
	);
};

const IGNORED = new Set([403, 404]);

const askPolicies = async (policyIds) => {
	const answers = await Promise.allSettled(
		policyIds.map((id) => hypervisorAPI.readiness({ policy_id: id })),
	);
	const reports = answers.flatMap((a) =>
		a.status === "fulfilled" && a.value ? [a.value] : [],
	);
	return {
		failed: answers.some(
			(a) =>
				a.status === "rejected" && !IGNORED.has(a.reason?.response?.status),
		),
		total: reports.reduce((n, r) => n + (r.total ?? 0), 0),
		hosts: reports.flatMap((r) => r.hosts ?? []),
	};
};

const newlyNotReady = (before, after) => {
	const known = new Set(before.hosts.map((h) => h.host_id));
	const hosts = after.hosts.filter((h) => !known.has(h.host_id));
	const listed = after.total <= after.hosts.length;
	return {
		hosts,
		total: listed
			? hosts.length
			: Math.max(hosts.length, after.total - before.total),
	};
};

export const useReadinessChange = () => {
	const toast = useToast();
	const queryClient = useQueryClient();
	return useCallback(
		async (change, { deletes } = {}) => {
			const policies = await queryClient
				.fetchQuery({ ...policiesListQuery, staleTime: 30 * 1000 })
				.catch((err) => (err?.response?.status === 403 ? [] : null));
			if (policies === null) {
				const result = await change();
				queryClient.invalidateQueries({ queryKey: ["snapshot-readiness"] });
				toast.warning(UNCHECKED);
				return result;
			}
			const sources = policies
				.filter((p) => snapshotAction(p.settings?.actions))
				.map((p) => p.id);
			if (sources.length === 0) return change();
			const before = await askPolicies(sources);
			const result = await change();
			queryClient.invalidateQueries({ queryKey: ["snapshot-readiness"] });
			askPolicies(sources.filter((id) => id !== deletes)).then((after) => {
				if (before.failed || after.failed) {
					toast.warning(UNCHECKED);
					return;
				}
				const report = newlyNotReady(before, after);
				if (report.total > 0) toast.warning(notReadyText(report));
			});
			return result;
		},
		[queryClient, toast],
	);
};
