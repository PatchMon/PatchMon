import { useQuery } from "@tanstack/react-query";
import { Building2, ExternalLink, RefreshCw } from "lucide-react";
import { useId, useState } from "react";
import { Link } from "react-router-dom";
import { useAuth } from "../../../contexts/AuthContext";
import FleetDialog, { CancelButton } from "./FleetDialog";
import FleetNotice from "./FleetNotice";
import { clientLoginsQuery, fleetClientsQuery } from "./fleetApi";
import { openableAddress } from "./fleetText";

const CLIENTS_PATH = "/settings/clients";
const HERE = "here";
const LOGINS_HERE = ["ready", "not_set_up", "needs_admin"];
const STEPS = ["Add the client.", "Choose its host groups.", "Add its users."];
const OPEN = "btn-primary min-h-[44px] gap-2 md:min-h-0";

const useWorkspaceServers = () => {
	const { hasPermission } = useAuth();
	const mayOpenHere =
		hasPermission("can_view_users") && hasPermission("can_view_hosts");
	const fleet = useQuery(fleetClientsQuery);
	const logins = useQuery({
		...clientLoginsQuery,
		enabled: mayOpenHere,
		retry: false,
	});
	const servers = (fleet.data?.clients ?? [])
		.filter(({ member }) => member?.confirmed_at)
		.map(({ id, name, member }) => ({
			id,
			name,
			address: openableAddress(member.address),
		}))
		.filter(({ address }) => address);
	if (mayOpenHere && LOGINS_HERE.includes(logins.data?.logins?.state)) {
		servers.unshift({ id: HERE, name: "This server" });
	}
	return { servers, checking: logins.isLoading };
};

const OpenClients = ({ server }) =>
	server.id === HERE ? (
		<Link to={CLIENTS_PATH} className={OPEN}>
			Open Clients
		</Link>
	) : (
		<a
			href={new URL(CLIENTS_PATH, server.address).href}
			target="_blank"
			rel="noopener noreferrer"
			aria-label={`Open Clients on ${server.name} in a new tab`}
			className={OPEN}
		>
			Open Clients
			<ExternalLink className="h-4 w-4" aria-hidden="true" />
		</a>
	);

const SharedWorkspaceForm = ({ homeUsable, onAddInstall, onBack, onClose }) => {
	const selectId = useId();
	const [chosen, setChosen] = useState("");
	const { servers, checking } = useWorkspaceServers();
	const server =
		servers.length === 1
			? servers[0]
			: servers.find((entry) => entry.id === chosen);
	const none = !checking && servers.length === 0;

	return (
		<FleetDialog
			title="Add client to a shared workspace"
			icon={Building2}
			onClose={onClose}
			footer={
				<>
					<CancelButton onClick={onBack}>Back</CancelButton>
					{none && (
						<button
							type="button"
							onClick={onAddInstall}
							disabled={!homeUsable}
							className={`${OPEN} disabled:cursor-not-allowed disabled:opacity-50`}
						>
							Add the client install
						</button>
					)}
					{!checking && server && <OpenClients server={server} />}
				</>
			}
		>
			{checking && (
				<div className="flex justify-center py-8">
					<RefreshCw
						className="h-6 w-6 animate-spin text-primary-600"
						aria-label="Loading"
					/>
				</div>
			)}
			{none && (
				<FleetNotice tone="info">
					<p>
						There is no server to choose yet. The client install, the PatchMon
						that holds your shared workspace, has to be in your fleet first. Add
						it with a join code, the same way as a client with its own server.
					</p>
					{!homeUsable && (
						<p className="mt-1">
							This server's URL has to be put right before you can make a code.
						</p>
					)}
				</FleetNotice>
			)}
			{!checking && servers.length > 0 && (
				<>
					<div>
						<label htmlFor={selectId} className="label mb-1">
							Where does the shared workspace run?
						</label>
						<select
							id={selectId}
							value={server?.id ?? ""}
							onChange={(event) => setChosen(event.target.value)}
							className="input"
						>
							{servers.length > 1 && (
								<option value="" disabled>
									Choose a server
								</option>
							)}
							{servers.map(({ id, name, address }) => (
								<option key={id} value={id}>
									{address ? `${name}, ${address}` : name}
								</option>
							))}
						</select>
					</div>
					<div className="text-sm text-secondary-700 dark:text-secondary-200">
						<p className="font-medium text-secondary-900 dark:text-white">
							Next, on that server:
						</p>
						<ol className="mt-1 list-decimal space-y-1 pl-5">
							{STEPS.map((step) => (
								<li key={step}>{step}</li>
							))}
						</ol>
					</div>
					<p className="text-sm text-secondary-600 dark:text-secondary-300">
						You finish it there. Nothing is added to the Fleet page, and you
						need no join code.
					</p>
				</>
			)}
		</FleetDialog>
	);
};

export default SharedWorkspaceForm;
