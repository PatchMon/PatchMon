import { AlertTriangle } from "lucide-react";

const HostDownAlertSetting = ({
	host,
	globalConfig,
	alertsEnabled,
	canManage,
	saving,
	onChange,
	message,
}) => {
	return (
		<div className="bg-secondary-50 dark:bg-secondary-700 rounded-lg p-4 border border-secondary-200 dark:border-secondary-600">
			<div className="flex items-center gap-3 mb-3">
				<AlertTriangle className="h-5 w-5 text-primary-600 dark:text-primary-400" />
				<h4 className="text-sm font-medium text-secondary-900 dark:text-white">
					Host Agent Down Alerts
				</h4>
			</div>
			<p className="text-xs text-secondary-600 dark:text-white mb-4">
				Control whether this host triggers alert entries when it goes offline.
				When disabled, no alerts will be created for this host even if the
				global setting is enabled.
			</p>

			<div className="grid grid-cols-1 md:grid-cols-2 gap-4 mb-4">
				<div>
					<label className="text-xs font-medium text-secondary-500 dark:text-white mb-2 block">
						Current Setting
					</label>
					<div className="text-sm text-secondary-900 dark:text-white">
						{host?.host_down_alerts_enabled === null ? (
							<span className="inline-flex items-center px-2 py-1 rounded bg-blue-100 text-blue-800 dark:bg-blue-900 dark:text-blue-200">
								Inherit from global settings
							</span>
						) : host?.host_down_alerts_enabled === true ? (
							<span className="inline-flex items-center px-2 py-1 rounded bg-green-100 text-green-800 dark:bg-green-900 dark:text-green-200">
								Enabled
							</span>
						) : (
							<span className="inline-flex items-center px-2 py-1 rounded bg-gray-100 text-gray-800 dark:bg-gray-700 dark:text-gray-200">
								Disabled
							</span>
						)}
					</div>
				</div>

				{globalConfig && (
					<div>
						<label className="text-xs font-medium text-secondary-500 dark:text-white mb-2 block">
							Global Setting
						</label>
						<div className="text-sm text-secondary-600 dark:text-white">
							{alertsEnabled === false ? (
								<span className="inline-flex items-center px-2 py-1 rounded bg-gray-100 text-gray-800 dark:bg-gray-700 dark:text-gray-200">
									Disabled (Master Switch Off)
								</span>
							) : globalConfig.is_enabled ? (
								<span className="inline-flex items-center px-2 py-1 rounded bg-green-100 text-green-800 dark:bg-green-900 dark:text-green-200">
									Enabled
								</span>
							) : (
								<span className="inline-flex items-center px-2 py-1 rounded bg-gray-100 text-gray-800 dark:bg-gray-700 dark:text-gray-200">
									Disabled
								</span>
							)}
							{host?.host_down_alerts_enabled === null &&
								alertsEnabled !== false && (
									<span className="ml-2 text-xs text-secondary-500 dark:text-white">
										(currently inherited)
									</span>
								)}
						</div>
					</div>
				)}
			</div>

			{canManage && (
				<div className="flex flex-wrap gap-2">
					<button
						type="button"
						onClick={() => {
							if (host?.host_down_alerts_enabled !== null) {
								onChange(null);
							}
						}}
						aria-pressed={host?.host_down_alerts_enabled === null}
						disabled={saving}
						className={`px-3 py-1.5 ${
							host?.host_down_alerts_enabled === null
								? "btn-primary cursor-default"
								: "btn-outline"
						} disabled:opacity-50 disabled:cursor-not-allowed`}
					>
						Inherit
					</button>
					<button
						type="button"
						onClick={() => {
							if (host?.host_down_alerts_enabled !== true) {
								onChange(true);
							}
						}}
						aria-pressed={host?.host_down_alerts_enabled === true}
						disabled={saving}
						className={`px-3 py-1.5 ${
							host?.host_down_alerts_enabled === true
								? "btn-success cursor-default"
								: "btn-outline"
						} disabled:opacity-50 disabled:cursor-not-allowed`}
					>
						Enable
					</button>
					<button
						type="button"
						onClick={() => {
							if (host?.host_down_alerts_enabled !== false) {
								onChange(false);
							}
						}}
						aria-pressed={host?.host_down_alerts_enabled === false}
						disabled={saving}
						className={`px-3 py-1.5 ${
							host?.host_down_alerts_enabled === false
								? "btn-danger cursor-default"
								: "btn-outline"
						} disabled:opacity-50 disabled:cursor-not-allowed`}
					>
						Disable
					</button>
				</div>
			)}

			{message && (
				<div
					className={`mt-3 text-sm ${
						message.includes("successfully")
							? "text-green-600 dark:text-green-400"
							: "text-red-600 dark:text-red-400"
					}`}
				>
					{message}
				</div>
			)}
		</div>
	);
};

export default HostDownAlertSetting;
