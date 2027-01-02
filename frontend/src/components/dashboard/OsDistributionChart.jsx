import { useEffect, useRef, useState } from "react";
import { Link, useNavigate } from "react-router-dom";
import {
	familyHue,
	formatHosts,
	formatShare,
	groupOsDistribution,
	segmentTone,
	versionLabelFits,
} from "./osDistributionGroups";

const useElementWidth = (ref) => {
	const [width, setWidth] = useState(0);
	useEffect(() => {
		const node = ref.current;
		if (!node || typeof ResizeObserver === "undefined") return undefined;
		const observer = new ResizeObserver((entries) => {
			const next = entries[0]?.contentRect?.width;
			if (typeof next === "number") setWidth(next);
		});
		observer.observe(node);
		return () => observer.disconnect();
	}, [ref]);
	return width;
};

const focusClasses =
	"focus-visible:outline focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-primary-500 focus-visible:z-10";

const OsDistributionChart = ({ distribution, maxFamilies = 6 }) => {
	const navigate = useNavigate();
	const trackRef = useRef(null);
	const trackWidth = useElementWidth(trackRef);
	const { rows, total, max } = groupOsDistribution(distribution, {
		maxFamilies,
	});

	if (rows.length === 0) {
		return (
			<p className="text-sm text-secondary-500 dark:text-secondary-400">
				No operating system data yet.
			</p>
		);
	}

	const handleTrackClick = (event, href) => {
		if (!href || event.target.closest("a")) return;
		navigate(href);
	};

	return (
		<ul
			className="flex flex-col gap-2 w-full h-full min-h-0 overflow-y-auto pr-1"
			aria-label="Hosts by operating system and version"
		>
			{rows.map((row, rowIndex) => {
				const hue = row.isOther ? 215 : familyHue(row.key);
				const barPercent = max > 0 ? (row.total / max) * 100 : 0;
				const barPx = trackWidth * (barPercent / 100);
				return (
					<li
						key={row.key}
						className="flex items-center gap-3 min-h-[28px] sm:min-h-[32px]"
					>
						<div className="w-28 sm:w-36 flex-shrink-0 leading-tight">
							{row.href ? (
								<Link
									to={row.href}
									aria-label={`${row.name}: ${formatHosts(row.total)} (${formatShare(row.total, total)}), view all ${row.name} hosts`}
									className={`block rounded text-sm font-medium text-secondary-900 dark:text-white hover:underline break-words ${focusClasses}`}
								>
									{row.name}
								</Link>
							) : (
								<span className="block text-sm font-medium text-secondary-900 dark:text-white">
									{row.name}
								</span>
							)}
							<span className="block text-xs tabular-nums text-secondary-500 dark:text-secondary-400">
								{formatHosts(row.total)}
							</span>
						</div>
						<div
							role="presentation"
							ref={rowIndex === 0 ? trackRef : undefined}
							className={`flex-1 min-w-0 h-6 sm:h-7 rounded-md bg-secondary-100/70 dark:bg-secondary-700/40 ${row.href ? "cursor-pointer" : ""}`}
							onClick={(event) => handleTrackClick(event, row.href)}
						>
							<div
								className="flex h-full gap-px"
								style={{ width: `${barPercent}%`, minWidth: "6px" }}
							>
								{row.segments.map((segment, index) => {
									const tone = segmentTone(
										hue,
										index,
										row.segments.length,
										row.isOther,
									);
									const share = formatShare(segment.count, total);
									const text = `${segment.label}: ${formatHosts(segment.count)} (${share})`;
									const segPx = barPx * (segment.count / row.total);
									const showLabel = versionLabelFits(segPx, segment.label);
									const first = index === 0;
									const last = index === row.segments.length - 1;
									return (
										<Link
											key={segment.id}
											to={segment.href}
											title={text}
											aria-label={`${text}, view hosts`}
											style={{
												flexGrow: segment.count,
												flexBasis: 0,
												minWidth: "3px",
												backgroundColor: tone.background,
												color: tone.color,
											}}
											className={`relative flex items-center justify-center overflow-hidden text-xs font-medium whitespace-nowrap hover:brightness-110 transition-[filter] ${first ? "rounded-l-md" : ""} ${last ? "rounded-r-md" : ""} ${focusClasses}`}
										>
											{showLabel ? (
												<span aria-hidden="true">{segment.label}</span>
											) : null}
										</Link>
									);
								})}
							</div>
						</div>
					</li>
				);
			})}
		</ul>
	);
};

export default OsDistributionChart;
