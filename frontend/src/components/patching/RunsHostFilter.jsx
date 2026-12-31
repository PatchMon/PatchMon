import { useQuery } from "@tanstack/react-query";
import { ChevronDown } from "lucide-react";
import { hostNamesQuery } from "../../queries/pageQueries";
import LoadError from "../LoadError";

const RunsHostFilter = ({ value, onChange }) => {
	const query = useQuery(hostNamesQuery);
	const hosts = query.data ?? [];
	const listed = !value || hosts.some((h) => h.id === value);
	return (
		<div className="flex-1 min-w-0">
			<label
				htmlFor="patching-runs-filter-host"
				className="block text-xs font-medium text-secondary-500 dark:text-white/80 mb-1 uppercase tracking-wider"
			>
				Host
			</label>
			<div className="relative">
				<select
					id="patching-runs-filter-host"
					value={value}
					onChange={(e) => onChange(e.target.value)}
					className="appearance-none w-full pl-3 pr-8 py-2.5 sm:py-2 min-h-[44px] sm:min-h-0 border border-secondary-300 dark:border-secondary-600 rounded-lg focus:ring-2 focus:ring-primary-500 focus:border-primary-500 bg-white dark:bg-secondary-800 text-secondary-900 dark:text-white text-sm"
				>
					<option value="">All hosts</option>
					{!listed && <option value={value}>Selected host</option>}
					{hosts.map((h) => (
						<option key={h.id} value={h.id}>
							{h.friendly_name || h.hostname || h.id}
						</option>
					))}
				</select>
				<ChevronDown className="absolute right-2 top-1/2 -translate-y-1/2 h-4 w-4 text-secondary-400 pointer-events-none" />
			</div>
			<LoadError query={query} what="the hosts" compact />
		</div>
	);
};

export default RunsHostFilter;
