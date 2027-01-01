import { formatDistanceToNow } from "date-fns";
import {
	AlertTriangle,
	ChevronLeft,
	ChevronRight,
	History,
	Search,
	Siren,
} from "lucide-react";
import { useEffect, useRef, useState } from "react";
import { useSearchParams } from "react-router-dom";
import InfoTooltip from "../../components/ui/InfoTooltip";
import { formatDate } from "../../utils/api";
import { timeAgo } from "../../utils/securityCoverage";
import {
	resultsFromText,
	riskMeta,
	severityMeta,
	statusMeta,
} from "./vulnUtils";

export const SeverityBadge = ({ severity, className = "" }) => {
	const meta = severityMeta(severity);
	return (
		<span
			className={`inline-flex w-fit items-center align-middle px-2 py-0.5 rounded text-xs font-medium ${meta.badge} ${className}`}
		>
			{meta.label}
		</span>
	);
};

export const KevBadge = ({ kev }) =>
	kev ? (
		<span
			className="inline-flex w-fit items-center gap-1 px-2 py-0.5 rounded text-xs font-semibold bg-red-100 text-red-800 dark:bg-red-900 dark:text-red-200"
			title="Listed in the CISA Known Exploited Vulnerabilities catalogue"
		>
			<Siren className="h-3 w-3" aria-hidden="true" />
			KEV
		</span>
	) : null;

export const OldResultMark = ({ text, warning = false }) =>
	text ? (
		<span
			role="img"
			aria-label={text}
			title={text}
			className={`inline-flex flex-shrink-0 align-middle ${warning ? "text-warning-600 dark:text-warning-400" : "text-secondary-500 dark:text-white/60"}`}
		>
			<History className="h-3.5 w-3.5" aria-hidden="true" />
		</span>
	) : null;

export const EarlierMark = ({ row }) => {
	const text = resultsFromText(row);
	return text ? (
		<span className="ml-1.5 inline-flex flex-shrink-0 align-middle">
			<OldResultMark text={text} />
		</span>
	) : null;
};

export const EarlierText = ({ row, className = "" }) => {
	const text = resultsFromText(row);
	return text ? (
		<span
			className={`block text-xs text-secondary-500 dark:text-white/70 ${className}`}
		>
			{text}
		</span>
	) : null;
};

export const KevMark = () => (
	<span
		className="inline-flex text-red-700 dark:text-red-300"
		title="Known to be exploited (CISA catalogue)"
	>
		<Siren className="h-4 w-4" aria-hidden="true" />
		<span className="sr-only">Known exploited</span>
	</span>
);

export const ExploitBadge = ({ exploit }) =>
	exploit ? (
		<span
			className="inline-flex w-fit items-center px-2 py-0.5 rounded text-xs font-medium bg-orange-100 text-orange-800 dark:bg-orange-900 dark:text-orange-200"
			title="Public exploit code is available"
		>
			Exploit
		</span>
	) : null;

export const StatusBadge = ({ status }) => {
	const meta = statusMeta(status);
	return (
		<span
			className={`${meta.badge} w-fit align-middle whitespace-nowrap`}
			title={meta.short ? meta.label : undefined}
		>
			{meta.short ?? meta.label}
		</span>
	);
};

export const FixNoteTip = ({ text }) => (
	<InfoTooltip content={text} label={text} side="left" className="ml-1" />
);

export const RiskMeter = ({ score, compact = false }) => {
	const value = Math.max(0, Math.min(100, Math.round(Number(score) || 0)));
	const meta = riskMeta(value);
	return (
		<div className="flex items-center gap-2 min-w-[6rem]">
			<span
				className={`text-sm font-semibold tabular-nums w-7 text-right ${meta.text}`}
				title={`Risk ${value} of 100 (${meta.label})`}
			>
				{value}
			</span>
			{!compact && (
				<div
					className="h-1.5 flex-1 rounded-full bg-secondary-200 dark:bg-white/10 overflow-hidden"
					aria-hidden="true"
				>
					<div
						className="h-full rounded-full"
						style={{ width: `${value}%`, backgroundColor: meta.hex }}
					/>
				</div>
			)}
		</div>
	);
};

