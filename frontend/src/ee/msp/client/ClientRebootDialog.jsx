import { Power } from "lucide-react";
import { useId, useState } from "react";
import { useToast } from "../../../contexts/ToastContext";
import { proxmoxRebootWarning } from "../../../utils/proxmox";
import {
	MAX_REBOOT_REASON_LENGTH,
	REBOOT_DELAY_OPTIONS,
	rebootAPI,
	rebootAvailability,
} from "../../../utils/rebootApi";
import FleetDialog, { CancelButton, SubmitButton } from "../fleet/FleetDialog";
import FleetNotice from "../fleet/FleetNotice";
import ClientRefusal from "./ClientRefusal";
import { REBOOT_BLOCKED, useClientAction } from "./clientActions";
import { windowClosedText, windowEndText } from "./clientWindow";

const ClientRebootDialog = ({ host, connected, onClose }) => {
	const delayId = useId();
	const reasonId = useId();
	const toast = useToast();
	const [delay, setDelay] = useState(0);
	const [reason, setReason] = useState("");
	const name = host.friendly_name || host.hostname;
	const guests = proxmoxRebootWarning([host.os_type]);
	const state = rebootAvailability(host, { canReboot: true, connected });
	const reboot = useClientAction({
		run: () => rebootAPI.rebootHost(host.id, { delay_seconds: delay, reason }),
		onDone: () => {
			toast.success(`Reboot requested for ${name}`);
			onClose();
		},
	});

	const closed = windowClosedText(host);
	const ends = windowEndText(host);
	if (closed || !state.available) {
		return (
			<FleetDialog
				title={`Reboot ${name}`}
				icon={Power}
				onClose={onClose}
				footer={<CancelButton onClick={onClose}>Close</CancelButton>}
			>
				<FleetNotice tone="info">
					{closed ||
						REBOOT_BLOCKED[state.reason] ||
						"This host cannot be rebooted now. Ask your provider about it."}
				</FleetNotice>
			</FleetDialog>
		);
	}

	return (
		<FleetDialog
			title={`Reboot ${name}`}
			icon={Power}
			onClose={onClose}
			onSubmit={() => !reboot.isPending && reboot.mutate()}
			footer={
				<>
					<CancelButton onClick={onClose} />
					<SubmitButton pending={reboot.isPending}>Reboot</SubmitButton>
				</>
			}
		>
			<FleetNotice>
				<p>
					Services on this host stop until it has started again, and people who
					are signed in to it are cut off.
				</p>
				{guests && <p className="mt-1">{guests}</p>}
				{ends && <p className="mt-1">{ends}</p>}
			</FleetNotice>
			<div>
				<label htmlFor={delayId} className="label mb-1">
					When
				</label>
				<select
					id={delayId}
					value={delay}
					onChange={(e) => setDelay(Number(e.target.value))}
					className="input w-full min-h-[44px] md:min-h-0"
				>
					{REBOOT_DELAY_OPTIONS.map(({ value, label }) => (
						<option key={value} value={value}>
							{label}
						</option>
					))}
				</select>
				<p className="mt-1 text-xs text-secondary-600 dark:text-secondary-300">
					Only your provider can cancel a reboot once you have asked for it.
				</p>
			</div>
			<div>
				<label htmlFor={reasonId} className="label mb-1">
					Reason (optional)
				</label>
				<textarea
					id={reasonId}
					rows={2}
					maxLength={MAX_REBOOT_REASON_LENGTH}
					value={reason}
					onChange={(e) => setReason(e.target.value)}
					className="input w-full resize-y"
				/>
				<p className="mt-1 text-xs text-secondary-600 dark:text-secondary-300">
					Your provider can see it.
				</p>
			</div>
			<ClientRefusal
				error={reboot.error}
				fallback="Could not request the reboot"
			/>
		</FleetDialog>
	);
};

export default ClientRebootDialog;
