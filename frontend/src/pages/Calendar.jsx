import { keepPreviousData, useQuery } from "@tanstack/react-query";
import {
	AlertTriangle,
	CalendarPlus,
	ChevronLeft,
	ChevronRight,
	RefreshCw,
} from "lucide-react";
import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { useSearchParams } from "react-router-dom";
import CalendarFilters from "../components/calendar/CalendarFilters";
import CalendarView from "../components/calendar/CalendarView";
import {
	ALL_KIND_IDS,
	addHidden,
	CALENDAR_VIEWS,
	EMPTY_FILTERS,
	effectiveKinds,
	eventQueryParams,
	filtersToPrefs,
	filtersToSaved,
	formatDateParam,
	HIDDEN_MAX,
	hasFilterParams,
	hiddenFull,
	initialFilters,
	isHidden,
	parseDateParam,
	rangeFromDates,
	removeHidden,
	toCalendarEvent,
	toggleKind,
	viewInfo,
	viewRange,
	writeFiltersToSearchParams,
} from "../components/calendar/calendarModel";
import EventPopover from "../components/calendar/EventPopover";
import SubscribeModal from "../components/calendar/SubscribeModal";
import { useCalendarPrefs } from "../components/calendar/useCalendarPrefs";
import DashboardTabStrip, {
	useDashboardStripTabs,
} from "../components/dashboard/DashboardTabStrip";
import { CALENDAR_TAB_ID } from "../components/dashboard/useDashboardTabs";
import { useGlassSegmented } from "../components/glass/useGlassSegmented";
import PageHeader, { HeaderIconButton } from "../components/layout/PageHeader";
import LoadingBlock from "../components/ui/LoadingBlock";
import { useAuth } from "../contexts/AuthContext";
import { useToast } from "../contexts/ToastContext";
import { usePageRefresh } from "../hooks/usePageRefresh";
import {
	calendarEventsQuery,
	hostGroupsQuery,
	policiesListQuery,
} from "../queries/pageQueries";
import { calendarKeys } from "../utils/calendarApi";
import { isCalendarBusy } from "../utils/license";
import { failedToLoad } from "../utils/loadErrors";

const SAVE_DELAY_MS = 800;
const timeZoneName = Intl.DateTimeFormat().resolvedOptions().timeZone;

const toOptions = (list) =>
	Array.isArray(list)
		? list
				.filter((item) => item?.id != null)
				.map((item) => ({
					value: String(item.id),
					label: item.name || "Unnamed",
				}))
		: [];

const sameFilters = (a, b) =>
	JSON.stringify(filtersToSaved(a)) === JSON.stringify(filtersToSaved(b));

