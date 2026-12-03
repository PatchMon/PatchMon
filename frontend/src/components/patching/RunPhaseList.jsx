import { Ban, Check, Minus, RefreshCw, X } from "lucide-react";
import { useEffect, useState } from "react";
import { getGlobalTimezone } from "../../utils/api";
import { PHASE, PHASE_SPOKEN, runPhases } from "../../utils/runPhases";

export const formatPhaseTime = (value, now = Date.now()) => {
	const d = new Date(value);
	if (Number.isNaN(d.getTime())) return "";
	const timeZone = getGlobalTimezone() || undefined;
	const sameDay = (a, b) => {
		try {
			const f = new Intl.DateTimeFormat("en-CA", { timeZone });
			return f.format(a) === f.format(b);
		} catch {
			return a.toDateString() === b.toDateString();
		}
	};
	const options = sameDay(d, new Date(now))
		? { hour: "2-digit", minute: "2-digit" }
		: { day: "numeric", month: "short", hour: "2-digit", minute: "2-digit" };
	try {
		return new Intl.DateTimeFormat(undefined, { ...options, timeZone }).format(
			d,
		);
	} catch {
		return d.toLocaleString(undefined, options);
	}
};

const MARKER = {
	[PHASE.DONE]: "bg-success-600 text-white dark:bg-success-500",
	[PHASE.CURRENT]:
		"bg-primary-50 text-primary-600 ring-2 ring-primary-500 dark:bg-primary-900/40 dark:text-primary-300 dark:ring-primary-400",
	[PHASE.UPCOMING]:
		"bg-white text-secondary-600 ring-1 ring-secondary-300 dark:bg-transparent dark:text-secondary-300 dark:ring-secondary-500",
	[PHASE.FAILED]: "bg-danger-600 text-white dark:bg-danger-500",
	[PHASE.SKIPPED]:
		"text-secondary-400 border border-dashed border-secondary-300 dark:text-secondary-500 dark:border-white/25",
	[PHASE.STOPPED]: "bg-secondary-500 text-white dark:bg-secondary-500",
};

const TITLE = {
	[PHASE.DONE]: "text-secondary-900 dark:text-white",
	[PHASE.CURRENT]: "font-semibold text-secondary-900 dark:text-white",
	[PHASE.UPCOMING]: "text-secondary-500 dark:text-secondary-400",
	[PHASE.FAILED]: "font-medium text-danger-700 dark:text-danger-300",
	[PHASE.SKIPPED]: "text-secondary-500 dark:text-secondary-400",
	[PHASE.STOPPED]: "font-medium text-secondary-700 dark:text-secondary-200",
};

const Marker = ({ phase }) => {
	const base = `flex h-6 w-6 flex-shrink-0 items-center justify-center rounded-full text-xs font-semibold tabular-nums ${MARKER[phase.state] || MARKER[PHASE.UPCOMING]}`;
	switch (phase.state) {
		case PHASE.DONE:
			return (
				<span className={base}>
					<Check className="h-3.5 w-3.5" strokeWidth={3} />
				</span>
			);
		case PHASE.CURRENT:
			return (
				<span className={base}>
					<RefreshCw className="h-3.5 w-3.5 animate-spin" />
				</span>
			);
		case PHASE.FAILED:
			return (
				<span className={base}>
					<X className="h-3.5 w-3.5" strokeWidth={3} />
				</span>
			);
		case PHASE.SKIPPED:
			return (
				<span className={base}>
					<Minus className="h-3.5 w-3.5" />
				</span>
			);
		case PHASE.STOPPED:
			return (
				<span className={base}>
					<Ban className="h-3.5 w-3.5" />
				</span>
			);
		default:
			return <span className={base}>{phase.step}</span>;
	}
};

const spokenStep = (p, count, now) => {
	const when = p.time ? formatPhaseTime(p.time, now) : "";
	return [
		`Step ${p.step} of ${count}: ${p.title}`,
		PHASE_SPOKEN[p.state],
		p.detail,
		when,
		p.note,
	]
		.filter(Boolean)
		.join(", ");
};

const connectorClass = (done) =>
	done
		? "bg-success-500 dark:bg-success-500"
		: "bg-secondary-200 dark:bg-white/15";

