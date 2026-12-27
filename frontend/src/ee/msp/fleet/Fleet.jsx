import { useQuery } from "@tanstack/react-query";
import { Building2, Plus, RefreshCw } from "lucide-react";
import { useMemo, useState } from "react";
import { Link } from "react-router-dom";
import PageHeader, {
	HeaderIconButton,
} from "../../../components/layout/PageHeader";
import ModuleGate from "../../../components/ModuleGate";
import ProtectedRoute from "../../../components/ProtectedRoute";
import { useAuth } from "../../../contexts/AuthContext";
import { useConfirm } from "../../../contexts/ConfirmContext";
import { useToast } from "../../../contexts/ToastContext";
import { usePageRefresh } from "../../../hooks/usePageRefresh";
import { useTick } from "../../../hooks/useTick";
import UpgradeRequired from "../../../pages/UpgradeRequired";
import { LICENCE_SETTINGS_PATH } from "../../../utils/license";
import { Pager, SearchBox, useUrlSearch } from "../../vulnerabilities/shared";
import LoginsState from "../manage/LoginsState";
import { mspErrorText, useMspSave } from "../manage/useMspSave";
import { mspAPI, mspClientsQuery } from "../mspApi";
import { useWorkspaces } from "../workspaces/useWorkspaces";
import { useWorkspacesOn } from "../workspaces/useWorkspacesOn";
import {
	DeletedWorkspaces,
	WorkspacesNeed,
	WorkspaceWarnings,
} from "../workspaces/WorkspaceNotices";
import { workspacesQuery } from "../workspaces/workspacesApi";
import AddClientDialog from "./AddClientDialog";
import AllClients, { hasClientTotals } from "./AllClients";
import ClientModal from "./ClientModal";
import ConfirmClientDialog from "./ConfirmClientDialog";
import FleetCsv from "./FleetCsv";
import FleetList from "./FleetList";
import FleetNotice from "./FleetNotice";
import FleetTotals from "./FleetTotals";
import {
	FLEET_PERMISSIONS,
	useFleetAccess,
	useFleetParts,
} from "./fleetAccess";
import { fleetAPI, fleetClientsQuery } from "./fleetApi";
import {
	clientErrorText,
	errorCode,
	homeAddressText,
	isLicenceEnded,
	memberPlace,
} from "./fleetText";
import HostConflicts from "./HostConflicts";
import NewCodeDialog from "./NewCodeDialog";
import {
	familyNoticeText,
	holdsLicence,
	LICENCE_ENDS_TEXT,
	overPool,
} from "./providedText";
import RenameClientDialog from "./RenameClientDialog";
import { fleetTotals, useSharedClients } from "./sharedClients";
import { useFleetSave } from "./useFleetSave";

const REFRESH_MS = 30 * 1000;
const CHECK_MS = 5 * 1000;
const CHECK_TIMES = 12;
const DIALOGS = {
	confirm: ConfirmClientDialog,
	new_code: NewCodeDialog,
	rename: RenameClientDialog,
};

const openCodeText = (client) =>
	client.code ? " The code that is open now stops working." : "";

const licenceEndText = (client) =>
	holdsLicence(client) ? ` ${LICENCE_ENDS_TEXT}` : "";

const ROW_ACTIONS = {
	resume: {
		run: (client) => fleetAPI.resume(client.id, client.member.membership_id),
		done: (client) => `${client.name} resumed`,
	},
	cancel_code: {
		run: (client) => fleetAPI.cancelCode(client.id),
		done: (client) => `Code for ${client.name} cancelled`,
		ask: (client) => ({
			title: `Cancel the code for ${client.name}?`,
			subtitle: null,
			message: client.member
				? "The code stops working. The server that is in your fleet now stays."
				: "The code stops working. The client needs a new one from you to join.",
			confirmLabel: "Cancel code",
			cancelLabel: "Keep code",
		}),
	},
	not_ours: {
		run: (client) => fleetAPI.notOurs(client.id, client.member.membership_id),
		done: (client) => `Server removed from ${client.name}`,
		ask: (client) => ({
			title: "Not this client's server?",
			message: `The membership of the server at ${memberPlace(client.member)} ends for good and it stops reporting to you.${licenceEndText(client)} ${client.name} stays on the list, so you can send a new code.`,
			confirmLabel: "Not ours",
		}),
	},
	remove: {
		run: (client) => fleetAPI.remove(client.id),
		done: (client) => `${client.name} removed`,
		ask: (client) => ({
			title: `Remove ${client.name}?`,
			message: client.member
				? `The membership of the server at ${memberPlace(client.member)} ends and it stops reporting to you. The client keeps its own PatchMon${holdsLicence(client) ? " and hosts" : ", hosts and licence"}.${licenceEndText(client)}${openCodeText(client)}`
				: `The entry leaves your list.${openCodeText(client)}`,
			confirmLabel: "Remove client",
		}),
	},
};

