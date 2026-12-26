import { keepPreviousData, useQuery } from "@tanstack/react-query";
import { useEffect, useId, useState } from "react";
import {
	Pager,
	SearchBox,
	useDebouncedValue,
} from "../../vulnerabilities/shared";
import ClientTotalsTable from "./ClientTotalsTable";
import { clientTotalsQuery } from "./fleetApi";
import LoadFailed from "./LoadFailed";

const PAGE_SIZE = 50;

export const hasClientTotals = ({ own, clients }) =>
	Boolean(own?.clients?.some(({ name }) => name !== null)) ||
	clients.some(({ member }) => member?.client_count > 0);

const AllClients = ({ clients }) => {
	const titleId = useId();
	const [search, setSearch] = useState("");
	const [page, setPage] = useState(1);
	const term = useDebouncedValue(search.trim());
	const { data, error, refetch } = useQuery({
		...clientTotalsQuery({
			search: term,
			offset: (page - 1) * PAGE_SIZE,
			limit: PAGE_SIZE,
		}),
		placeholderData: keepPreviousData,
	});
	const pages = Math.max(1, Math.ceil((data?.total ?? 0) / PAGE_SIZE));
	useEffect(() => {
		if (data && page > pages) setPage(pages);
	}, [data, page, pages]);

	const sharing = new Set(
		clients
			.filter(({ member }) => member?.client_count != null)
			.map(({ id }) => id),
	);
	const rows = (data?.rows ?? []).map((row) => ({
		...row,
		whole: row.server_id !== null && !sharing.has(row.server_id),
	}));

	return (
		<section
			aria-labelledby={titleId}
			className="card flex flex-col gap-4 p-4 sm:p-6"
		>
			<div>
				<h2
					id={titleId}
					className="text-lg font-medium text-secondary-900 dark:text-white"
				>
					Clients on all servers
				</h2>
				<p className="mt-1 text-sm text-secondary-600 dark:text-secondary-300">
					The most hosts first. A server that does not share totals per client
					is one line.
				</p>
			</div>
			<SearchBox
				value={search}
				onChange={(value) => {
					setSearch(value);
					setPage(1);
				}}
				placeholder="Search clients or servers"
			/>
			{error && <LoadFailed error={error} onRetry={refetch} />}
			{!error && !data && (
				<p className="text-sm text-secondary-600 dark:text-secondary-300">
					Loading clients...
				</p>
			)}
			{!error && data && rows.length === 0 && (
				<p className="py-6 text-center text-sm text-secondary-600 dark:text-secondary-300">
					{term
						? "No clients or servers match your search"
						: "No hosts to show yet"}
				</p>
			)}
			{!error && rows.length > 0 && (
				<div>
					<ClientTotalsTable
						rows={rows}
						label="Clients on all servers"
						withServer
					/>
					<Pager
						page={page}
						pageSize={PAGE_SIZE}
						total={data.total}
						onPage={setPage}
					/>
				</div>
			)}
		</section>
	);
};

export default AllClients;