export const RelativeTime = ({ value, fallback = "Never" }) => {
	if (!value) return <span>{fallback}</span>;
	const d = new Date(value);
	if (Number.isNaN(d.getTime())) return <span>{fallback}</span>;
	return (
		<time dateTime={d.toISOString()} title={formatDate(d)}>
			{formatDistanceToNow(d, { addSuffix: true })}
		</time>
	);
};

export const ShortTime = ({ value, fallback = "Never" }) => {
	const ago = value ? timeAgo(value) : null;
	if (!ago) return <span>{fallback}</span>;
	const d = new Date(value);
	return (
		<time dateTime={d.toISOString()} title={formatDate(d)}>
			{ago}
		</time>
	);
};

export const ErrorPanel = ({
	error,
	onRetry,
	title = "Could not load data",
}) => (
	<div className="bg-danger-50 dark:bg-danger-900/20 border border-danger-200 dark:border-danger-700 rounded-md p-4">
		<div className="flex">
			<AlertTriangle className="h-5 w-5 flex-shrink-0 text-danger-400" />
			<div className="ml-3">
				<h3 className="text-sm font-medium text-danger-800 dark:text-danger-200">
					{title}
				</h3>
				<p className="text-sm text-danger-700 dark:text-danger-300 mt-1">
					{error?.response?.data?.error || error?.message || "Unknown error"}
				</p>
				{onRetry && (
					<button
						type="button"
						onClick={() => onRetry()}
						className="mt-2 btn-danger text-xs min-h-[44px] sm:min-h-0"
					>
						Try again
					</button>
				)}
			</div>
		</div>
	</div>
);

export const EmptyState = ({ icon: Icon, title, children, note, action }) => (
	<div className="text-center py-12 px-4">
		{Icon && <Icon className="h-12 w-12 text-secondary-400 mx-auto mb-4" />}
		<h3 className="text-lg font-medium text-secondary-900 dark:text-white mb-2">
			{title}
		</h3>
		{children && (
			<p className="text-sm text-secondary-600 dark:text-white/80 max-w-md mx-auto">
				{children}
			</p>
		)}
		{note && (
			<p
				data-testid="coverage-note"
				className="mt-2 text-xs text-secondary-500 dark:text-white/70 max-w-md mx-auto"
			>
				{note}
			</p>
		)}
		{action && <div className="mt-6 flex justify-center">{action}</div>}
	</div>
);

export const useDebouncedValue = (value, delay = 400) => {
	const [debounced, setDebounced] = useState(value);
	const timer = useRef(null);
	useEffect(() => {
		if (timer.current) clearTimeout(timer.current);
		timer.current = setTimeout(() => setDebounced(value), delay);
		return () => {
			if (timer.current) clearTimeout(timer.current);
		};
	}, [value, delay]);
	return debounced;
};

export const useUrlSearch = (key = "q", pageKey = "page") => {
	const [sp, setSp] = useSearchParams();
	const urlValue = sp.get(key) || "";
	const [value, setValue] = useState(urlValue);
	const debounced = useDebouncedValue(value.trim());
	const pushed = useRef(urlValue);
	const setSpRef = useRef(setSp);
	setSpRef.current = setSp;

	useEffect(() => {
		if (pushed.current === debounced) return;
		pushed.current = debounced;
		setSpRef.current(
			(prev) => {
				const next = new URLSearchParams(prev);
				if (debounced) next.set(key, debounced);
				else next.delete(key);
				next.delete(pageKey);
				return next;
			},
			{ replace: true },
		);
	}, [debounced, key, pageKey]);

	useEffect(() => {
		pushed.current = urlValue;
		setValue((cur) => (cur.trim() === urlValue ? cur : urlValue));
	}, [urlValue]);

	return [value, setValue, urlValue];
};