const CalendarPage = ({ prefs }) => {
	const { canViewHosts } = useAuth();
	const [searchParams, setSearchParams] = useSearchParams();
	const calendarRef = useRef(null);
	const view = viewInfo(searchParams.get("view") || "month");
	const [initialDate] = useState(
		() => parseDateParam(searchParams.get("date")) ?? new Date(),
	);
	const [filters, setFilters] = useState(() =>
		initialFilters(searchParams, prefs.savedFilters),
	);
	const [range, setRange] = useState(() => viewRange(view.id, initialDate));
	const [title, setTitle] = useState("");
	const [selected, setSelected] = useState(null);
	const [showHidden, setShowHidden] = useState(false);
	const [subscribeOpen, setSubscribeOpen] = useState(false);
	const seg = useGlassSegmented([view.id]);

	const noKinds = effectiveKinds(filters).length === 0;
	const params = useMemo(
		() => eventQueryParams(range, filters),
		[range, filters],
	);
	const eventsQuery = useQuery({
		...calendarEventsQuery(params),
		enabled: !noKinds,
		placeholderData: keepPreviousData,
	});
	const [busyRetry, setBusyRetry] = useState(false);
	useEffect(() => {
		if (isCalendarBusy(eventsQuery.error)) setBusyRetry(true);
		else if (eventsQuery.isSuccess) setBusyRetry(false);
	}, [eventsQuery.error, eventsQuery.isSuccess]);
	const groupsQuery = useQuery({ ...hostGroupsQuery, enabled: canViewHosts() });
	const policiesQuery = useQuery({
		...policiesListQuery,
		enabled: canViewHosts(),
		retry: false,
	});
	const { refresh, isRefreshing } = usePageRefresh([calendarKeys.all]);

	const urlFiltersRef = useRef(null);
	useEffect(() => {
		const key = JSON.stringify(filtersToSaved(filters));
		if (urlFiltersRef.current === key) return;
		urlFiltersRef.current = key;
		setSearchParams((prev) => writeFiltersToSearchParams(prev, filters), {
			replace: true,
		});
	}, [filters, setSearchParams]);

	const { saveFilters } = prefs;
	const savedRef = useRef(JSON.stringify(filtersToSaved(filters)));
	useEffect(() => {
		const key = JSON.stringify(filtersToSaved(filters));
		if (savedRef.current === key) return undefined;
		const timer = setTimeout(() => {
			savedRef.current = key;
			saveFilters(filtersToPrefs(filters));
		}, SAVE_DELAY_MS);
		return () => clearTimeout(timer);
	}, [filters, saveFilters]);

	const onDatesSet = useCallback(
		({ start, end, title: nextTitle, currentStart }) => {
			setTitle(nextTitle);
			setRange((prev) => {
				const next = rangeFromDates(start, end);
				return prev.from === next.from && prev.to === next.to ? prev : next;
			});
			const date = formatDateParam(currentStart);
			setSearchParams(
				(prev) => {
					if (prev.get("date") === date) return prev;
					const next = new URLSearchParams(prev);
					next.set("date", date);
					return next;
				},
				{ replace: true },
			);
		},
		[setSearchParams],
	);

	const setView = (id) => {
		setSelected(null);
		setSearchParams(
			(prev) => {
				const next = new URLSearchParams(prev);
				if (id === "month") next.delete("view");
				else next.set("view", id);
				return next;
			},
			{ replace: true },
		);
	};

	const data = eventsQuery.data;
	const kindsAvailable = Array.isArray(data?.kinds_available)
		? data.kinds_available
		: data || noKinds
			? ALL_KIND_IDS
			: [];
	const hidden = prefs.hidden;

	const events = useMemo(() => {
		const list = !noKinds && Array.isArray(data?.events) ? data.events : [];
		const out = [];
		for (const event of list) {
			const hide = isHidden(event, hidden);
			if (hide && !showHidden) continue;
			out.push(toCalendarEvent(event, { dimmed: hide }));
		}
		return out;
	}, [data, hidden, showHidden, noKinds]);

	const onEventClick = useCallback((source, el) => {
		setSelected({ event: source, el });
	}, []);
	const closePopover = useCallback(() => setSelected(null), []);

	const { updateHidden } = prefs;
	const toast = useToast();
	const hideItem = (item) => {
		if (hiddenFull(hidden, item)) {
			toast.warning(
				`You can hide up to ${HIDDEN_MAX} items. Show some again before hiding more.`,
			);
			return;
		}
		updateHidden((current) => addHidden(current, item));
		setSelected(null);
	};
	const unhideItem = (item) =>
		updateHidden((current) => removeHidden(current, item));

	const hostGroups =
		canViewHosts() && !failedToLoad(groupsQuery)
			? toOptions(groupsQuery.data)
			: null;
	const policies =
		canViewHosts() && !policiesQuery.isError
			? toOptions(policiesQuery.data)
			: null;

	const formDefaults = useMemo(
		() => ({
			kinds: effectiveKinds(filters).filter((k) => kindsAvailable.includes(k)),
			hostGroupIds: filters.hostGroupId ? [filters.hostGroupId] : [],
			policyIds: filters.policyId ? [filters.policyId] : [],
			hidden,
		}),
		[filters, kindsAvailable, hidden],
	);

	const canClear = !sameFilters(filters, EMPTY_FILTERS);

	return (
		<div className="flex flex-col gap-4 md:h-[calc(100vh-var(--app-main-inset))] min-h-0">
			<CalendarHeader
				onRefresh={refresh}
				isRefreshing={isRefreshing}
				onSubscribe={() => setSubscribeOpen(true)}
			/>
			<div className="card p-3 sm:p-4 flex flex-col gap-3 flex-shrink-0">
				<div className="flex flex-col sm:flex-row sm:items-center gap-3">
					<div className="flex items-center gap-2">
						<button
							type="button"
							onClick={() => calendarRef.current?.today()}
							className="btn-outline min-h-[44px] sm:min-h-0"
						>
							Today
						</button>
						<button
							type="button"
							onClick={() => calendarRef.current?.prev()}
							aria-label="Previous period"
							className="btn-outline p-0 h-[38px] w-[38px] min-h-[44px] min-w-[44px] sm:min-h-0 sm:min-w-0"
						>
							<ChevronLeft className="h-4 w-4" />
						</button>
						<button
							type="button"
							onClick={() => calendarRef.current?.next()}
							aria-label="Next period"
							className="btn-outline p-0 h-[38px] w-[38px] min-h-[44px] min-w-[44px] sm:min-h-0 sm:min-w-0"
						>
							<ChevronRight className="h-4 w-4" />
						</button>
						<h2
							className="ml-1 text-lg font-medium text-secondary-900 dark:text-white"
							aria-live="polite"
						>
							{title}
						</h2>
						{eventsQuery.isFetching && (
							<RefreshCw
								className="h-4 w-4 animate-spin text-primary-600 page-fallback-delayed"
								aria-label="Loading events"
							/>
						)}
					</div>
					<fieldset className="sm:ml-auto">
						<legend className="sr-only">Calendar view</legend>
						<div
							ref={seg.ref}
							className="inline-flex w-fit gap-1 glass-segmented"
							data-track
						>
							{seg.indicator}
							{CALENDAR_VIEWS.map((v) => (
								<button
									key={v.id}
									type="button"
									aria-pressed={view.id === v.id}
									onClick={() => setView(v.id)}
									className={`rounded-md px-3 text-sm font-medium min-h-[44px] sm:min-h-[32px] ${
										view.id === v.id
											? "bg-primary-100 text-primary-900 dark:bg-primary-600 dark:text-white"
											: "text-secondary-600 hover:bg-secondary-100 dark:text-secondary-300 dark:hover:bg-secondary-700"
									}`}
								>
									{v.label}
								</button>
							))}
						</div>
					</fieldset>
				</div>
				<CalendarFilters
					filters={filters}
					onToggleKind={(kind) => setFilters((f) => toggleKind(f, kind))}
					onChange={(patch) => setFilters((f) => ({ ...f, ...patch }))}
					kindsAvailable={kindsAvailable}
					hostGroups={hostGroups}
					policies={policies}
					hidden={hidden}
					onUnhide={unhideItem}
					showHidden={showHidden}
					onShowHiddenChange={setShowHidden}
					canClear={canClear}
					onClear={() => setFilters({ ...EMPTY_FILTERS })}
				/>
			</div>
			{(isCalendarBusy(eventsQuery.failureReason) ||
				(busyRetry && eventsQuery.isFetching)) &&
				(eventsQuery.isFetching || !eventsQuery.isError) && (
					<div
						role="status"
						className="bg-warning-50 dark:bg-warning-900/30 border border-warning-200 dark:border-warning-700 rounded-md p-4 flex items-center gap-3"
					>
						<RefreshCw className="h-5 w-5 text-warning-500 animate-spin flex-shrink-0" />
						<p className="text-sm font-medium text-warning-800 dark:text-warning-200">
							Calendar is busy, retrying
						</p>
					</div>
				)}
			{eventsQuery.isError &&
				isCalendarBusy(eventsQuery.error) &&
				!eventsQuery.isFetching && (
					<div className="bg-warning-50 dark:bg-warning-900/30 border border-warning-200 dark:border-warning-700 rounded-md p-4 flex items-start gap-3">
						<AlertTriangle className="h-5 w-5 text-warning-500 flex-shrink-0" />
						<div>
							<p className="text-sm font-medium text-warning-800 dark:text-warning-200">
								The calendar is busy. Try again in a few seconds.
							</p>
							<button
								type="button"
								onClick={() => eventsQuery.refetch()}
								className="mt-2 btn-warning text-xs min-h-[44px] md:min-h-0"
							>
								Try again
							</button>
						</div>
					</div>
				)}
			{eventsQuery.isError && !isCalendarBusy(eventsQuery.error) && (
				<div className="bg-danger-50 dark:bg-danger-900/30 border border-danger-200 dark:border-danger-700 rounded-md p-4 flex items-start gap-3">
					<AlertTriangle className="h-5 w-5 text-danger-400 flex-shrink-0" />
					<div>
						<p className="text-sm font-medium text-danger-800 dark:text-danger-200">
							Could not load calendar events
						</p>
						<button
							type="button"
							onClick={() => eventsQuery.refetch()}
							className="mt-2 btn-danger text-xs"
						>
							Try again
						</button>
					</div>
				</div>
			)}
			{data?.truncated && (
				<p
					className="text-xs text-warning-700 dark:text-warning-300"
					role="status"
				>
					Not every event in this period is shown. Narrow the filters or pick a
					shorter view to see the rest.
				</p>
			)}
			<div className="card p-2 sm:p-3 flex-none h-[70vh] min-h-[360px] md:flex-1 md:h-auto md:min-h-[420px] overflow-hidden">
				<CalendarView
					ref={calendarRef}
					fcView={view.fc}
					initialDate={initialDate}
					events={events}
					onDatesSet={onDatesSet}
					onEventClick={onEventClick}
				/>
			</div>
			<p className="text-xs text-secondary-500 dark:text-secondary-400 flex-shrink-0">
				Times are shown in your time zone ({timeZoneName}).
			</p>
			{selected && (
				<EventPopover
					key={selected.event.uid}
					event={selected.event}
					anchorEl={selected.el}
					onClose={closePopover}
					onHide={hideItem}
				/>
			)}
			<SubscribeModal
				open={subscribeOpen}
				onClose={() => setSubscribeOpen(false)}
				formDefaults={formDefaults}
				kindsAvailable={kindsAvailable}
				hostGroups={hostGroups}
				policies={policies}
			/>
		</div>
	);
};

