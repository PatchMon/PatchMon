import { useQuery } from "@tanstack/react-query";
import { FolderOpen, Plus, RefreshCw, Search, Server, X } from "lucide-react";
import { useEffect, useId, useMemo, useState } from "react";
import { hostGroupsQuery, hostNamesQuery } from "../../queries/pageQueries";
import { dashboardAPI } from "../../utils/api";
import { failedUnknown } from "../../utils/loadErrors";
import LoadError from "../LoadError";
import SegmentedControl from "../ui/SegmentedControl";
import { controlClass } from "./PolicyFields";

export const useTargetNames = () => {
	const groups = useQuery(hostGroupsQuery);
	const hosts = useQuery(hostNamesQuery);
	return useMemo(() => {
		const groupMap = new Map((groups.data || []).map((g) => [g.id, g]));
		const hostMap = new Map((hosts.data || []).map((h) => [h.id, h]));
		const nameOf = (type, id) => {
			if (type === "group")
				return (
					groupMap.get(id)?.name ??
					(groups.isError ? "Group (name not loaded)" : "Unknown group")
				);
			const h = hostMap.get(id);
			return (
				h?.friendly_name ||
				h?.hostname ||
				(hosts.isError ? "Host (name not loaded)" : "Unknown host")
			);
		};
		return {
			nameOf,
			hostName: (id) => nameOf("host", id),
			groups: groups.data || [],
			loading: groups.isLoading || hosts.isLoading,
		};
	}, [
		groups.data,
		hosts.data,
		groups.isLoading,
		hosts.isLoading,
		groups.isError,
		hosts.isError,
	]);
};

export const TargetChip = ({ type, name, onRemove, removeLabel, tone }) => {
	const Icon = type === "group" ? FolderOpen : Server;
	const toneClass =
		tone === "predecessor"
			? "bg-warning-100 text-warning-800 dark:bg-warning-900 dark:text-warning-200"
			: "bg-secondary-100 text-secondary-800 dark:bg-secondary-700 dark:text-secondary-200";
	return (
		<span
			className={`inline-flex items-center gap-1 rounded px-2 py-0.5 text-xs font-medium ${toneClass}`}
		>
			<Icon className="h-3 w-3 flex-shrink-0" />
			<span className="truncate max-w-[14rem]">{name}</span>
			{onRemove && (
				<button
					type="button"
					onClick={onRemove}
					aria-label={removeLabel ?? `Remove ${name}`}
					className="ml-0.5 rounded p-0.5 hover:bg-secondary-200 dark:hover:bg-secondary-600 relative before:absolute before:-inset-3 before:content-[''] md:before:hidden"
				>
					<X className="h-3 w-3" />
				</button>
			)}
		</span>
	);
};

const SHOWN = 20;

const isPicked = (picked, type, id) =>
	(picked || []).some((t) => t.type === type && t.id === id);

export const FixedTargetPicker = ({
	options,
	picked,
	onPick,
	disabled,
	label,
}) => (
	<ul
		aria-label={label}
		data-glass-table
		className="max-h-56 overflow-y-auto rounded-md border border-secondary-200 dark:border-secondary-600 divide-y divide-secondary-200 dark:divide-secondary-600"
	>
		{options.length === 0 && (
			<li className="px-3 py-2 text-sm text-secondary-500 dark:text-secondary-300">
				This policy has no groups or hosts assigned.
			</li>
		)}
		{options.map((o) => {
			const already = isPicked(picked, o.type, o.id);
			const Icon = o.type === "group" ? FolderOpen : Server;
			return (
				<li key={`${o.type}:${o.id}`}>
					<button
						type="button"
						disabled={disabled || already}
						onClick={() => onPick(o)}
						className="flex w-full items-center justify-between gap-2 px-3 py-2 text-left text-sm text-secondary-900 dark:text-white hover:bg-secondary-50 dark:hover:bg-secondary-700 min-h-[44px] md:min-h-0 disabled:opacity-50 disabled:cursor-not-allowed"
					>
						<span className="flex items-center gap-2 min-w-0">
							<Icon className="h-4 w-4 flex-shrink-0 text-secondary-400" />
							<span className="truncate">{o.name}</span>
						</span>
						<span className="flex-shrink-0 text-xs text-secondary-500 dark:text-secondary-300">
							{already ? (
								"Added"
							) : (
								<Plus className="h-4 w-4" aria-hidden="true" />
							)}
						</span>
					</button>
				</li>
			);
		})}
	</ul>
);

