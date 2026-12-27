import { useQuery } from "@tanstack/react-query";
import { AlertTriangle, Link2, RefreshCw } from "lucide-react";
import { mcpConnectionsQuery } from "../../queries/pageQueries";
import { mcpAPI } from "../../utils/mcpApi";
import McpConnectionsTable from "./McpConnectionsTable";
import { useRevokeConnection } from "./useRevokeConnection";

const MyMcpConnections = () => {
	const { data, isLoading, isError, refetch } = useQuery(mcpConnectionsQuery);
	const revoke = useRevokeConnection({
		queryKey: mcpConnectionsQuery.queryKey,
		revoke: mcpAPI.revokeConnection,
		whose: "on your behalf",
	});

	return (
		<div className="flex flex-col gap-4">
			<div>
				<h3 className="text-lg font-medium text-secondary-900 dark:text-white mb-1">
					Connected applications
				</h3>
				<p className="text-sm text-secondary-500 dark:text-secondary-400">
					AI assistants you have allowed to use PatchMon with your account.
					Revoking one signs it out straight away.
				</p>
			</div>

			{isLoading ? (
				<div className="flex items-center justify-center py-8">
					<RefreshCw className="h-6 w-6 animate-spin text-primary-600" />
				</div>
			) : isError && !data ? (
				<div className="bg-danger-50 dark:bg-danger-900/30 border border-danger-200 dark:border-danger-700 rounded-md p-4">
					<div className="flex">
						<AlertTriangle className="h-5 w-5 text-danger-400 flex-shrink-0" />
						<div className="ml-3">
							<p className="text-sm font-medium text-danger-800 dark:text-danger-200">
								Unable to load connected applications
							</p>
							<button
								type="button"
								onClick={() => refetch()}
								className="mt-2 btn-danger text-xs min-h-[44px] md:min-h-0"
							>
								Try again
							</button>
						</div>
					</div>
				</div>
			) : data?.length ? (
				<McpConnectionsTable
					connections={data}
					onRevoke={revoke}
					label="Connected applications"
				/>
			) : (
				<div className="text-center py-8">
					<Link2 className="h-12 w-12 text-secondary-400 mx-auto mb-4" />
					<p className="text-secondary-500 dark:text-white">
						No connected applications
					</p>
					<p className="text-sm text-secondary-400 dark:text-white mt-2">
						When you approve an AI assistant, it appears here.
					</p>
				</div>
			)}
		</div>
	);
};

export default MyMcpConnections;
