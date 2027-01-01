import { useQuery } from "@tanstack/react-query";
import { RefreshCw, Search, Star } from "lucide-react";
import { useEffect, useId, useMemo, useRef, useState } from "react";
import { Link } from "react-router-dom";
import { useAuth } from "../../contexts/AuthContext";
import { useDebouncedValue } from "../../hooks/useDebouncedValue";
import { useIsDesktop } from "../../hooks/useMediaQuery";
import { useTick } from "../../hooks/useTick";
import { userPreferencesQuery } from "../../queries/pageQueries";
import {
	alertsAPI,
	dashboardAPI,
	formatRelativeTime,
	settingsAPI,
} from "../../utils/api";
import {
	deriveReportingState,
	hasNeverReported,
	hasRejectedReport,
	isReadOnlyHost,
} from "../../utils/hostStatus";
import { hostDownSeconds } from "../../utils/hostStatusSentence";
import { failedToLoad } from "../../utils/loadErrors";
import { fetchWsStatusBatches } from "../../utils/wsStatus";
import FailedCard from "../FailedCard";
import HostStatusPills from "../HostStatusPills";
import FavouriteStar, { useCanFavouriteHosts } from "../hosts/FavouriteStar";
import {
	FAVOURITE_HOSTS_KEY,
	FAVOURITE_HOSTS_REFRESH_MS,
	favouriteHostsQuery,
	useFavouriteHosts,
} from "../hosts/useFavouriteHosts";
import LoadError from "../LoadError";
import { ChartCardHeader } from "../ui/CardLinkIcon";

const TITLE = "Favourite hosts";
const SHORT_COUNT = 8;
const PICKER_LIMIT = 10;
const PICKER_MIN_CHARS = 2;
const DEFAULT_DOWN_SECONDS = 30;
const DEFAULT_INTERVAL_MINUTES = 60;

const positive = (raw, fallback) => {
	const parsed = Number.parseInt(raw, 10);
	return Number.isFinite(parsed) && parsed > 0 ? parsed : fallback;
};

const nameOf = (host) => host.friendly_name || host.hostname || "Unnamed host";

const needsAttention = (host, ws, downSeconds, intervalMinutes) => {
	if (isReadOnlyHost(host) || hasRejectedReport(host)) return true;
	if (host.needs_reboot || host.securityUpdatesCount > 0) return true;
	if (hasNeverReported(host)) return false;
	if (ws && !ws.connected) {
		const seconds = ws.disconnected_seconds_ago;
		if (
			typeof seconds !== "number" ||
			seconds > hostDownSeconds(host, downSeconds)
		)
			return true;
	}
	return deriveReportingState(host, true, intervalMinutes) !== "reporting";
};

const Count = ({ count, label, to, tone }) => {
	const text = `${count} ${label}`;
	const colour =
		count > 0 ? tone : "text-secondary-700 dark:text-secondary-200";
	return to && count > 0 ? (
		<Link
			to={to}
			className={`inline-flex items-center min-h-[44px] md:min-h-0 font-medium hover:underline ${colour}`}
		>
			{text}
		</Link>
	) : (
		<span className={`font-medium ${colour}`}>{text}</span>
	);
};

