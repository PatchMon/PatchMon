import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import {
	AlertCircle,
	CheckCircle,
	Copy,
	RefreshCw,
	Save,
	Shield,
	X,
} from "lucide-react";
import { useEffect, useId, useState } from "react";
import { settingsAPI } from "../../utils/api";
import { windowsRemoveCommand } from "../../utils/windowsScript";
import Toggle from "../ui/Toggle";

const CARD = "card p-4 sm:p-6";
const CARD_TITLE = "text-lg font-medium text-secondary-900 dark:text-white";
const CARD_TEXT =
	"mt-1 max-w-2xl text-sm text-secondary-600 dark:text-secondary-300";
const CARD_HELP =
	"mt-3 max-w-2xl text-xs text-secondary-500 dark:text-secondary-300";
const TOGGLE_ROW =
	"flex max-w-2xl items-start justify-between gap-4 xl:max-w-none";
const CODE =
	"rounded bg-secondary-200 px-1 py-0.5 text-xs dark:bg-secondary-700";

const choiceClass = (selected) =>
	`rounded-md border px-3 py-1.5 text-xs font-medium min-h-[44px] md:min-h-0 ${
		selected
			? "bg-primary-600 text-white border-primary-600"
			: "bg-white dark:bg-secondary-700 text-secondary-700 dark:text-secondary-200 border-secondary-300 dark:border-secondary-600 hover:bg-secondary-50 dark:hover:bg-secondary-600"
	}`;

const cadenceText = (minutes) => {
	if (minutes < 60) return `${minutes} minute${minutes === 1 ? "" : "s"}`;
	const hours = Math.floor(minutes / 60);
	const rest = minutes % 60;
	return `${hours} hour${hours === 1 ? "" : "s"}${rest ? ` ${rest} min` : ""}`;
};

