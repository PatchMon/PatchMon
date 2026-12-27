import { useQuery } from "@tanstack/react-query";
import {
	Legend,
	Line,
	LineChart,
	ResponsiveContainer,
	Tooltip,
	XAxis,
	YAxis,
} from "recharts";
import { formatDateOnly } from "../../utils/api";
import { complianceAPI } from "../../utils/complianceApi";
import { failedUnknown } from "../../utils/loadErrors";
import LoadError from "../LoadError";

const ComplianceTrend = ({ hostId, days = 30 }) => {
	const query = useQuery({
		queryKey: ["compliance-trends", hostId, days],
		queryFn: () =>
			complianceAPI.getTrends(hostId, days).then((res) => res.data),
		enabled: !!hostId,
	});

	const trends = query.data;
	if (failedUnknown(query)) {
		return <LoadError query={query} what="the compliance trend" compact />;
	}
	if (!trends || trends.length === 0) {
		return null;
	}

	// Check if we have both profile types
	const hasOpenSCAP = trends.some(
		(t) => t.compliance_profiles?.type === "openscap",
	);
	const hasDockerBench = trends.some(
		(t) => t.compliance_profiles?.type === "docker-bench",
	);
	const hasMscp = trends.some((t) => t.compliance_profiles?.type === "mscp");
	const hasWindows = trends.some(
		(t) => t.compliance_profiles?.type === "windows-baseline",
	);

	// Group data by date and profile type
	const dateMap = new Map();
	trends.forEach((t) => {
		const date = formatDateOnly(t.completed_at);
		const type = t.compliance_profiles?.type || "unknown";

		if (!dateMap.has(date)) {
			dateMap.set(date, {
				date,
				openscap: null,
				dockerBench: null,
				mscp: null,
				windows: null,
			});
		}

		const entry = dateMap.get(date);
		if (type === "openscap") {
			// Keep the latest score for each date
			entry.openscap = t.score;
		} else if (type === "docker-bench") {
			entry.dockerBench = t.score;
		} else if (type === "mscp") {
			entry.mscp = t.score;
		} else if (type === "windows-baseline") {
			entry.windows = t.score;
		}
	});

	const chartData = Array.from(dateMap.values());

	// Custom tooltip formatter
	const CustomTooltip = ({ active, payload, label }) => {
		if (!active || !payload || payload.length === 0) return null;

		return (
			<div className="bg-gray-900 border border-gray-700 rounded-lg px-3 py-2 shadow-lg">
				<p className="text-gray-400 text-sm mb-1">{label}</p>
				{payload.map(
					(entry) =>
						entry.value != null && (
							<div
								key={`entry-${entry.name || entry.dataKey}`}
								className="flex items-center gap-2 text-sm"
							>
								<div
									className="w-2.5 h-2.5 rounded-full"
									style={{ backgroundColor: entry.color }}
								/>
								<span className="text-gray-300">{entry.name}:</span>
								<span className="text-white font-medium">
									{entry.value.toFixed(1)}%
								</span>
							</div>
						),
				)}
			</div>
		);
	};

	return (
		<div className="bg-secondary-800 rounded-lg border border-secondary-700 p-4">
			<h3 className="text-white font-medium mb-4">Compliance Trend</h3>
			<div className="h-48">
				<ResponsiveContainer width="100%" height="100%">
					<LineChart data={chartData}>
						<XAxis
							dataKey="date"
							stroke="#6b7280"
							fontSize={12}
							tickLine={false}
						/>
						<YAxis
							domain={[0, 100]}
							stroke="#6b7280"
							fontSize={12}
							tickLine={false}
							tickFormatter={(v) => `${v}%`}
						/>
						<Tooltip content={<CustomTooltip />} />
						{hasOpenSCAP && (
							<Line
								type="monotone"
								dataKey="openscap"
								name="OpenSCAP"
								stroke="#22c55e"
								strokeWidth={2}
								dot={{ fill: "#22c55e", r: 4 }}
								connectNulls
							/>
						)}
						{hasDockerBench && (
							<Line
								type="monotone"
								dataKey="dockerBench"
								name="Docker Bench"
								stroke="#3b82f6"
								strokeWidth={2}
								dot={{ fill: "#3b82f6", r: 4 }}
								connectNulls
							/>
						)}
						{hasMscp && (
							<Line
								type="monotone"
								dataKey="mscp"
								name="mSCP (macOS)"
								stroke="#8b5cf6"
								strokeWidth={2}
								dot={{ fill: "#8b5cf6", r: 4 }}
								connectNulls
							/>
						)}
						{hasWindows && (
							<Line
								type="monotone"
								dataKey="windows"
								name="Windows baseline"
								stroke="#06b6d4"
								strokeWidth={2}
								dot={{ fill: "#06b6d4", r: 4 }}
								connectNulls
							/>
						)}
						{(hasOpenSCAP || hasDockerBench || hasMscp || hasWindows) && (
							<Legend
								wrapperStyle={{ paddingTop: "10px" }}
								formatter={(value) => (
									<span className="text-gray-300 text-sm">{value}</span>
								)}
							/>
						)}
					</LineChart>
				</ResponsiveContainer>
			</div>
		</div>
	);
};

export default ComplianceTrend;
