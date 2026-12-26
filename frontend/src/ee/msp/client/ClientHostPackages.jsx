import { CheckCircle, Package, Search } from "lucide-react";
import { useMemo, useState } from "react";
import { Link } from "react-router-dom";
import TableShell from "../../../components/ui/TableShell";
import Toggle from "../../../components/ui/Toggle";
import {
	EmptyState,
	Pager,
	SearchBox,
	TABLE_CLASS,
	TBODY_CLASS,
	TD_CLASS,
	TH_CLASS,
	THEAD_CLASS,
	useDebouncedValue,
} from "../vulnParts";

const PAGE_SIZE = 50;

const UpdateBadge = ({ row }) => {
	if (!row.needs_update)
		return <span className="badge-success">Up to date</span>;
	return row.is_security_update ? (
		<span className="badge-danger">Security update</span>
	) : (
		<span className="badge-warning">Update available</span>
	);
};

const PackageLink = ({ row }) => (
	<Link
		to={`/packages/${encodeURIComponent(row.package_id)}`}
		className="font-medium text-primary-600 hover:underline dark:text-primary-400"
	>
		{row.packages?.name}
	</Link>
);

const ClientHostPackages = ({ packages }) => {
	const [search, setSearch] = useState("");
	const [onlyUpdates, setOnlyUpdates] = useState(true);
	const [page, setPage] = useState(1);
	const term = useDebouncedValue(search.trim().toLowerCase());

	const rows = useMemo(
		() =>
			(packages || []).filter(
				(row) =>
					(!onlyUpdates || row.needs_update) &&
					(!term || row.packages?.name?.toLowerCase().includes(term)),
			),
		[packages, onlyUpdates, term],
	);
	const pages = Math.max(1, Math.ceil(rows.length / PAGE_SIZE));
	const current = Math.min(page, pages);
	const visible = rows.slice((current - 1) * PAGE_SIZE, current * PAGE_SIZE);

	const change = (apply) => (value) => {
		apply(value);
		setPage(1);
	};

	return (
		<div className="card flex flex-col gap-4 p-4 sm:p-6">
			<div className="flex flex-col gap-3 sm:flex-row sm:items-center">
				<SearchBox
					value={search}
					onChange={change(setSearch)}
					placeholder="Search packages"
				/>
				<Toggle
					checked={onlyUpdates}
					onChange={change(setOnlyUpdates)}
					label="Only pending updates"
					size="sm"
					className="whitespace-nowrap"
				/>
			</div>

			{rows.length === 0 ? (
				term ? (
					<EmptyState icon={Search} title="No packages match your search" />
				) : onlyUpdates && packages?.length > 0 ? (
					<EmptyState icon={CheckCircle} title="Every package is up to date" />
				) : (
					<EmptyState icon={Package} title="No packages reported yet" />
				)
			) : (
				<>
					<TableShell className="hidden md:block">
						<table className={TABLE_CLASS}>
							<thead className={THEAD_CLASS}>
								<tr>
									<th className={TH_CLASS}>Package</th>
									<th className={TH_CLASS}>Installed</th>
									<th className={TH_CLASS}>Available</th>
									<th className={TH_CLASS}>Status</th>
								</tr>
							</thead>
							<tbody className={TBODY_CLASS}>
								{visible.map((row) => (
									<tr key={row.id} className="row-hover">
										<td className={TD_CLASS}>
											<PackageLink row={row} />
										</td>
										<td className={`${TD_CLASS} font-mono text-xs`}>
											{row.current_version || "-"}
										</td>
										<td className={`${TD_CLASS} font-mono text-xs`}>
											{(row.needs_update && row.available_version) || "-"}
										</td>
										<td className={TD_CLASS}>
											<UpdateBadge row={row} />
										</td>
									</tr>
								))}
							</tbody>
						</table>
					</TableShell>
					<ul className="space-y-3 md:hidden" data-glass-table>
						{visible.map((row) => (
							<li key={row.id} className="card space-y-2 p-4 text-sm">
								<div className="flex items-start justify-between gap-2">
									<PackageLink row={row} />
									<UpdateBadge row={row} />
								</div>
								<p className="break-all font-mono text-xs text-secondary-600 dark:text-secondary-300">
									{row.current_version}
									{row.needs_update &&
										row.available_version &&
										` to ${row.available_version}`}
								</p>
							</li>
						))}
					</ul>
					<Pager
						page={current}
						pageSize={PAGE_SIZE}
						total={rows.length}
						onPage={setPage}
					/>
				</>
			)}
		</div>
	);
};

export default ClientHostPackages;
