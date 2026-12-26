import { useQuery } from "@tanstack/react-query";
import { Building2, Plus, RefreshCw } from "lucide-react";
import { useState } from "react";
import { Link } from "react-router-dom";
import PageHeader, {
	HeaderIconButton,
} from "../../../components/layout/PageHeader";
import ModuleGate from "../../../components/ModuleGate";
import { useAuth } from "../../../contexts/AuthContext";
import { useConfirm } from "../../../contexts/ConfirmContext";
import { useToast } from "../../../contexts/ToastContext";
import { usePageRefresh } from "../../../hooks/usePageRefresh";
import { useTick } from "../../../hooks/useTick";
import { LICENCE_SETTINGS_PATH } from "../../../utils/license";
import AddClientDialog from "./AddClientDialog";
import AllClients, { hasClientTotals } from "./AllClients";
import ConfirmClientDialog from "./ConfirmClientDialog";
import FleetCsv from "./FleetCsv";
import FleetList from "./FleetList";
import FleetNotice from "./FleetNotice";
import FleetTotals from "./FleetTotals";
import { useFleetAccess } from "./fleetAccess";
import { fleetAPI, fleetClientsQuery } from "./fleetApi";
import {
	clientErrorText,
	errorCode,
	homeAddressText,
	isLicenceEnded,
	memberPlace,
} from "./fleetText";
import NewCodeDialog from "./NewCodeDialog";
import {
	familyNoticeText,
	holdsLicence,
	LICENCE_ENDS_TEXT,
	overPool,
} from "./providedText";
import RenameClientDialog from "./RenameClientDialog";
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

const FleetPage = () => {
	const confirm = useConfirm();
	const toast = useToast();
	const { canManage, ended } = useFleetAccess();
	const [dialog, setDialog] = useState(null);
	useTick(REFRESH_MS);
	const { data, error, refetch } = useQuery({
		...fleetClientsQuery,
		refetchInterval: ({ state: { data: last, dataUpdateCount } }) =>
			last?.family?.notice === "unknown" && dataUpdateCount < CHECK_TIMES
				? CHECK_MS
				: REFRESH_MS,
	});
	const { refresh, isRefreshing } = usePageRefresh([
		fleetClientsQuery.queryKey,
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

	const homeUsable = data?.home?.usable !== false;
	const canAdd = canManage && !ended && data;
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
			{!data && !error && <Spinner />}

			{data && (
				<>
					{ended && <LicenceEndedNotice />}
					{canAdd && !homeUsable && (
						<HomeAddressNotice address={data.home.address} />
					)}
					{data.clients.length === 0 ? (
						<div className="card px-4 py-12 text-center">
							<Building2 className="mx-auto mb-4 h-12 w-12 text-secondary-400" />
							<h2 className="mb-2 text-lg font-medium text-secondary-900 dark:text-white">
								No clients yet
							</h2>
							<p className="mx-auto max-w-md text-secondary-600 dark:text-secondary-300">
								{canAdd
									? "Add a client to get a join code. Their PatchMon uses the code once, and then shows up here with its hosts and updates."
									: "Clients show up here once they are added and have joined."}
							</p>
							{canAdd && <div className="mt-6 inline-flex">{addButton}</div>}
						</div>
					) : (
						<>
							<FamilyNotices family={data.family} clients={data.clients} />
							<FleetTotals totals={data.totals} family={data.family} />
							<FleetList
								clients={data.clients}
								access={{ canManage, ended, homeUsable }}
								busyId={row.isPending ? row.variables.client.id : null}
								onAction={act}
								onRename={(client) => setDialog({ kind: "rename", client })}
							/>
						</>
					)}
					{hasClientTotals(data) && <AllClients clients={data.clients} />}
					{data.own &&
						(hasClientTotals(data) ||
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
					onClose={close}
				/>
			)}
			{Dialog && (
				<Dialog client={dialog.client} family={data?.family} onClose={close} />
			)}
		</div>
	);
};

const Fleet = () => (
	<ModuleGate module="msp">
		<FleetPage />
	</ModuleGate>
);

export default Fleet;
