import { useState } from "react";
import { Bar } from "react-chartjs-2";
import { useNavigate } from "react-router-dom";
import { useTheme } from "../../../contexts/ThemeContext";
import {
	PLATFORM_PROFILE_TYPES,
	PROFILE_TYPE_LABELS,
	PROFILE_TYPES,
} from "../../../utils/complianceProfiles";
import FitChart from "../../charts/FitChart";
import Toggle from "../../ui/Toggle";
import { getBarOptions } from "./chartOptions";

const PASSED_COLOR = "#10B981";
const FAILED_COLOR = "#EF4444";
const WARNINGS_COLOR = "#F59E0B";
const SKIPPED_COLOR = "#6B7280";

function getSegmentValues(stats) {
	const passed = stats?.total_passed ?? 0;
	const failed = stats?.total_failed ?? 0;
	const warnings = stats?.total_warnings ?? 0;
	const total_rules = stats?.total_rules ?? 0;
	const skipped = Math.max(0, total_rules - passed - failed - warnings);
	return { passed, failed, warnings, skipped };
}

const OpenSCAPDistributionDoughnut = ({ data }) => {
	const { isDark, isGlass } = useTheme();
	const navigate = useNavigate();
	const [show_skipped, set_show_skipped] = useState(false);

	const profile_stats = data?.profile_type_stats || [];
	const rows = PROFILE_TYPES.map((type) => {
		const stats = profile_stats.find((p) => p.type === type);
		return {
			type,
			label: PROFILE_TYPE_LABELS[type],
			total: stats?.total_rules ?? 0,
			values: getSegmentValues(stats),
		};
	}).filter(
		(row) => !PLATFORM_PROFILE_TYPES.includes(row.type) || row.total > 0,
	);

	const has_data = rows.some((row) => row.total > 0);
	const series = (key) => rows.map((row) => row.values[key]);

	const datasets = [
		{
			label: "Passed",
			data: series("passed"),
			backgroundColor: PASSED_COLOR,
			borderWidth: 0,
			borderRadius: 4,
			borderSkipped: false,
		},
		{
			label: "Failed",
			data: series("failed"),
			backgroundColor: FAILED_COLOR,
			borderWidth: 0,
			borderRadius: 4,
			borderSkipped: false,
		},
		{
			label: "Warnings",
			data: series("warnings"),
			backgroundColor: WARNINGS_COLOR,
			borderWidth: 0,
			borderRadius: 4,
			borderSkipped: false,
		},
		...(show_skipped
			? [
					{
						label: "Skipped",
						data: series("skipped"),
						backgroundColor: SKIPPED_COLOR,
						borderWidth: 0,
						borderRadius: 4,
						borderSkipped: false,
					},
				]
			: []),
	];

	const chart_data = {
		labels: rows.map((row) => row.label),
		datasets,
	};

	const base_options = getBarOptions(isDark, "y", isGlass);
	const options = {
		...base_options,
		plugins: { ...base_options.plugins },
		scales: { ...base_options.scales },
		onClick: (_event, elements) => {
			const row = elements.length > 0 ? rows[elements[0].index] : null;
			if (row) {
				navigate(`/compliance?tab=hosts&profile_type=${row.type}`);
			}
		},
		onHover: (event, elements) => {
			event.native.target.style.cursor =
				elements.length > 0 ? "pointer" : "default";
		},
	};

	return (
		<div className="card p-4 sm:p-6 w-full h-full flex flex-col">
			<div className="flex flex-wrap items-center justify-between gap-2 mb-4 flex-shrink-0">
				<h3 className="text-lg font-medium text-secondary-900 dark:text-white">
					Benchmark Distribution
				</h3>
				<Toggle
					checked={show_skipped}
					onChange={set_show_skipped}
					label="Show skipped"
					size="sm"
				/>
			</div>
			<div className="h-48 sm:h-56 w-full flex-1 min-h-0">
				{has_data ? (
					<FitChart
						chart={Bar}
						data={chart_data}
						options={options}
						className="w-full h-full"
					/>
				) : (
					<div className="flex items-center justify-center h-full text-secondary-500 dark:text-white text-sm">
						No benchmark data yet
					</div>
				)}
			</div>
		</div>
	);
};

export default OpenSCAPDistributionDoughnut;