const CalendarHeader = ({ onRefresh, isRefreshing, onSubscribe }) => {
	const { canSubscribeCalendar } = useAuth();
	const { stripTabs } = useDashboardStripTabs();
	return (
		<PageHeader
			toolbar={
				stripTabs.length > 0 ? (
					<DashboardTabStrip tabs={stripTabs} active={CALENDAR_TAB_ID} />
				) : undefined
			}
			actions={
				<>
					<HeaderIconButton
						icon={RefreshCw}
						label="Refresh calendar events"
						onClick={onRefresh}
						disabled={isRefreshing}
						spinning={isRefreshing}
					/>
					{canSubscribeCalendar() && (
						<button
							type="button"
							onClick={onSubscribe}
							className="btn-outline flex items-center gap-2 h-[38px] min-h-[44px] md:min-h-0"
						>
							<CalendarPlus className="h-4 w-4" />
							<span className="hidden sm:inline">Subscribe</span>
							<span className="sr-only sm:hidden">Subscribe</span>
						</button>
					)}
				</>
			}
		/>
	);
};

const Calendar = () => {
	const [searchParams] = useSearchParams();
	const prefs = useCalendarPrefs();
	const needsSaved = !hasFilterParams(searchParams);
	const [openedWithFilters] = useState(!needsSaved);
	if (needsSaved && !prefs.ready) return <LoadingBlock />;
	return (
		<CalendarPage
			key={openedWithFilters || prefs.loaded ? "saved" : "unsaved"}
			prefs={prefs}
		/>
	);
};

export default Calendar;