const HostTile = ({
	host,
	ws,
	downSeconds,
	intervalMinutes,
	compact,
	canOpenPackages,
	onRemoved,
}) => {
	const neverReported = hasNeverReported(host);
	const updates = host.updatesCount || 0;
	const security = host.securityUpdatesCount || 0;
	const hasPackages = host.totalPackagesCount > 0 || updates > 0;
	const packages = `/packages?host=${host.id}&filter=`;
	return (
		<li className="flex min-w-0 flex-col gap-2 rounded-lg border border-secondary-200 dark:border-secondary-600 p-3">
			<div className="flex items-center justify-between gap-2">
				<Link
					to={`/hosts/${host.id}`}
					className="inline-flex min-w-0 items-center min-h-[44px] md:min-h-0 text-sm font-medium text-secondary-900 dark:text-white hover:text-primary-600 dark:hover:text-primary-400 hover:underline [overflow-wrap:anywhere]"
				>
					{nameOf(host)}
				</Link>
				<FavouriteStar
					hostId={host.id}
					hostName={nameOf(host)}
					onToggled={onRemoved}
				/>
			</div>
			<HostStatusPills
				host={host}
				wsStatus={ws}
				hostDownThresholdSeconds={downSeconds}
				updateIntervalMinutes={intervalMinutes}
				compact={compact}
			/>
			<div className="mt-auto flex flex-wrap items-center gap-x-4 gap-y-1 text-sm">
				{hasPackages ? (
					<>
						<Count
							count={updates}
							label={updates === 1 ? "update" : "updates"}
							to={canOpenPackages ? `${packages}outdated` : null}
							tone="text-primary-600 dark:text-primary-400"
						/>
						<Count
							count={security}
							label="security"
							to={canOpenPackages ? `${packages}security-updates` : null}
							tone="text-danger-600 dark:text-danger-400"
						/>
					</>
				) : (
					<span className="text-secondary-700 dark:text-secondary-200">
						Updates not known yet
					</span>
				)}
				<span className="ml-auto text-xs text-secondary-600 dark:text-secondary-300">
					{neverReported
						? "No report yet"
						: `Last report ${formatRelativeTime(host.last_update).trim()}`}
				</span>
			</div>
		</li>
	);
};

const HostPicker = ({ onPicked, onDone, focusOnOpen }) => {
	const inputId = useId();
	const inputRef = useRef(null);
	const focusFirst = useRef(focusOnOpen);
	useEffect(() => {
		if (focusFirst.current) inputRef.current?.focus();
	}, []);
	const [search, setSearch] = useState("");
	const [opened, setOpened] = useState(false);
	const term = useDebouncedValue(search.trim());
	const tooShort = term.length > 0 && term.length < PICKER_MIN_CHARS;
	const { isFavourite, toggle, loaded, full, max } = useFavouriteHosts();
	const query = useQuery({
		queryKey: [...FAVOURITE_HOSTS_KEY, "picker", term],
		queryFn: () =>
			dashboardAPI
				.getHosts({
					search: term || undefined,
					limit: PICKER_LIMIT,
					sort: "friendly_name",
					order: "asc",
				})
				.then((res) => res.data),
		enabled: opened && !tooShort,
		staleTime: FAVOURITE_HOSTS_REFRESH_MS,
	});
	const hosts = tooShort ? [] : (query.data?.items ?? []);
	return (
		<div className="w-full max-w-md">
			<label htmlFor={inputId} className="sr-only">
				Find a host to add to your favourites
			</label>
			<div className="flex items-center gap-2">
				<div className="relative flex-1">
					<Search
						className="pointer-events-none absolute left-3 top-1/2 h-4 w-4 -translate-y-1/2 text-secondary-500 dark:text-secondary-300"
						aria-hidden="true"
					/>
					<input
						ref={inputRef}
						id={inputId}
						type="search"
						autoComplete="off"
						maxLength={200}
						value={search}
						placeholder="Find a host"
						onFocus={() => setOpened(true)}
						onChange={(e) => {
							setOpened(true);
							setSearch(e.target.value);
						}}
						className="input !pl-9 min-h-[44px] md:min-h-0"
					/>
				</div>
				{onDone && (
					<button
						type="button"
						onClick={onDone}
						className="btn-outline min-h-[44px] md:min-h-0"
					>
						Done
					</button>
				)}
			</div>
			{opened && (
				<div className="mt-2 text-sm">
					<LoadError query={query} what="the hosts" compact />
					<p
						role="status"
						className="text-secondary-600 dark:text-secondary-300"
					>
						{tooShort
							? `Type at least ${PICKER_MIN_CHARS} characters`
							: query.isFetching && !query.data
								? "Loading hosts"
								: query.data && hosts.length === 0
									? "No hosts found"
									: full
										? `You have ${max} favourites. Remove one to add another.`
										: ""}
					</p>
					{hosts.length > 0 && (
						<ul className="divide-y divide-secondary-200 dark:divide-secondary-600">
							{hosts.map((host) => {
								const chosen = isFavourite(host.id);
								const blocked = !loaded || (full && !chosen);
								return (
									<li key={host.id}>
										<button
											type="button"
											aria-pressed={chosen}
											aria-label={`Favourite ${nameOf(host)}`}
											disabled={blocked}
											onClick={() => {
												toggle(host.id);
												onPicked();
											}}
											className="flex w-full items-center gap-2 rounded px-2 py-2 min-h-[44px] md:min-h-0 text-left hover:bg-secondary-50 dark:hover:bg-secondary-700 disabled:opacity-50 disabled:cursor-not-allowed focus:outline-none focus-visible:ring-2 focus-visible:ring-primary-500"
										>
											<Star
												className={`h-4 w-4 flex-shrink-0 ${
													chosen
														? "fill-current text-primary-600 dark:text-primary-400"
														: "text-secondary-500 dark:text-secondary-300"
												}`}
												aria-hidden="true"
											/>
											<span className="min-w-0 text-secondary-900 dark:text-white [overflow-wrap:anywhere]">
												{nameOf(host)}
											</span>
										</button>
									</li>
								);
							})}
						</ul>
					)}
				</div>
			)}
		</div>
	);
};

