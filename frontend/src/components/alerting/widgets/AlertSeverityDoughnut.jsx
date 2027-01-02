import { useRef } from "react";
import { Doughnut } from "react-chartjs-2";
import { useNavigate } from "react-router-dom";
import { useTheme } from "../../../contexts/ThemeContext";
import FitChart from "../../charts/FitChart";
import { getDoughnutOptions } from "../../compliance/widgets/chartOptions";
import { ChartCardHeader } from "../../ui/CardLinkIcon";

const SEVERITY_FILTERS = ["critical", "error", "warning", "informational"];

const AlertSeverityDoughnut = ({ stats }) => {
	const { isDark } = useTheme();
	const navigate = useNavigate();
	const chart_ref = useRef(null);

	const critical = stats?.critical ?? 0;
	const error = stats?.error ?? 0;
	const warning = stats?.warning ?? 0;
	const informational = stats?.informational ?? 0;

	const has_data =
		critical > 0 || error > 0 || warning > 0 || informational > 0;

	const chart_data = {
		labels: has_data
			? ["Critical", "Error", "Warning", "Informational"]
			: ["No alerts"],
		datasets: [
			{
				data: has_data ? [critical, error, warning, informational] : [1],
				backgroundColor: has_data
					? ["#ef4444", "#f97316", "#f59e0b", "#3b82f6"]
					: ["#374151"],
				borderWidth: 0,
			},
		],
	};

	const base_options = getDoughnutOptions(isDark, false);
	const options = {
		...base_options,
		onClick: (_event, elements) => {
			if (elements.length > 0) {
				const severity = SEVERITY_FILTERS[elements[0].index];
				if (severity) {
					navigate(`/reporting?tab=alerts&severity=${severity}`);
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
				title="Alerts by Severity"
				link={{ to: "/reporting?tab=alerts", label: "View all alerts" }}
			/>
			<div className="relative w-full flex-1 min-h-[12rem]">
				<div className="absolute inset-0">
					{has_data ? (
						<FitChart
							chart={Doughnut}
							ref={chart_ref}
							data={chart_data}
							options={options}
							className="w-full h-full"
						/>
					) : (
						<div className="flex items-center justify-center h-full text-secondary-500 dark:text-white text-sm">
							No active alerts
						</div>
					)}
				</div>
			</div>
		</div>
	);
};

export default AlertSeverityDoughnut;
