import { useQuery } from "@tanstack/react-query";
import { UserCog } from "lucide-react";
import { useId, useState } from "react";
import {
	Field,
	fieldProps,
	ModalShell,
} from "../../../components/settings/UsersTab";
import { mspAPI, mspClientsQuery, mspClientUsersQuery } from "../mspApi";
import ClientRoleField from "./ClientRoleField";
import FormButtons from "./FormButtons";
import FormError from "./FormError";
import MakeStaffModal from "./MakeStaffModal";
import { mspErrorText, useMspSave } from "./useMspSave";

const EditClientUserModal = ({ user, onClose, onAccountDetails }) => {
	const clientFieldId = useId();
	const { data } = useQuery(mspClientsQuery);
	const { data: clientUsers } = useQuery(mspClientUsersQuery);
	const current = clientUsers?.find((entry) => entry.user_id === user.id);
	const clients =
		data?.clients ??
		(current ? [{ id: current.client_id, name: current.client_name }] : []);
	const [chosen, setChosen] = useState({});
	const [toStaff, setToStaff] = useState(false);
	const [submitted, setSubmitted] = useState(false);
	const clientId = chosen.clientId ?? current?.client_id ?? "";
	const role = chosen.role ?? current?.role ?? "";
	const save = useMspSave({
		save: () => mspAPI.setClientUser(user.id, { client_id: clientId, role }),
		done: `${user.username} saved`,
		onSaved: onClose,
	});

	if (toStaff) return <MakeStaffModal user={user} onClose={onClose} />;

	const clientError = submitted && !clientId ? "Choose a client" : "";
	const roleError = submitted && !role ? "Choose a role" : "";

	const submit = (event) => {
		event.preventDefault();
		setSubmitted(true);
		if (clientId && role && !save.isPending) save.mutate();
	};

	return (
		<ModalShell
			title={`Edit ${user.username}`}
			icon={UserCog}
			onClose={onClose}
			onSubmit={submit}
			footer={
				<FormButtons
					onClose={onClose}
					saving={save.isPending}
					label="Save changes"
				/>
			}
		>
			<Field id={clientFieldId} label="Client" required error={clientError}>
				<select
					{...fieldProps(clientFieldId, clientError)}
					value={clientId}
					onChange={(e) =>
						setChosen((prev) => ({ ...prev, clientId: e.target.value }))
					}
				>
					<option value="">Choose a client</option>
					{clients.map((client) => (
						<option key={client.id} value={client.id}>
							{client.name}
						</option>
					))}
				</select>
			</Field>
			<ClientRoleField
				value={role}
				onChange={(next) => setChosen((prev) => ({ ...prev, role: next }))}
				error={roleError}
			/>
			<div className="flex flex-wrap gap-2 border-t border-secondary-200 pt-4 dark:border-secondary-600">
				{onAccountDetails && (
					<button
						type="button"
						onClick={() => onAccountDetails(user)}
						className="btn-outline min-h-[44px] md:min-h-0"
					>
						Name, email and status
					</button>
				)}
				<button
					type="button"
					onClick={() => setToStaff(true)}
					className="btn-outline min-h-[44px] md:min-h-0"
				>
					Turn into a staff user
				</button>
			</div>
			<FormError>
				{save.error && mspErrorText(save.error, "Could not save the user")}
			</FormError>
		</ModalShell>
	);
};

export default EditClientUserModal;
