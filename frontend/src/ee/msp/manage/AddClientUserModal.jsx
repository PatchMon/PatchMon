import { useQuery } from "@tanstack/react-query";
import { UserPlus } from "lucide-react";
import { useId, useState } from "react";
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
import { useAuth } from "../../../contexts/AuthContext";
import { emailError } from "../../../utils/email";
import { isClientUser } from "../clientUser";
import { mspAPI, usersQuery } from "../mspApi";
import ClientRoleField from "./ClientRoleField";
import FormButtons from "./FormButtons";
import FormError from "./FormError";
import LoginsState from "./LoginsState";
import MayActField from "./MayActField";
import { mspErrorText, useMspSave } from "./useMspSave";

const EMPTY = {
	username: "",
	email: "",
	password: "",
	first_name: "",
	last_name: "",
};

const SOURCES = [
	{ id: "new", label: "New user" },
	{ id: "staff", label: "Existing staff user" },
];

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

const StaffField = ({ value, onChange, error }) => {
	const id = useId();
	const { user: me } = useAuth();
	const { data } = useQuery(usersQuery);
	const staff = (data ?? []).filter(
		(user) => user.id !== me?.id && !isClientUser(user),
	);
	return (
		<>
			<Field id={id} label="Staff user" required error={error}>
				<select
					{...fieldProps(id, error)}
					value={value}
					onChange={(e) => onChange(e.target.value)}
				>
					<option value="">Choose a user</option>
					{staff.map((user) => (
						<option key={user.id} value={user.id}>
							{user.username} ({user.email})
						</option>
					))}
				</select>
			</Field>
			<p className="text-sm text-secondary-600 dark:text-secondary-300">
				The user is signed out everywhere and loses their remembered devices,
				calendar feeds and AI assistant connections. The role below replaces
				their current one.
			</p>
		</>
	);
};

const AddClientUserModal = ({ client, onClose }) => {
	const passwordId = useId();
	const [source, setSource] = useState("new");
	const [form, setForm] = useState(EMPTY);
	const [userId, setUserId] = useState("");
	const [role, setRole] = useState("");
	const [mayAct, setMayAct] = useState(false);
	const [submitted, setSubmitted] = useState(false);
	const { data: policy = DEFAULT_PASSWORD_POLICY } = usePasswordPolicy();
	const isNew = source === "new";
	const access = { role, ...(mayAct && { may_act: true }) };
	const save = useMspSave({
		save: () =>
			isNew
				? mspAPI.createClientUser(client.id, { ...trimmed(form), ...access })
				: mspAPI.setClientUser(userId, { client_id: client.id, ...access }),
		done: `User added to ${client.name}`,
		onSaved: onClose,
	});

	const errors = isNew
		? {
				username: usernameError(form.username),
				email: form.email.trim()
					? emailError(form.email)
					: "Enter an email address",
				password: passwordRules(policy).every((rule) =>
					rule.test(form.password),
				)
					? ""
					: "The password does not meet the requirements below",
			}
		: { user: userId ? "" : "Choose a user" };
	errors.role = role ? "" : "Choose a role";
	const shown = (key) => (submitted ? errors[key] : "");

	const change = (event) => {
		const { name, value } = event.target;
		setForm((current) => ({ ...current, [name]: value }));
	};

	const submit = (event) => {
		event.preventDefault();
		setSubmitted(true);
		if (Object.values(errors).some(Boolean) || save.isPending) return;
		save.mutate();
	};

	return (
		<ModalShell
			title={`Add user to ${client.name}`}
			icon={UserPlus}
			onClose={onClose}
			onSubmit={submit}
			footer={
				<FormButtons
					onClose={onClose}
					saving={save.isPending}
					label="Add user"
				/>
			}
		>
			<p className="text-sm text-secondary-600 dark:text-secondary-300">
				Someone who signed up or signed in with SSO already has an account.
				Assign it from the accounts that are waiting on this page.
			</p>
			<fieldset className="m-0 flex flex-wrap gap-2 border-0 p-0">
				<legend className="sr-only">Who to add</legend>
				{SOURCES.map(({ id, label }) => (
					<button
						key={id}
						type="button"
						aria-pressed={source === id}
						onClick={() => {
							setSource(id);
							setSubmitted(false);
							save.reset();
						}}
						className={`min-h-[44px] rounded-md px-3 py-1.5 text-sm font-medium md:min-h-0 ${
							source === id
								? "bg-primary-100 text-primary-800 dark:bg-primary-900/40 dark:text-white"
								: "text-secondary-600 hover:bg-secondary-100 dark:text-secondary-300 dark:hover:bg-secondary-700"
						}`}
					>
						{label}
					</button>
				))}
			</fieldset>

			{isNew ? (
				<>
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
				</>
			) : (
				<StaffField value={userId} onChange={setUserId} error={shown("user")} />
			)}

			<ClientRoleField
				value={role}
				mayAct={mayAct}
				onChange={setRole}
				error={shown("role")}
			/>
			<MayActField checked={mayAct} onChange={setMayAct} />

			<FormError>
				{save.error &&
					!save.error.response?.data?.logins &&
					mspErrorText(save.error, "Could not add the user")}
			</FormError>
			<LoginsState logins={save.error?.response?.data?.logins} />
		</ModalShell>
	);
};

export default AddClientUserModal;
