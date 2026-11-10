import { useQuery } from "@tanstack/react-query";
import { Link2 } from "lucide-react";
import api from "../utils/api";

export default function McpConnectionsLink() {
	const { data, isError, error } = useQuery({
		queryKey: ["mcp-grants"],
		queryFn: async () => {
			try {
				const response = await api.get("/auth/mcp-grants");
				return Array.isArray(response.data) ? response.data : null;
			} catch (error) {
				// The optional MCP routes do not exist when the feature is disabled.
				if (error.response?.status === 404) return null;
				throw error;
			}
		},
		retry: false,
	});

	if (!data && !isError) return null;
	if (isError && error.response?.status === 401) return null;

	return (
		<section className="border border-secondary-200 dark:border-secondary-700 rounded-lg p-4">
			<div className="flex items-start gap-3">
				<Link2 className="h-5 w-5 mt-1 text-primary-600" aria-hidden="true" />
				<div>
					<h4 className="font-medium text-secondary-900 dark:text-white">
						Connected applications
					</h4>
					<p className="text-sm text-secondary-500 dark:text-white mt-1">
						Review and revoke access granted to AI clients through MCP.
					</p>
					{isError ? (
						<p role="alert" className="text-sm text-red-600 mt-1">
							Unable to load application connections. Open the management page
							to try again.
						</p>
					) : (
						<p className="text-sm text-secondary-500 dark:text-white mt-1">
							{data.length} active{" "}
							{data.length === 1 ? "connection" : "connections"}
						</p>
					)}
					<a
						href="/oauth/connections"
						className="inline-block mt-3 text-sm font-medium text-primary-600 hover:underline"
					>
						Manage application access
					</a>
				</div>
			</div>
		</section>
	);
}
