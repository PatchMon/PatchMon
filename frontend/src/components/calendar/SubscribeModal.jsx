import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import {
	CalendarPlus,
	Check,
	CheckSquare,
	Copy,
	Plus,
	RefreshCw,
	Rss,
	Square,
	Trash2,
	X,
} from "lucide-react";
import { useId, useRef, useState } from "react";
import { useAuth } from "../../contexts/AuthContext";
import { useConfirm } from "../../contexts/ConfirmContext";
import { useSettings } from "../../contexts/SettingsContext";
import { useToast } from "../../contexts/ToastContext";
import {
	calendarAllFeedsQuery,
	calendarFeedsQuery,
} from "../../queries/pageQueries";
import {
	calendarAPI,
	calendarErrorCode,
	calendarKeys,
	feedUrl,
} from "../../utils/calendarApi";
import { failedToLoad } from "../../utils/loadErrors";
import { useGlassSegmented } from "../glass/useGlassSegmented";
import InlineEdit from "../InlineEdit";
import LoadError from "../LoadError";
import ModalPortal from "../ui/ModalPortal";
import { useDialogFocus } from "../ui/useDialogFocus";
import {
	CALENDAR_KINDS,
	DATE_LOCALE,
	hiddenKey,
	hiddenLabel,
	removeHidden,
} from "./calendarModel";

const dateFmt = new Intl.DateTimeFormat(DATE_LOCALE, {
	dateStyle: "medium",
	timeStyle: "short",
});

const formatWhen = (value) => {
	if (!value) return "Never";
	const d = new Date(value);
	return Number.isNaN(d.getTime()) ? "Never" : dateFmt.format(d);
};

const DETAIL_LABEL = { minimal: "Minimal", full: "Full" };

export const settingsFeedState = (settings) => ({
	enabled: settings?.calendar_feeds_enabled !== false,
	fullAllowed: settings?.calendar_feed_max_detail === "full",
});

const copyText = async (text, inputRef) => {
	try {
		await navigator.clipboard.writeText(text);
		return true;
	} catch {
		const input = inputRef.current;
		if (!input) return false;
		input.focus();
		input.select();
		try {
			return document.execCommand("copy");
		} catch {
			return false;
		}
	}
};

const CheckOption = ({ checked, onToggle, children }) => (
	<button
		type="button"
		aria-pressed={checked}
		onClick={onToggle}
		className="flex w-full items-center gap-2 rounded-md px-2 py-1.5 text-left text-sm text-secondary-900 dark:text-white hover:bg-secondary-50 dark:hover:bg-secondary-700 min-h-[44px] sm:min-h-0"
	>
		{checked ? (
			<CheckSquare className="h-4 w-4 flex-shrink-0 text-primary-600" />
		) : (
			<Square className="h-4 w-4 flex-shrink-0 text-secondary-400" />
		)}
		{children}
	</button>
);

const toggleIn = (list, value) =>
	list.includes(value) ? list.filter((v) => v !== value) : [...list, value];

const FeedUrlReveal = ({ reveal, onDone }) => {
	const inputRef = useRef(null);
	const [copied, setCopied] = useState(false);
	const url = feedUrl(reveal.path);
	const toast = useToast();

	const copy = async () => {
		if (await copyText(url, inputRef)) {
			setCopied(true);
			toast.success("Feed URL copied");
		} else {
			toast.error("Copy failed. Select the URL and copy it yourself.");
		}
	};

	return (
		<div className="space-y-4">
			<div className="p-3 rounded-md border border-warning-200 bg-warning-50 dark:border-warning-700 dark:bg-warning-900/30">
				<p className="text-sm text-warning-800 dark:text-warning-200">
					This is the only time the URL for "{reveal.name}" is shown. Anyone
					with it can read this feed, so treat it like a password.
				</p>
			</div>
			<div>
				<label
					htmlFor="calendar-feed-url"
					className="block text-sm font-medium text-secondary-700 dark:text-white mb-1"
				>
					Feed URL
				</label>
				<div className="flex gap-2">
					<input
						id="calendar-feed-url"
						ref={inputRef}
						readOnly
						value={url}
						onFocus={(e) => e.target.select()}
						className="input font-mono text-xs flex-1 min-w-0"
					/>
					<button
						type="button"
						onClick={copy}
						className="btn-outline flex items-center gap-1.5 min-h-[44px] sm:min-h-0"
					>
						{copied ? (
							<Check className="h-4 w-4" />
						) : (
							<Copy className="h-4 w-4" />
						)}
						{copied ? "Copied" : "Copy"}
					</button>
				</div>
			</div>
			<div className="space-y-2 text-sm text-secondary-700 dark:text-secondary-200">
				<p className="font-medium text-secondary-900 dark:text-white">
					Add it to your calendar
				</p>
				<ul className="list-disc pl-5 space-y-1">
					<li>
						Google Calendar: next to Other calendars, click + (Add other
						calendars), then From URL, and paste the URL.
					</li>
					<li>
						Outlook or Microsoft 365: Add calendar, then Subscribe from web, and
						paste the URL.
					</li>
					<li>
						Apple Calendar: File, then New Calendar Subscription, and paste the
						URL.
					</li>
				</ul>
				<p className="text-xs text-secondary-500 dark:text-secondary-400">
					Your calendar app decides how often it refreshes a subscription, and
					it can lag behind PatchMon by several hours.
				</p>
			</div>
			<div className="flex justify-end">
				<button type="button" onClick={onDone} className="btn-primary">
					Done
				</button>
			</div>
		</div>
	);
};

