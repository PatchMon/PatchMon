import { Ban } from "lucide-react";
import { useId, useState } from "react";
import { DECLINE_REASON_MAX } from "../../../components/patching/DeclineRunModal";
import { useToast } from "../../../contexts/ToastContext";
import { patchingAPI } from "../../../utils/patchingApi";
import { runHostName } from "../../../utils/runOutcome";
import FleetDialog, { CancelButton, SubmitButton } from "../fleet/FleetDialog";
import ClientRefusal from "./ClientRefusal";
import { useClientAction } from "./clientActions";

const ClientDeclineDialog = ({ run, onClose, onRefused }) => {
	const reasonId = useId();
	const helpId = useId();
	const toast = useToast();
	const [reason, setReason] = useState("");
	const trimmed = reason.trim();
	const decline = useClientAction({
		run: () => patchingAPI.declineRun(run.id, trimmed),
		onDone: () => {
			toast.success("Run declined");
			onClose();
		},
		onRefused,
	});

	return (
		<FleetDialog
			title="Decline this run"
			icon={Ban}
			onClose={onClose}
			onSubmit={() => trimmed && !decline.isPending && decline.mutate()}
			footer={
				<>
					<CancelButton onClick={onClose} />
					<SubmitButton pending={decline.isPending} disabled={!trimmed}>
						Decline run
					</SubmitButton>
				</>
			}
		>
			<p className="text-sm text-secondary-700 dark:text-secondary-200">
				{runHostName(run)} will not be patched by this run.
			</p>
			<div>
				<label htmlFor={reasonId} className="label mb-1">
					Reason
				</label>
				<textarea
					id={reasonId}
					rows={3}
					required
					maxLength={DECLINE_REASON_MAX}
					value={reason}
					onChange={(e) => setReason(e.target.value)}
					aria-describedby={helpId}
					className="input w-full resize-y"
				/>
				<p
					id={helpId}
					className="mt-1 text-xs text-secondary-600 dark:text-secondary-300"
				>
					Required. Your provider can see it.
				</p>
			</div>
			<ClientRefusal
				error={decline.error}
				fallback="Could not decline the run"
			/>
		</FleetDialog>
	);
};

export default ClientDeclineDialog;
