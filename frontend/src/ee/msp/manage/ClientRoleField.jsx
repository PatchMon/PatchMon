import { useQuery } from "@tanstack/react-query";
import { useId } from "react";
import { Field, fieldProps } from "../../../components/settings/UsersTab";
import { permissionsAPI } from "../../../utils/api";
import { humaniseIdentifier } from "../../../utils/humanise";
import { clientRoles, roleEffect } from "./clientRoles";

const Effect = ({ role }) => {
	const { works, ignored } = roleEffect(role);
	return (
		<div className="mt-2 flex flex-col gap-1 text-xs text-secondary-600 dark:text-secondary-300">
			<p>
				{works.length > 0
					? `Works for client users: ${works.join(", ")}.`
					: "Nothing in this role works for client users, so they would see no hosts."}
			</p>
			{ignored.length > 0 && (
				<p>
					Has no effect for client users in this version: {ignored.join(", ")}.
				</p>
			)}
		</div>
	);
};

const ClientRoleField = ({ value, onChange, error }) => {
	const id = useId();
	const { data } = useQuery({
		queryKey: ["rolePermissions"],
		queryFn: () => permissionsAPI.getRoles().then((res) => res.data),
	});
	const roles = clientRoles(data);
	const selected = roles.find((role) => role.role === value);
	return (
		<div>
			<Field id={id} label="Role" required error={error}>
				<select
					{...fieldProps(id, error)}
					value={value}
					onChange={(e) => onChange(e.target.value)}
				>
					<option value="">Choose a role</option>
					{roles.map(({ role }) => (
						<option key={role} value={role}>
							{humaniseIdentifier(role)}
						</option>
					))}
				</select>
			</Field>
			{selected && <Effect role={selected} />}
		</div>
	);
};

export default ClientRoleField;