const FeedForm = ({
	defaults,
	kindsAvailable,
	hostGroups,
	policies,
	fullAllowed,
	pending,
	onCancel,
	onSubmit,
}) => {
	const nameId = useId();
	const [name, setName] = useState("");
	const [kinds, setKinds] = useState(defaults.kinds);
	const [groupIds, setGroupIds] = useState(defaults.hostGroupIds);
	const [policyIds, setPolicyIds] = useState(defaults.policyIds);
	const [hidden, setHidden] = useState(defaults.hidden);
	const [detail, setDetail] = useState("minimal");
	const [error, setError] = useState("");

	const kindOptions = CALENDAR_KINDS.filter((k) =>
		kindsAvailable.includes(k.id),
	);

	const submit = (e) => {
		e.preventDefault();
		const trimmed = name.trim();
		if (!trimmed) {
			setError("Give the feed a name");
			return;
		}
		if (kinds.length === 0) {
			setError("Choose at least one event type");
			return;
		}
		setError("");
		onSubmit({
			name: trimmed,
			detail_level: fullAllowed ? detail : "minimal",
			filter: {
				kinds,
				host_group_ids: groupIds,
				policy_ids: policyIds,
				hidden: hidden.map(({ type, value }) => ({ type, value })),
			},
		});
	};

	const detailOption = (value, title, description, disabled) => (
		<button
			type="button"
			aria-pressed={detail === value}
			disabled={disabled}
			onClick={() => setDetail(value)}
			className={`flex-1 text-left p-3 border-2 rounded-lg disabled:opacity-50 disabled:cursor-not-allowed ${
				detail === value
					? "border-primary-500 bg-primary-50 dark:bg-primary-900/30"
					: "border-secondary-300 dark:border-secondary-600 bg-white dark:bg-secondary-700"
			}`}
		>
			<span className="block text-sm font-medium text-secondary-900 dark:text-white">
				{title}
			</span>
			<span className="block mt-0.5 text-xs text-secondary-600 dark:text-secondary-300">
				{description}
			</span>
		</button>
	);

	return (
		<form onSubmit={submit} className="space-y-5" noValidate>
			<div>
				<label
					htmlFor={nameId}
					className="block text-sm font-medium text-secondary-700 dark:text-white mb-1"
				>
					Name <span className="text-danger-500 ml-0.5">*</span>
				</label>
				<input
					id={nameId}
					value={name}
					maxLength={100}
					onChange={(e) => setName(e.target.value)}
					placeholder="For example, Production patch windows"
					className="input"
				/>
			</div>

			<fieldset>
				<legend className="text-sm font-medium text-secondary-700 dark:text-white mb-1">
					Event types
				</legend>
				<div className="grid grid-cols-1 sm:grid-cols-2 gap-x-2">
					{kindOptions.map((k) => (
						<CheckOption
							key={k.id}
							checked={kinds.includes(k.id)}
							onToggle={() => setKinds((prev) => toggleIn(prev, k.id))}
						>
							<span
								className="inline-block h-2.5 w-2.5 rounded-full"
								style={{ backgroundColor: k.color }}
								aria-hidden="true"
							/>
							{k.label}
						</CheckOption>
					))}
				</div>
			</fieldset>

			{hostGroups && hostGroups.length > 0 && (
				<fieldset>
					<legend className="text-sm font-medium text-secondary-700 dark:text-white mb-1">
						Host groups
						<span className="ml-1 font-normal text-xs text-secondary-500 dark:text-secondary-400">
							(none selected means all)
						</span>
					</legend>
					<div className="max-h-40 overflow-y-auto grid grid-cols-1 sm:grid-cols-2 gap-x-2">
						{hostGroups.map((g) => (
							<CheckOption
								key={g.value}
								checked={groupIds.includes(g.value)}
								onToggle={() => setGroupIds((prev) => toggleIn(prev, g.value))}
							>
								{g.label}
							</CheckOption>
						))}
					</div>
				</fieldset>
			)}

			{policies && policies.length > 0 && (
				<fieldset>
					<legend className="text-sm font-medium text-secondary-700 dark:text-white mb-1">
						Policies
						<span className="ml-1 font-normal text-xs text-secondary-500 dark:text-secondary-400">
							(none selected means all)
						</span>
					</legend>
					<div className="max-h-40 overflow-y-auto grid grid-cols-1 sm:grid-cols-2 gap-x-2">
						{policies.map((p) => (
							<CheckOption
								key={p.value}
								checked={policyIds.includes(p.value)}
								onToggle={() => setPolicyIds((prev) => toggleIn(prev, p.value))}
							>
								{p.label}
							</CheckOption>
						))}
					</div>
				</fieldset>
			)}

			{hidden.length > 0 && (
				<div>
					<p className="text-sm font-medium text-secondary-700 dark:text-white mb-1">
						Left out of this feed
					</p>
					<ul
						className="flex flex-wrap gap-2"
						aria-label="Left out of this feed"
					>
						{hidden.map((item) => {
							const label = hiddenLabel(item);
							return (
								<li key={hiddenKey(item)}>
									<span className="badge-secondary gap-1 pr-1">
										{label}
										<button
											type="button"
											onClick={() =>
												setHidden((prev) => removeHidden(prev, item))
											}
											aria-label={`Include ${label} in this feed`}
											className="ml-0.5 rounded p-0.5 hover:bg-secondary-200 dark:hover:bg-secondary-600 min-h-[44px] min-w-[44px] md:min-h-[28px] md:min-w-[28px] flex items-center justify-center"
										>
											<X className="h-3 w-3" />
										</button>
									</span>
								</li>
							);
						})}
					</ul>
				</div>
			)}

			<fieldset>
				<legend className="text-sm font-medium text-secondary-700 dark:text-white mb-1">
					Detail level
				</legend>
				<div className="flex flex-col sm:flex-row gap-2">
					{detailOption(
						"minimal",
						"Minimal",
						"Type, policy or group name, time, host count, status and a link. No host names.",
						false,
					)}
					{detailOption(
						"full",
						"Full",
						"Adds host names and run notes.",
						!fullAllowed,
					)}
				</div>
				{!fullAllowed && (
					<p className="mt-2 text-xs text-secondary-500 dark:text-secondary-400">
						Your administrator allows Minimal feeds only, because a subscription
						copies PatchMon data to your calendar provider.
					</p>
				)}
			</fieldset>

			{error && (
				<p
					className="text-sm text-danger-600 dark:text-danger-400"
					role="alert"
				>
					{error}
				</p>
			)}

			<div className="flex justify-end gap-3">
				<button type="button" onClick={onCancel} className="btn-outline">
					Cancel
				</button>
				<button type="submit" disabled={pending} className="btn-primary gap-2">
					{pending && <RefreshCw className="h-4 w-4 animate-spin" />}
					Create feed
				</button>
			</div>
		</form>
	);
};

