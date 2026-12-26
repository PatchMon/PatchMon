import { KeyRound } from "lucide-react";
import { useState } from "react";
import CodeConsent from "./CodeConsent";
import ConfirmsItselfToggle from "./ConfirmsItselfToggle";
import FleetDialog, { CancelButton, SubmitButton } from "./FleetDialog";
import FleetNotice from "./FleetNotice";
import { fleetAPI } from "./fleetApi";
import { memberPlace } from "./fleetText";
import JoinCodeDialog from "./JoinCodeDialog";
import ProvideLicenceToggle from "./ProvideLicenceToggle";
import {
	canProvide,
	holdsLicence,
	issueErrorText,
	provideField,
} from "./providedText";
import { useFleetSave } from "./useFleetSave";

const NewCodeDialog = ({ client, family, onClose }) => {
	const [provide, setProvide] = useState(client.provide_licence === true);
	const [confirmsItself, setConfirmsItself] = useState(false);
	const [issued, setIssued] = useState(null);
	const withLicence = provide && canProvide(family);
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
				!save.isPending &&
				save.mutate({
					confirms_itself: confirmsItself,
					...provideField(family, provide),
				})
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
					? `The current server at ${memberPlace(client.member)} stays in your fleet until the new code is used. Its membership then ends and the new server takes its place.${holdsLicence(client) ? " Its licence from you ends then as well." : ""}`
					: `The server that uses the code joins as ${client.name}.`}
			</p>
			{client.code && (
				<p className="text-sm text-secondary-700 dark:text-secondary-200">
					The code that is open now stops working.
				</p>
			)}
			<ProvideLicenceToggle
				checked={provide}
				onChange={setProvide}
				family={family}
			/>
			<ConfirmsItselfToggle
				withLicence={withLicence}
				checked={confirmsItself}
				onChange={setConfirmsItself}
			/>
			{save.error && (
				<FleetNotice tone="danger" role="alert">
					{issueErrorText(save.error, family, "Could not create a code.")}
				</FleetNotice>
			)}
			<CodeConsent />
		</FleetDialog>
	);
};

export default NewCodeDialog;
