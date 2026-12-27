import { useQuery } from "@tanstack/react-query";
import { useState } from "react";
import { Pager } from "../../vulnerabilities/shared";
import ClientTotalsTable from "./ClientTotalsTable";
import { serverClientsQuery } from "./fleetApi";
import { MUTED } from "./fleetCells";
import LoadFailed from "./LoadFailed";

const PAGE_SIZE = 50;

const ServerClients = ({ client }) => {
	const [page, setPage] = useState(1);
	const { data, error, refetch } = useQuery(serverClientsQuery(client.id));
	if (error && !data) return <LoadFailed error={error} onRetry={refetch} />;
	if (!data) return <p className={MUTED}>Loading clients...</p>;

	const rows = data.client.member?.clients ?? [];
	if (rows.length === 0) {
		return (
			<p className={MUTED}>This server does not share totals per client now.</p>
		);
	}
	const shown = Math.min(page, Math.ceil(rows.length / PAGE_SIZE));
	return (
		<>
			<ClientTotalsTable
				rows={rows.slice((shown - 1) * PAGE_SIZE, shown * PAGE_SIZE)}
				label={`Clients on the server of ${client.name}`}
			/>
			{rows.length > PAGE_SIZE && (
				<Pager
					page={shown}
					pageSize={PAGE_SIZE}
					total={rows.length}
					onPage={setPage}
				/>
			)}
		</>
	);
};

export default ServerClients;