const FeedRow = ({ feed, onRename, onRegenerate, onDelete, busy }) => (
	<li className="rounded-lg border border-secondary-200 dark:border-secondary-600 p-3">
		<div className="flex flex-col sm:flex-row sm:items-start gap-2">
			<div className="min-w-0 flex-1">
				<div className="flex flex-wrap items-center gap-2">
					{onRename ? (
						<InlineEdit
							value={feed.name}
							onSave={onRename}
							maxLength={100}
							validate={(v) => (v.trim() ? null : "Name is required")}
						/>
					) : (
						<span className="text-sm font-medium text-secondary-900 dark:text-white">
							{feed.name}
						</span>
					)}
					<span
						className={
							feed.detail_level === "full" ? "badge-warning" : "badge-secondary"
						}
					>
						{DETAIL_LABEL[feed.detail_level] ?? feed.detail_level}
					</span>
				</div>
				<dl className="mt-1 grid grid-cols-1 sm:grid-cols-2 gap-x-4 gap-y-0.5 text-xs text-secondary-600 dark:text-secondary-300">
					{feed.username && (
						<div>
							<dt className="inline">Owner: </dt>
							<dd className="inline">{feed.username}</dd>
						</div>
					)}
					{feed.created_at && (
						<div>
							<dt className="inline">Created: </dt>
							<dd className="inline">{formatWhen(feed.created_at)}</dd>
						</div>
					)}
					<div>
						<dt className="inline">Last fetched: </dt>
						<dd className="inline">{formatWhen(feed.last_fetched_at)}</dd>
					</div>
					{feed.fetch_count != null && (
						<div>
							<dt className="inline">Fetches: </dt>
							<dd className="inline">{feed.fetch_count}</dd>
						</div>
					)}
					{feed.last_user_agent && (
						<div className="sm:col-span-2">
							<dt className="inline">Last client: </dt>
							<dd className="inline [overflow-wrap:anywhere]">
								{feed.last_user_agent}
							</dd>
						</div>
					)}
				</dl>
			</div>
			<div className="flex gap-2 flex-shrink-0">
				{onRegenerate && (
					<button
						type="button"
						onClick={onRegenerate}
						disabled={busy}
						aria-label={`Regenerate URL for ${feed.name}`}
						className="btn-outline flex items-center gap-1.5 px-3 text-xs min-h-[44px] sm:min-h-[32px] disabled:opacity-50 disabled:cursor-not-allowed"
					>
						<RefreshCw
							className={`h-3.5 w-3.5 ${busy ? "animate-spin" : ""}`}
						/>
						Regenerate URL
					</button>
				)}
				<button
					type="button"
					onClick={onDelete}
					aria-label={`Delete ${feed.name}`}
					className="btn-outline flex items-center gap-1.5 px-3 text-xs text-danger-600 dark:text-danger-400 min-h-[44px] sm:min-h-[32px]"
				>
					<Trash2 className="h-3.5 w-3.5" />
					Delete
				</button>
			</div>
		</div>
	</li>
);

