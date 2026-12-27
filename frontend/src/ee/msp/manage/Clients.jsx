import { useQuery } from "@tanstack/react-query";
import {
	Building2,
	ChevronDown,
	Edit,
	Plus,
	Search,
	Trash2,
} from "lucide-react";
import { Fragment, useState } from "react";
import { useNavigate } from "react-router-dom";
import ErrorPanel from "../../../components/ErrorPanel";
import PageHeader from "../../../components/layout/PageHeader";
import UpgradeRequiredContent from "../../../components/UpgradeRequiredContent";
import TableShell from "../../../components/ui/TableShell";
import Tooltip from "../../../components/ui/Tooltip";
import { useConfirm } from "../../../contexts/ConfirmContext";
import { useToast } from "../../../contexts/ToastContext";
import { licenseEntitlementsQuery } from "../../../queries/pageQueries";
import { clientsPageOpens } from "../clientsModule";
import { mspAPI, mspClientsQuery } from "../mspApi";
import { useClientsAccess } from "../useClientsAccess";
import {
	EmptyState,
	LoadingBlock,
	SearchBox,
	TABLE_CLASS,
	TBODY_CLASS,
	TD_CLASS,
	TH_CLASS,
	THEAD_CLASS,
	useUrlSearch,
} from "../vulnParts";
import ChooseClientModal from "../workspaces/ChooseClientModal";
import OwnWorkspaces from "../workspaces/OwnWorkspaces";
import { useWorkspaces } from "../workspaces/useWorkspaces";
import { isGone, WORKSPACES_PATH } from "../workspaces/workspaceText";
import AddClientUserModal from "./AddClientUserModal";
import ClientModal from "./ClientModal";
import ClientUsers from "./ClientUsers";
import EditClientUserModal from "./EditClientUserModal";
import HostConflicts from "./HostConflicts";
import LoginsState from "./LoginsState";
import MakeStaffModal from "./MakeStaffModal";
import { mspErrorText, useMspSave } from "./useMspSave";
import WaitingAccounts from "./WaitingAccounts";

const plural = (count, one) => `${count} ${one}${count === 1 ? "" : "s"}`;

const groupNames = (client) =>
	(client.host_groups ?? []).map((group) => group.name).join(", ");

const IconButton = ({ icon: Icon, label, tone = "", ...props }) => (
	<button
		type="button"
		aria-label={label}
		className={`inline-flex min-h-[44px] min-w-[44px] items-center justify-center rounded-md hover:bg-secondary-100 disabled:cursor-not-allowed disabled:opacity-40 dark:hover:bg-secondary-700 md:h-8 md:min-h-0 md:w-8 md:min-w-0 ${
			tone || "text-secondary-500 dark:text-secondary-300"
		}`}
		{...props}
	>
		<Icon className="h-4 w-4" />
	</button>
);

const deleteBlock = (users, canMove) =>
	canMove
		? `Move its ${plural(users, "user")} or make them staff first`
		: `Make its ${plural(users, "user")} staff first`;

const DeleteButton = ({ client, canMove, onDelete }) => {
	const blocked =
		client.user_count > 0 ? deleteBlock(client.user_count, canMove) : null;
	const button = (
		<IconButton
			icon={Trash2}
			label={
				blocked
					? `Delete ${client.name} (unavailable: ${blocked.toLowerCase()})`
					: `Delete ${client.name}`
			}
			tone="text-danger-600 dark:text-danger-400"
			disabled={Boolean(blocked)}
			onClick={() => onDelete(client)}
		/>
	);
	return blocked ? (
		<Tooltip content={blocked} variant="label">
			<span className="inline-flex">{button}</span>
		</Tooltip>
	) : (
		button
	);
};

const ConflictCount = ({ client }) =>
	client.conflict_count > 0 ? (
		<span className="block text-xs text-warning-700 dark:text-warning-300">
			{client.conflict_count} more not shown, also in another client's groups
		</span>
	) : null;

const NameToggle = ({ client, open, onToggle }) => (
	<button
		type="button"
		onClick={() => onToggle(client.id)}
		aria-expanded={open}
		className="inline-flex min-h-[44px] items-center gap-2 text-left font-medium text-secondary-900 hover:text-primary-600 dark:text-white dark:hover:text-primary-400 md:min-h-0"
	>
		<ChevronDown
			className={`h-4 w-4 flex-shrink-0 text-secondary-400 transition-transform motion-reduce:transition-none ${
				open ? "" : "-rotate-90"
			}`}
			aria-hidden="true"
		/>
		{client.name}
	</button>
);