const AgentUpdatesTab = () => {
	const updateIntervalId = useId();
	const autoUpdateId = useId();
	const aptDisableRetriesId = useId();
	const maxAgeId = useId();
	const uninstallTitleId = useId();
	const [formData, setFormData] = useState({
		updateInterval: 60,
		autoUpdate: false,
		packageCacheRefreshMode: "always",
		packageCacheRefreshMaxAge: 60,
		aptDisableRetries: true,
	});
	const [typed, setTyped] = useState({});
	const [uninstallOs, setUninstallOs] = useState("linux");
	const [errors, setErrors] = useState({});
	const [isDirty, setIsDirty] = useState(false);
	const [toast, setToast] = useState(null);

	const queryClient = useQueryClient();

	// Auto-hide toast after 3 seconds
	useEffect(() => {
		if (toast) {
			const timer = setTimeout(() => {
				setToast(null);
			}, 3000);
			return () => clearTimeout(timer);
		}
	}, [toast]);

	const showToast = (message, type = "success") => {
		setToast({ message, type });
	};

	// Fallback clipboard copy function for HTTP and older browsers
	const copyToClipboard = async (text) => {
		// Try modern clipboard API first
		if (navigator.clipboard?.writeText) {
			try {
				await navigator.clipboard.writeText(text);
				return true;
			} catch (err) {
				console.warn("Clipboard API failed, using fallback:", err);
			}
		}

		// Fallback for HTTP or unsupported browsers
		try {
			const textArea = document.createElement("textarea");
			textArea.value = text;
			textArea.style.position = "fixed";
			textArea.style.left = "-999999px";
			textArea.style.top = "-999999px";
			document.body.appendChild(textArea);
			textArea.focus();
			textArea.select();

			const successful = document.execCommand("copy");
			document.body.removeChild(textArea);

			if (successful) {
				return true;
			}
			throw new Error("execCommand failed");
		} catch (err) {
			console.error("Fallback copy failed:", err);
			throw err;
		}
	};

	// Fetch current settings
	const {
		data: settings,
		isLoading,
		error,
	} = useQuery({
		queryKey: ["settings"],
		queryFn: () => settingsAPI.get().then((res) => res.data),
	});

	const { data: serverUrlData } = useQuery({
		queryKey: ["serverUrl"],
		queryFn: () => settingsAPI.getServerUrl().then((res) => res.data),
	});
	const serverUrl = serverUrlData?.server_url || window.location.origin;

	// Hydrate the form from the server, but never over unsaved edits: any
	// refetch (returning to the tab, a sibling tab's save, a reconnect) would
	// otherwise discard whatever the user had typed.
	useEffect(() => {
		if (!settings || isDirty) return;
		setFormData({
			updateInterval: settings.update_interval || 60,
			autoUpdate: settings.auto_update || false,
			packageCacheRefreshMode: settings.package_cache_refresh_mode || "always",
			packageCacheRefreshMaxAge: settings.package_cache_refresh_max_age || 60,
			aptDisableRetries: settings.apt_disable_retries ?? true,
		});
	}, [settings, isDirty]);

	// Update settings mutation
	const updateSettingsMutation = useMutation({
		mutationFn: (data) => {
			return settingsAPI.update(data).then((res) => res.data);
		},
		onSuccess: () => {
			queryClient.invalidateQueries({ queryKey: ["settings"] });
			queryClient.invalidateQueries({ queryKey: ["serverUrl"] });
			queryClient.invalidateQueries({ queryKey: ["serverUrlCorsCheck"] });
			setIsDirty(false);
			setErrors({});
		},
		onError: (error) => {
			if (error.response?.data?.errors) {
				setErrors(
					error.response.data.errors.reduce((acc, err) => {
						acc[err.path] = err.msg;
						return acc;
					}, {}),
				);
			} else {
				setErrors({
					general: error.response?.data?.error || "Failed to update settings",
				});
			}
		},
	});

	// Normalize update interval to safe presets
	const normalizeInterval = (minutes) => {
		let m = parseInt(minutes, 10);
		if (Number.isNaN(m)) return 60;
		if (m < 5) m = 5;
		if (m > 1440) m = 1440;
		// If less than 60 minutes, keep within 5-59 and step of 5
		if (m < 60) {
			return Math.min(59, Math.max(5, Math.round(m / 5) * 5));
		}
		// 60 or more: only allow exact hour multiples (60, 120, 180, 360, 720, 1440)
		const allowed = [60, 120, 180, 360, 720, 1440];
		// Snap to nearest allowed value
		let nearest = allowed[0];
		let bestDiff = Math.abs(m - nearest);
		for (const a of allowed) {
			const d = Math.abs(m - a);
			if (d < bestDiff) {
				bestDiff = d;
				nearest = a;
			}
		}
		return nearest;
	};

	const handleInputChange = (field, value) => {
		setFormData((prev) => {
			const newData = {
				...prev,
				[field]: field === "updateInterval" ? normalizeInterval(value) : value,
			};
			return newData;
		});
		setIsDirty(true);
		if (errors[field]) {
			setErrors((prev) => ({ ...prev, [field]: null }));
		}
	};

	const typedMinutes = (field, min) => {
		const finish = () => {
			const minutes = Number.parseInt(typed[field], 10);
			setTyped({});
			if (!Number.isNaN(minutes)) {
				handleInputChange(field, Math.min(1440, Math.max(min, minutes)));
			}
		};
		return {
			value: typed[field] ?? formData[field],
			onChange: (e) => {
				setTyped({ [field]: e.target.value });
				setIsDirty(true);
			},
			onBlur: finish,
			onKeyDown: (e) => {
				if (e.key === "Enter") finish();
			},
		};
	};

	const typedInterval = Number.parseInt(typed.updateInterval, 10);
	const interval = Number.isNaN(typedInterval)
		? formData.updateInterval
		: normalizeInterval(typedInterval);

	const copyCommand = async (kind, command) => {
		try {
			await copyToClipboard(command);
			showToast(`${kind} removal command copied!`, "success");
		} catch (err) {
			console.error("Failed to copy:", err);
			showToast("Failed to copy to clipboard", "error");
		}
	};

	const validateForm = () => {
		const newErrors = {};

		if (
			!formData.updateInterval ||
			formData.updateInterval < 5 ||
			formData.updateInterval > 1440
		) {
			newErrors.updateInterval =
				"Update interval must be between 5 and 1440 minutes";
		}

		setErrors(newErrors);
		return Object.keys(newErrors).length === 0;
	};

	const handleSave = () => {
		if (validateForm()) {
			updateSettingsMutation.mutate(formData);
		}
	};

	const removeWithCurl = `curl ${settings?.ignore_ssl_self_signed ? "-sk" : "-s"} ${serverUrl}/api/v1/hosts/remove | sudo`;
	const uninstallCommands =
		uninstallOs === "windows"
			? [
					{
						kind: "Standard",
						title: "Standard Removal (preserves config/logs):",
						command: windowsRemoveCommand(serverUrl),
					},
					{
						kind: "Complete",
						title: "Complete Removal (config + logs):",
						command: windowsRemoveCommand(serverUrl, " -RemoveAll -Force"),
						note: "Removes: Windows Service, binaries, configuration, logs, and backup files",
					},
				]
			: [
					{
						kind: "Standard",
						title: "Standard Removal (preserves backups):",
						command: `${removeWithCurl} sh`,
					},
					{
						kind: "Complete",
						title: "Complete Removal (includes backups):",
						command: `${removeWithCurl} REMOVE_BACKUPS=1 sh`,
						note: "This removes: binaries, systemd/OpenRC/launchd services, configuration files, logs, crontab entries, and backup files",
					},
				];

	if (isLoading) {
		return (
			<div className="flex items-center justify-center h-64">
				<div className="animate-spin rounded-full h-8 w-8 border-b-2 border-primary-600"></div>
			</div>
		);
	}

	if (error) {
		return (
			<div className="bg-red-50 dark:bg-red-900 border border-red-200 dark:border-red-700 rounded-md p-4">
				<div className="flex">
					<AlertCircle className="h-5 w-5 text-red-400 dark:text-red-300" />
					<div className="ml-3">
						<h3 className="text-sm font-medium text-red-800 dark:text-red-200">
							Error loading settings
						</h3>
						<p className="mt-1 text-sm text-red-700 dark:text-red-300">
							{error.response?.data?.error || "Failed to load settings"}
						</p>
					</div>
				</div>
			</div>
		);
	}

	return (
		<div className="space-y-6">
			{/* Toast Notification */}
			{toast && (
				<div
					className={`fixed top-20 right-4 z-[100] max-w-md rounded-lg shadow-lg border-2 p-4 flex items-start space-x-3 animate-in slide-in-from-top-5 ${
						toast.type === "success"
							? "bg-green-50 dark:bg-green-900/90 border-green-500 dark:border-green-600"
							: "bg-red-50 dark:bg-red-900/90 border-red-500 dark:border-red-600"
					}`}
				>
					<div
						className={`flex-shrink-0 rounded-full p-1 ${
							toast.type === "success"
								? "bg-green-100 dark:bg-green-800"
								: "bg-red-100 dark:bg-red-800"
						}`}
					>
						{toast.type === "success" ? (
							<CheckCircle className="h-5 w-5 text-green-600 dark:text-green-400" />
						) : (
							<AlertCircle className="h-5 w-5 text-red-600 dark:text-red-400" />
						)}
					</div>
					<div className="flex-1">
						<p
							className={`text-sm font-medium ${
								toast.type === "success"
									? "text-green-800 dark:text-green-100"
									: "text-red-800 dark:text-red-100"
							}`}
						>
							{toast.message}
						</p>
					</div>
					<button
						type="button"
						onClick={() => setToast(null)}
						aria-label="Close message"
						className={`flex-shrink-0 rounded-lg p-1 transition-colors ${
							toast.type === "success"
								? "hover:bg-green-100 dark:hover:bg-green-800 text-green-600 dark:text-green-400"
								: "hover:bg-red-100 dark:hover:bg-red-800 text-red-600 dark:text-red-400"
						}`}
					>
						<X className="h-4 w-4" />
					</button>
				</div>
			)}

			{errors.general && (
				<div className="bg-red-50 dark:bg-red-900 border border-red-200 dark:border-red-700 rounded-md p-4">
					<div className="flex">
						<AlertCircle className="h-5 w-5 text-red-400 dark:text-red-300" />
						<div className="ml-3">
							<p className="text-sm text-red-700 dark:text-red-300">
								{errors.general}
							</p>
						</div>
					</div>
				</div>
			)}

			<form className="space-y-6" onSubmit={(e) => e.preventDefault()}>
				<div className="grid grid-cols-1 gap-6 xl:grid-cols-2">
					<div className={CARD}>
						<h3 className={CARD_TITLE}>
							<label htmlFor={updateIntervalId}>
								Agent Update Interval (minutes)
							</label>
						</h3>
						<p className={CARD_TEXT}>
							This affects new installations and will update existing ones when
							they next reach out.
						</p>
						<div className="mt-4 flex flex-wrap items-center gap-3">
							<input
								id={updateIntervalId}
								type="number"
								min="5"
								max="1440"
								step="5"
								{...typedMinutes("updateInterval", 5)}
								className={`input w-28 min-h-[44px] md:min-h-0 ${
									errors.updateInterval
										? "border-danger-500 dark:border-danger-400"
										: ""
								}`}
								placeholder="60"
							/>
							<p className="text-sm text-secondary-600 dark:text-secondary-300">
								<span className="font-medium">Effective cadence:</span>{" "}
								{cadenceText(interval)}
							</p>
						</div>
						{errors.updateInterval && (
							<p className="mt-1 text-sm text-danger-600 dark:text-danger-400">
								{errors.updateInterval}
							</p>
						)}
						<div className="mt-3 flex flex-wrap gap-1.5">
							{[5, 10, 15, 30, 45, 60, 120, 180, 360, 720, 1440].map((m) => (
								<button
									key={m}
									type="button"
									onClick={() => handleInputChange("updateInterval", m)}
									className={choiceClass(interval === m)}
									aria-pressed={interval === m}
									aria-label={`Set ${m} minutes`}
								>
									{m % 60 === 0 ? `${m / 60}h` : `${m}m`}
								</button>
							))}
						</div>
						<input
							type="range"
							min="5"
							max="1440"
							step="5"
							value={interval}
							onChange={(e) =>
								handleInputChange("updateInterval", e.target.value)
							}
							className="mt-4 block w-full max-w-md accent-primary-600 dark:accent-primary-400"
							aria-label="Update interval slider"
						/>
					</div>

					<div className={CARD}>
						<h3 className={CARD_TITLE}>Host Package Cache Refresh</h3>
						<p className={CARD_TEXT}>
							Controls whether agents refresh the host's package cache (e.g.{" "}
							<code className={CODE}>apt update</code>) before collecting
							package data.
						</p>
						<div className="mt-4 flex flex-wrap gap-1.5">
							{[
								{ value: "always", label: "Refresh every time" },
								{ value: "if_stale", label: "Refresh if stale" },
								{ value: "never", label: "Don't refresh" },
							].map((option) => (
								<button
									key={option.value}
									type="button"
									onClick={() =>
										handleInputChange("packageCacheRefreshMode", option.value)
									}
									className={choiceClass(
										formData.packageCacheRefreshMode === option.value,
									)}
									aria-pressed={
										formData.packageCacheRefreshMode === option.value
									}
								>
									{option.label}
								</button>
							))}
						</div>
						{formData.packageCacheRefreshMode === "if_stale" && (
							<div className="mt-4">
								<label htmlFor={maxAgeId} className="label">
									Maximum cache age (minutes)
								</label>
								<input
									id={maxAgeId}
									type="number"
									min="1"
									max="1440"
									step="1"
									{...typedMinutes("packageCacheRefreshMaxAge", 1)}
									className="input mt-1 w-28 min-h-[44px] md:min-h-0"
								/>
								<div className="mt-3 flex flex-wrap gap-1.5">
									{[15, 30, 60, 120, 360].map((m) => (
										<button
											key={m}
											type="button"
											onClick={() =>
												handleInputChange("packageCacheRefreshMaxAge", m)
											}
											className={choiceClass(
												formData.packageCacheRefreshMaxAge === m,
											)}
											aria-pressed={formData.packageCacheRefreshMaxAge === m}
											aria-label={`Set maximum cache age to ${m} minutes`}
										>
											{m >= 60 ? `${m / 60}h` : `${m}m`}
										</button>
									))}
								</div>
								<p className={CARD_HELP}>
									The agent will only run a cache refresh if the host's package
									cache is older than this value.
								</p>
							</div>
						)}
						<p className={CARD_HELP}>
							{formData.packageCacheRefreshMode === "always" &&
								"The agent will always refresh the package cache before collecting updates. This ensures the most accurate data but adds time to each report."}
							{formData.packageCacheRefreshMode === "if_stale" &&
								"The agent will only refresh the cache if it is older than the specified maximum age. Balances accuracy with performance."}
							{formData.packageCacheRefreshMode === "never" &&
								"The agent will never refresh the package cache. It relies on the host's own update schedule (e.g. systemd timers, cron). Fastest but may report stale data."}
						</p>
					</div>

					<div className={CARD}>
						<div className={TOGGLE_ROW}>
							<div className="min-w-0">
								<div className="flex flex-wrap items-center gap-2">
									<h3 className={CARD_TITLE}>
										<label htmlFor={autoUpdateId}>
											Enable Automatic Agent Updates
										</label>
									</h3>
									<span className="badge-primary">Master</span>
								</div>
								<p className={CARD_TEXT}>
									Master switch for all agent auto-updates. Per-host toggles in
									the dashboard control individual agents. Enabling a host
									toggle will automatically enable this master switch.
								</p>
							</div>
							<Toggle
								id={autoUpdateId}
								checked={Boolean(formData.autoUpdate)}
								onChange={(value) => handleInputChange("autoUpdate", value)}
							/>
						</div>
					</div>

					<div className={CARD}>
						<div className={TOGGLE_ROW}>
							<div className="min-w-0">
								<h3 className={CARD_TITLE}>
									<label htmlFor={aptDisableRetriesId}>
										Disable apt download retries
									</label>
								</h3>
								<p className={CARD_TEXT}>
									On Debian and Ubuntu hosts, PatchMon patch runs use{" "}
									<code className={CODE}>Acquire::Retries=0</code>. This closes
									the CVE-2026-109518 package-swap window, where an on-path
									attacker can swap a package when apt retries a redirected
									download. Recommended. Turn it off only if your mirrors are
									unreliable: a transient download failure then fails the patch
									run instead of being retried.
								</p>
								<p className={CARD_HELP}>
									Applies to PatchMon patch runs on hosts running agent 2.1.8 or
									later. The compliance scanner install always uses it. Saving
									here replaces any per-host apt.disable_retries value in
									config.yml when an agent restarts or this setting changes.
									Updating apt itself is still required.
								</p>
							</div>
							<Toggle
								id={aptDisableRetriesId}
								checked={formData.aptDisableRetries}
								onChange={(value) =>
									handleInputChange("aptDisableRetries", value)
								}
							/>
						</div>
					</div>
				</div>

				<div className="flex flex-col gap-3 sm:flex-row sm:items-center">
					<button
						type="button"
						onClick={handleSave}
						disabled={!isDirty || updateSettingsMutation.isPending}
						className="btn-primary w-full flex-shrink-0 sm:w-auto min-h-[44px] md:min-h-0 disabled:opacity-50 disabled:cursor-not-allowed"
					>
						{updateSettingsMutation.isPending ? (
							<>
								<RefreshCw className="h-4 w-4 mr-2 animate-spin" />
								Deploying...
							</>
						) : (
							<>
								<Save className="h-4 w-4 mr-2" />
								Save and deploy
							</>
						)}
					</button>
					<p className="max-w-lg text-sm text-secondary-600 dark:text-secondary-300">
						Note: This will push out the change to each connected agent
						immediately. Their report schedule will update without restarting
						the service.
					</p>
				</div>

				{updateSettingsMutation.isSuccess && (
					<div className="bg-green-50 dark:bg-green-900 border border-green-200 dark:border-green-700 rounded-md p-4">
						<div className="flex">
							<CheckCircle className="h-5 w-5 text-green-400 dark:text-green-300" />
							<div className="ml-3">
								<p className="text-sm text-green-700 dark:text-green-300">
									Settings saved successfully!
								</p>
							</div>
						</div>
					</div>
				)}
			</form>

			<section
				className={`${CARD} border border-danger-200 dark:border-danger-700/60`}
				aria-labelledby={uninstallTitleId}
			>
				<h3
					id={uninstallTitleId}
					className={`${CARD_TITLE} flex items-center gap-2`}
				>
					<Shield
						className="h-5 w-5 flex-shrink-0 text-danger-600 dark:text-danger-400"
						aria-hidden="true"
					/>
					Agent Uninstall Command
				</h3>
				<p className={CARD_TEXT}>To completely remove PatchMon from a host:</p>
				<div className="mt-4 flex flex-wrap gap-1.5">
					{[
						{ value: "linux", label: "Linux / macOS / Unix" },
						{ value: "windows", label: "Windows" },
					].map((os) => (
						<button
							key={os.value}
							type="button"
							onClick={() => setUninstallOs(os.value)}
							className={choiceClass(uninstallOs === os.value)}
							aria-pressed={uninstallOs === os.value}
						>
							{os.label}
						</button>
					))}
				</div>
				{uninstallOs === "windows" && (
					<p className={CARD_HELP}>Run PowerShell as Administrator.</p>
				)}
				<div className="mt-4 grid grid-cols-1 gap-6 xl:grid-cols-2">
					{uninstallCommands.map(({ kind, title, command, note }) => (
						<div key={title} className="min-w-0">
							<p className="text-sm font-medium text-secondary-900 dark:text-white">
								{title}
							</p>
							<div className="mt-1 flex flex-col gap-2 sm:flex-row sm:items-start">
								<code className="block min-w-0 flex-1 break-words rounded-md border border-secondary-200 bg-secondary-50 px-3 py-2 font-mono text-xs leading-5 text-secondary-900 dark:border-secondary-600 dark:bg-secondary-900/40 dark:text-white">
									{command}
								</code>
								<button
									type="button"
									onClick={() => copyCommand(kind, command)}
									className="btn-outline flex-shrink-0 gap-2 min-h-[44px] md:min-h-0"
								>
									<Copy className="h-4 w-4" aria-hidden="true" />
									<span>
										Copy
										<span className="sr-only">
											{" "}
											{kind.toLowerCase()} removal command
										</span>
									</span>
								</button>
							</div>
							{note && <p className={CARD_HELP}>{note}</p>}
						</div>
					))}
				</div>
				<p className={CARD_HELP}>
					Standard removal preserves backup files (and config/logs on Windows).
					Use complete removal to delete everything.
				</p>
			</section>
		</div>
	);
};

export default AgentUpdatesTab;
