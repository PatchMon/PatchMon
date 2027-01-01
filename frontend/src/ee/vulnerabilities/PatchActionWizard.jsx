import { useQueryClient } from "@tanstack/react-query";
import { useNavigate } from "react-router-dom";
import PatchWizard from "../../components/PatchWizard";
import { useToast } from "../../contexts/ToastContext";
import { patchRunsToast } from "../../utils/patchingApi";
import { invalidateVulnData } from "./vulnApi";
import { actionPackageNames, actionPatchHosts } from "./vulnUtils";

const PatchActionWizard = ({ target, onClose }) => {
	const queryClient = useQueryClient();
	const navigate = useNavigate();
	const toast = useToast();
	if (!target) return null;

	const packageNames = target.packageNames || actionPackageNames(target);
	const presetHosts = target.presetHosts || actionPatchHosts(target);

	const onSuccess = (mode, info) => {
		onClose();
		queryClient.invalidateQueries({ queryKey: ["patching-dashboard"] });
		queryClient.invalidateQueries({ queryKey: ["patching-runs"] });
		invalidateVulnData(queryClient);
		const runs = info?.runs || [];
		if (mode === "approval") {
			toast.success(
				runs.length === 1
					? "Submitted 1 run for approval"
					: `Submitted ${runs.length} runs for approval`,
			);
			if (!info?.deferred) navigate("/patching?tab=runs");
			return;
		}
		if (info?.deferred) return;
		if (runs.some((r) => r.awaitingApproval)) {
			const t = patchRunsToast(runs);
			toast[t.type](t.message);
		}
		const immediate = runs.filter((r) => r.immediate);
		if (mode === "patch" && immediate.length === 1) {
			navigate(`/patching/runs/${immediate[0].runId}`);
		} else {
			navigate("/patching?tab=runs");
		}
	};

	return (
		<PatchWizard
			isOpen
			onClose={onClose}
			mode="trigger"
			patchType="patch_package"
			packageNames={packageNames}
			packagesByHost={target.packagesByHost}
			{...(presetHosts.length > 0
				? { lockHosts: true, presetHosts, lockPackages: true }
				: {})}
			onSuccess={onSuccess}
		/>
	);
};

export default PatchActionWizard;
