import { keepPreviousData, useQuery } from "@tanstack/react-query";
import { ChevronDown, ChevronLeft, ChevronRight, Search } from "lucide-react";
import { useEffect, useId, useState } from "react";
import { Link } from "react-router-dom";
import {
	policiesAPI,
	policyKeys,
	refusalMessage,
} from "../../utils/policiesApi";

export const NOTE_PAGE_SIZE = 25;

export const hostsText = (n) =>
	`${n.toLocaleString("en-GB")} ${n === 1 ? "host" : "hosts"}`;

const Pager = ({ label, offset, total, onChange }) => {
	if (total <= NOTE_PAGE_SIZE) return null;
	const last = Math.min(offset + NOTE_PAGE_SIZE, total);
	const button =
		"btn-outline px-2 min-h-[44px] min-w-[44px] justify-center md:min-h-[32px] md:min-w-[32px] disabled:opacity-50 disabled:cursor-not-allowed";
	return (
		<div className="flex items-center justify-between gap-3 px-3 py-2 text-sm text-secondary-600 dark:text-secondary-300">
			<span>
				{(offset + 1).toLocaleString("en-GB")} to {last.toLocaleString("en-GB")}{" "}
				of {total.toLocaleString("en-GB")}
			</span>
			<span className="flex gap-2">
				<button
					type="button"
					aria-label={`Previous ${label}`}
					disabled={offset === 0}
					onClick={() => onChange(Math.max(0, offset - NOTE_PAGE_SIZE))}
					className={button}
				>
					<ChevronLeft className="h-4 w-4" aria-hidden="true" />
				</button>
				<button
					type="button"
					aria-label={`Next ${label}`}
					disabled={last >= total}
					onClick={() => onChange(offset + NOTE_PAGE_SIZE)}
					className={button}
				>
					<ChevronRight className="h-4 w-4" aria-hidden="true" />
				</button>
			</span>
		</div>
	);
};

const LoadState = ({ query, what }) => {
	if (query.isError)
		return (
			<p
				role="alert"
				className="px-3 py-2 text-sm text-danger-700 dark:text-danger-300"
			>
				{refusalMessage(query.error, `Could not load ${what}`)}
			</p>
		);
	return (
		<p className="page-fallback-delayed px-3 py-2 text-sm text-secondary-500 dark:text-secondary-300">
			Loading {what}
		</p>
	);
};

const GroupHosts = ({ kind, group }) => {
	const [text, setText] = useState("");
	const [search, setSearch] = useState("");
	const [offset, setOffset] = useState(0);
	useEffect(() => {
		const next = text.trim();
		if (next === search) return undefined;
		const timer = setTimeout(() => {
			setSearch(next);
			setOffset(0);
		}, 400);
		return () => clearTimeout(timer);
	}, [text, search]);
	const params = {
		kind,
		group: group.key,
		search,
		limit: NOTE_PAGE_SIZE,
		offset,
	};
	const query = useQuery({
		queryKey: [...policyKeys.upgradeNotes, "hosts", params],
		queryFn: () => policiesAPI.upgradeNoteHosts(params),
		placeholderData: keepPreviousData,
	});
	const hosts = query.data?.hosts;
	return (
		<div className="border-t border-secondary-200 dark:border-secondary-600">
			{group.hosts > NOTE_PAGE_SIZE && (
				<div className="relative m-3 mb-1 max-w-sm">
					<Search
						className="pointer-events-none absolute left-3 top-1/2 h-4 w-4 -translate-y-1/2 text-secondary-400"
						aria-hidden="true"
					/>
					<input
						type="search"
						value={text}
						onChange={(e) => setText(e.target.value)}
						aria-label="Search these hosts"
						placeholder="Search these hosts"
						className="input w-full pl-9 min-h-[44px] md:min-h-0"
					/>
				</div>
			)}
			{!hosts ? (
				<LoadState query={query} what="the hosts" />
			) : hosts.length === 0 ? (
				<p className="px-3 py-2 text-sm text-secondary-500 dark:text-secondary-300">
					No host matches.
				</p>
			) : (
				<ul className="grid grid-cols-1 gap-x-4 px-3 py-1 sm:grid-cols-2 lg:grid-cols-3">
					{hosts.map((host) => (
						<li key={host.id} className="min-w-0">
							<Link
								to={`/policies?tab=overrides&host=${encodeURIComponent(host.host_id)}`}
								className="flex min-h-[44px] items-center text-sm font-medium text-primary-600 hover:underline dark:text-primary-400 md:min-h-[32px]"
							>
								<span className="truncate">
									{host.friendly_name || host.host_id}
								</span>
							</Link>
						</li>
					))}
				</ul>
			)}
			<Pager
				label="hosts"
				offset={offset}
				total={query.data?.total ?? 0}
				onChange={setOffset}
			/>
		</div>
	);
};

const Group = ({ kind, group, detail }) => {
	const [open, setOpen] = useState(false);
	const id = useId();
	return (
		<li>
			<button
				type="button"
				aria-expanded={open}
				aria-controls={id}
				onClick={() => setOpen((v) => !v)}
				className="flex w-full items-start gap-3 px-3 py-2 text-left text-sm min-h-[44px] hover:bg-secondary-50 dark:hover:bg-secondary-700/50"
			>
				<ChevronDown
					className={`mt-0.5 h-4 w-4 flex-shrink-0 transition-transform duration-200 ${open ? "" : "-rotate-90"}`}
					aria-hidden="true"
				/>
				<span className="flex min-w-0 flex-1 flex-col gap-1 sm:flex-row sm:justify-between sm:gap-4">
					<span className="text-secondary-700 dark:text-secondary-200">
						{detail(group)}
					</span>
					<span className="flex-shrink-0 font-medium text-secondary-900 dark:text-white">
						{hostsText(group.hosts)}
					</span>
				</span>
			</button>
			<div id={id}>{open && <GroupHosts kind={kind} group={group} />}</div>
		</li>
	);
};

const UpgradeNoteGroups = ({ id, kind, detail }) => {
	const [offset, setOffset] = useState(0);
	const params = { kind, limit: NOTE_PAGE_SIZE, offset };
	const query = useQuery({
		queryKey: [...policyKeys.upgradeNotes, "groups", params],
		queryFn: () => policiesAPI.upgradeNoteGroups(params),
		placeholderData: keepPreviousData,
	});
	const groups = query.data?.groups;
	return (
		<div
			id={id}
			className="rounded-md border border-secondary-200 dark:border-secondary-600"
		>
			{groups ? (
				<ul className="divide-y divide-secondary-200 dark:divide-secondary-600">
					{groups.map((group) => (
						<Group key={group.key} kind={kind} group={group} detail={detail} />
					))}
				</ul>
			) : (
				<LoadState query={query} what="the list" />
			)}
			<Pager
				label="changes"
				offset={offset}
				total={query.data?.total ?? 0}
				onChange={setOffset}
			/>
		</div>
	);
};

export default UpgradeNoteGroups;