const FavouriteHostsCard = () => {
	useTick(FAVOURITE_HOSTS_REFRESH_MS);
	const compact = !useIsDesktop();
	const { canViewPackages } = useAuth();
	const cardRef = useRef(null);
	const listId = useId();
	const [picking, setPicking] = useState(false);
	const [showAll, setShowAll] = useState(false);
	const { favourites, loaded, full } = useFavouriteHosts();
	const preferences = useQuery(userPreferencesQuery);
	const hostsQuery = useQuery(favouriteHostsQuery(favourites));

	const { data: settings } = useQuery({
		queryKey: ["settings", "public"],
		queryFn: () => settingsAPI.getPublic().then((res) => res.data),
	});
	const { data: downConfig } = useQuery({
		queryKey: ["alert-config", "host_down"],
		queryFn: () =>
			alertsAPI.getAlertConfigByType("host_down").then((res) => res.data.data),
		staleTime: 5 * 60 * 1000,
		refetchOnWindowFocus: false,
	});
	const downSeconds = positive(
		downConfig?.metadata?.threshold,
		DEFAULT_DOWN_SECONDS,
	);
	const intervalMinutes = positive(
		settings?.update_interval,
		DEFAULT_INTERVAL_MINUTES,
	);

	const byId = useMemo(
		() => new Map((hostsQuery.data?.items ?? []).map((h) => [h.id, h])),
		[hostsQuery.data],
	);
	const hosts = favourites.map((id) => byId.get(id)).filter(Boolean);
	const apiIds = hosts.map((host) => host.api_id).filter(Boolean);
	const { data: wsStatus } = useQuery({
		queryKey: [...FAVOURITE_HOSTS_KEY, "connection", apiIds],
		queryFn: () => fetchWsStatusBatches(apiIds),
		enabled: apiIds.length > 0,
		placeholderData: (previous) => previous,
		staleTime: FAVOURITE_HOSTS_REFRESH_MS,
		refetchInterval: FAVOURITE_HOSTS_REFRESH_MS,
		refetchIntervalInBackground: false,
	});

	if (!loaded && preferences.isError) {
		return (
			<FailedCard
				title={TITLE}
				query={preferences}
				what="your favourite hosts"
			/>
		);
	}
	if (favourites.length > 0 && failedToLoad(hostsQuery)) {
		return (
			<FailedCard
				title={TITLE}
				query={hostsQuery}
				what="your favourite hosts"
			/>
		);
	}

	const loading =
		!loaded ||
		(favourites.length > 0 &&
			hosts.length === 0 &&
			(hostsQuery.isPending || hostsQuery.isPlaceholderData));
	const empty = !loading && hosts.length === 0;

	const urgent = (host) =>
		needsAttention(host, wsStatus?.[host.api_id], downSeconds, intervalMinutes);
	const ordered = [
		...hosts.filter(urgent),
		...hosts.filter((host) => !urgent(host)),
	];
	const shown = showAll ? ordered : ordered.slice(0, SHORT_COUNT);

	return (
		<section
			ref={cardRef}
			tabIndex={-1}
			aria-label={TITLE}
			aria-busy={loading}
			className="card p-4 sm:p-6 w-full h-full flex flex-col focus:outline-none"
		>
			<ChartCardHeader
				title={TITLE}
				link={{ to: "/hosts", label: "View all hosts" }}
			>
				{hosts.length > 0 && !picking && !full && (
					<button
						type="button"
						onClick={() => setPicking(true)}
						className="inline-flex items-center px-2 min-h-[44px] md:min-h-0 md:py-1 text-sm font-medium text-primary-600 hover:text-primary-700 dark:text-primary-400 dark:hover:text-primary-300 hover:underline"
					>
						Add hosts
					</button>
				)}
			</ChartCardHeader>
			<div className="flex flex-col gap-3">
				{loading && (
					<div className="page-fallback-delayed flex items-center gap-3 text-sm text-secondary-600 dark:text-secondary-300">
						<RefreshCw
							className="h-4 w-4 animate-spin text-primary-600"
							aria-hidden="true"
						/>
						Loading your favourite hosts
					</div>
				)}
				{favourites.length > 0 && (
					<LoadError query={hostsQuery} what="your favourite hosts" compact />
				)}
				{empty && (
					<p className="flex items-center gap-2 text-sm text-secondary-700 dark:text-secondary-200">
						<Star
							className="h-4 w-4 flex-shrink-0 text-secondary-500 dark:text-secondary-300"
							aria-hidden="true"
						/>
						Star the hosts you want to keep an eye on.
					</p>
				)}
				{hosts.length > 0 && (
					<ul
						id={listId}
						className="grid grid-cols-1 gap-3 md:grid-cols-2 xl:grid-cols-3 2xl:grid-cols-4"
					>
						{shown.map((host) => (
							<HostTile
								key={host.id}
								host={host}
								ws={wsStatus?.[host.api_id]}
								downSeconds={downSeconds}
								intervalMinutes={intervalMinutes}
								compact={compact}
								canOpenPackages={canViewPackages?.() === true}
								onRemoved={() => cardRef.current?.focus()}
							/>
						))}
					</ul>
				)}
				{hosts.length > SHORT_COUNT && (
					<button
						type="button"
						aria-expanded={showAll}
						aria-controls={listId}
						onClick={() => setShowAll((all) => !all)}
						className="self-center px-3 min-h-[44px] md:min-h-0 md:py-1 text-sm font-medium text-primary-600 hover:text-primary-700 dark:text-primary-400 dark:hover:text-primary-300 hover:underline"
					>
						{showAll ? "Show fewer" : `Show all ${hosts.length}`}
					</button>
				)}
				{loaded && (empty || picking) && (
					<HostPicker
						key="picker"
						focusOnOpen={picking}
						onPicked={() => setPicking(true)}
						onDone={
							picking && !empty
								? () => {
										setPicking(false);
										cardRef.current?.focus();
									}
								: undefined
						}
					/>
				)}
				{empty && (
					<Link
						to="/hosts"
						className="inline-flex self-start items-center min-h-[44px] md:min-h-0 text-sm font-medium text-primary-600 hover:text-primary-700 dark:text-primary-400 dark:hover:text-primary-300 hover:underline"
					>
						Go to the host list
					</Link>
				)}
			</div>
		</section>
	);
};

const FavouriteHosts = () =>
	useCanFavouriteHosts() ? <FavouriteHostsCard /> : null;

export default FavouriteHosts;