const ClientsPage = () => {
	const confirm = useConfirm();
	const toast = useToast();
	const { canView, canManage, canRelease, licensed } = useClientsAccess();
	const [search, setSearch, urlSearch] = useUrlSearch("search");
	const [openId, setOpenId] = useState(null);
	const [modal, setModal] = useState(null);
	const { data, isPending, error, refetch, isFetching } = useQuery({
		...mspClientsQuery,
		enabled: canView,
	});
	const remove = useMspSave({
		save: (client) => mspAPI.deleteClient(client.id),
		done: "Client deleted",
	});
	const close = () => setModal(null);
	const loginState = data?.logins?.state;
	const loginsPossible = licensed && loginState !== "unsupported";
	const canAddClients = canManage && loginsPossible && !isPending;
	const navigate = useNavigate();
	const own = useWorkspaces();
	const canAddWorkspaces = own.canManage && own.server.state === "ready";
	const chooseClient = (choice) =>
		choice === "own"
			? navigate(`${WORKSPACES_PATH}/new`)
			: setModal({ kind: "client" });
	const addClient = () => {
		if (!canAddClients) chooseClient("own");
		else
			setModal({
				kind: own.canManage && own.server.state !== "off" ? "choose" : "client",
			});
	};
	const canAdd = canAddClients || canAddWorkspaces;

	const header = (
		<PageHeader
			title="Clients"
			actions={
				canAdd && (
					<button
						type="button"
						onClick={addClient}
						className="btn-primary flex items-center gap-2"
					>
						<Plus className="h-4 w-4" />
						Add client
					</button>
				)
			}
		/>
	);

	if (error) {
		return (
			<>
				{header}
				<ErrorPanel
					title="Could not load the clients"
					error={error}
					onRetry={refetch}
				/>
			</>
		);
	}
	if (isPending) {
		return (
			<>
				{header}
				<LoadingBlock />
			</>
		);
	}

	const clients = data.clients ?? [];
	const canAddUsers =
		canManage && !["unsupported", "unlicensed"].includes(loginState);
	const term = urlSearch.toLowerCase();
	const visible = clients.filter((client) =>
		`${client.name} ${groupNames(client)}`.toLowerCase().includes(term),
	);
	const toggle = (id) => setOpenId((current) => (current === id ? null : id));

	const deleteClient = async (client) => {
		const agreed = await confirm({
			title: "Delete client",
			message: `Delete "${client.name}"? Its host groups and hosts stay.`,
			confirmLabel: "Delete client",
		});
		if (!agreed) return;
		remove.mutate(client, {
			onError: (failure) =>
				toast.error(mspErrorText(failure, "Could not delete the client")),
		});
	};

	const users = (client) => (
		<ClientUsers
			client={client}
			canAdd={canAddUsers}
			canEdit={canManage}
			canRelease={canRelease}
			onRelease={(user) => setModal({ kind: "staff", user })}
			onAdd={(target) => setModal({ kind: "add-user", client: target })}
			onEdit={(user, onAccountDetails) =>
				setModal({ kind: "edit-user", user, onAccountDetails })
			}
		/>
	);
	const actions = (client) =>
		canRelease && (
			<>
				{canManage && (
					<IconButton
						icon={Edit}
						label={`Edit ${client.name}`}
						onClick={() => setModal({ kind: "client", client })}
					/>
				)}
				<DeleteButton
					client={client}
					canMove={canManage}
					onDelete={deleteClient}
				/>
			</>
		);

	return (
		<div className="flex flex-col gap-4 sm:gap-6">
			{header}
			<LoginsState
				logins={data.logins}
				onCheck={refetch}
				checking={isFetching}
			/>
			<WaitingAccounts />
			<HostConflicts conflicts={data.conflicts} />

			{clients.length === 0 ? (
				<div className="card">
					<EmptyState
						icon={Building2}
						title={
							own.workspaces.every(isGone)
								? loginsPossible
									? "No clients yet"
									: "No clients"
								: "No clients in the shared workspace"
						}
						action={
							canAdd && (
								<button
									type="button"
									onClick={addClient}
									className="btn-primary min-h-[44px] gap-2"
								>
									<Plus className="h-4 w-4" />
									Add client
								</button>
							)
						}
					>
						{loginsPossible &&
							"Add the clients of this shared workspace and choose their host groups. Their users then sign in here and see only those hosts."}
					</EmptyState>
				</div>
			) : (
				<div className="card flex flex-col gap-4 p-4 sm:p-6">
					<p className="text-sm text-secondary-600 dark:text-secondary-300">
						The clients of this shared workspace. Their users sign in here and
						see only the hosts in their client's groups.
					</p>
					<SearchBox
						value={search}
						onChange={setSearch}
						placeholder="Search clients or host groups"
					/>
					{visible.length === 0 ? (
						<EmptyState icon={Search} title="No clients match your search" />
					) : (
						<>
							<TableShell className="hidden md:block">
								<table className={TABLE_CLASS}>
									<thead className={THEAD_CLASS}>
										<tr>
											<th className={TH_CLASS}>Client</th>
											<th className={TH_CLASS}>Host groups</th>
											<th className={TH_CLASS}>Hosts</th>
											<th className={TH_CLASS}>Users</th>
											{canRelease && <th className={TH_CLASS}>Actions</th>}
										</tr>
									</thead>
									<tbody className={TBODY_CLASS}>
										{visible.map((client) => {
											const open = openId === client.id;
											return (
												<Fragment key={client.id}>
													<tr className="row-hover">
														<td className={TD_CLASS}>
															<NameToggle
																client={client}
																open={open}
																onToggle={toggle}
															/>
														</td>
														<td className={TD_CLASS}>
															{groupNames(client) || "None"}
														</td>
														<td className={`${TD_CLASS} tabular-nums`}>
															{client.host_count}
															<ConflictCount client={client} />
														</td>
														<td className={`${TD_CLASS} tabular-nums`}>
															{client.user_count}
														</td>
														{canRelease && (
															<td className={TD_CLASS}>
																<div className="flex items-center gap-1">
																	{actions(client)}
																</div>
															</td>
														)}
													</tr>
													{open && (
														<tr>
															<td
																colSpan={canRelease ? 5 : 4}
																className="bg-secondary-50 px-4 py-4 dark:bg-secondary-900/40 sm:px-10"
															>
																{users(client)}
															</td>
														</tr>
													)}
												</Fragment>
											);
										})}
									</tbody>
								</table>
							</TableShell>
							<ul className="space-y-3 md:hidden" data-glass-table>
								{visible.map((client) => {
									const open = openId === client.id;
									return (
										<li key={client.id} className="card space-y-3 p-4">
											<div className="flex items-center justify-between gap-2">
												<NameToggle
													client={client}
													open={open}
													onToggle={toggle}
												/>
												<div className="flex items-center">
													{actions(client)}
												</div>
											</div>
											<p className="text-sm text-secondary-600 dark:text-secondary-300">
												{groupNames(client) || "No host groups"}
											</p>
											<p className="text-xs text-secondary-500 dark:text-secondary-400">
												{plural(client.host_count, "host")},{" "}
												{plural(client.user_count, "user")}
												<ConflictCount client={client} />
											</p>
											{open && users(client)}
										</li>
									);
								})}
							</ul>
						</>
					)}
				</div>
			)}

			<OwnWorkspaces />

			{modal?.kind === "choose" && (
				<ChooseClientModal
					server={own.server}
					onChoose={chooseClient}
					onClose={close}
				/>
			)}
			{modal?.kind === "client" && (
				<ClientModal client={modal.client} onClose={close} />
			)}
			{modal?.kind === "add-user" && (
				<AddClientUserModal client={modal.client} onClose={close} />
			)}
			{modal?.kind === "edit-user" && (
				<EditClientUserModal
					user={modal.user}
					onClose={close}
					onAccountDetails={modal.onAccountDetails}
				/>
			)}
			{modal?.kind === "staff" && (
				<MakeStaffModal user={modal.user} onClose={close} />
			)}
		</div>
	);
};

const Clients = () => {
	const { data, error, isPending, refetch } = useQuery(
		licenseEntitlementsQuery,
	);
	if (isPending) return <LoadingBlock />;
	if (error) return <ErrorPanel error={error} onRetry={refetch} />;
	if (clientsPageOpens(data)) return <ClientsPage />;
	if (data?.has_workspaces) {
		return (
			<div className="flex flex-col gap-4 sm:gap-6">
				<PageHeader title="Clients" />
				<OwnWorkspaces />
			</div>
		);
	}
	return <UpgradeRequiredContent module="msp_clients" />;
};

export default Clients;