export const SearchBox = ({
	value,
	onChange,
	placeholder,
	label,
	compact = false,
}) => (
	<div className="relative flex-1 min-w-0">
		<Search className="absolute left-3 top-1/2 -translate-y-1/2 h-4 w-4 text-secondary-400 dark:text-white pointer-events-none" />
		<input
			type="search"
			value={value}
			onChange={(e) => onChange(e.target.value)}
			placeholder={placeholder}
			aria-label={label || placeholder}
			className={`pl-10 pr-4 w-full min-h-[44px] sm:min-h-0 ${compact ? "sm:h-9 py-0 text-sm" : "py-2"} border border-secondary-300 dark:border-secondary-600 rounded-lg focus:ring-2 focus:ring-primary-500 focus:border-primary-500 bg-white dark:bg-secondary-800 text-secondary-900 dark:text-white placeholder-secondary-500 dark:placeholder-secondary-400`}
		/>
	</div>
);

export const SELECT_CLASS =
	"w-full sm:w-auto border border-secondary-300 dark:border-secondary-600 rounded-lg px-3 py-2.5 sm:py-2 min-h-[44px] sm:min-h-0 text-sm focus:ring-2 focus:ring-primary-500 focus:border-primary-500 bg-white dark:bg-secondary-800 text-secondary-900 dark:text-white";

export const Pager = ({ page, pageSize, total, onPage }) => {
	const pages = Math.max(1, Math.ceil((Number(total) || 0) / pageSize));
	if (pages <= 1) {
		return (
			<p className="mt-4 text-sm text-secondary-500 dark:text-white/70">
				{total} {total === 1 ? "result" : "results"}
			</p>
		);
	}
	const start = (page - 1) * pageSize + 1;
	const end = Math.min(total, page * pageSize);
	return (
		<div className="flex items-center justify-between mt-4 pt-4 border-t border-secondary-200 dark:border-secondary-600 gap-3">
			<p className="text-sm text-secondary-500 dark:text-white/70">
				{start}-{end} of {total}
			</p>
			<div className="flex items-center gap-2">
				<button
					type="button"
					onClick={() => onPage(page - 1)}
					disabled={page <= 1}
					aria-label="Previous page"
					className="btn-outline px-2 min-h-[44px] sm:min-h-0 disabled:opacity-50 disabled:cursor-not-allowed"
				>
					<ChevronLeft className="h-4 w-4" />
				</button>
				<span className="text-sm text-secondary-700 dark:text-white">
					Page {page} of {pages}
				</span>
				<button
					type="button"
					onClick={() => onPage(page + 1)}
					disabled={page >= pages}
					aria-label="Next page"
					className="btn-outline px-2 min-h-[44px] sm:min-h-0 disabled:opacity-50 disabled:cursor-not-allowed"
				>
					<ChevronRight className="h-4 w-4" />
				</button>
			</div>
		</div>
	);
};

export const TH_CLASS =
	"px-3 sm:px-4 py-2 text-left text-xs font-medium text-secondary-500 dark:text-white whitespace-nowrap";
export const TD_CLASS =
	"px-3 sm:px-4 py-2 text-sm text-secondary-900 dark:text-white";
export const ROW_CLASS =
	"hover:bg-secondary-50 dark:hover:bg-secondary-700 transition-colors";
export const TABLE_CLASS =
	"min-w-full divide-y divide-secondary-200 dark:divide-secondary-600";
export const THEAD_CLASS = "bg-secondary-50 dark:bg-secondary-700";
export const TBODY_CLASS =
	"bg-white dark:bg-secondary-800 divide-y divide-secondary-200 dark:divide-secondary-600";

export const SectionTitle = ({ children, right }) => (
	<div className="flex items-start justify-between gap-2 mb-4">
		<h3 className="text-lg font-medium text-secondary-900 dark:text-white">
			{children}
		</h3>
		{right}
	</div>
);

export const Chip = ({ active, onClick, children, count }) => (
	<button
		type="button"
		onClick={onClick}
		aria-pressed={active}
		className={`inline-flex items-center gap-1.5 text-xs font-medium px-3 py-1.5 min-h-[44px] sm:min-h-0 rounded-full transition-colors ${
			active
				? "bg-primary-100 text-primary-700 dark:bg-primary-900/40 dark:text-primary-200"
				: "bg-secondary-100 text-secondary-600 dark:bg-secondary-700 dark:text-secondary-200 hover:bg-secondary-200 dark:hover:bg-secondary-600"
		}`}
	>
		{children}
		{count !== undefined && (
			<span className="tabular-nums opacity-70">{count}</span>
		)}
	</button>
);