const useOptimisticFeedMutations = (key) => {
	const queryClient = useQueryClient();
	const toast = useToast();

	const optimistic = (patchList, failure) => ({
		onMutate: async (vars) => {
			await queryClient.cancelQueries({ queryKey: key });
			const previous = queryClient.getQueryData(key);
			queryClient.setQueryData(key, (old) =>
				Array.isArray(old) ? patchList(old, vars) : old,
			);
			return { previous };
		},
		onError: (_e, _v, ctx) => {
			if (ctx?.previous !== undefined)
				queryClient.setQueryData(key, ctx.previous);
			toast.error(failure);
		},
		onSettled: () =>
			queryClient.invalidateQueries({ queryKey: calendarKeys.feeds }),
	});

	const rename = useMutation({
		mutationFn: ({ id, name }) => calendarAPI.updateFeed(id, { name }),
		...optimistic(
			(list, { id, name }) =>
				list.map((f) => (f.id === id ? { ...f, name } : f)),
			"Could not rename the feed",
		),
	});

	const remove = useMutation({
		mutationFn: ({ id }) => calendarAPI.deleteFeed(id),
		...optimistic(
			(list, { id }) => list.filter((f) => f.id !== id),
			"Could not delete the feed",
		),
	});

	return { rename, remove };
};

