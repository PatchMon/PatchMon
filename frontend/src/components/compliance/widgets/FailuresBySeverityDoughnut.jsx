import { useRef } from "react";
import { Doughnut } from "react-chartjs-2";
import { useNavigate } from "react-router-dom";
import { useTheme } from "../../../contexts/ThemeContext";
import FitChart from "../../charts/FitChart";
import { ChartCardHeader } from "../../ui/CardLinkIcon";
import { getDoughnutOptions } from "./chartOptions";

const SEVERITY_COLORS = {
	critical: "#EF4444",
	high: "#F59E0B",
	medium: "#3B82F6",
	low: "#10B981",
	unknown: "#6B7280",
};

const FailuresBySeverityDoughnut = ({ data, onTabChange }) => {
	const { isDark } = useTheme();
	const navigate = useNavigate();
	const chart_ref = useRef(null);

	const goToScanResults = (severity) => {
		if (onTabChange) {
			onTabChange("scan-results", severity ? { severity } : undefined);
		} else {
			navigate("/compliance", {
				state: {
					complianceTab: "scan-results",
					scanResultsFilters: severity ? { severity } : undefined,
				},
			});
		}
	};

	const severity_breakdown = data?.severity_breakdown || [];
	const labels = severity_breakdown.map((s) =>
		s.severity
			? `${s.severity.charAt(0).toUpperCase()}${s.severity.slice(1)}`
			: "Unknown",
	);
	const values = severity_breakdown.map((s) => Number(s.count) || 0);
	const colors = severity_breakdown.map(
		(s) => SEVERITY_COLORS[s.severity] || SEVERITY_COLORS.unknown,
	);
	const has_data = values.some((v) => v > 0);

	const chart_data = {
		labels: has_data ? labels : ["No failures"],
		datasets: [
			{
				data: has_data ? values : [1],
				backgroundColor: has_data ? colors : ["#374151"],
				borderWidth: 0,
			},
		],
	};

	const base_options = getDoughnutOptions(isDark, false);
	const options = {
		...base_options,
		onClick: (_event, elements) => {
			if (elements.length > 0 && has_data) {
				const severity = severity_breakdown[elements[0].index]?.severity;
				if (severity) {
					goToScanResults(severity);
				}
			}
		},
		onHover: (event, elements) => {
			event.native.target.style.cursor =
				has_data && elements.length > 0 ? "pointer" : "default";
		},
	};

	return (
		<div className="card p-4 sm:p-6 w-full h-full flex flex-col">
			<ChartCardHeader
				title="Failures by Severity"
				link={
					onTabChange
						? { onClick: () => goToScanResults(), label: "View scan results" }
						: {
								to: "/compliance",
								state: { complianceTab: "scan-results" },
								label: "View scan results",
							}
				}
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
							No failure data yet
						</div>
					)}
				</div>
			</div>
		</div>
	);
};

export default FailuresBySeverityDoughnut;
