import { Building2 } from "lucide-react";
import { useState } from "react";
import ConfirmsItselfToggle from "./ConfirmsItselfToggle";
import FleetDialog, { CancelButton, SubmitButton } from "./FleetDialog";
import FleetNotice from "./FleetNotice";
import { fleetAPI } from "./fleetApi";
import { clientErrorText, errorCode } from "./fleetText";
import NameField, { NAME_ERRORS } from "./NameField";
import { useFleetSave } from "./useFleetSave";

const AddClientForm = ({ onClose, onBack, onIssued }) => {
	const [name, setName] = useState("");
	const [confirmsItself, setConfirmsItself] = useState(false);
	const [empty, setEmpty] = useState(false);
	const save = useFleetSave(fleetAPI.create, { onSuccess: onIssued });
	const failure =
		save.error && clientErrorText(save.error, "Could not add the client.");
	const nameFailed = NAME_ERRORS.includes(errorCode(save.error));

	const close = () => {
		if (!save.isPending) onClose();
	};
	const submit = () => {
		if (save.isPending) return;
		setEmpty(!name.trim());
		if (name.trim()) {
			save.mutate({ name: name.trim(), confirms_itself: confirmsItself });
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
			<ConfirmsItselfToggle
				checked={confirmsItself}
				onChange={setConfirmsItself}
			/>
			{failure && !nameFailed && (
				<FleetNotice tone="danger" role="alert">
					{failure}
				</FleetNotice>
			)}
			<p className="text-sm text-secondary-700 dark:text-secondary-200">
				Create the code only if your client has agreed to connect its server and
				knows what is shared.
			</p>
		</FleetDialog>
	);
};

export default AddClientForm;
