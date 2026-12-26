import { useQueryClient } from "@tanstack/react-query";
import { useCallback } from "react";
import { useToast } from "../contexts/ToastContext";
import { hypervisorAPI } from "../utils/hypervisorApi";
import { notReadySentences, outcomeCounts } from "../utils/hypervisorText";

const MAX_HOST_IDS = 1000;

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
				toast.warning(
					`${notReadySentences(outcomeCounts(report)).join(" ")} PatchMon cannot take a snapshot first. The Policy tab of each host says why.`,
				);
			} catch (err) {
				if (err?.response?.status === 403) return;
				toast.warning(
					"PatchMon could not check whether these hosts are ready for a snapshot. Their Policy tab shows it.",
				);
			}
		},
		[queryClient, toast],
	);
};