export const TargetPicker = ({
	onPick,
	picked,
	disabled,
	allowGroups = true,
	allowHosts = true,
	label = "Add a group or host",
}) => {
	const id = useId();
	const [type, setType] = useState(allowGroups ? "group" : "host");
	const [search, setSearch] = useState("");
	const [debounced, setDebounced] = useState("");
	const groups = useQuery(hostGroupsQuery);

	useEffect(() => {
		const t = setTimeout(() => setDebounced(search.trim()), 400);
		return () => clearTimeout(t);
	}, [search]);

	const hosts = useQuery({
		queryKey: ["hostOptions", "search", debounced],
		queryFn: () =>
			dashboardAPI
				.getHostOptions({ search: debounced || undefined, limit: SHOWN + 1 })
				.then((res) => res.data ?? []),
		enabled: type === "host",
		staleTime: 30 * 1000,
	});

	const groupMatches = (groups.data || []).filter((g) =>
		g.name?.toLowerCase().includes(debounced.toLowerCase()),
	);
	const matches = type === "group" ? groupMatches : hosts.data || [];
	const shown = matches.slice(0, SHOWN);
	const results =
		type === "group"
			? shown.map((g) => ({ id: g.id, name: g.name }))
			: shown.map((h) => ({
					id: h.id,
					name: h.friendly_name || h.hostname || h.id,
					sub: h.hostname && h.hostname !== h.friendly_name ? h.hostname : "",
				}));
	const loading = type === "group" ? groups.isLoading : hosts.isFetching;
	const query = type === "group" ? groups : hosts;
	const failed = failedUnknown(query);

	return (
		<div className="space-y-2">
			<div className="flex flex-col sm:flex-row gap-2">
				{allowGroups && allowHosts && (
					<SegmentedControl
						ariaLabel="Target type"
						value={type}
						disabled={disabled}
						onChange={setType}
						className="self-start"
						options={[
							{ value: "group", label: "Groups" },
							{ value: "host", label: "Hosts" },
						]}
					/>
				)}
				<div className="relative flex-1">
					<Search className="absolute left-3 top-1/2 -translate-y-1/2 h-4 w-4 text-secondary-400 dark:text-white" />
					<label htmlFor={id} className="sr-only">
						{label}
					</label>
					<input
						id={id}
						type="text"
						value={search}
						disabled={disabled}
						onChange={(e) => setSearch(e.target.value)}
						placeholder={type === "group" ? "Search groups" : "Search hosts"}
						className={`${controlClass()} pl-10`}
					/>
				</div>
			</div>
			<ul
				aria-label={type === "group" ? "Matching groups" : "Matching hosts"}
				data-glass-table
				className="max-h-56 overflow-y-auto rounded-md border border-secondary-200 dark:border-secondary-600 divide-y divide-secondary-200 dark:divide-secondary-600"
			>
				{loading && (
					<li className="flex items-center gap-2 px-3 py-2 text-sm text-secondary-500 dark:text-secondary-300">
						<RefreshCw className="h-4 w-4 animate-spin" />
						Loading
					</li>
				)}
				{!loading && failed && (
					<li className="px-3 py-2">
						<LoadError
							query={query}
							what={type === "group" ? "the groups" : "the hosts"}
							compact
						/>
					</li>
				)}
				{!loading && !failed && results.length === 0 && (
					<li className="px-3 py-2 text-sm text-secondary-500 dark:text-secondary-300">
						{type === "group" ? "No groups match" : "No hosts match"}
					</li>
				)}
				{!loading &&
					results.map((r) => {
						const already = isPicked(picked, type, r.id);
						return (
							<li key={r.id}>
								<button
									type="button"
									disabled={disabled || already}
									onClick={() => onPick({ type, id: r.id, name: r.name })}
									className="flex w-full items-center justify-between gap-2 px-3 py-2 text-left text-sm text-secondary-900 dark:text-white hover:bg-secondary-50 dark:hover:bg-secondary-700 min-h-[44px] md:min-h-0 disabled:opacity-50 disabled:cursor-not-allowed"
								>
									<span className="min-w-0">
										<span className="block truncate">{r.name}</span>
										{r.sub && (
											<span className="block truncate text-xs font-mono text-secondary-500 dark:text-secondary-300">
												{r.sub}
											</span>
										)}
									</span>
									<span className="flex-shrink-0 text-xs text-secondary-500 dark:text-secondary-300">
										{already ? (
											"Added"
										) : (
											<Plus className="h-4 w-4" aria-hidden="true" />
										)}
									</span>
								</button>
							</li>
						);
					})}
			</ul>
			<p
				role="status"
				className="text-xs text-secondary-600 dark:text-secondary-300"
			>
				{!loading &&
					matches.length > SHOWN &&
					(type === "group"
						? `Showing the first ${SHOWN} of ${matches.length}. Type to narrow the list.`
						: `Showing the first ${SHOWN}. Type to narrow the list.`)}
			</p>
		</div>
	);
};
