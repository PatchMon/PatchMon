import { useMutation } from "@tanstack/react-query";
import { ArrowLeft } from "lucide-react";
import { useCallback, useId, useState } from "react";
import { Link, Navigate, useNavigate } from "react-router-dom";
import ErrorPanel from "../../../components/ErrorPanel";
import PageHeader from "../../../components/layout/PageHeader";
import {
	Field,
	fieldProps,
	usernameError,
} from "../../../components/settings/UsersTab";
import { emailError } from "../../../utils/email";
import { CLIENTS_PATH } from "../clientsModule";
import FleetNotice from "../fleet/FleetNotice";
import FormError from "../manage/FormError";
import { mspErrorText } from "../manage/useMspSave";
import { LoadingBlock } from "../vulnParts";
import AddressField from "./AddressField";
import ClientTerms from "./ClientTerms";
import { useWorkspaceAction } from "./useWorkspaceAction";
import { useWorkspaces } from "./useWorkspaces";
import { workspacesAPI } from "./workspacesApi";
import { workspacePath } from "./workspaceText";

const EMPTY = {
	name: "",
	address: "",
	first_name: "",
	last_name: "",
	username: "",
	email: "",
};
const FIELD_OF_CODE = {
	invalid_name: "name",
	name_in_use: "name",
	invalid_address: "address",
	address_is_main: "address",
	address_in_use: "address",
	address_has_jobs: "address",
	check_missing: "address",
	invalid_administrator: "administrator",
};

const TextField = ({ label, name, type = "text", form, onChange, error }) => {
	const id = useId();
	return (
		<Field id={id} label={label} required error={error}>
			<input
				{...fieldProps(id, error)}
				type={type}
				name={name}
				autoComplete="off"
				value={form[name]}
				onChange={(event) => onChange(name, event.target.value)}
			/>
		</Field>
	);
};

const Part = ({ title, children }) => {
	const id = useId();
	return (
		<section
			aria-labelledby={id}
			className="card flex min-w-0 flex-col gap-4 p-4 sm:p-6"
		>
			<h2
				id={id}
				className="text-base font-medium text-secondary-900 dark:text-white"
			>
				{title}
			</h2>
			{children}
		</section>
	);
};

