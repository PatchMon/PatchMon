import TableShell from "../../../components/ui/TableShell";
import { ActiveHostsInfo, Count, MUTED, TD, TH } from "./fleetCells";

const NUMBERS = [
	{ key: "hosts", label: "Hosts" },
	{ key: "active_30d", label: "In 30 days", info: true },
	{ key: "outdated", label: "Outdated hosts", tone: "warning" },
	{ key: "security", label: "Hosts with security updates", tone: "danger" },
];

const Label = ({ label, info }) => (
	<>
		{label}
		{info && (
			<>
				{" "}
				<ActiveHostsInfo />
			</>
		)}
	</>
);

const RowName = ({ row }) => {
	if (row.whole) return <span className="italic">All of its hosts</span>;
	return row.name === null ? (
		<span className="italic">Not assigned to a client</span>
	) : (
		<span className="font-medium">{row.name}</span>
	);
};

const ClientTotalsTable = ({ rows, label, withServer = false }) => {
	const keyed = rows.map((row, index) => ({ row, key: `${index}` }));
	return (
		<>
			<ul className="flex flex-col gap-2 md:hidden" aria-label={label}>
				{keyed.map(({ row, key }) => (
					<li
						key={key}
						className="rounded-md border border-secondary-200 p-3 text-sm text-secondary-900 dark:border-secondary-600 dark:text-white"
					>
						<p className="[overflow-wrap:anywhere]">
							<RowName row={row} />
						</p>
						{withServer && (
							<p className={`${MUTED} [overflow-wrap:anywhere]`}>
								{row.server}
							</p>
						)}
						<dl className="mt-2 grid grid-cols-2 gap-2">
							{NUMBERS.map(({ key: field, label: name, info, tone }) => (
								<div key={field}>
									<dt className={MUTED}>
										<Label label={name} info={info} />
									</dt>
									<dd>
										<Count value={row[field]} tone={tone} />
									</dd>
								</div>
							))}
						</dl>
					</li>
				))}
			</ul>
			<TableShell className="hidden md:block">
				<table
					className="min-w-full divide-y divide-secondary-200 dark:divide-secondary-600"
					aria-label={label}
				>
					<thead className="bg-secondary-50 dark:bg-secondary-700">
						<tr>
							<th scope="col" className={TH}>
								Client
							</th>
							{withServer && (
								<th scope="col" className={TH}>
									Server
								</th>
							)}
							{NUMBERS.map(({ key, label: name, info }) => (
								<th key={key} scope="col" className={TH}>
									<Label label={name} info={info} />
								</th>
							))}
						</tr>
					</thead>
					<tbody className="divide-y divide-secondary-200 bg-white dark:divide-secondary-600 dark:bg-secondary-800">
						{keyed.map(({ row, key }) => (
							<tr key={key}>
								<td className={`${TD} max-w-xs [overflow-wrap:anywhere]`}>
									<RowName row={row} />
								</td>
								{withServer && (
									<td className={`${TD} max-w-xs [overflow-wrap:anywhere]`}>
										{row.server}
									</td>
								)}
								{NUMBERS.map(({ key: field, tone }) => (
									<td key={field} className={TD}>
										<Count value={row[field]} tone={tone} />
									</td>
								))}
							</tr>
						))}
					</tbody>
				</table>
			</TableShell>
		</>
	);
};

export default ClientTotalsTable;