const MyFeeds = ({
	feedsEnabled,
	fullAllowed,
	formDefaults,
	kindsAvailable,
	hostGroups,
	policies,
	reveal,
	setReveal,
}) => {
	const queryClient = useQueryClient();
	const toast = useToast();
	const confirm = useConfirm();
	const [creating, setCreating] = useState(false);
	const [serverDisabled, setServerDisabled] = useState(false);
	const feeds = useQuery(calendarFeedsQuery);
	const { rename, remove } = useOptimisticFeedMutations(calendarKeys.feeds);
	const disabled =
		!feedsEnabled ||
		serverDisabled ||
		calendarErrorCode(feeds.error) === "calendar_feeds_disabled";

	const create = useMutation({
		mutationFn: calendarAPI.createFeed,
		onSuccess: (data, vars) => {
			setCreating(false);
			setReveal({ name: data?.feed?.name ?? vars.name, path: data?.path });
			queryClient.invalidateQueries({ queryKey: calendarKeys.feeds });
		},
		onError: (error) => {
			const code = calendarErrorCode(error);
			if (code === "calendar_feeds_disabled") {
				setServerDisabled(true);
				toast.error("Calendar subscriptions are turned off");
			} else if (code === "detail_level_not_allowed") {
				toast.error("Your administrator allows Minimal feeds only");
			} else {
				toast.error("Could not create the feed");
			}
		},
	});

	const regenerate = useMutation({
		mutationFn: ({ id }) => calendarAPI.regenerateFeed(id),
		onSuccess: (data, { name }) => {
			setReveal({ name, path: data?.path });
			queryClient.invalidateQueries({ queryKey: calendarKeys.feeds });
		},
		onError: () => toast.error("Could not regenerate the feed URL"),
	});

	const onRegenerate = async (feed) => {
		const ok = await confirm({
			title: "Regenerate feed URL",
			message: `A new URL will be created for "${feed.name}". The old URL stops working straight away, so update every calendar that uses it.`,
			subtitle: null,
			confirmLabel: "Regenerate URL",
			variant: "primary",
		});
		if (ok) regenerate.mutate({ id: feed.id, name: feed.name });
	};

	const onDelete = async (feed) => {
		const ok = await confirm({
			title: "Delete feed",
			message: `Delete "${feed.name}"? Calendars subscribed to it stop updating.`,
			confirmLabel: "Delete feed",
		});
		if (ok) remove.mutate({ id: feed.id });
	};

	if (reveal)
		return <FeedUrlReveal reveal={reveal} onDone={() => setReveal(null)} />;

	if (creating && !disabled) {
		return (
			<FeedForm
				defaults={formDefaults}
				kindsAvailable={kindsAvailable}
				hostGroups={hostGroups}
				policies={policies}
				fullAllowed={fullAllowed}
				pending={create.isPending}
				onCancel={() => setCreating(false)}
				onSubmit={(body) => create.mutate(body)}
			/>
		);
	}

	const list = Array.isArray(feeds.data) ? feeds.data : [];

	return (
		<div className="space-y-4">
			{disabled ? (
				<div className="p-3 rounded-md border border-secondary-200 dark:border-secondary-600 bg-secondary-50 dark:bg-secondary-700">
					<p className="text-sm text-secondary-700 dark:text-secondary-200">
						Calendar subscriptions are turned off by your administrator.
						Existing feeds stop updating until they are turned back on.
					</p>
				</div>
			) : (
				<div className="flex flex-col sm:flex-row sm:items-center sm:justify-between gap-3">
					<p className="text-sm text-secondary-600 dark:text-secondary-300">
						A feed is a saved filter that Google Calendar, Outlook or Apple
						Calendar can subscribe to.
					</p>
					<button
						type="button"
						onClick={() => setCreating(true)}
						className="btn-primary flex items-center gap-2 flex-shrink-0"
					>
						<Plus className="h-4 w-4" />
						New feed
					</button>
				</div>
			)}
			{feeds.isLoading ? (
				<div className="page-fallback-delayed flex items-center justify-center py-8">
					<RefreshCw className="h-6 w-6 animate-spin text-primary-600" />
				</div>
			) : failedToLoad(feeds) ? (
				<LoadError query={feeds} what="your feeds" />
			) : list.length === 0 ? (
				!disabled && (
					<div className="text-center py-8">
						<Rss className="h-12 w-12 text-secondary-400 mx-auto mb-4" />
						<p className="text-secondary-500 dark:text-white">No feeds yet</p>
					</div>
				)
			) : (
				<ul className="space-y-2" aria-label="My feeds">
					{list.map((feed) => (
						<FeedRow
							key={feed.id}
							feed={feed}
							busy={
								regenerate.isPending && regenerate.variables?.id === feed.id
							}
							onRename={(name) => rename.mutateAsync({ id: feed.id, name })}
							onRegenerate={disabled ? null : () => onRegenerate(feed)}
							onDelete={() => onDelete(feed)}
						/>
					))}
				</ul>
			)}
		</div>
	);
};

