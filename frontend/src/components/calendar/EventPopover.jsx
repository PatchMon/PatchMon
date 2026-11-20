import { EyeOff, X } from "lucide-react";
import { useEffect, useId, useLayoutEffect, useRef, useState } from "react";
import { createPortal } from "react-dom";
import { Link } from "react-router-dom";
import {
	anchorVertically,
	clampHorizontally,
	contentLeftEdge,
} from "../../utils/popoverPosition";
import { useDialogFocus } from "../ui/useDialogFocus";
import { DATE_LOCALE, kindInfo, statusInfo } from "./calendarModel";

const WIDTH = 320;
const HOST_NAME_LIMIT = 10;

const dateTime = new Intl.DateTimeFormat(DATE_LOCALE, {
	dateStyle: "long",
	timeStyle: "short",
	hourCycle: "h23",
});
const dateOnly = new Intl.DateTimeFormat(DATE_LOCALE, { dateStyle: "long" });

export const formatEventTime = (event) => {
	const fmt = event.all_day ? dateOnly : dateTime;
	const start = event.start ? new Date(event.start) : null;
	const end = event.end ? new Date(event.end) : null;
	if (!start || Number.isNaN(start.getTime())) return "";
	if (!end || Number.isNaN(end.getTime()) || end.getTime() === start.getTime())
		return fmt.format(start);
	return fmt.formatRange(start, end);
};

export const internalPath = (link) => {
	if (typeof link !== "string" || link === "") return null;
	if (link.startsWith("/") && !link.startsWith("//")) return link;
	try {
		const url = new URL(link);
		if (url.origin !== window.location.origin) return null;
		return `${url.pathname}${url.search}${url.hash}`;
	} catch {
		return null;
	}
};

const Row = ({ label, children }) => (
	<div className="flex gap-3 text-sm">
		<dt className="w-20 flex-shrink-0 text-secondary-500 dark:text-secondary-300">
			{label}
		</dt>
		<dd className="min-w-0 flex-1 text-secondary-900 dark:text-white break-words">
			{children}
		</dd>
	</div>
);

const EventPopover = ({ event, anchorEl, onClose, onHide }) => {
	const panelRef = useRef(null);
	const titleId = useId();
	const [position, setPosition] = useState(null);

	useDialogFocus(panelRef, { isOpen: true, onClose });

	useLayoutEffect(() => {
		const place = () => {
			if (!anchorEl?.isConnected) return;
			const rect = anchorEl.getBoundingClientRect();
			const { top, maxHeight } = anchorVertically(rect, 360);
			setPosition({
				top,
				maxHeight,
				left: clampHorizontally(rect.left, WIDTH, contentLeftEdge(anchorEl)),
			});
		};
		place();
		window.addEventListener("scroll", place, true);
		window.addEventListener("resize", place);
		return () => {
			window.removeEventListener("scroll", place, true);
			window.removeEventListener("resize", place);
		};
	}, [anchorEl]);

	useEffect(() => {
		const onPointerDown = (e) => {
			if (panelRef.current?.contains(e.target)) return;
			if (anchorEl?.contains(e.target)) return;
			onClose();
		};
		document.addEventListener("mousedown", onPointerDown);
		document.addEventListener("touchstart", onPointerDown);
		return () => {
			document.removeEventListener("mousedown", onPointerDown);
			document.removeEventListener("touchstart", onPointerDown);
		};
	}, [anchorEl, onClose]);

	const kind = kindInfo(event.kind);
	const status = statusInfo(event.status);
	const refs = event.refs ?? {};
	const hostNames = Array.isArray(refs.host_names) ? refs.host_names : [];
	const hostCount = refs.host_count ?? (hostNames.length || null);
	const shownHosts = hostNames.slice(0, HOST_NAME_LIMIT);
	const moreHosts = Math.max(
		(hostCount ?? hostNames.length) - shownHosts.length,
		0,
	);
	const path = internalPath(event.link);

	const hideButton = (type, value, label, text) => (
		<button
			type="button"
			onClick={() => onHide({ type, value, label })}
			className="btn-outline flex items-center gap-1.5 px-2.5 py-1.5 text-xs min-h-[44px] md:min-h-0"
		>
			<EyeOff className="h-3.5 w-3.5" />
			{text}
		</button>
	);

	return createPortal(
		<div
			ref={panelRef}
			role="dialog"
			aria-labelledby={titleId}
			className="fixed z-[110] overflow-auto rounded-lg border border-secondary-200 dark:border-secondary-600 bg-white dark:bg-secondary-800 shadow-xl"
			style={{
				width: `min(${WIDTH}px, calc(100vw - 16px))`,
				top: position?.top ?? -9999,
				left: position?.left ?? -9999,
				maxHeight: position?.maxHeight,
				visibility: position ? "visible" : "hidden",
			}}
		>
			<div className="flex items-start justify-between gap-2 px-4 pt-3 pb-2 border-b border-secondary-200 dark:border-secondary-600">
				<div className="min-w-0">
					<p className="flex items-center gap-1.5 text-xs font-medium text-secondary-500 dark:text-secondary-300">
						<span
							className="inline-block h-2.5 w-2.5 rounded-full flex-shrink-0"
							style={{ backgroundColor: kind.color }}
							aria-hidden="true"
						/>
						{kind.label}
					</p>
					<h3
						id={titleId}
						className="mt-0.5 text-sm font-semibold text-secondary-900 dark:text-white break-words"
					>
						{event.title}
					</h3>
				</div>
				<button
					type="button"
					onClick={onClose}
					aria-label="Close event details"
					className="p-1 rounded hover:bg-secondary-100 dark:hover:bg-secondary-700 text-secondary-400 hover:text-secondary-600 min-h-[44px] min-w-[44px] md:min-h-0 md:min-w-0 flex items-center justify-center"
				>
					<X className="h-4 w-4" />
				</button>
			</div>
			<dl className="px-4 py-3 space-y-2">
				<Row label="Status">
					<span className={`${status.badge} w-fit`}>{status.label}</span>
				</Row>
				<Row label="When">{formatEventTime(event)}</Row>
				{refs.policy_name && <Row label="Policy">{refs.policy_name}</Row>}
				{hostCount != null && (
					<Row label="Hosts">
						{hostCount}
						{shownHosts.length > 0 && (
							<ul className="mt-1 space-y-0.5 font-mono text-xs">
								{shownHosts.map((name) => (
									<li key={name}>{name}</li>
								))}
								{moreHosts > 0 && (
									<li className="font-sans text-secondary-500 dark:text-secondary-300">
										and {moreHosts} more
									</li>
								)}
							</ul>
						)}
					</Row>
				)}
			</dl>
			<div className="px-4 pb-3 space-y-3">
				{path && (
					<Link
						to={path}
						className="btn-primary w-full min-h-[44px] md:min-h-0"
						onClick={onClose}
					>
						Open in PatchMon
					</Link>
				)}
				<div className="flex flex-wrap gap-2">
					{refs.policy_id &&
						hideButton(
							"policy",
							String(refs.policy_id),
							refs.policy_name || "Policy",
							"Hide this policy",
						)}
					{hideButton("kind", event.kind, kind.label, "Hide this kind")}
					{hideButton("uid", event.uid, event.title, "Hide this event")}
				</div>
			</div>
		</div>,
		document.body,
	);
};

export default EventPopover;
