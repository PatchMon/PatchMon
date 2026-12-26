import { Power, Wrench } from "lucide-react";
import { useState } from "react";
import { HeaderIconButton } from "../../../components/layout/PageHeader";
import Tooltip from "../../../components/ui/Tooltip";
import { isReadOnlyHost } from "../../../utils/hostStatus";
import ClientPatchDialog from "./ClientPatchDialog";
import ClientRebootDialog from "./ClientRebootDialog";
import { useClientActions } from "./clientActions";

const patchBlock = (host, connected) => {
	if (host.stats?.outdated_packages === 0) return "Every package is up to date";
	return connected ? null : "This host is not connected";
};

const ClientHostActions = ({ host, connected }) => {
	const { canPatch, canReboot } = useClientActions();
	const [open, setOpen] = useState(null);
	const close = () => setOpen(null);
	if (isReadOnlyHost(host)) return null;
	const blocked = patchBlock(host, connected);

	return (
		<>
			{canPatch && (
				<Tooltip
					content={blocked || "Install updates on this host"}
					side="bottom"
				>
					<button
						type="button"
						onClick={() => setOpen("patch")}
						disabled={Boolean(blocked)}
						aria-label={blocked ? `Patch (${blocked})` : "Patch"}
						className="btn-outline h-[38px] min-h-[44px] min-w-[44px] gap-2 px-0 disabled:cursor-not-allowed disabled:opacity-50 sm:px-3 md:min-h-0 md:min-w-0"
					>
						<Wrench className="h-4 w-4" aria-hidden="true" />
						<span className="hidden sm:inline">Patch</span>
					</button>
				</Tooltip>
			)}
			{canReboot && (
				<HeaderIconButton
					icon={Power}
					label="Reboot host"
					onClick={() => setOpen("reboot")}
				/>
			)}
			{open === "patch" && (
				<ClientPatchDialog host={host} canReboot={canReboot} onClose={close} />
			)}
			{open === "reboot" && (
				<ClientRebootDialog host={host} connected={connected} onClose={close} />
			)}
		</>
	);
};

export default ClientHostActions;
