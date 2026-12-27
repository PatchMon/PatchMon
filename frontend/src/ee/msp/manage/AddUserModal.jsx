import { useQuery } from "@tanstack/react-query";
import { UserPlus } from "lucide-react";
import { useId, useRef, useState } from "react";
import ErrorPanel from "../../../components/ErrorPanel";
import LoadError from "../../../components/LoadError";
import {
	DEFAULT_PASSWORD_POLICY,
	Field,
	fieldProps,
	ModalShell,
	PasswordField,
	passwordRules,
	usePasswordPolicy,
	usernameError,
} from "../../../components/settings/UsersTab";
import { adminUsersAPI, permissionsAPI } from "../../../utils/api";
import { emailError } from "../../../utils/email";
import { humaniseIdentifier } from "../../../utils/humanise";
import { mspAPI, mspClientsQuery } from "../mspApi";
import { LoadingBlock } from "../vulnParts";
import AccessChoice from "./AccessChoice";
import ClientField, { NoClientYet } from "./ClientField";
import ClientRoleField from "./ClientRoleField";
import FormButtons from "./FormButtons";
import FormError from "./FormError";
import LoginsState from "./LoginsState";
import MayActField from "./MayActField";
import { mspErrorText, useMspSave } from "./useMspSave";
import { EXTERNAL, INTERNAL, loginsPossible } from "./userAccess";

const EMPTY = {
	username: "",
	email: "",
	password: "",
	first_name: "",
	last_name: "",
};
const ROLE_HINT = "Controls what this user can see and change.";

const trimmed = ({ password, ...rest }) => ({
	...Object.fromEntries(
		Object.entries(rest).map(([key, value]) => [key, value.trim()]),
	),
	password,
});

const TextField = ({ label, name, type = "text", form, onChange, error }) => {
	const id = useId();
	return (
		<Field id={id} label={label} required={error !== undefined} error={error}>
			<input
				{...fieldProps(id, error)}
				type={type}
				name={name}
				autoComplete="off"
				value={form[name]}
				onChange={onChange}
			/>
		</Field>
	);
};

const InternalRoleField = ({ value, onChange, error }) => {
	const id = useId();
	const rolesQuery = useQuery({
		queryKey: ["rolePermissions"],
		queryFn: () => permissionsAPI.getRoles().then((res) => res.data),
	});
	return (
		<Field id={id} label="Role" required error={error} hint={ROLE_HINT}>
			<select
				{...fieldProps(id, error, ROLE_HINT)}
				value={value}
				onChange={(event) => onChange(event.target.value)}
			>
				<option value="">Choose a role</option>
				{(rolesQuery.data ?? []).map(({ role }) => (
					<option key={role} value={role}>
						{humaniseIdentifier(role)}
					</option>
				))}
			</select>
			<LoadError query={rolesQuery} what="the roles" compact />
		</Field>
	);
};

