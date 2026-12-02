import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { CalendarDays, RefreshCw, Rss } from "lucide-react";
import { AllFeeds } from "../../components/calendar/SubscribeModal";
import Toggle from "../../components/ui/Toggle";
import { useAuth } from "../../contexts/AuthContext";
import { useToast } from "../../contexts/ToastContext";
import { settingsAPI } from "../../utils/api";

const SETTINGS_KEY = ["settings"];

const DETAIL_OPTIONS = [
	{
		value: "minimal",
		label: "Minimal",
		description:
			"Type, policy or group name, time, host count, status and a link. No host names, IP addresses, package names or CVE IDs.",
	},
	{
		value: "full",
		label: "Full",
		description:
			"Users may also choose feeds that include host names and run notes.",
	},
];

export const calendarSettingsFrom = (settings) => ({
	enabled: settings?.calendar_feeds_enabled !== false,
	maxDetail: settings?.calendar_feed_max_detail === "full" ? "full" : "minimal",
});

const SettingsCalendar = () => {
	const { canManageSettings, canManageUsers } = useAuth();
	return (
		<div className="space-y-6">
			{canManageSettings() && <FeedSettings />}
			{canManageUsers() && (
				<div className="card p-4 sm:p-6 space-y-4">
					<div className="flex items-start gap-3">
						<Rss className="h-5 w-5 mt-0.5 text-primary-600 dark:text-primary-400 flex-shrink-0" />
						<div>
							<h2 className="text-lg font-medium text-secondary-900 dark:text-white">
								All feeds
							</h2>
							<p className="mt-1 text-sm text-secondary-600 dark:text-secondary-300">
								Every user's calendar feeds. Deleting one stops it straight
								away.
							</p>
						</div>
					</div>
					<AllFeeds />
				</div>
			)}
		</div>
	);
};

const FeedSettings = () => {
	const queryClient = useQueryClient();
	const toast = useToast();
	const settingsQuery = useQuery({
		queryKey: SETTINGS_KEY,
		queryFn: () => settingsAPI.get().then((res) => res.data),
	});

	const save = useMutation({
		mutationFn: (patch) => settingsAPI.update(patch).then((res) => res.data),
		onMutate: async (patch) => {
			await queryClient.cancelQueries({ queryKey: SETTINGS_KEY, exact: true });
			const previous = queryClient.getQueryData(SETTINGS_KEY);
			queryClient.setQueryData(SETTINGS_KEY, (old) =>
				old ? { ...old, ...patch } : old,
			);
			return { previous };
		},
		onError: (error, _patch, context) => {
			if (context?.previous !== undefined) {
				queryClient.setQueryData(SETTINGS_KEY, context.previous);
			}
			toast.error(
				error.response?.data?.error || "Failed to save calendar settings",
			);
		},
		onSettled: () => queryClient.invalidateQueries({ queryKey: SETTINGS_KEY }),
	});

	if (settingsQuery.isLoading) {
		return (
			<div className="page-fallback-delayed flex items-center justify-center h-64">
				<RefreshCw className="h-8 w-8 animate-spin text-primary-600" />
			</div>
		);
	}

	if (settingsQuery.isError) {
		return (
			<div className="bg-danger-50 dark:bg-danger-900/30 border border-danger-200 dark:border-danger-700 rounded-md p-4">
				<p className="text-sm font-medium text-danger-800 dark:text-danger-200">
					Could not load settings
				</p>
				<button
					type="button"
					onClick={() => settingsQuery.refetch()}
					className="mt-2 btn-danger text-xs"
				>
					Try again
				</button>
			</div>
		);
	}

	const { enabled, maxDetail } = calendarSettingsFrom(settingsQuery.data);

	return (
		<div className="card p-4 sm:p-6 space-y-5">
			<div className="flex items-start gap-3">
				<CalendarDays className="h-5 w-5 mt-0.5 text-primary-600 dark:text-primary-400 flex-shrink-0" />
				<div>
					<h2 className="text-lg font-medium text-secondary-900 dark:text-white">
						Calendar subscriptions
					</h2>
					<p className="mt-1 text-sm text-secondary-600 dark:text-secondary-300">
						Users can subscribe to their PatchMon calendar from Google Calendar,
						Outlook, Microsoft 365 or Apple Calendar. A subscription copies
						PatchMon data onto the calendar provider's servers and onto every
						device that syncs that calendar.
					</p>
				</div>
			</div>

			<Toggle
				checked={enabled}
				onChange={(value) => save.mutate({ calendar_feeds_enabled: value })}
				label="Allow calendar subscriptions"
				description="Turning this off stops every feed straight away. Feeds are kept, and start working again if you turn it back on."
			/>

			<fieldset>
				<legend className="text-sm font-medium text-secondary-900 dark:text-white">
					Highest detail level allowed
				</legend>
				<p className="mt-1 text-xs text-secondary-500 dark:text-secondary-400">
					Each feed has its own detail level, chosen by its owner up to this
					limit.
				</p>
				<div className="mt-3 flex flex-col sm:flex-row gap-3">
					{DETAIL_OPTIONS.map((opt) => (
						<button
							key={opt.value}
							type="button"
							aria-pressed={maxDetail === opt.value}
							disabled={!enabled}
							onClick={() =>
								maxDetail !== opt.value &&
								save.mutate({ calendar_feed_max_detail: opt.value })
							}
							className={`flex-1 text-left p-3 border-2 rounded-lg min-h-[44px] disabled:opacity-50 disabled:cursor-not-allowed ${
								maxDetail === opt.value
									? "border-primary-500 bg-primary-50 dark:bg-primary-900/30"
									: "border-secondary-300 dark:border-secondary-600 bg-white dark:bg-secondary-700"
							}`}
						>
							<span className="block text-sm font-medium text-secondary-900 dark:text-white">
								{opt.label}
							</span>
							<span className="block mt-0.5 text-xs text-secondary-600 dark:text-secondary-300">
								{opt.description}
							</span>
						</button>
					))}
				</div>
			</fieldset>
		</div>
	);
};

export default SettingsCalendar;
