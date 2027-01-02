import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import {
	AlertCircle,
	CheckCircle,
	Clock,
	Code,
	Download,
	ExternalLink,
	RefreshCw,
} from "lucide-react";
import { useCallback, useEffect, useState } from "react";
import { formatDate, settingsAPI, versionAPI } from "../../utils/api";
import { failedToLoad } from "../../utils/loadErrors";
import LoadError from "../LoadError";
import PageHeader, { HeaderActionButton } from "../layout/PageHeader";
import Toggle from "../ui/Toggle";

const VersionUpdateTab = () => {
	const queryClient = useQueryClient();

	// Fetch current settings
	const settingsQuery = useQuery({
		queryKey: ["settings"],
		queryFn: () => settingsAPI.get().then((res) => res.data),
	});
	const { data: settings, isLoading: settingsLoading } = settingsQuery;
	const settingsFailed = failedToLoad(settingsQuery);

	// Update settings mutation
	const updateSettingsMutation = useMutation({
		mutationFn: (data) => {
			return settingsAPI.update(data).then((res) => res.data);
		},
		onSuccess: () => {
			queryClient.invalidateQueries({ queryKey: ["settings"] });
		},
		onError: (error) => {
			console.error("Failed to update settings:", error);
		},
	});

	// Version checking state
	const [versionInfo, setVersionInfo] = useState({
		currentVersion: null,
		latestVersion: null,
		isUpdateAvailable: false,
		checking: false,
		error: null,
		github: null,
	});

	// Version checking functions
	const checkForUpdates = useCallback(async () => {
		setVersionInfo((prev) => ({ ...prev, checking: true, error: null }));

		try {
			const response = await versionAPI.checkUpdates();
			const data = response.data;

			setVersionInfo({
				currentVersion: data.currentVersion,
				latestVersion: data.latestVersion,
				isUpdateAvailable: data.isUpdateAvailable,
				last_update_check: data.lastUpdateCheck || data.last_update_check,
				latestRelease: data.latestRelease,
				checking: false,
				error: null,
			});
		} catch (error) {
			console.error("Version check error:", error);
			setVersionInfo((prev) => ({
				...prev,
				checking: false,
				error: error.response?.data?.error || "Failed to check for updates",
			}));
		}
	}, []);

	// Load current version and automatically check for updates on component mount
	useEffect(() => {
		const loadAndCheckUpdates = async () => {
			try {
				// First, get current version info
				const response = await versionAPI.getCurrent();
				const data = response.data;
				setVersionInfo({
					currentVersion: data.version,
					latestVersion: data.latest_version || null,
					isUpdateAvailable: data.is_update_available || false,
					last_update_check: data.last_update_check || null,
					latestRelease: null,
					checking: false,
					error: null,
				});

				// Then automatically trigger a fresh update check
				await checkForUpdates();
			} catch (error) {
				console.error("Error loading version info:", error);
				setVersionInfo((prev) => ({
					...prev,
					error: "Failed to load version information",
				}));
			}
		};

		loadAndCheckUpdates();
	}, [checkForUpdates]); // Run when component mounts

	return (
		<div className="space-y-6">
			<PageHeader
				actions={
					<HeaderActionButton
						icon={RefreshCw}
						label={versionInfo.checking ? "Checking..." : "Check for Updates"}
						onClick={checkForUpdates}
						disabled={versionInfo.checking}
						spinning={versionInfo.checking}
						primary
					/>
				}
			/>
			<div className="bg-secondary-50 dark:bg-secondary-700 rounded-lg p-6">
				<h3 className="text-lg font-medium text-secondary-900 dark:text-white mb-4">
					Version Information
				</h3>
				<p className="text-sm text-secondary-600 dark:text-white mb-6">
					Current server version and latest updates from GitHub repository.
					{versionInfo.checking && (
						<span className="ml-2 text-blue-600 dark:text-blue-400">
							🔄 Checking for updates...
						</span>
					)}
				</p>

				{/* Toggle for showing GitHub version on login */}
				<div className="bg-white dark:bg-secondary-800 rounded-lg p-4 border border-secondary-200 dark:border-secondary-600 mb-6">
					<Toggle
						id="show-github-version-toggle"
						checked={
							!settingsFailed &&
							settings?.show_github_version_on_login !== false
						}
						onChange={(value) =>
							updateSettingsMutation.mutate({ showGithubVersionOnLogin: value })
						}
						disabled={settingsLoading || settingsFailed}
						loading={updateSettingsMutation.isPending}
						label="Show GitHub Version / Release Notes on Login Screen"
						description="When enabled, the login screen will display the latest GitHub release version and release notes information. When disabled, the installed server version is not shown to signed-out visitors."
					/>
					<LoadError query={settingsQuery} what="this setting" compact />
				</div>

				<div className="grid grid-cols-1 md:grid-cols-2 gap-4">
					{/* My Version */}
					<div className="bg-white dark:bg-secondary-800 rounded-lg p-4 border border-secondary-200 dark:border-secondary-600">
						<div className="flex items-center gap-2 mb-2">
							<CheckCircle className="h-4 w-4 text-green-600 dark:text-green-400" />
							<span className="text-sm font-medium text-secondary-700 dark:text-white">
								My Version
							</span>
						</div>
						<span className="text-lg font-mono text-secondary-900 dark:text-white">
							{versionInfo.currentVersion}
						</span>
					</div>

					{/* Latest Release */}
					{versionInfo.latestRelease && (
						<div className="bg-white dark:bg-secondary-800 rounded-lg p-4 border border-secondary-200 dark:border-secondary-600">
							<div className="flex items-center gap-2 mb-2">
								<Download className="h-4 w-4 text-blue-600 dark:text-blue-400" />
								<span className="text-sm font-medium text-secondary-700 dark:text-white">
									Latest Release
								</span>
							</div>
							<div className="space-y-1">
								<span className="text-lg font-mono text-secondary-900 dark:text-white">
									{versionInfo.latestRelease.tagName}
								</span>
								{versionInfo.latestRelease.htmlUrl && (
									<div className="text-xs text-secondary-500 dark:text-white">
										<a
											href={versionInfo.latestRelease.htmlUrl}
											target="_blank"
											rel="noopener noreferrer"
											className="text-blue-600 dark:text-blue-400 hover:text-blue-800 dark:hover:text-blue-300"
										>
											View on GitHub{" "}
											<ExternalLink className="h-3 w-3 inline ml-1" />
										</a>
									</div>
								)}
							</div>
						</div>
					)}
				</div>

				{/* Release Information */}
				{versionInfo.latestRelease && (
					<div className="bg-white dark:bg-secondary-800 rounded-lg p-4 border border-secondary-200 dark:border-secondary-600 mt-4">
						<div className="flex items-center gap-2 mb-4">
							<Code className="h-4 w-4 text-purple-600 dark:text-purple-400" />
							<span className="text-sm font-medium text-secondary-700 dark:text-white">
								Release Information
							</span>
						</div>

						<div className="grid grid-cols-1 md:grid-cols-2 gap-4">
							{/* Repository Link */}
							<div className="space-y-2">
								<span className="text-xs font-medium text-secondary-600 dark:text-white uppercase tracking-wide">
									Repository
								</span>
								<div className="flex items-center gap-2">
									<a
										href="https://github.com/PatchMon/PatchMon"
										target="_blank"
										rel="noopener noreferrer"
										className="text-blue-600 dark:text-blue-400 hover:text-blue-800 dark:hover:text-blue-300 text-sm font-mono"
									>
										PatchMon/PatchMon{" "}
										<ExternalLink className="h-3 w-3 inline ml-1" />
									</a>
								</div>
							</div>

							{/* Latest Release Info */}
							{versionInfo.latestRelease.htmlUrl && (
								<div className="space-y-2">
									<span className="text-xs font-medium text-secondary-600 dark:text-white uppercase tracking-wide">
										Release Link
									</span>
									<div className="flex items-center gap-2">
										<a
											href={versionInfo.latestRelease.htmlUrl}
											target="_blank"
											rel="noopener noreferrer"
											className="text-blue-600 dark:text-blue-400 hover:text-blue-800 dark:hover:text-blue-300 text-sm"
										>
											View Release{" "}
											<ExternalLink className="h-3 w-3 inline ml-1" />
										</a>
									</div>
								</div>
							)}
						</div>
					</div>
				)}

				{/* Last Checked Time */}
				{versionInfo.last_update_check && (
					<div className="bg-white dark:bg-secondary-800 rounded-lg p-4 border border-secondary-200 dark:border-secondary-600 mt-4">
						<div className="flex items-center gap-2 mb-2">
							<Clock className="h-4 w-4 text-blue-600 dark:text-blue-400" />
							<span className="text-sm font-medium text-secondary-700 dark:text-white">
								Last Checked
							</span>
						</div>
						<span className="text-sm text-secondary-600 dark:text-white">
							{formatDate(versionInfo.last_update_check)}
						</span>
						<p className="text-xs text-secondary-500 dark:text-white mt-1">
							Updates are checked automatically every 24 hours
						</p>
					</div>
				)}

				{versionInfo.error && (
					<div className="bg-red-50 dark:bg-red-900/20 border border-red-200 dark:border-red-700 rounded-lg p-4 mt-4">
						<div className="flex">
							<AlertCircle className="h-5 w-5 text-red-400 dark:text-red-300" />
							<div className="ml-3">
								<h3 className="text-sm font-medium text-red-800 dark:text-red-200">
									Version Check Failed
								</h3>
								<p className="mt-1 text-sm text-red-700 dark:text-red-300">
									{versionInfo.error}
								</p>
							</div>
						</div>
					</div>
				)}
			</div>
		</div>
	);
};

export default VersionUpdateTab;
