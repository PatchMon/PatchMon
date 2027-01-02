import { Doughnut } from "react-chartjs-2";
import { useNavigate } from "react-router-dom";
import { useTheme } from "../../../contexts/ThemeContext";
import { PROFILE_TYPES } from "../../../utils/complianceProfiles";
import FitChart from "../../charts/FitChart";
import { ChartCardHeader } from "../../ui/CardLinkIcon";
import { getDoughnutOptions } from "./chartOptions";

const LABELS = ["Today", "This week", "This month", "Older"];
const COLORS = ["#10B981", "#3B82F6", "#F59E0B", "#6B7280"];

const LastScanAgeBar = ({ data, onTabChange }) => {
	const { isDark } = useTheme();
	const navigate = useNavigate();

	const scan_age = data?.scan_age_distribution || {};
	const sumTypes = (bucket) =>
		PROFILE_TYPES.reduce((total, type) => total + (bucket?.[type] ?? 0), 0);
	const values = [
		sumTypes(scan_age.today),
		sumTypes(scan_age.this_week),
		sumTypes(scan_age.this_month),
		sumTypes(scan_age.older),
	];
	const has_data = values.some((v) => v > 0);

	const chart_data = {
		labels: LABELS,
		datasets: [
			{
				data: has_data ? values : [1],
				backgroundColor: has_data ? COLORS : ["#374151"],
				borderWidth: 0,
			},
		],
	};

	const base_options = getDoughnutOptions(isDark, false);
	const options = {
		...base_options,
		plugins: { ...base_options.plugins },
		onClick: (_event, elements) => {
			if (elements.length > 0) {
				if (onTabChange) {
					onTabChange("hosts");
				} else {
					navigate("/compliance?tab=hosts");
				}
			}
		},
		onHover: (event, elements) => {
			event.native.target.style.cursor =
				elements.length > 0 ? "pointer" : "default";
		},
	};

	return (
		<div className="card p-4 sm:p-6 w-full h-full flex flex-col">
			<ChartCardHeader
				title="Last Scan Age"
				link={
					onTabChange
						? {
								onClick: () => onTabChange("hosts"),
								label: "View compliance hosts",
							}
						: {
								to: "/compliance",
								state: { complianceTab: "hosts" },
								label: "View compliance hosts",
							}
				}
			/>
			<div className="relative w-full flex-1 min-h-[12rem]">
				<div className="absolute inset-0">
					{has_data ? (
						<FitChart
							chart={Doughnut}
							data={chart_data}
							options={options}
							className="w-full h-full"
						/>
					) : (
						<div className="flex items-center justify-center h-full text-secondary-500 dark:text-white text-sm">
							No scan data yet
						</div>
					)}
				</div>
			</div>
		</div>
	);
};

export default LastScanAgeBar;