const NewWorkspaceForm = ({ server, onPassword }) => {
	const navigate = useNavigate();
	const [form, setForm] = useState(EMPTY);
	const [check, setCheck] = useState(null);
	const [submitted, setSubmitted] = useState(false);
	const startCheck = useMutation({
		mutationFn: workspacesAPI.startCheck,
		onSuccess: setCheck,
	});
	const create = useWorkspaceAction({
		run: (body) => workspacesAPI.create(body),
		onDone: ({ workspace, password }) => {
			onPassword({ id: workspace.id, password });
			navigate(workspacePath(workspace.id), { replace: true });
		},
	});
	const updateCheck = useCallback((next) => setCheck(next), []);

	const refusal = create.error?.response?.data;
	const refusedField = FIELD_OF_CODE[refusal?.code];
	const refusedText = (field) =>
		refusedField === field ? refusal.error : undefined;

	const change = (name, value) => {
		setForm((current) => ({ ...current, [name]: value }));
		if (name === "address") {
			setCheck(null);
			startCheck.reset();
		}
		if (create.error) create.reset();
	};

	const required = (name, text) => (form[name].trim() ? "" : text);
	const errors = {
		name: required("name", "Enter the name of the client"),
		address:
			check?.state === "passed"
				? ""
				: "Check the address first, until it is green",
		first_name: required("first_name", "Enter a first name"),
		last_name: required("last_name", "Enter a last name"),
		username: usernameError(form.username),
		email: emailError(form.email),
	};
	const shown = (field) =>
		(submitted && errors[field]) || refusedText(field) || "";

	const submit = (event) => {
		event.preventDefault();
		setSubmitted(true);
		if (Object.values(errors).some(Boolean) || create.isPending) return;
		const { name, address: _typed, ...administrator } = form;
		create.mutate({
			name: name.trim(),
			address: check.address,
			check_id: check.id,
			administrator: Object.fromEntries(
				Object.entries(administrator).map(([key, value]) => [
					key,
					value.trim(),
				]),
			),
		});
	};

	const field = { form, onChange: change };
	return (
		<form onSubmit={submit} noValidate className="flex flex-col gap-4 sm:gap-6">
			<Part title="Client">
				<TextField
					label="Name of the client"
					name="name"
					error={shown("name")}
					{...field}
				/>
				<AddressField
					value={form.address}
					onChange={(value) => change("address", value)}
					check={check}
					onCheck={updateCheck}
					start={startCheck}
					error={startCheck.error ? "" : shown("address")}
				/>
			</Part>

			<Part title="First administrator">
				<p className="text-sm text-secondary-600 dark:text-secondary-300">
					This person runs the workspace and adds everybody else. You get a
					first password for them. You cannot sign in to the workspace yourself
					unless they give you an account.
				</p>
				<div className="grid grid-cols-1 gap-4 sm:grid-cols-2">
					<TextField
						label="First name"
						name="first_name"
						error={shown("first_name")}
						{...field}
					/>
					<TextField
						label="Last name"
						name="last_name"
						error={shown("last_name")}
						{...field}
					/>
					<TextField
						label="Username"
						name="username"
						error={shown("username")}
						{...field}
					/>
					<TextField
						label="Email"
						name="email"
						type="email"
						error={shown("email")}
						{...field}
					/>
				</div>
				<FormError>{refusedText("administrator")}</FormError>
			</Part>

			<Part title="Tell your client">
				<ClientTerms />
			</Part>

			<FleetNotice tone="info">
				The workspace gets its own database on your database server. Before the
				client uses it, make sure your backup covers every database there and
				the .env file.
			</FleetNotice>
			<FormError>
				{create.error &&
					!refusedField &&
					mspErrorText(create.error, "Could not create the workspace")}
			</FormError>
			<div className="flex flex-wrap items-center gap-3">
				<button
					type="submit"
					disabled={create.isPending || server.state !== "ready"}
					className="btn-primary min-h-[44px] disabled:cursor-not-allowed disabled:opacity-50 md:min-h-0"
				>
					{create.isPending ? "Creating..." : "Create workspace"}
				</button>
				<Link to={CLIENTS_PATH} className="btn-outline min-h-[44px] md:min-h-0">
					Cancel
				</Link>
				{server.state === "ready" && (
					<p className="text-sm text-secondary-600 dark:text-secondary-300">
						Room for {server.room} more on this database server.
					</p>
				)}
			</div>
		</form>
	);
};

const NewWorkspace = ({ onPassword }) => {
	const { available, canManage, server, isPending, error, refetch } =
		useWorkspaces({ onPage: true });
	if (isPending) return <LoadingBlock />;
	if (error && !available) {
		return (
			<ErrorPanel
				title="Could not load the own workspaces"
				error={error}
				onRetry={refetch}
			/>
		);
	}
	if (!available) return <Navigate to={CLIENTS_PATH} replace />;
	return (
		<div className="flex flex-col gap-4 sm:gap-6">
			<PageHeader title="New own workspace" />
			<Link
				to={CLIENTS_PATH}
				className="inline-flex min-h-[44px] items-center gap-2 self-start text-sm text-secondary-600 hover:text-secondary-900 dark:text-secondary-300 dark:hover:text-white md:min-h-0"
			>
				<ArrowLeft className="h-4 w-4" aria-hidden="true" />
				Back to Clients
			</Link>
			<h1 className="text-lg font-semibold text-secondary-900 dark:text-white">
				New own workspace
			</h1>
			{!canManage ? (
				<div className="card p-8 text-center text-secondary-600 dark:text-secondary-300">
					Only a superadmin can create workspaces.
				</div>
			) : (
				<>
					{server.state !== "ready" && (
						<FleetNotice>{server.message}</FleetNotice>
					)}
					<NewWorkspaceForm server={server} onPassword={onPassword} />
				</>
			)}
		</div>
	);
};

export default NewWorkspace;
