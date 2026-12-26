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
import LoginsState from "./LoginsState";
import MakeStaffModal from "./MakeStaffModal";
import MayActField from "./MayActField";
import { mspErrorText, useMspSave } from "./useMspSave";

const EditClientUserModal = ({ user, onClose, onAccountDetails }) => {
	const clientFieldId = useId();
	const { data } = useQuery(mspClientsQuery);
	const { data: clientUsers } = useQuery(mspClientUsersQuery);
	const current = clientUsers?.find((entry) => entry.user_id === user.id);
	const assigned = Boolean(current?.client_id);
	const clients =
		data?.clients ??
		(assigned ? [{ id: current.client_id, name: current.client_name }] : []);
	const [chosen, setChosen] = useState({});
	const [toStaff, setToStaff] = useState(false);
	const [submitted, setSubmitted] = useState(false);
	const clientId = chosen.clientId ?? current?.client_id ?? "";
	const role = chosen.role ?? current?.role ?? "";
	const savedMayAct = current?.may_act === true;
	const mayAct = chosen.mayAct ?? savedMayAct;
	const save = useMspSave({
		save: () =>
			mspAPI.setClientUser(user.id, {
				client_id: clientId,
				role,
				...(mayAct !== savedMayAct && { may_act: mayAct }),
			}),
		done: assigned ? `${user.username} saved` : `${user.username} assigned`,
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
			title={
				assigned
					? `Edit ${user.username}`
					: `Assign ${user.username} to a client`
			}
			icon={UserCog}
			onClose={onClose}
			onSubmit={submit}
			footer={
				<FormButtons
					onClose={onClose}
					saving={save.isPending}
					label={assigned ? "Save changes" : "Assign"}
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
				mayAct={mayAct}
				onChange={(next) => setChosen((prev) => ({ ...prev, role: next }))}
				error={roleError}
			/>
			<MayActField
				checked={mayAct}
				onChange={(next) => setChosen((prev) => ({ ...prev, mayAct: next }))}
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
					Make staff
				</button>
			</div>
			<FormError>
				{save.error &&
					!save.error.response?.data?.logins &&
					mspErrorText(save.error, "Could not save the user")}
			</FormError>
			<LoginsState logins={save.error?.response?.data?.logins} />
		</ModalShell>
	);
};

export default EditClientUserModal;
