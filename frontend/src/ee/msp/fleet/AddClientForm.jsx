import { Building2 } from "lucide-react";
import { useState } from "react";
import CodeConsent from "./CodeConsent";
import ConfirmsItselfToggle from "./ConfirmsItselfToggle";
import FleetDialog, { CancelButton, SubmitButton } from "./FleetDialog";
import FleetNotice from "./FleetNotice";
import { fleetAPI } from "./fleetApi";
import { errorCode } from "./fleetText";
import NameField, { NAME_ERRORS } from "./NameField";
import ProvideLicenceToggle from "./ProvideLicenceToggle";
import { canProvide, issueErrorText, provideField } from "./providedText";
import { useFleetSave } from "./useFleetSave";

const AddClientForm = ({ family, onClose, onBack, onIssued }) => {
	const [name, setName] = useState("");
	const [provide, setProvide] = useState(true);
	const [confirmsItself, setConfirmsItself] = useState(false);
	const [empty, setEmpty] = useState(false);
	const withLicence = provide && canProvide(family);
	const save = useFleetSave(fleetAPI.create, { onSuccess: onIssued });
	const failure =
		save.error &&
		issueErrorText(save.error, family, "Could not add the client.");
	const nameFailed = NAME_ERRORS.includes(errorCode(save.error));

	const close = () => {
		if (!save.isPending) onClose();
	};
	const submit = () => {
		if (save.isPending) return;
		setEmpty(!name.trim());
		if (name.trim()) {
			save.mutate({
				name: name.trim(),
				confirms_itself: confirmsItself,
				...provideField(family, provide),
			});
		}
	};
	const change = (value) => {
		setName(value);
		setEmpty(false);
		if (nameFailed) save.reset();
	};

	return (
		<FleetDialog
			title="Add client"
			icon={Building2}
			onClose={close}
			onSubmit={submit}
			footer={
				<>
					<CancelButton onClick={() => !save.isPending && onBack()}>
						Back
					</CancelButton>
					<SubmitButton pending={save.isPending}>Create join code</SubmitButton>
				</>
			}
		>
			<NameField
				value={name}
				hint="For your own team."
				onChange={change}
				error={empty ? "Enter a name." : nameFailed && failure}
			/>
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
			{failure && !nameFailed && (
				<FleetNotice tone="danger" role="alert">
					{failure}
				</FleetNotice>
			)}
			<CodeConsent />
		</FleetDialog>
	);
};

export default AddClientForm;
