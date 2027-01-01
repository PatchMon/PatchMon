import { useQueryClient } from "@tanstack/react-query";
import { useNavigate } from "react-router-dom";
import PatchWizard from "../../components/PatchWizard";
import { useToast } from "../../contexts/ToastContext";
import { patchRunsToast } from "../../utils/patchingApi";
import { invalidateVulnData } from "./vulnApi";

const PatchActionWizard = ({ target, onClose, onNext }) => {
	const queryClient = useQueryClient();
	const navigate = useNavigate();
	const toast = useToast();
	if (!target) return null;

	const onSuccess = (mode, info) => {
		onClose();
		queryClient.invalidateQueries({ queryKey: ["patching-dashboard"] });
		queryClient.invalidateQueries({ queryKey: ["patching-runs"] });
		invalidateVulnData(queryClient);
		const runs = info?.runs || [];
		const { next } = target;
		const goOn = Boolean(next);
		if (goOn) {
			const done = new Set(runs.map((r) => r.hostId));
			onNext({
				...next,
				leftOut: target.leftOut,
				notDone: info?.deferred
					? target.presetHosts.filter((h) => !done.has(h.id))
					: [],
			});
		}
		if (mode === "approval") {
			toast.success(
				runs.length === 1
					? "Submitted 1 run for approval"
					: `Submitted ${runs.length} runs for approval`,
			);
			if (!info?.deferred && !goOn) navigate("/patching?tab=runs");
			return;
		}
		if (info?.deferred) return;
		if (runs.some((r) => r.awaitingApproval)) {
			const t = patchRunsToast(runs);
			toast[t.type](t.message);
		}
		if (goOn) return;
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
			patchType={target.patchAll ? "patch_all" : "patch_package"}
			packageNames={target.packageNames}
			packagesByHost={target.packagesByHost}
			presetHosts={target.presetHosts}
			lockHosts
			lockPackages
			onSuccess={onSuccess}
		/>
	);
};

export default PatchActionWizard;
