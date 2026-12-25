import { KeyRound } from "lucide-react";
import { useState } from "react";
import CodeConsent from "./CodeConsent";
import ConfirmsItselfToggle from "./ConfirmsItselfToggle";
import FleetDialog, { CancelButton, SubmitButton } from "./FleetDialog";
import FleetNotice from "./FleetNotice";
import { fleetAPI } from "./fleetApi";
import { clientErrorText, memberPlace } from "./fleetText";
import JoinCodeDialog from "./JoinCodeDialog";
import { useFleetSave } from "./useFleetSave";

const NewCodeDialog = ({ client, onClose }) => {
	const [confirmsItself, setConfirmsItself] = useState(false);
	const [issued, setIssued] = useState(null);
	const save = useFleetSave((data) => fleetAPI.newCode(client.id, data), {
		onSuccess: setIssued,
	});

	if (issued) return <JoinCodeDialog issued={issued} onClose={onClose} />;

	const close = () => {
		if (!save.isPending) onClose();
	};

	return (
		<FleetDialog
			title={`New code for ${client.name}`}
			icon={KeyRound}
			onClose={close}
			onSubmit={() =>
				!save.isPending && save.mutate({ confirms_itself: confirmsItself })
			}
			footer={
				<>
					<CancelButton onClick={close} />
					<SubmitButton pending={save.isPending}>Create join code</SubmitButton>
				</>
			}
		>
			<p className="text-sm text-secondary-700 [overflow-wrap:anywhere] dark:text-secondary-200">
				{client.member
					? `The current server at ${memberPlace(client.member)} stays in your fleet until the new code is used. Its membership then ends and the new server takes its place.`
					: `The server that uses the code joins as ${client.name}.`}
			</p>
			{client.code && (
				<p className="text-sm text-secondary-700 dark:text-secondary-200">
					The code that is open now stops working.
				</p>
			)}
			<ConfirmsItselfToggle
				checked={confirmsItself}
				onChange={setConfirmsItself}
			/>
			{save.error && (
				<FleetNotice tone="danger" role="alert">
					{clientErrorText(save.error, "Could not create a code.")}
				</FleetNotice>
			)}
			<CodeConsent />
		</FleetDialog>
	);
};

export default NewCodeDialog;