const Spinner = () => (
	<div className="page-fallback-delayed flex h-64 items-center justify-center">
		<RefreshCw
			className="h-8 w-8 animate-spin text-primary-600"
			aria-label="Loading"
		/>
	</div>
);

const LoadError = ({ error, onRetry }) => {
	const unavailable = errorCode(error) === "fleet_unavailable";
	return (
		<FleetNotice tone={unavailable ? "info" : "danger"} role="alert">
			<p>{clientErrorText(error, "Could not load your fleet.")}</p>
			{!unavailable && (
				<button
					type="button"
					onClick={() => onRetry()}
					className="btn-danger mt-2 min-h-[44px] text-xs md:min-h-0"
				>
					Try again
				</button>
			)}
		</FleetNotice>
	);
};

const HomeAddressNotice = ({ address }) => {
	const { canManageSettings } = useAuth();
	return (
		<FleetNotice>
			<p>
				You cannot make join codes yet, because a join code carries this
				server's URL. {homeAddressText(address)}
			</p>
			<p className="mt-1">
				{canManageSettings() ? (
					<Link to="/settings/server-url" className="font-medium underline">
						Change the server URL
					</Link>
				) : (
					"Ask an administrator to change the server URL in Settings."
				)}
			</p>
		</FleetNotice>
	);
};

const LicenceEndedNotice = () => {
	const { canManageLicense } = useAuth();
	return (
		<FleetNotice>
			<p>
				Your licence has ended. You can still see your fleet, cancel codes and
				remove clients. To add, confirm, resume or rename a client you need an
				active licence.
			</p>
			{canManageLicense() && (
				<p className="mt-1">
					<Link to={LICENCE_SETTINGS_PATH} className="font-medium underline">
						Open Licence settings
					</Link>
				</p>
			)}
		</FleetNotice>
	);
};

const FamilyNotices = ({ family, clients }) => {
	const notice = familyNoticeText(family);
	const provides = clients.some(
		(client) => client.licence || client.provide_licence,
	);
	return (
		<>
			{notice && provides && family.notice !== "unknown" && (
				<FleetNotice>{notice}</FleetNotice>
			)}
			{overPool(family) && (
				<FleetNotice>
					You use {family.hosts} of {family.pool} hosts. Nothing is switched
					off. Talk to us about more.
				</FleetNotice>
			)}
		</>
	);
};

const PAGE_SIZE = 50;

const coveredBy = (parts, shared) => {
	if (!parts.servers) return shared.length > 0 ? "shared" : null;
	return shared.length > 0 ? "both" : "servers";
};

const mergeClients = (servers, shared, workspaces) =>
	[
		...servers.map((client) => ({ place: "own_server", client })),
		...shared.map((client) => ({ place: "shared", client })),
		...workspaces.map((client) => ({ place: "own_workspace", client })),
	].sort((a, b) =>
		a.client.name.localeCompare(b.client.name, undefined, {
			sensitivity: "base",
		}),
	);

const matches = ({ client }, term) =>
	[
		client.name,
		memberPlace(client.member),
		client.address,
		...(client.host_groups ?? []).map(({ name }) => name),
	].some((text) => text?.toLowerCase().includes(term));

const SharedFailed = ({
	error,
	fallback = "Could not load the clients of this shared workspace.",
	onRetry,
}) => (
	<FleetNotice role="alert">
		<p>{mspErrorText(error, fallback)}</p>
		<button
			type="button"
			onClick={() => onRetry()}
			className="mt-1 min-h-[44px] font-medium underline md:min-h-0"
		>
			Try again
		</button>
	</FleetNotice>
);

const addText = (servers, shared, own, workspacesOn) => {
	if (servers || !workspacesOn) {
		return "Add a client to this server's shared workspace, or get a join code for one with their own PatchMon.";
	}
	if (!own) {
		return "Add a client and choose its host groups. Its users then sign in here and see only those hosts.";
	}
	return shared
		? "Add a client and choose where it lives."
		: "Add a client with its own workspace on this server.";
};