const AddUserModal = ({
	clientId: chosenClient,
	onlyExternal = false,
	onClose,
}) => {
	const passwordId = useId();
	const focusRef = useRef(null);
	const start = chosenClient || onlyExternal ? EXTERNAL : "";
	const [kind, setKind] = useState(start);
	const [clientId, setClientId] = useState(chosenClient ?? "");
	const [form, setForm] = useState(EMPTY);
	const [roles, setRoles] = useState({});
	const [mayAct, setMayAct] = useState(false);
	const [submitted, setSubmitted] = useState(false);
	const { data: policy = DEFAULT_PASSWORD_POLICY } = usePasswordPolicy();
	const directory = useQuery(mspClientsQuery);
	const clients = directory.data?.clients ?? [];
	const logins = directory.data?.logins;
	const client = clients.find(({ id }) => id === clientId);
	const external = kind === EXTERNAL;
	const role = roles[kind] ?? "";
	const ready =
		kind === INTERNAL ||
		(external && clients.length > 0 && loginsPossible(logins));

	const save = useMspSave({
		save: () =>
			external
				? mspAPI.createClientUser(client.id, {
						...trimmed(form),
						role,
						...(mayAct && { may_act: true }),
					})
				: adminUsersAPI.create({ ...trimmed(form), role }),
		done: external
			? `User added to ${client?.name}`
			: `User "${form.username.trim()}" created`,
		onSaved: onClose,
	});
	const refusedLogins = save.error?.response?.data?.logins;

	const errors = {
		client: external && !client ? "Choose a client" : "",
		username: usernameError(form.username),
		email: form.email.trim()
			? emailError(form.email)
			: "Enter an email address",
		password: passwordRules(policy).every((rule) => rule.test(form.password))
			? ""
			: "The password does not meet the requirements below",
		role: role ? "" : "Choose a role",
	};
	const shown = (key) => (submitted ? errors[key] : "");

	const change = (event) => {
		const { name, value } = event.target;
		setForm((current) => ({ ...current, [name]: value }));
	};
	const chooseRole = (next) =>
		setRoles((current) => ({ ...current, [kind]: next }));

	const submit = (event) => {
		event.preventDefault();
		if (!ready) return;
		setSubmitted(true);
		if (Object.values(errors).some(Boolean) || save.isPending) return;
		save.mutate();
	};

	return (
		<ModalShell
			title={onlyExternal ? "Add external user" : "Add user"}
			icon={UserPlus}
			initialFocusRef={focusRef}
			onClose={onClose}
			onSubmit={submit}
			footer={
				<FormButtons
					onClose={onClose}
					saving={save.isPending}
					disabled={!ready}
					label="Add user"
				/>
			}
		>
			{!onlyExternal && (
				<AccessChoice
					value={kind}
					focusRef={focusRef}
					focusOn={start || INTERNAL}
					onChange={(next) => {
						setKind(next);
						setSubmitted(false);
						save.reset();
					}}
				/>
			)}

			{external && directory.isPending && <LoadingBlock />}
			{external && directory.error && !directory.data && (
				<ErrorPanel
					title="Could not load the clients"
					error={directory.error}
					onRetry={directory.refetch}
				/>
			)}
			{external && directory.data && (
				<>
					{!refusedLogins && (
						<LoginsState
							logins={logins}
							onCheck={directory.refetch}
							checking={directory.isFetching}
						/>
					)}
					{clients.length === 0 && loginsPossible(logins) && <NoClientYet />}
				</>
			)}

			{ready && (
				<>
					{external && (
						<>
							<p className="text-sm text-secondary-600 dark:text-secondary-300">
								Someone who already has an account does not need a new one. Edit
								their account in the list instead.
							</p>
							<ClientField
								clients={clients}
								value={client?.id ?? ""}
								onChange={setClientId}
								error={shown("client")}
							/>
						</>
					)}
					<TextField
						label="Username"
						name="username"
						form={form}
						onChange={change}
						error={shown("username")}
					/>
					<TextField
						label="Email"
						name="email"
						type="email"
						form={form}
						onChange={change}
						error={shown("email")}
					/>
					<div className="grid grid-cols-1 gap-4 sm:grid-cols-2">
						<TextField
							label="First name"
							name="first_name"
							form={form}
							onChange={change}
						/>
						<TextField
							label="Last name"
							name="last_name"
							form={form}
							onChange={change}
						/>
					</div>
					<PasswordField
						id={passwordId}
						label="Password"
						name="password"
						value={form.password}
						onChange={change}
						error={shown("password")}
						policy={policy}
					/>
					{external ? (
						<>
							<ClientRoleField
								value={role}
								mayAct={mayAct}
								onChange={chooseRole}
								error={shown("role")}
							/>
							<MayActField checked={mayAct} onChange={setMayAct} />
						</>
					) : (
						<InternalRoleField
							value={role}
							onChange={chooseRole}
							error={shown("role")}
						/>
					)}
				</>
			)}

			<FormError>
				{save.error &&
					!refusedLogins &&
					mspErrorText(save.error, "Could not add the user")}
			</FormError>
			<LoginsState logins={refusedLogins} />
		</ModalShell>
	);
};

export default AddUserModal;
