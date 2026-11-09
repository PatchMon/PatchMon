import { Link } from "react-router-dom";
import { ChartCardHeader } from "../../ui/CardLinkIcon";

const ROW_CLASS =
	"relative flex w-full min-h-[44px] sm:min-h-[36px] items-center gap-3 overflow-hidden rounded-lg bg-secondary-100 dark:bg-secondary-700/50 text-left hover:ring-2 hover:ring-primary-300 dark:hover:ring-primary-600 focus-visible:outline focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-primary-500 transition-shadow";

const formatHosts = (count) =>
	`${count.toLocaleString("en-GB")} ${count === 1 ? "host" : "hosts"}`;

const ComplianceProfilesPie = ({ data, onTabChange }) => {
	const rows = (data?.profile_distribution || [])
		.map((p, i) => ({
			key: `${p.name || p.type || "unknown"}-${i}`,
			name: p.name || p.type || "Unknown",
			count: Number(p.host_count) || 0,
		}))
		.filter((row) => row.count > 0)
		.sort((a, b) => b.count - a.count || a.name.localeCompare(b.name));
	const max = rows.reduce((m, row) => Math.max(m, row.count), 0);

	const link = onTabChange
		? {
				onClick: () => onTabChange("scan-results"),
				label: "View scan results",
			}
		: {
				to: "/compliance",
				state: { complianceTab: "scan-results" },
				label: "View scan results",
			};

	const rowContent = (row) => (
		<>
			<span
				aria-hidden="true"
				className="absolute inset-y-0 left-0 rounded-lg bg-primary-200 dark:bg-primary-800"
				style={{ width: `${(row.count / max) * 100}%`, minWidth: "4px" }}
			/>
			<span className="relative min-w-0 flex-1 py-1.5 pl-3 text-sm font-medium leading-snug text-secondary-900 dark:text-white break-words">
				{row.name}
			</span>
			<span className="relative flex-shrink-0 pr-3 text-sm font-semibold tabular-nums text-secondary-900 dark:text-white">
				{row.count.toLocaleString("en-GB")}
			</span>
		</>
	);

	return (
		<div className="card p-4 sm:p-6 w-full h-full flex flex-col">
			<ChartCardHeader title="Compliance Profiles in Use" link={link} />
			<div className="flex-1 min-h-0">
				{rows.length > 0 ? (
					<ul
						className="flex flex-col gap-1.5 h-full overflow-y-auto pr-1"
						aria-label="Hosts by compliance profile"
					>
						{rows.map((row) => {
							const label = `${row.name}: ${formatHosts(row.count)}, view scan results`;
							return (
								<li key={row.key}>
									{onTabChange ? (
										<button
											type="button"
											onClick={() => onTabChange("scan-results")}
											aria-label={label}
											title={`${row.name}: ${formatHosts(row.count)}`}
											className={ROW_CLASS}
										>
											{rowContent(row)}
										</button>
									) : (
										<Link
											to="/compliance"
											state={{ complianceTab: "scan-results" }}
											aria-label={label}
											title={`${row.name}: ${formatHosts(row.count)}`}
											className={ROW_CLASS}
										>
											{rowContent(row)}
										</Link>
									)}
								</li>
							);
						})}
					</ul>
				) : (
					<div className="flex items-center justify-center h-full text-secondary-500 dark:text-white text-sm">
						No profile data yet
					</div>
				)}
			</div>
		</div>
	);
};

export default ComplianceProfilesPie;
