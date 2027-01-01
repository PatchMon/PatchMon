import { useState } from "react";
import RebootHostsModal from "../../components/reboot/RebootHostsModal";
import { useAuth } from "../../contexts/AuthContext";
import { useClientMode } from "../msp/useClientMode";
import PatchActionWizard from "./PatchActionWizard";
import PatchHostsDialog from "./PatchHostsDialog";
import PatchLimitDialog from "./PatchLimitDialog";
import PatchNextDialog from "./PatchNextDialog";
import { MAX_RUN_HOSTS, usePatchTargets } from "./patchTarget";

export const useVulnActions = () => {
	const auth = useAuth();
	const clientMode = useClientMode();
	const [target, setTarget] = useState(null);
	const [rebootHosts, setRebootHosts] = useState([]);
	const { patchRows, patchPackages, patchCve, isPending } =
		usePatchTargets(setTarget);
	const canPatch = !clientMode && Boolean(auth.canManagePatching?.());
	const canReboot = !clientMode && Boolean(auth.canRebootHosts?.());

	return {
		canPatch,
		canReboot,
		patch: patchRows,
		patchPackages,
		patchCve,
		patching: isPending,
		reboot: (row) =>
			setRebootHosts(
				row.hosts.map((h) => ({ id: h.id, friendly_name: h.hostname })),
			),
		dialogs: (
			<>
				{target?.asNext ? (
					<PatchNextDialog
						target={target}
						onClose={() => setTarget(null)}
						onPatch={setTarget}
					/>
				) : target?.tooMany?.length > 0 ? (
					<PatchLimitDialog
						target={target}
						onClose={() => setTarget(null)}
						onPatch={setTarget}
					/>
				) : target?.presetHosts.length > MAX_RUN_HOSTS ? (
					<PatchHostsDialog
						target={target}
						onClose={() => setTarget(null)}
						onPatch={setTarget}
					/>
				) : (
					<PatchActionWizard
						target={target}
						onClose={() => setTarget((now) => (now?.asNext ? now : null))}
						onNext={(next) => setTarget({ ...next, asNext: true })}
					/>
				)}
				<RebootHostsModal
					isOpen={rebootHosts.length > 0}
					onClose={() => setRebootHosts([])}
					hosts={rebootHosts}
					canReboot={canReboot}
				/>
			</>
		),
	};
};
