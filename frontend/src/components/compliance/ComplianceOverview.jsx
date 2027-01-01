import { useQuery, useQueryClient } from "@tanstack/react-query";
import { formatDistanceToNow } from "date-fns";
import {
	AlertTriangle,
	BarChart3,
	CheckCircle,
	Clock,
	Container,
	Laptop,
	PieChart as PieChartIcon,
	RefreshCw,
	Server,
	Wifi,
	WifiOff,
} from "lucide-react";
import { useEffect, useRef } from "react";
import { Doughnut } from "react-chartjs-2";
import { Link, useNavigate, useSearchParams } from "react-router-dom";
import {
	Bar,
	BarChart,
	Cell,
	ResponsiveContainer,
	Tooltip,
	XAxis,
	YAxis,
} from "recharts";
import { useTheme } from "../../contexts/ThemeContext";
import { usePageRefresh } from "../../hooks/usePageRefresh";
import {
	complianceActiveScansQuery,
	complianceDashboardQuery,
} from "../../queries/pageQueries";
import {
	PROFILE_TYPES,
	profileTypeLabel,
} from "../../utils/complianceProfiles";
import { scanWaitsForHost } from "../../utils/complianceStatus";
import ErrorPanel from "../ErrorPanel";
import PageHeader, { HeaderIconButton } from "../layout/PageHeader";
import RunApiCredential from "../patching/RunApiCredential";
import ComplianceCoverageNote from "./ComplianceCoverageNote";
import ComplianceStats from "./ComplianceStats";
import {
	ComplianceProfilesPie,
	FailuresBySeverityDoughnut,
	HostComplianceStatusBar,
	LastScanAgeBar,
	OpenSCAPDistributionDoughnut,
} from "./widgets";
import { getDoughnutOptions } from "./widgets/chartOptions";

const CustomTooltip = ({ active, payload, label, type }) => {
	if (!active || !payload || payload.length === 0) return null;

	const getTitle = () => {
		if (type === "hostStatus") return `${label} Hosts`;
		if (type === "severity") return `${label} Severity`;
		if (type === "scoreRange") return `Score: ${label}`;
		if (type === "profile") return label;
		if (type === "scanAge") return `${label}`;
		return label;
	};

	return (
		<div className="bg-gray-900 border border-gray-700 rounded-lg px-3 py-2 shadow-lg">
			<p className="text-white font-medium text-sm mb-1">{getTitle()}</p>
			<div className="space-y-1">
				{payload.map((entry) => {
					let name = entry.name;
					let color = entry.color;

					if (name === "openscap") {
						name = "OpenSCAP";
						color = "#22c55e";
					} else if (name === "dockerBench") {
						name = "Docker Bench";
						color = "#3b82f6";
					} else if (name === "mscp") {
						name = "mSCP (macOS)";
						color = "#8b5cf6";
					} else if (name === "windows-baseline") {
						name = "Windows baseline";
						color = "#06b6d4";
					} else if (name === "count") {
						name = "Scans";
					} else if (name === "host_count") {
						name = "Hosts";
					}

					return (
						<div
							key={`entry-${entry.name || entry.dataKey}`}
							className="flex items-center justify-between gap-4 text-sm"
						>
							<div className="flex items-center gap-2">
								<div
									className="w-2.5 h-2.5 rounded-sm"
									style={{ backgroundColor: color }}
								/>
								<span className="text-gray-300">{name}</span>
							</div>
							<span className="text-white font-medium">
								{entry.value?.toLocaleString()}
							</span>
						</div>
					);
				})}
			</div>
		</div>
	);
};