export const AllFeeds = () => {
	const confirm = useConfirm();
	const feeds = useQuery(calendarAllFeedsQuery);
	const { remove } = useOptimisticFeedMutations(calendarKeys.allFeeds);

	const onDelete = async (feed) => {
		const ok = await confirm({
			title: "Delete feed",
			message: `Delete "${feed.name}" owned by ${feed.username || "this user"}? Calendars subscribed to it stop updating.`,
			confirmLabel: "Delete feed",
		});
		if (ok) remove.mutate({ id: feed.id });
	};

	if (feeds.isLoading) {
		return (
			<div className="page-fallback-delayed flex items-center justify-center py-8">
				<RefreshCw className="h-6 w-6 animate-spin text-primary-600" />
			</div>
		);
	}
	if (failedToLoad(feeds)) {
		return <LoadError query={feeds} what="the feeds" />;
	}
	const list = Array.isArray(feeds.data) ? feeds.data : [];
	if (list.length === 0) {
		return (
			<div className="text-center py-8">
				<Rss className="h-12 w-12 text-secondary-400 mx-auto mb-4" />
				<p className="text-secondary-500 dark:text-white">
					No one has created a feed yet
				</p>
			</div>
		);
	}
	return (
		<ul className="space-y-2" aria-label="All feeds">
			{list.map((feed) => (
				<FeedRow key={feed.id} feed={feed} onDelete={() => onDelete(feed)} />
			))}
		</ul>
	);
};

const SubscribeModal = ({
	open,
	onClose,
	formDefaults,
	kindsAvailable,
	hostGroups,
	policies,
}) => {
	const panelRef = useRef(null);
	const titleId = useId();
	const { canManageUsers } = useAuth();
	const { settings } = useSettings();
	const { enabled, fullAllowed } = settingsFeedState(settings);
	const [tab, setTab] = useState("mine");
	const [reveal, setReveal] = useState(null);
	const seg = useGlassSegmented([tab]);
	const showAll = canManageUsers();

	const close = () => {
		setReveal(null);
		setTab("mine");
		onClose();
	};

	useDialogFocus(panelRef, { isOpen: open, onClose: close });

	if (!open) return null;

	return (
		<ModalPortal>
			<div className="fixed inset-0 bg-black/50 flex items-center justify-center z-[120] p-4">
				<button
					type="button"
					onClick={close}
					className="fixed inset-0 cursor-default"
					aria-label="Close"
					tabIndex={-1}
				/>
				<div
					ref={panelRef}
					role="dialog"
					aria-modal="true"
					aria-labelledby={titleId}
					className="bg-white dark:bg-secondary-800 rounded-lg shadow-xl max-w-2xl w-full relative z-10 max-h-[85vh] flex flex-col"
				>
					<div className="px-6 py-4 border-b border-secondary-200 dark:border-secondary-600 flex-shrink-0">
						<div className="flex items-center justify-between gap-3">
							<h3
								id={titleId}
								className="text-lg font-medium text-secondary-900 dark:text-white flex items-center gap-2"
							>
								<CalendarPlus className="h-5 w-5 text-primary-600" />
								Calendar subscriptions
							</h3>
							<button
								type="button"
								onClick={close}
								aria-label="Close calendar subscriptions"
								className="p-1 rounded hover:bg-secondary-100 dark:hover:bg-secondary-700 text-secondary-400 hover:text-secondary-600"
							>
								<X className="h-5 w-5" />
							</button>
						</div>
						{showAll && !reveal && (
							<div
								ref={seg.ref}
								className="mt-3 inline-flex gap-1 glass-segmented"
								data-track
							>
								{seg.indicator}
								{[
									{ id: "mine", label: "My feeds" },
									{ id: "all", label: "All feeds" },
								].map((t) => (
									<button
										key={t.id}
										type="button"
										aria-pressed={tab === t.id}
										onClick={() => setTab(t.id)}
										className={`rounded-md px-3 text-sm font-medium min-h-[44px] sm:min-h-[32px] ${
											tab === t.id
												? "bg-primary-100 text-primary-900 dark:bg-primary-600 dark:text-white"
												: "text-secondary-600 hover:bg-secondary-100 dark:text-secondary-300 dark:hover:bg-secondary-700"
										}`}
									>
										{t.label}
									</button>
								))}
							</div>
						)}
					</div>
					<div className="px-6 py-4 flex-1 overflow-y-auto">
						{tab === "all" && showAll ? (
							<AllFeeds />
						) : (
							<MyFeeds
								feedsEnabled={enabled}
								fullAllowed={fullAllowed}
								formDefaults={formDefaults}
								kindsAvailable={kindsAvailable}
								hostGroups={hostGroups}
								policies={policies}
								reveal={reveal}
								setReveal={setReveal}
							/>
						)}
					</div>
				</div>
			</div>
		</ModalPortal>
	);
};

export default SubscribeModal;
