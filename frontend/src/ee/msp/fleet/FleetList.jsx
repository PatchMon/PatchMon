import { Edit2 } from "lucide-react";
import InfoTooltip from "../../../components/ui/InfoTooltip";
import { statTone } from "../../../components/ui/StatPill";
import TableShell from "../../../components/ui/TableShell";
import { formatDate, formatRelativeTime } from "../../../utils/api";
import ClientActions from "./ClientActions";
import {
	ACTIVE_HOSTS_TEXT,
	clientStatus,
	licenceText,
	memberPlace,
} from "./fleetText";
import { holdsLicence, providedLicence } from "./providedText";

const TH =
	"px-3 py-2 text-left text-xs font-medium text-secondary-500 dark:text-white whitespace-nowrap";
const TD = "px-3 py-2 text-sm text-secondary-900 dark:text-white";
const MUTED = "text-xs text-secondary-500 dark:text-secondary-400";

const When = ({ at }) => (
	<span title={formatDate(at)}>{formatRelativeTime(at)}</span>
);

const ClientName = ({ client, canRename, onRename }) => {
	const place = memberPlace(client.member);
	return (
		<div className="min-w-0">
			<div className="flex items-center gap-1">
				<span className="font-medium [overflow-wrap:anywhere]">
					{client.name}
				</span>
				{canRename && (
					<button
						type="button"
						onClick={() => onRename(client)}
						aria-label={`Rename ${client.name}`}
						className="inline-flex min-h-[44px] min-w-[44px] flex-shrink-0 items-center justify-center rounded text-secondary-400 hover:bg-secondary-100 hover:text-secondary-600 dark:hover:bg-secondary-700 dark:hover:text-secondary-200 md:h-6 md:min-h-0 md:w-6 md:min-w-0"
					>
						<Edit2 className="h-3.5 w-3.5" />
					</button>
				)}
			</div>
			{place && (
				<p className={`${MUTED} [overflow-wrap:anywhere]`}>
					{place}
					{!client.member.confirmed_at && " (not confirmed)"}
				</p>
			)}
			{client.reference && (client.licence || client.provide_licence) && (
				<p className={MUTED}>
					Reference <span className="font-mono">{client.reference}</span>
				</p>
			)}
		</div>
	);
};

const ClientStatus = ({ client }) => {
	const { label, badge, about } = clientStatus(client);
	const { member, code, ended } = client;
	return (
		<div className="flex flex-col items-start gap-1">
			<span className="inline-flex items-center gap-1">
				<span className={`${badge} whitespace-nowrap`}>{label}</span>
				<InfoTooltip content={about} label={`About the status "${label}"`} />
			</span>
			{member && !member.confirmed_at && (
				<p className={MUTED}>
					Joined <When at={member.joined_at} />
				</p>
			)}
			{member?.confirmed_by_code && (
				<p className={MUTED}>Confirmed by its code</p>
			)}
			{member?.paused && (
				<p className={MUTED}>
					Since <When at={member.paused.at} />.{" "}
					{member.paused.ip === member.ip
						? `Both reports came from ${member.ip}.`
						: `Reports came from ${member.ip} and ${member.paused.ip}.`}
				</p>
			)}
			{member?.same_server && (
				<p className="text-xs text-warning-600 dark:text-warning-400">
					Same server as another client
				</p>
			)}
			{ended && (
				<p className={MUTED}>
					{ended.reason === "left" ? "Left" : "Marked not ours"}{" "}
					<When at={ended.at} />
				</p>
			)}
			{code && (
				<p className={MUTED}>
					{member ? "New code" : "Code"} ends <When at={code.expires_at} />
					{code.confirms_itself && ", confirms itself"}
					{client.provide_licence && ", with a licence"}
				</p>
			)}
		</div>
	);
};

const Count = ({ value, tone }) =>
	value == null ? (
		<span className={MUTED}>-</span>
	) : (
		<span
			className={`tabular-nums ${tone ? statTone(value > 0, tone).valueClass : ""}`}
		>
			{value}
		</span>
	);

const HostCount = ({ client, summary }) => (
	<>
		<Count value={summary?.hosts?.total} />
		{summary?.hosts?.active_30d != null && (
			<span className={`${MUTED} block whitespace-nowrap`}>
				{summary.hosts.active_30d} in 30 days
			</span>
		)}
		{holdsLicence(client) && client.licence.hosts != null && (
			<span className={`${MUTED} block whitespace-nowrap`}>
				{client.licence.hosts} on your licence
			</span>
		)}
	</>
);

const SecurityCount = ({ summary }) => (
	<>
		<Count value={summary?.hosts?.security} tone="danger" />
		{summary?.security_updates > 0 && (
			<span className={`${MUTED} block whitespace-nowrap`}>
				{summary.security_updates}{" "}
				{summary.security_updates === 1 ? "package" : "packages"}
			</span>
		)}
	</>
);

const LastReport = ({ client }) => {
	const { member } = client;
	if (!member) return <span className={MUTED}>-</span>;
	return (
		<>
			<When at={member.last_report_at} />
			{member.answering === false && client.status !== "not_answering" && (
				<span className="block text-xs text-danger-600 dark:text-danger-400">
					Not answering
				</span>
			)}
		</>
	);
};