const ComplianceOverview = () => {
	const queryClient = useQueryClient();
	const navigate = useNavigate();
	const { isDark } = useTheme();
	const [searchParams] = useSearchParams();
	const urlProfileType = searchParams.get("profile_type");
	const profileTypeFilter = PROFILE_TYPES.includes(urlProfileType)
		? urlProfileType
		: "all";

	const { data: activeScansData } = useQuery(complianceActiveScansQuery);
	const hasActiveScans = (activeScansData?.activeScans?.length ?? 0) > 0;
	const {
		data: dashboard,
		isLoading,
		error,
	} = useQuery({
		...complianceDashboardQuery,
		refetchInterval: hasActiveScans ? 30000 : 120000,
	});
	const { refresh, isRefreshing } = usePageRefresh([
		complianceDashboardQuery.queryKey,
		complianceActiveScansQuery.queryKey,
	]);

	const prevActiveScanIds = useRef(null);
	useEffect(() => {
		const ids = new Set(
			(activeScansData?.activeScans || []).map((scan) => scan.id),
		);
		const prev = prevActiveScanIds.current;
		if (prev && [...prev].some((id) => !ids.has(id))) {
			queryClient.invalidateQueries({
				queryKey: complianceDashboardQuery.queryKey,
			});
		}
		prevActiveScanIds.current = ids;
	}, [activeScansData, queryClient]);

	const header = (
		<PageHeader
			actions={
				<HeaderIconButton
					icon={RefreshCw}
					label="Refresh compliance data"
					onClick={() => refresh()}
					disabled={isRefreshing}
					spinning={isRefreshing}
				/>
			}
		/>
	);

	if (isLoading) {
		return (
			<>
				{header}
				<div className="page-fallback-delayed flex items-center justify-center h-64">
					<RefreshCw className="h-8 w-8 animate-spin text-primary-600" />
				</div>
			</>
		);
	}

	if (error && !dashboard) {
		return (
			<>
				{header}
				<ErrorPanel
					title="Could not load compliance dashboard"
					error={error}
					onRetry={refresh}
				/>
			</>
		);
	}

	const {
		summary,
		recent_scans,
		severity_by_profile_type,
		docker_bench_by_section,
		scan_age_distribution,
		profile_type_stats,
	} = dashboard || {};

	const activeScans = activeScansData?.activeScans || [];
	const statsFor = (type) => profile_type_stats?.find((p) => p.type === type);
	const openscapStats = statsFor("openscap");
	const dockerBenchStats = statsFor("docker-bench");

	const getFilteredSummary = () => {
		if (profileTypeFilter === "all") {
			return summary;
		}
		const stats = statsFor(profileTypeFilter);
		if (!stats) return null;
		const passRate =
			stats.total_rules > 0
				? (stats.total_passed / stats.total_rules) * 100
				: 0;
		return {
			total_hosts: stats.hosts_scanned || 0,
			average_score: stats.average_score || 0,
			total_rules: stats.total_rules || 0,
			total_passed_rules: stats.total_passed || 0,
			total_failed_rules: stats.total_failed || 0,
			total_warnings: stats.total_warnings || 0,
			pass_rate: passRate,
		};
	};
	const filteredSummary = getFilteredSummary();

	const filteredScans =
		recent_scans?.filter((scan) => {
			if (profileTypeFilter === "all") return true;
			return scan.profile?.type === profileTypeFilter;
		}) || [];

	const getFilterDisplayName = () =>
		profileTypeFilter === "all"
			? "All Scans"
			: profileTypeLabel(profileTypeFilter);

	return (
		<div className="space-y-6">
			{header}
			<ComplianceStats
				summary={summary}
				onNeverScanned={() =>
					navigate("/compliance?tab=hosts", {
						state: {
							complianceTab: "hosts",
							complianceTableFilter: "never-scanned",
						},
					})
				}
			/>
			<ComplianceCoverageNote summary={summary} recentScans={recent_scans} />

			<div className="grid grid-cols-1 md:grid-cols-2 lg:grid-cols-3 gap-4 sm:gap-6 mb-6 motion-stagger">
				<FailuresBySeverityDoughnut data={dashboard} />
				<OpenSCAPDistributionDoughnut data={dashboard} />
				<ComplianceProfilesPie data={dashboard} />
				<LastScanAgeBar data={dashboard} />
				<HostComplianceStatusBar data={dashboard} />
			</div>

			{activeScans.length > 0 && (
				<div className="card p-4 border-blue-700/50 bg-blue-900/20">
					<div className="flex items-center gap-2 mb-3">
						<RefreshCw className="h-5 w-5 text-blue-400 animate-spin" />
						<h2 className="text-lg font-semibold text-blue-300">
							Scans in Progress ({activeScans.length})
						</h2>
					</div>
					<div className="grid grid-cols-1 md:grid-cols-2 lg:grid-cols-3 gap-3">
						{activeScans.map((scan) => (
							<Link
								key={scan.id}
								to={`/compliance/hosts/${scan.hostId}`}
								className={`rounded-lg p-3 border transition-colors ${
									scan.profileType === "docker-bench"
										? "bg-blue-900/20 border-blue-700/50 hover:border-blue-500"
										: scan.profileType === "mscp"
											? "bg-purple-900/20 border-purple-700/50 hover:border-purple-500"
											: scan.profileType === "windows-baseline"
												? "bg-cyan-900/20 border-cyan-700/50 hover:border-cyan-500"
												: "bg-green-900/20 border-green-700/50 hover:border-green-500"
								}`}
							>
								<div className="flex items-center justify-between mb-2">
									<span className="font-medium text-white truncate">
										{scan.hostName}
									</span>
									{scan.connected ? (
										<Wifi
											className="h-4 w-4 text-green-400"
											title="Connected"
										/>
									) : (
										<WifiOff
											className="h-4 w-4 text-red-400"
											title="Disconnected"
										/>
									)}
								</div>
								<div className="flex items-center gap-2 text-sm text-white">
									<span
										className={`px-2 py-0.5 rounded text-xs ${
											scan.profileType === "docker-bench"
												? "bg-blue-900/50 text-blue-300"
												: scan.profileType === "mscp"
													? "bg-purple-900/50 text-purple-300"
													: scan.profileType === "windows-baseline"
														? "bg-cyan-900/50 text-cyan-300"
														: "bg-green-900/50 text-green-300"
										}`}
									>
										{profileTypeLabel(scan.profileType, "Scanning...")}
									</span>
									<span className="text-xs">
										{scanWaitsForHost(scan) ? "Queued" : "Started"}{" "}
										{formatDistanceToNow(new Date(scan.startedAt), {
											addSuffix: true,
										})}
										{scanWaitsForHost(scan) ? ", waiting for the host" : ""}
									</span>
								</div>
								<RunApiCredential
									run={scan}
									colour="text-white"
									className="mt-2"
								/>
							</Link>
						))}
					</div>
				</div>
			)}

			{profileTypeFilter !== "all" && filteredSummary && (
				<>
					<div className="flex items-center gap-3 pt-2">
						<div className="flex items-center gap-2">
							{profileTypeFilter === "openscap" ? (
								<Server className="h-5 w-5 text-green-400" />
							) : profileTypeFilter === "mscp" ? (
								<Laptop className="h-5 w-5 text-purple-400" />
							) : profileTypeFilter === "windows-baseline" ? (
								<Server className="h-5 w-5 text-cyan-400" />
							) : (
								<Container className="h-5 w-5 text-blue-400" />
							)}
							<h2 className="text-lg font-semibold text-white">
								{getFilterDisplayName()} Statistics
							</h2>
						</div>
						<div className="flex-1 h-px bg-secondary-700" />
					</div>

					<div
						className={`card p-4 sm:p-5 border-2 ${
							profileTypeFilter === "openscap"
								? "border-green-700/50"
								: profileTypeFilter === "mscp"
									? "border-purple-700/50"
									: profileTypeFilter === "windows-baseline"
										? "border-cyan-700/50"
										: "border-blue-700/50"
						}`}
					>
						<div className="grid grid-cols-2 md:grid-cols-4 lg:grid-cols-6 gap-6">
							<div className="text-center">
								<p className="text-xs text-white uppercase tracking-wide mb-1">
									Hosts
								</p>
								<p className="text-3xl font-bold text-white">
									{filteredSummary.total_hosts || 0}
								</p>
							</div>
							<div className="text-center">
								<p className="text-xs text-white uppercase tracking-wide mb-1">
									Avg Score
								</p>
								<p
									className={`text-3xl font-bold ${
										filteredSummary.average_score >= 80
											? "text-green-400"
											: filteredSummary.average_score >= 60
												? "text-yellow-400"
												: "text-red-400"
									}`}
								>
									{filteredSummary.average_score?.toFixed(1) || 0}%
								</p>
							</div>
							<div className="text-center">
								<p className="text-xs text-green-400 uppercase tracking-wide mb-1">
									Passed
								</p>
								<p className="text-3xl font-bold text-green-400">
									{filteredSummary.total_passed_rules?.toLocaleString() || 0}
								</p>
							</div>
							{profileTypeFilter === "docker-bench" ? (
								<div className="text-center">
									<p className="text-xs text-yellow-400 uppercase tracking-wide mb-1">
										Warnings
									</p>
									<p className="text-3xl font-bold text-yellow-400">
										{filteredSummary.total_warnings?.toLocaleString() || 0}
									</p>
								</div>
							) : (
								<div className="text-center">
									<p className="text-xs text-red-400 uppercase tracking-wide mb-1">
										Failed
									</p>
									<p className="text-3xl font-bold text-red-400">
										{filteredSummary.total_failed_rules?.toLocaleString() || 0}
									</p>
								</div>
							)}
							<div className="text-center">
								<p className="text-xs text-white uppercase tracking-wide mb-1">
									Total Rules
								</p>
								<p className="text-3xl font-bold text-white">
									{filteredSummary.total_rules?.toLocaleString() || 0}
								</p>
							</div>
							<div className="text-center">
								<p className="text-xs text-white uppercase tracking-wide mb-1">
									Pass Rate
								</p>
								<p className="text-3xl font-bold text-white">
									{filteredSummary.total_rules > 0
										? (
												(filteredSummary.total_passed_rules /
													filteredSummary.total_rules) *
												100
											).toFixed(1)
										: 0}
									%
								</p>
							</div>
						</div>
						{(profileTypeFilter === "docker-bench" ||
							profileTypeFilter === "mscp") &&
							filteredSummary.total_rules > 0 && (
								<div className="mt-4 pt-4 border-t border-secondary-700 text-center">
									<span className="text-sm text-white">Warning Rate: </span>
									<span className="text-sm font-bold text-yellow-400">
										{(
											(filteredSummary.total_warnings /
												filteredSummary.total_rules) *
											100
										).toFixed(1)}
										%
									</span>
								</div>
							)}
					</div>
				</>
			)}

			{!filteredSummary && (
				<div className="card p-8 text-center">
					<p className="text-white">
						No {getFilterDisplayName()} scan data available
					</p>
				</div>
			)}

			{profileTypeFilter === "openscap" && filteredSummary && (
				<>
					<div className="flex items-center gap-3 pt-4">
						<div className="flex items-center gap-2">
							<PieChartIcon className="h-5 w-5 text-green-400" />
							<h2 className="text-lg font-semibold text-white">
								OpenSCAP Analysis
							</h2>
						</div>
						<div className="flex-1 h-px bg-green-700/50" />
					</div>

					<div className="grid grid-cols-1 lg:grid-cols-2 gap-4">
						{openscapStats && (
							<div className="card p-4 border border-green-700/50">
								<h3 className="text-white font-medium mb-1 flex items-center gap-2">
									<CheckCircle className="h-4 w-4 text-green-400" />
									Rule Results
								</h3>
								<p className="text-xs text-secondary-500 dark:text-white mb-3">
									{(
										openscapStats.total_passed + openscapStats.total_failed
									).toLocaleString()}{" "}
									rules evaluated
								</p>
								<div className="h-40">
									<Doughnut
										data={{
											labels: ["Passed", "Failed"],
											datasets: [
												{
													data: [
														openscapStats.total_passed || 0,
														openscapStats.total_failed || 0,
													],
													backgroundColor: ["#22c55e", "#ef4444"],
													borderWidth: 0,
												},
											],
										}}
										options={getDoughnutOptions(isDark)}
									/>
								</div>
								<div className="flex justify-center gap-6 mt-2 text-sm">
									<div className="flex items-center gap-2">
										<div className="w-3 h-3 rounded-full bg-green-500" />
										<span className="text-green-400">
											Passed: {openscapStats.total_passed?.toLocaleString()}
										</span>
									</div>
									<div className="flex items-center gap-2">
										<div className="w-3 h-3 rounded-full bg-red-500" />
										<span className="text-red-400">
											Failed: {openscapStats.total_failed?.toLocaleString()}
										</span>
									</div>
								</div>
							</div>
						)}

						{severity_by_profile_type &&
							severity_by_profile_type.filter(
								(s) => s.profile_type === "openscap",
							).length > 0 &&
							(() => {
								const openscapSeverity = severity_by_profile_type.filter(
									(s) => s.profile_type === "openscap",
								);
								const totalFailures = openscapSeverity.reduce(
									(sum, s) => sum + s.count,
									0,
								);
								const severityOrder = ["critical", "high", "medium", "low"];
								const severityColors = {
									critical: "#ef4444",
									high: "#f97316",
									medium: "#eab308",
									low: "#22c55e",
								};
								const chartData = severityOrder
									.map((sev) => {
										const count =
											openscapSeverity.find((s) => s.severity === sev)?.count ||
											0;
										if (count === 0) return null;
										return {
											name: sev.charAt(0).toUpperCase() + sev.slice(1),
											count,
											color: severityColors[sev],
										};
									})
									.filter(Boolean);

								return (
									<div className="card p-4 border border-green-700/50">
										<h3 className="text-white font-medium mb-1 flex items-center gap-2">
											<AlertTriangle className="h-4 w-4 text-red-400" />
											Failures by Severity
										</h3>
										<p className="text-xs text-secondary-500 dark:text-white mb-3">
											{totalFailures.toLocaleString()} total failures
										</p>
										<div className="h-40">
											<ResponsiveContainer width="100%" height="100%">
												<BarChart data={chartData} layout="vertical">
													<XAxis type="number" stroke="#6b7280" fontSize={12} />
													<YAxis
														type="category"
														dataKey="name"
														stroke="#6b7280"
														fontSize={12}
														width={70}
													/>
													<Tooltip
														content={<CustomTooltip type="severity" />}
													/>
													<Bar dataKey="count" radius={[0, 4, 4, 0]}>
														{chartData.map((entry) => (
															<Cell
																key={`cell-${entry.name || entry.color || entry.dataKey}`}
																fill={entry.color}
															/>
														))}
													</Bar>
												</BarChart>
											</ResponsiveContainer>
										</div>
									</div>
								);
							})()}

						{filteredScans &&
							filteredScans.length > 0 &&
							(() => {
								const scoreRanges = [
									{
										range: "90-100%",
										count: filteredScans.filter((s) => s.score >= 90).length,
										color: "#22c55e",
									},
									{
										range: "80-89%",
										count: filteredScans.filter(
											(s) => s.score >= 80 && s.score < 90,
										).length,
										color: "#84cc16",
									},
									{
										range: "70-79%",
										count: filteredScans.filter(
											(s) => s.score >= 70 && s.score < 80,
										).length,
										color: "#eab308",
									},
									{
										range: "60-69%",
										count: filteredScans.filter(
											(s) => s.score >= 60 && s.score < 70,
										).length,
										color: "#f97316",
									},
									{
										range: "<60%",
										count: filteredScans.filter((s) => s.score < 60).length,
										color: "#ef4444",
									},
								];
								return (
									<div className="card p-4 border border-green-700/50">
										<h3 className="text-white font-medium mb-1 flex items-center gap-2">
											<BarChart3 className="h-4 w-4 text-green-400" />
											Score Distribution
										</h3>
										<p className="text-xs text-secondary-500 dark:text-white mb-3">
											{filteredScans.length} scans
										</p>
										<div className="h-40">
											<ResponsiveContainer width="100%" height="100%">
												<BarChart data={scoreRanges} layout="vertical">
													<XAxis type="number" stroke="#6b7280" fontSize={12} />
													<YAxis
														type="category"
														dataKey="range"
														stroke="#6b7280"
														fontSize={12}
														width={60}
													/>
													<Tooltip
														content={<CustomTooltip type="scoreRange" />}
													/>
													<Bar dataKey="count" radius={[0, 4, 4, 0]}>
														{scoreRanges.map((entry) => (
															<Cell
																key={`cell-${entry.name || entry.color || entry.dataKey}`}
																fill={entry.color}
															/>
														))}
													</Bar>
												</BarChart>
											</ResponsiveContainer>
										</div>
									</div>
								);
							})()}

						{scan_age_distribution &&
							(() => {
								const chartData = [
									{
										name: "Today",
										count: scan_age_distribution.today?.openscap || 0,
										color: "#22c55e",
									},
									{
										name: "This Week",
										count: scan_age_distribution.this_week?.openscap || 0,
										color: "#84cc16",
									},
									{
										name: "This Month",
										count: scan_age_distribution.this_month?.openscap || 0,
										color: "#eab308",
									},
									{
										name: "Older",
										count: scan_age_distribution.older?.openscap || 0,
										color: "#ef4444",
									},
								].filter((d) => d.count > 0);
								const totalScans = chartData.reduce(
									(sum, d) => sum + d.count,
									0,
								);

								if (totalScans === 0) return null;

								return (
									<div className="card p-4 border border-green-700/50">
										<h3 className="text-white font-medium mb-1 flex items-center gap-2">
											<Clock className="h-4 w-4 text-green-400" />
											Scan Freshness
										</h3>
										<p className="text-xs text-secondary-500 dark:text-white mb-3">
											{totalScans} OpenSCAP scans
										</p>
										<div className="h-40">
											<ResponsiveContainer width="100%" height="100%">
												<BarChart data={chartData} layout="vertical">
													<XAxis type="number" stroke="#6b7280" fontSize={12} />
													<YAxis
														type="category"
														dataKey="name"
														stroke="#6b7280"
														fontSize={11}
														width={80}
													/>
													<Tooltip content={<CustomTooltip type="scanAge" />} />
													<Bar dataKey="count" radius={[0, 4, 4, 0]}>
														{chartData.map((entry) => (
															<Cell
																key={`cell-${entry.name || entry.color || entry.dataKey}`}
																fill={entry.color}
															/>
														))}
													</Bar>
												</BarChart>
											</ResponsiveContainer>
										</div>
									</div>
								);
							})()}
					</div>
				</>
			)}

			{profileTypeFilter === "docker-bench" && filteredSummary && (
				<>
					<div className="flex items-center gap-3 pt-4">
						<div className="flex items-center gap-2">
							<PieChartIcon className="h-5 w-5 text-blue-400" />
							<h2 className="text-lg font-semibold text-white">
								Docker Bench Analysis
							</h2>
						</div>
						<div className="flex-1 h-px bg-blue-700/50" />
					</div>

					<div className="grid grid-cols-1 lg:grid-cols-2 gap-4">
						{dockerBenchStats && (
							<div className="card p-4 border border-blue-700/50">
								<h3 className="text-white font-medium mb-1 flex items-center gap-2">
									<CheckCircle className="h-4 w-4 text-blue-400" />
									Rule Results
								</h3>
								<p className="text-xs text-secondary-500 dark:text-white mb-3">
									{(
										dockerBenchStats.total_passed +
										dockerBenchStats.total_warnings
									).toLocaleString()}{" "}
									rules evaluated
								</p>
								<div className="h-40">
									<Doughnut
										data={{
											labels: ["Passed", "Warnings"],
											datasets: [
												{
													data: [
														dockerBenchStats.total_passed || 0,
														dockerBenchStats.total_warnings || 0,
													],
													backgroundColor: ["#22c55e", "#eab308"],
													borderWidth: 0,
												},
											],
										}}
										options={getDoughnutOptions(isDark)}
									/>
								</div>
								<div className="flex justify-center gap-6 mt-2 text-sm">
									<div className="flex items-center gap-2">
										<div className="w-3 h-3 rounded-full bg-green-500" />
										<span className="text-green-400">
											Passed: {dockerBenchStats.total_passed?.toLocaleString()}
										</span>
									</div>
									<div className="flex items-center gap-2">
										<div className="w-3 h-3 rounded-full bg-yellow-500" />
										<span className="text-yellow-400">
											Warnings:{" "}
											{dockerBenchStats.total_warnings?.toLocaleString()}
										</span>
									</div>
								</div>
							</div>
						)}

						{docker_bench_by_section &&
							docker_bench_by_section.length > 0 &&
							(() => {
								const totalWarnings = docker_bench_by_section.reduce(
									(sum, s) => sum + s.count,
									0,
								);
								const sectionColors = {
									"Host Configuration": "#ef4444",
									"Docker Daemon Configuration": "#f97316",
									"Docker Daemon Configuration Files": "#eab308",
									"Container Images and Build File": "#84cc16",
									"Container Runtime": "#22c55e",
									"Docker Security Operations": "#3b82f6",
									"Docker Swarm Configuration": "#8b5cf6",
								};
								const chartData = docker_bench_by_section.map((s) => ({
									name: s.section,
									shortName:
										s.section.length > 20
											? `${s.section.slice(0, 17)}...`
											: s.section,
									count: s.count,
									color: sectionColors[s.section] || "#6b7280",
								}));

								return (
									<div className="card p-4 border border-blue-700/50">
										<h3 className="text-white font-medium mb-1 flex items-center gap-2">
											<Container className="h-4 w-4 text-yellow-400" />
											Warnings by Section
										</h3>
										<p className="text-xs text-secondary-500 dark:text-white mb-3">
											{totalWarnings.toLocaleString()} total warnings
										</p>
										<div className="h-40">
											<ResponsiveContainer width="100%" height="100%">
												<BarChart data={chartData} layout="vertical">
													<XAxis type="number" stroke="#6b7280" fontSize={12} />
													<YAxis
														type="category"
														dataKey="shortName"
														stroke="#6b7280"
														fontSize={10}
														width={85}
													/>
													<Tooltip
														content={({ active, payload }) => {
															if (!active || !payload || payload.length === 0)
																return null;
															const data = payload[0].payload;
															return (
																<div className="bg-gray-900 border border-gray-700 rounded-lg px-3 py-2 shadow-lg max-w-xs">
																	<p className="text-white font-medium text-sm mb-1">
																		{data.name}
																	</p>
																	<div className="flex items-center gap-2 text-sm">
																		<div
																			className="w-2.5 h-2.5 rounded"
																			style={{
																				backgroundColor: data.color,
																			}}
																		/>
																		<span className="text-gray-300">
																			Warnings:
																		</span>
																		<span className="text-white font-medium">
																			{data.count.toLocaleString()}
																		</span>
																	</div>
																</div>
															);
														}}
													/>
													<Bar dataKey="count" radius={[0, 4, 4, 0]}>
														{chartData.map((entry) => (
															<Cell
																key={`cell-${entry.name || entry.color || entry.dataKey}`}
																fill={entry.color}
															/>
														))}
													</Bar>
												</BarChart>
											</ResponsiveContainer>
										</div>
									</div>
								);
							})()}

						{filteredScans &&
							filteredScans.length > 0 &&
							(() => {
								const scoreRanges = [
									{
										range: "90-100%",
										count: filteredScans.filter((s) => s.score >= 90).length,
										color: "#22c55e",
									},
									{
										range: "80-89%",
										count: filteredScans.filter(
											(s) => s.score >= 80 && s.score < 90,
										).length,
										color: "#84cc16",
									},
									{
										range: "70-79%",
										count: filteredScans.filter(
											(s) => s.score >= 70 && s.score < 80,
										).length,
										color: "#eab308",
									},
									{
										range: "60-69%",
										count: filteredScans.filter(
											(s) => s.score >= 60 && s.score < 70,
										).length,
										color: "#f97316",
									},
									{
										range: "<60%",
										count: filteredScans.filter((s) => s.score < 60).length,
										color: "#ef4444",
									},
								];
								return (
									<div className="card p-4 border border-blue-700/50">
										<h3 className="text-white font-medium mb-1 flex items-center gap-2">
											<BarChart3 className="h-4 w-4 text-blue-400" />
											Score Distribution
										</h3>
										<p className="text-xs text-secondary-500 dark:text-white mb-3">
											{filteredScans.length} scans
										</p>
										<div className="h-40">
											<ResponsiveContainer width="100%" height="100%">
												<BarChart data={scoreRanges} layout="vertical">
													<XAxis type="number" stroke="#6b7280" fontSize={12} />
													<YAxis
														type="category"
														dataKey="range"
														stroke="#6b7280"
														fontSize={12}
														width={60}
													/>
													<Tooltip
														content={<CustomTooltip type="scoreRange" />}
													/>
													<Bar dataKey="count" radius={[0, 4, 4, 0]}>
														{scoreRanges.map((entry) => (
															<Cell
																key={`cell-${entry.name || entry.color || entry.dataKey}`}
																fill={entry.color}
															/>
														))}
													</Bar>
												</BarChart>
											</ResponsiveContainer>
										</div>
									</div>
								);
							})()}

						{scan_age_distribution &&
							(() => {
								const chartData = [
									{
										name: "Today",
										count: scan_age_distribution.today?.["docker-bench"] || 0,
										color: "#22c55e",
									},
									{
										name: "This Week",
										count:
											scan_age_distribution.this_week?.["docker-bench"] || 0,
										color: "#84cc16",
									},
									{
										name: "This Month",
										count:
											scan_age_distribution.this_month?.["docker-bench"] || 0,
										color: "#eab308",
									},
									{
										name: "Older",
										count: scan_age_distribution.older?.["docker-bench"] || 0,
										color: "#ef4444",
									},
								].filter((d) => d.count > 0);
								const totalScans = chartData.reduce(
									(sum, d) => sum + d.count,
									0,
								);

								if (totalScans === 0) return null;

								return (
									<div className="card p-4 border border-blue-700/50">
										<h3 className="text-white font-medium mb-1 flex items-center gap-2">
											<Clock className="h-4 w-4 text-blue-400" />
											Scan Freshness
										</h3>
										<p className="text-xs text-secondary-500 dark:text-white mb-3">
											{totalScans} Docker Bench scans
										</p>
										<div className="h-40">
											<ResponsiveContainer width="100%" height="100%">
												<BarChart data={chartData} layout="vertical">
													<XAxis type="number" stroke="#6b7280" fontSize={12} />
													<YAxis
														type="category"
														dataKey="name"
														stroke="#6b7280"
														fontSize={11}
														width={80}
													/>
													<Tooltip content={<CustomTooltip type="scanAge" />} />
													<Bar dataKey="count" radius={[0, 4, 4, 0]}>
														{chartData.map((entry) => (
															<Cell
																key={`cell-${entry.name || entry.color || entry.dataKey}`}
																fill={entry.color}
															/>
														))}
													</Bar>
												</BarChart>
											</ResponsiveContainer>
										</div>
									</div>
								);
							})()}
					</div>
				</>
			)}
		</div>
	);
};

export default ComplianceOverview;