const NoClients = ({ canAdd, servers, shared, own, addButton }) => {
	const workspacesOn = useWorkspacesOn();
	return (
		<div className="card px-4 py-12 text-center">
			<Building2 className="mx-auto mb-4 h-12 w-12 text-secondary-400" />
			<h2 className="mb-2 text-lg font-medium text-secondary-900 dark:text-white">
				{canAdd || servers ? "No clients yet" : "No clients"}
			</h2>
			{(canAdd || servers) && (
				<p className="mx-auto max-w-md text-secondary-600 dark:text-secondary-300">
					{canAdd
						? addText(servers, shared, own, workspacesOn)
						: "Clients show up here once they are added."}
				</p>
			)}
			{canAdd && <div className="mt-6 inline-flex">{addButton}</div>}
		</div>
	);
};

const FleetPage = ({ parts }) => {
	const confirm = useConfirm();
	const toast = useToast();
	const { canManage, ended } = useFleetAccess();
	const [dialog, setDialog] = useState(null);
	const [search, setSearch, urlSearch] = useUrlSearch("search");
	const [page, setPage] = useState(1);
	useTick(REFRESH_MS);
	const { data, error, refetch } = useQuery({
		...fleetClientsQuery,
		enabled: parts.servers,
		refetchInterval: ({ state: { data: last, dataUpdateCount } }) =>
			last?.family?.notice === "unknown" && dataUpdateCount < CHECK_TIMES
				? CHECK_MS
				: REFRESH_MS,
	});
	const shared = useSharedClients();
	const own = useWorkspaces();
	const { refresh, isRefreshing } = usePageRefresh([
		fleetClientsQuery.queryKey,
		mspClientsQuery.queryKey,
		workspacesQuery.queryKey,
	]);
	const row = useFleetSave(({ key, client }) => ROW_ACTIONS[key].run(client), {
		onSuccess: (_answer, { key, client }) =>
			toast.success(ROW_ACTIONS[key].done(client)),
		onError: (failure) => {
			if (!isLicenceEnded(failure)) {
				toast.error(clientErrorText(failure, "That did not work. Try again."));
			}
		},
	});
	const removeShared = useMspSave({
		save: (client) => mspAPI.deleteClient(client.id),
		done: "Client deleted",
	});

	const servers = data?.clients;
	const rows = useMemo(
		() => mergeClients(servers ?? [], shared.clients, own.current),
		[servers, shared.clients, own.current],
	);
	const term = urlSearch.trim().toLowerCase();
	const found = term ? rows.filter((entry) => matches(entry, term)) : rows;
	const shownPage = Math.min(
		page,
		Math.max(1, Math.ceil(found.length / PAGE_SIZE)),
	);

	const homeUsable = data?.home?.usable !== false;
	const canAddServer = parts.servers && canManage && !ended && Boolean(data);
	const canAdd = canAddServer || shared.canAdd || own.canAdd;
	const loading =
		(parts.servers && !data && !error) || shared.loading || own.isLoading;
	const showLogins =
		shared.logins && (shared.clients.length > 0 || !parts.servers);
	const addButton = (
		<button
			type="button"
			onClick={() => setDialog({ kind: "add" })}
			className="btn-primary flex min-h-[44px] items-center gap-2 md:min-h-0"
		>
			<Plus className="h-4 w-4" />
			Add client
		</button>
	);
	const close = () => setDialog(null);

	const act = async (key, client) => {
		if (DIALOGS[key]) {
			setDialog({ kind: key, client });
			return;
		}
		const { ask } = ROW_ACTIONS[key];
		if (ask && !(await confirm(ask(client)))) return;
		row.mutate({ key, client });
	};
	const deleteShared = async (client) => {
		const agreed = await confirm({
			title: "Delete client",
			message: `Delete "${client.name}"? Its host groups and hosts stay.`,
			confirmLabel: "Delete client",
		});
		if (!agreed) return;
		removeShared.mutate(client, {
			onError: (failure) =>
				toast.error(mspErrorText(failure, "Could not delete the client")),
		});
	};

	const Dialog = DIALOGS[dialog?.kind];

	return (
		<div className="flex flex-col gap-4 sm:gap-6">
			<PageHeader
				title="Fleet"
				actions={
					<>
						<HeaderIconButton
							icon={RefreshCw}
							label="Refresh your fleet"
							onClick={refresh}
							disabled={isRefreshing}
							spinning={isRefreshing}
						/>
						{canAdd && addButton}
					</>
				}
			/>

			{error && <LoadError error={error} onRetry={refetch} />}
			{shared.error && (
				<SharedFailed error={shared.error} onRetry={shared.refetch} />
			)}
			{own.error && !own.available && (
				<SharedFailed
					error={own.error}
					fallback="Could not load the own workspaces."
					onRetry={own.refetch}
				/>
			)}
			{loading && <Spinner />}

			{!loading && (
				<>
					{data && ended && <LicenceEndedNotice />}
					{canAddServer && !homeUsable && (
						<HomeAddressNotice address={data.home.address} />
					)}
					{showLogins && (
						<LoginsState
							logins={shared.logins}
							onCheck={shared.refetch}
							checking={shared.isFetching}
						/>
					)}
					<WorkspacesNeed />
					<WorkspaceWarnings own={own} />
					<HostConflicts conflicts={shared.conflicts} />
					{rows.length === 0 ? (
						!error &&
						!shared.error &&
						!own.error && (
							<NoClients
								canAdd={canAdd}
								servers={parts.servers}
								shared={shared.canAdd}
								own={own.offered}
								addButton={addButton}
							/>
						)
					) : (
						<>
							{data && (
								<FamilyNotices family={data.family} clients={data.clients} />
							)}
							<FleetTotals
								totals={fleetTotals(data?.totals, shared.clients, own.current)}
								workspaces={own.current}
								family={data?.family}
								covers={coveredBy(parts, shared.clients)}
							/>
							<SearchBox
								value={search}
								onChange={(value) => {
									setSearch(value);
									setPage(1);
								}}
								placeholder="Search clients, servers or host groups"
							/>
							{found.length === 0 ? (
								<p className="card p-8 text-center text-secondary-600 dark:text-secondary-300">
									No clients match your search
								</p>
							) : (
								<FleetList
									rows={found.slice(
										(shownPage - 1) * PAGE_SIZE,
										shownPage * PAGE_SIZE,
									)}
									access={{ canManage, ended, homeUsable }}
									shared={shared}
									busyId={row.isPending ? row.variables.client.id : null}
									onAction={act}
									onRename={(client) => setDialog({ kind: "rename", client })}
									onEdit={(client) => setDialog({ kind: "shared", client })}
									onDelete={deleteShared}
								/>
							)}
							{found.length > PAGE_SIZE && (
								<Pager
									page={shownPage}
									pageSize={PAGE_SIZE}
									total={found.length}
									onPage={setPage}
								/>
							)}
						</>
					)}
					<DeletedWorkspaces workspaces={own.gone} />
					{data && hasClientTotals(data) && (
						<AllClients clients={data.clients} />
					)}
					{data?.own &&
						(data.own.clients.some(({ name }) => name !== null) ||
							data.clients.some(({ member }) => member?.confirmed_at)) && (
							<FleetCsv
								showsBilled={
									data.clients.length > 0 && data.family?.hosts != null
								}
							/>
						)}
				</>
			)}

			{dialog?.kind === "add" && (
				<AddClientDialog
					homeUsable={homeUsable}
					family={data?.family}
					canAddServer={canAddServer}
					canAddShared={shared.canAdd}
					own={own}
					onClose={close}
				/>
			)}
			{dialog?.kind === "shared" && (
				<ClientModal client={dialog.client} onClose={close} />
			)}
			{Dialog && (
				<Dialog client={dialog.client} family={data?.family} onClose={close} />
			)}
		</div>
	);
};

const Fleet = () => {
	const { entitlements, hasPermission, canViewUsers, canViewHosts } = useAuth();
	const parts = useFleetParts();
	if (parts.servers) {
		return (
			<ModuleGate module="msp">
				<FleetPage parts={parts} />
			</ModuleGate>
		);
	}
	if (parts.shared || parts.workspaces) return <FleetPage parts={parts} />;
	if (!entitlements) return <Spinner />;
	const mayUseIt =
		FLEET_PERMISSIONS.some((permission) => hasPermission(permission)) ||
		(canViewUsers() && canViewHosts());
	return mayUseIt ? (
		<UpgradeRequired module="msp" />
	) : (
		<ProtectedRoute requireAnyPermissions={FLEET_PERMISSIONS} />
	);
};

export default Fleet;
