import { Edit2 } from "lucide-react";
import { useState } from "react";
import FleetDialog, { CancelButton, SubmitButton } from "./FleetDialog";
import { fleetAPI } from "./fleetApi";
import { clientErrorText } from "./fleetText";
import NameField from "./NameField";
import { useFleetSave } from "./useFleetSave";

const RenameClientDialog = ({ client, onClose }) => {
	const [name, setName] = useState(client.name);
	const [empty, setEmpty] = useState(false);
	const save = useFleetSave((next) => fleetAPI.rename(client.id, next), {
		onSuccess: onClose,
	});

	const close = () => {
		if (!save.isPending) onClose();
	};
	const submit = () => {
		const next = name.trim();
		if (save.isPending) return;
		setEmpty(!next);
		if (next === client.name) onClose();
		else if (next) save.mutate(next);
	};
	const change = (value) => {
		setName(value);
		setEmpty(false);
		if (save.error) save.reset();
	};

	return (
		<FleetDialog
			title="Rename client"
			icon={Edit2}
			onClose={close}
			onSubmit={submit}
			footer={
				<>
					<CancelButton onClick={close} />
					<SubmitButton pending={save.isPending}>Save name</SubmitButton>
				</>
			}
		>
			<NameField
				value={name}
				onChange={change}
				error={
					empty
						? "Enter a name."
						: save.error &&
							clientErrorText(save.error, "Could not save the name.")
				}
			/>
		</FleetDialog>
	);
};

export default RenameClientDialog;
