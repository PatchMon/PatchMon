import { useQuery } from "@tanstack/react-query";
import { UserCog } from "lucide-react";
import { useState } from "react";
import LoadError from "../../../components/LoadError";
import { ModalShell } from "../../../components/settings/UsersTab";
import { isUnknown } from "../../../utils/loadErrors";
import { isClientUser } from "../clientUser";
import { mspAPI, mspClientsQuery, mspClientUsersQuery } from "../mspApi";
import ClientField, { NoClientYet } from "./ClientField";
import ClientRoleField from "./ClientRoleField";
import FormButtons from "./FormButtons";
import FormError from "./FormError";
import LoginsState from "./LoginsState";
import MakeStaffModal from "./MakeStaffModal";
import MayActField from "./MayActField";
import { mspErrorText, useMspSave } from "./useMspSave";

const wordsFor = (username, internal, assigned) => {
	if (internal) {
		return {
			title: `Make ${username} external`,
			button: "Make external",
			done: `${username} is now external`,
		};
	}
	return assigned
		? {
				title: `Edit ${username}`,
				button: "Save changes",
				done: `${username} saved`,
			}
		: {
				title: `Assign ${username} to a client`,
				button: "Assign",
				done: `${username} assigned`,
			};
};

const EditClientUserModal = ({ user, onClose, onAccountDetails }) => {
	const internal = !isClientUser(user);
	const clientsQuery = useQuery(mspClientsQuery);
	const { data } = clientsQuery;
	const peopleQuery = useQuery(mspClientUsersQuery);
	const clientUsers = peopleQuery.data;
	const unknown = isUnknown(peopleQuery);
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
	const words = wordsFor(user.username, internal, assigned);
	const noClient = data?.clients?.length === 0;
	const save = useMspSave({
		save: () =>
			mspAPI.setClientUser(user.id, {
				client_id: clientId,
				role,
				...(mayAct !== savedMayAct && { may_act: mayAct }),
			}),
		done: words.done,
		onSaved: onClose,
	});

	if (toStaff) return <MakeStaffModal user={user} onClose={onClose} />;

	const clientError = submitted && !clientId ? "Choose a client" : "";
	const roleError = submitted && !role ? "Choose a role" : "";
	const choose = (key) => (value) =>
		setChosen((previous) => ({ ...previous, [key]: value }));

	const submit = (event) => {
		event.preventDefault();
		if (noClient || unknown) return;
		setSubmitted(true);
		if (clientId && role && !save.isPending) save.mutate();
	};

	return (
		<ModalShell
			title={words.title}
			icon={UserCog}
			onClose={onClose}
			onSubmit={submit}
			footer={
				<FormButtons
					onClose={onClose}
					saving={save.isPending}
					disabled={noClient || unknown}
					label={words.button}
				/>
			}
		>
			{internal && (
				<p className="text-sm text-secondary-600 dark:text-secondary-300">
					The user is signed out everywhere and loses their remembered devices,
					calendar feeds and AI assistant connections. The role below replaces
					their current one.
				</p>
			)}
			<LoadError
				query={[clientsQuery, peopleQuery]}
				what="the clients and what this user has now"
				compact
			/>
			{noClient ? (
				<NoClientYet />
			) : (
				<>
					<ClientField
						clients={clients}
						value={clientId}
						onChange={choose("clientId")}
						error={clientError}
					/>
					<ClientRoleField
						value={role}
						mayAct={mayAct}
						onChange={choose("role")}
						error={roleError}
					/>
					<MayActField checked={mayAct} onChange={choose("mayAct")} />
				</>
			)}
			{!internal && (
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
						Make internal
					</button>
				</div>
			)}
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