const LicenceText = ({ client }) => {
	const provided = providedLicence(client);
	if (!provided) return licenceText(client.member?.summary?.licence) ?? "-";
	return provided.attention ? (
		<span className="text-warning-700 dark:text-warning-300">
			{provided.text}
		</span>
	) : (
		provided.text
	);
};

const Text = ({ value }) => value ?? <span className={MUTED}>-</span>;

const ActiveHostsInfo = () => (
	<InfoTooltip
		content={ACTIVE_HOSTS_TEXT}
		label="About hosts in the last 30 days"
	/>
);

const COLUMNS = [
	{ label: "Client" },
	{ label: "Status" },
	{ label: "Hosts", info: true },
	{ label: "Outdated hosts", short: "Outdated" },
	{ label: "Hosts with security updates", short: "Security" },
	{ label: "Last report" },
];

const FleetList = ({ clients, access, busyId, onAction, onRename }) => {
	const canRename = access.canManage && !access.ended;
	const actions = (client) => (
		<ClientActions
			client={client}
			{...access}
			busy={busyId === client.id}
			onAction={onAction}
		/>
	);

	return (
		<>
			<ul className="grid gap-3 md:grid-cols-2 xl:hidden" data-glass-table>
				{clients.map((client) => {
					const summary = client.member?.summary;
					return (
						<li key={client.id} className="card flex flex-col gap-3 p-4">
							<ClientName
								client={client}
								canRename={canRename}
								onRename={onRename}
							/>
							<ClientStatus client={client} />
							{client.member && (
								<dl className="grid grid-cols-2 gap-3 text-sm text-secondary-900 dark:text-white">
									<div>
										<dt className={MUTED}>
											Hosts <ActiveHostsInfo />
										</dt>
										<dd>
											<HostCount client={client} summary={summary} />
										</dd>
									</div>
									<div>
										<dt className={MUTED}>Outdated hosts</dt>
										<dd>
											<Count value={summary?.hosts?.outdated} tone="warning" />
										</dd>
									</div>
									<div>
										<dt className={MUTED}>Hosts with security updates</dt>
										<dd>
											<SecurityCount summary={summary} />
										</dd>
									</div>
									<div>
										<dt className={MUTED}>Last report</dt>
										<dd>
											<LastReport client={client} />
										</dd>
									</div>
									<div>
										<dt className={MUTED}>Version</dt>
										<dd className="[overflow-wrap:anywhere]">
											<Text value={summary?.version} />
										</dd>
									</div>
									<div>
										<dt className={MUTED}>Licence</dt>
										<dd>
											<LicenceText client={client} />
										</dd>
									</div>
								</dl>
							)}
							{actions(client)}
						</li>
					);
				})}
			</ul>
			<div className="card hidden p-3 xl:block">
				<TableShell>
					<table
						className="min-w-full divide-y divide-secondary-200 dark:divide-secondary-600"
						aria-label="Clients"
					>
						<thead className="bg-secondary-50 dark:bg-secondary-700">
							<tr>
								{COLUMNS.map(({ label, short, info }) => (
									<th
										key={label}
										scope="col"
										title={short && label}
										className={TH}
									>
										{short ? (
											<>
												<span aria-hidden="true">{short}</span>
												<span className="sr-only">{label}</span>
											</>
										) : (
											label
										)}
										{info && (
											<>
												{" "}
												<ActiveHostsInfo />
											</>
										)}
									</th>
								))}
								<th scope="col" className={TH}>
									<span className="sr-only">Actions</span>
								</th>
							</tr>
						</thead>
						<tbody className="divide-y divide-secondary-200 bg-white dark:divide-secondary-600 dark:bg-secondary-800">
							{clients.map((client) => {
								const summary = client.member?.summary;
								return (
									<tr
										key={client.id}
										className="transition-colors hover:bg-secondary-50 dark:hover:bg-secondary-700"
									>
										<td className={`${TD} min-w-[10.5rem] max-w-[18rem]`}>
											<ClientName
												client={client}
												canRename={canRename}
												onRename={onRename}
											/>
										</td>
										<td className={`${TD} min-w-[9rem]`}>
											<ClientStatus client={client} />
										</td>
										<td className={TD}>
											<HostCount client={client} summary={summary} />
										</td>
										<td className={TD}>
											<Count value={summary?.hosts?.outdated} tone="warning" />
										</td>
										<td className={TD}>
											<SecurityCount summary={summary} />
										</td>
										<td className={`${TD} min-w-[8.5rem] max-w-[14rem]`}>
											<LastReport client={client} />
											{summary && (
												<div className={`${MUTED} [overflow-wrap:anywhere]`}>
													<p>Version: {summary.version ?? "-"}</p>
													<p>
														Licence: <LicenceText client={client} />
													</p>
												</div>
											)}
										</td>
										<td className={`${TD} min-w-[13.5rem]`}>
											{actions(client)}
										</td>
									</tr>
								);
							})}
						</tbody>
					</table>
				</TableShell>
			</div>
		</>
	);
};

export default FleetList;