const HorizontalPhaseList = ({ phases, now, label }) => (
	<ol aria-label={label} data-orientation="horizontal" className="flex w-full">
		{phases.map((p, i) => {
			const first = i === 0;
			const last = i === phases.length - 1;
			const when = p.time ? formatPhaseTime(p.time, now) : "";
			const aside = p.detail || when;
			return (
				<li
					key={p.id}
					data-state={p.state}
					aria-current={p.state === PHASE.CURRENT ? "step" : undefined}
					className="flex min-w-0 flex-1 flex-col items-center text-center"
				>
					<span className="sr-only">{spokenStep(p, phases.length, now)}</span>
					<div className="flex w-full items-center" aria-hidden="true">
						<span
							className={`h-0.5 flex-1 ${
								first
									? "bg-transparent"
									: connectorClass(phases[i - 1].state === PHASE.DONE)
							}`}
						/>
						<Marker phase={p} />
						<span
							className={`h-0.5 flex-1 ${
								last ? "bg-transparent" : connectorClass(p.state === PHASE.DONE)
							}`}
						/>
					</div>
					<div aria-hidden="true" className="mt-2 min-w-0 px-1.5">
						<p
							className={`text-sm leading-snug break-words ${TITLE[p.state] || ""}`}
						>
							{p.title}
						</p>
						{aside && (
							<p className="mt-0.5 text-xs tabular-nums text-secondary-500 dark:text-secondary-400">
								{aside}
							</p>
						)}
						{p.note && (
							<p className="mt-0.5 text-xs text-secondary-600 dark:text-secondary-300 break-words">
								{p.note}
							</p>
						)}
					</div>
				</li>
			);
		})}
	</ol>
);

const RunPhaseList = ({
	phases,
	now = Date.now(),
	label = "Run progress",
	orientation = "vertical",
}) => {
	if (!phases?.length) return null;
	if (orientation === "horizontal") {
		return <HorizontalPhaseList phases={phases} now={now} label={label} />;
	}
	return (
		<ol
			aria-label={label}
			data-orientation="vertical"
			className="flex flex-col"
		>
			{phases.map((p, i) => {
				const last = i === phases.length - 1;
				const when = p.time ? formatPhaseTime(p.time, now) : "";
				const aside = p.detail || when;
				return (
					<li
						key={p.id}
						data-state={p.state}
						aria-current={p.state === PHASE.CURRENT ? "step" : undefined}
						className="flex gap-3"
					>
						<span className="sr-only">{spokenStep(p, phases.length, now)}</span>
						<div className="flex flex-col items-center" aria-hidden="true">
							<Marker phase={p} />
							{!last && (
								<span
									className={`w-0.5 flex-1 min-h-[12px] ${connectorClass(
										p.state === PHASE.DONE,
									)}`}
								/>
							)}
						</div>
						<div
							aria-hidden="true"
							className={`min-w-0 flex-1 ${last ? "" : "pb-3"}`}
						>
							<div className="flex flex-wrap items-baseline justify-between gap-x-3 pt-0.5">
								<span className={`text-sm ${TITLE[p.state] || ""}`}>
									{p.title}
								</span>
								{aside && (
									<span className="text-xs tabular-nums whitespace-nowrap text-secondary-500 dark:text-secondary-400">
										{aside}
									</span>
								)}
							</div>
							{p.note && (
								<p className="mt-0.5 text-xs text-secondary-600 dark:text-secondary-300 break-words">
									{p.note}
								</p>
							)}
						</div>
					</li>
				);
			})}
		</ol>
	);
};

export const ResponsiveRunPhaseList = ({ phases, now, label }) => (
	<>
		<div className="md:hidden" data-testid="run-steps-vertical">
			<RunPhaseList phases={phases} now={now} label={label} />
		</div>
		<div className="hidden md:block" data-testid="run-steps-horizontal">
			<RunPhaseList
				phases={phases}
				now={now}
				label={label}
				orientation="horizontal"
			/>
		</div>
	</>
);

const TICK_MS = 10_000;

export const useRunPhases = (run, viewer, reboot) => {
	const [now, setNow] = useState(() => Date.now());
	const ticking = ["running", "scheduled", "queued"].includes(run?.status);
	useEffect(() => {
		if (!ticking) return undefined;
		setNow(Date.now());
		const timer = setInterval(() => setNow(Date.now()), TICK_MS);
		return () => clearInterval(timer);
	}, [ticking]);
	return { phases: runPhases(run, viewer, { reboot, now: Date.now() }), now };
};

export const RunProgressCard = ({ run, viewer, reboot }) => {
	const { phases, now } = useRunPhases(run, viewer, reboot);
	if (phases.length === 0) return null;
	return (
		<section aria-labelledby="run-progress-title" className="card p-4 sm:p-6">
			<h3
				id="run-progress-title"
				className="text-lg font-medium text-secondary-900 dark:text-white mb-3 sm:mb-4"
			>
				Progress
			</h3>
			<ResponsiveRunPhaseList phases={phases} now={now} label="Run progress" />
		</section>
	);
};

export default RunPhaseList;
