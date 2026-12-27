import { useQuery } from "@tanstack/react-query";
import { useId } from "react";
import LoadError from "../../../components/LoadError";
import { Field, fieldProps } from "../../../components/settings/UsersTab";
import { permissionsAPI } from "../../../utils/api";
import { humaniseIdentifier } from "../../../utils/humanise";
import { clientRoles, roleEffect } from "./clientRoles";
import { MAY_ACT_LABEL } from "./MayActField";

const Effect = ({ role, mayAct }) => {
	const { works, switchedOff, ignored } = roleEffect(role, mayAct);
	return (
		<div className="mt-2 flex flex-col gap-1 text-xs text-secondary-600 dark:text-secondary-300">
			<p>
				{works.length > 0
					? `Works for external users: ${works.join(", ")}.`
					: "Nothing in this role works for external users, so they would see no hosts."}
			</p>
			{switchedOff.length > 0 && (
				<p>
					Only with "{MAY_ACT_LABEL}" on: {switchedOff.join(", ")}.
				</p>
			)}
			{ignored.length > 0 && (
				<p>
					Has no effect for external users in this version: {ignored.join(", ")}
					.
				</p>
			)}
		</div>
	);
};

const ClientRoleField = ({ value, mayAct, onChange, error }) => {
	const id = useId();
	const rolesQuery = useQuery({
		queryKey: ["rolePermissions"],
		queryFn: () => permissionsAPI.getRoles().then((res) => res.data),
	});
	const roles = clientRoles(rolesQuery.data);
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
			<LoadError query={rolesQuery} what="the roles" compact />
			{selected && <Effect role={selected} mayAct={mayAct} />}
		</div>
	);
};

export default ClientRoleField;
