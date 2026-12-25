import { useQuery } from "@tanstack/react-query";
import { UserCog } from "lucide-react";
import { useId, useState } from "react";
import {
	Field,
	fieldProps,
	ModalShell,
} from "../../../components/settings/UsersTab";
import { permissionsAPI } from "../../../utils/api";
import { humaniseIdentifier } from "../../../utils/humanise";
import { mspAPI } from "../mspApi";
import FormButtons from "./FormButtons";
import FormError from "./FormError";
import { mspErrorText, useMspSave } from "./useMspSave";

const MakeStaffModal = ({ user, onClose }) => {
	const id = useId();
	const [role, setRole] = useState("");
	const [submitted, setSubmitted] = useState(false);
	const { data } = useQuery({
		queryKey: ["rolePermissions"],
		queryFn: () => permissionsAPI.getRoles().then((res) => res.data),
	});
	const save = useMspSave({
		save: () => mspAPI.makeStaff(user.id, role),
		done: `${user.username} is now a staff user`,
		onSaved: onClose,
	});
	const error = submitted && !role ? "Choose a role" : "";

	const submit = (event) => {
		event.preventDefault();
		setSubmitted(true);
		if (role && !save.isPending) save.mutate();
	};

	return (
		<ModalShell
			title={`Turn ${user.username} into a staff user`}
			icon={UserCog}
			onClose={onClose}
			onSubmit={submit}
			footer={
				<FormButtons
					onClose={onClose}
					saving={save.isPending}
					label="Turn into staff"
				/>
			}
		>
			<p className="text-sm text-secondary-600 dark:text-secondary-300">
				Staff users are not limited to one client: the role decides what they
				see and do on every host. The user is signed out everywhere.
			</p>
			<Field id={id} label="Staff role" required error={error}>
				<select
					{...fieldProps(id, error)}
					value={role}
					onChange={(e) => setRole(e.target.value)}
				>
					<option value="">Choose a role</option>
					{(data ?? []).map((option) => (
						<option key={option.role} value={option.role}>
							{humaniseIdentifier(option.role)}
						</option>
					))}
				</select>
			</Field>
			<FormError>
				{save.error && mspErrorText(save.error, "Could not change the user")}
			</FormError>
		</ModalShell>
	);
};

export default MakeStaffModal;
