import { useMutation, useQueryClient } from "@tanstack/react-query";
import { useAuth } from "../../../contexts/AuthContext";
import { patchErrorMessage } from "../../../utils/windowsPatching";

export const useClientActions = () => {
	const { hasPermission } = useAuth();
	return {
		canPatch: hasPermission("can_manage_patching"),
		canReboot: hasPermission("can_reboot_hosts"),
	};
};

const SECOND_APPROVAL = "This host needs a second approval from your provider.";
const ACCESS_CHANGED =
	"Your access has changed. Load the page again to see what you can do.";

export const REBOOT_BLOCKED = {
	reboots_disabled: "Reboots are turned off. Ask your provider about it.",
	policy_forbids:
		"This host does not allow PatchMon to reboot it. Ask your provider about it.",
	agent_update_required:
		"The PatchMon agent on this host is too old to reboot it. Ask your provider to update it.",
	offline:
		"This host is not connected, so it cannot be rebooted now. Try again once it is back.",
	no_permission: "Your account may not reboot hosts.",
};

export const REFUSALS = {
	not_your_run: "Your provider started this run, so only they can change it.",
	staff_approval_required: SECOND_APPROVAL,
	approver_is_requester: SECOND_APPROVAL,
	window_closed:
		"The time for this run has passed, so it can no longer start. Start a new one.",
	window_ends_first:
		"This would start after the maintenance window of this host has ended. Ask your provider about it.",
	approval_rule_changed:
		"The approval rules for this host have just changed. Try again.",
	manual_start_unset:
		"No start time is set for patch runs on this host. Ask your provider to set one.",
	access_changed: ACCESS_CHANGED,
	no_permission: ACCESS_CHANGED,
	reboot_permission_required: REBOOT_BLOCKED.no_permission,
	reboots_disabled: REBOOT_BLOCKED.reboots_disabled,
	reboot_not_permitted: REBOOT_BLOCKED.policy_forbids,
	agent_update_required: REBOOT_BLOCKED.agent_update_required,
};

const BY_STATUS = {
	402: "PatchMon cannot do this on this host at the moment. Ask your provider about it.",
	403: ACCESS_CHANGED,
	404: "This is no longer there. Load the page again.",
};

export const NO_START_TIME_OFFER =
	"No start time is set for patch runs on this host. You can start this run now, or ask your provider to set a time.";

export const refusalText = (error, fallback) => {
	const { status, data } = error.response ?? {};
	if (Object.hasOwn(REFUSALS, data?.code ?? "")) return REFUSALS[data.code];
	if (BY_STATUS[status]) return BY_STATUS[status];
	return status >= 400 && status < 500
		? patchErrorMessage(error, fallback)
		: `${fallback}. Try again in a moment.`;
};

export const approvalRefusal = (approval) => {
	if (approval?.can_approve === true) return null;
	return (
		REFUSALS[approval?.reason] ||
		"PatchMon could not check who may approve this run. Try again in a moment."
	);
};

export const isAccessLost = (error) => {
	const { status, data } = error?.response ?? {};
	return data?.code === "access_changed" || (status === 403 && !data?.code);
};

export const useClientAction = ({ run, onDone, onRefused }) => {
	const queryClient = useQueryClient();
	return useMutation({
		mutationFn: run,
		onSuccess: onDone,
		onError: onRefused,
		onSettled: () => {
			for (const key of [
				"host",
				"hosts",
				"patching-run",
				"patching-runs",
				"patching-dashboard",
			]) {
				queryClient.invalidateQueries({ queryKey: [key] });
			}
		},
	});
};
