import { useMutation, useQueryClient } from "@tanstack/react-query";
import { useToast } from "../contexts/ToastContext";
import { effectivePolicyQueryKey } from "../utils/hostPolicy";
import { APPLY_DELIVERY, pendingConfigAPI } from "../utils/pendingConfig";

const toastType = (data) => {
	if (data?.compliance_scan_interval === APPLY_DELIVERY.FAILED) {
		return "warning";
	}
	return [APPLY_DELIVERY.QUEUED, APPLY_DELIVERY.SENDING].includes(
		data?.delivery,
	)
		? "info"
		: "success";
};

export const useSendScanInterval = (hostId) => {
	const queryClient = useQueryClient();
	const toast = useToast();
	return useMutation({
		mutationFn: () => pendingConfigAPI.resendScanInterval(hostId),
		onSuccess: (data) =>
			toast[toastType(data)](data?.message || "Sent to the agent"),
		onError: (error) =>
			toast.error(
				error.response?.data?.error || "Could not send the scan interval",
			),
		onSettled: () => {
			queryClient.invalidateQueries({
				queryKey: effectivePolicyQueryKey(hostId),
			});
			queryClient.invalidateQueries({
				queryKey: ["host-integrations", hostId],
			});
		},
	});
};
