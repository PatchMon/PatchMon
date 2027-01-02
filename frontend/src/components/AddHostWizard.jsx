import { useQuery, useQueryClient } from "@tanstack/react-query";
import {
	CheckCircle,
	Copy,
	Download,
	Package,
	RefreshCw,
	Server,
	Terminal,
	Wifi,
	X,
} from "lucide-react";
import { useEffect, useRef, useState } from "react";
import { DiWindows } from "react-icons/di";
import { SiApple, SiFreebsd, SiLinux, SiProxmox } from "react-icons/si";
import { Link, useNavigate } from "react-router-dom";
import { useAuth } from "../contexts/AuthContext";
import { MacOSPackageInstall, OptionToggle } from "../ee/macos/lazy";
import {
	MAC_TOOLS_HINT,
	MAC_TOOLS_LABEL,
	MACOS_PLATFORM,
} from "../ee/macos/macosAgent";
import { useMacLicenceGate } from "../ee/macos/useMacLicenceGate";
import {
	adminHostsAPI,
	dashboardAPI,
	hostGroupsAPI,
	settingsAPI,
} from "../utils/api";
import {
	MSCP_SCANNER_LABEL,
	WINDOWS_SCANNER_LABEL,
} from "../utils/complianceProfiles";
import { isLicenseLimitError, LICENCE_SETTINGS_PATH } from "../utils/license";
import { policiesAPI } from "../utils/policiesApi";
import { invalidateHostScope } from "../utils/queryScopes";
import { windowsInstallCommand } from "../utils/windowsScript";
import LoadError from "./LoadError";
import NoLicenceBadge from "./licence/NoLicenceBadge";
import ServerUrlCorsWarning from "./ServerUrlCorsWarning";
import ModalPortal from "./ui/ModalPortal";
import Toggle from "./ui/Toggle";
import { useDialogFocus } from "./ui/useDialogFocus";

const COMPLIANCE_START = {
	off: "Off",
	on_demand: "On demand",
	scheduled: "Scheduled",
};

const STEPS = [
	{ key: 1, label: "Choose OS" },
	{ key: 2, label: "Host details" },
	{ key: 3, label: "Copy command" },
	{ key: 4, label: "Connection" },
];

const hasInitialReport = (hostData) => {
	if (!hostData) return false;
	return (
		(hostData.os_type && hostData.os_type !== "unknown") ||
		(hostData.hostname &&
			hostData.hostname !== null &&
			hostData.hostname !== "") ||
		(hostData.ip && hostData.ip !== null && hostData.ip !== "") ||
		(hostData.architecture &&
			hostData.architecture !== null &&
			hostData.architecture !== "") ||
		(hostData.machine_id &&
			hostData.machine_id !== null &&
			!hostData.machine_id.startsWith("pending-"))
	);
};

export const installPolicyEnv = ({ platform, allowReboot, allowDocker }) => {
	if (platform === "windows") return [];
	return [
		allowReboot ? "PATCHMON_ALLOW_REBOOT=1" : "PATCHMON_ALLOW_REBOOT=0",
		allowDocker && "PATCHMON_ALLOW_DOCKER=1",
	].filter(Boolean);
};

export const installShellCommand = ({
	platform,
	allowReboot,
	allowDocker,
	force = false,
}) => {
	const env = installPolicyEnv({ platform, allowReboot, allowDocker });
	const sh = env.length > 0 ? `env ${env.join(" ")} sh` : "sh";
	const base =
		platform === "freebsd" || platform === "proxmox" ? sh : `sudo ${sh}`;
	return force ? `${base} -s -- --force` : base;
};

const InstallPolicyToggles = ({
	allowReboot,
	setAllowReboot,
	allowDocker,
	setAllowDocker,
	commandOnly = false,
}) => (
	<section className="border border-secondary-200 dark:border-secondary-600 rounded-lg p-4 space-y-3">
		<div>
			<h4 className="text-sm font-semibold text-secondary-900 dark:text-white">
				Host permissions
			</h4>
			<p className="text-xs text-secondary-600 dark:text-secondary-300 mt-1">
				Written to the host's root-owned policy.yaml by the installer. PatchMon
				cannot turn these on later; only someone with root on the host can.
			</p>
			{commandOnly && (
				<p className="text-xs text-secondary-600 dark:text-secondary-300 mt-1">
					These change the Terminal command below only, not the installer
					package.
				</p>
			)}
		</div>
		<Toggle
			size="sm"
			checked={allowReboot}
			onChange={setAllowReboot}
			label="Allow reboot"
			description={
				allowReboot
					? "On: PatchMon can reboot this host (PATCHMON_ALLOW_REBOOT=1)"
					: "Off: PatchMon cannot reboot this host (PATCHMON_ALLOW_REBOOT=0)"
			}
		/>
		<Toggle
			size="sm"
			checked={allowDocker}
			onChange={setAllowDocker}
			label="Allow Docker socket"
			description={
				allowDocker
					? "On: the agent can read Docker for the Docker integration (PATCHMON_ALLOW_DOCKER=1)"
					: "Off: no flag is added, so the host keeps its existing or default setting"
			}
		/>
	</section>
);

const AddHostWizard = ({ isOpen, onClose, onSuccess }) => {
	const [step, setStep] = useState(1);
	const [platform, setPlatform] = useState("linux"); // linux | proxmox | freebsd | windows | macos
	const [formData, setFormData] = useState({
		friendly_name: "",
		hostGroupIds: [],
		docker_enabled: false,
		compliance_enabled: undefined,
	});
	const [isSubmitting, setIsSubmitting] = useState(false);
	const [error, setError] = useState("");
	const [licenceLimitHit, setLicenceLimitHit] = useState(false);
	const { canManageLicense } = useAuth();
	const [createdHost, setCreatedHost] = useState(null);
	const [plaintextApiKey, setPlaintextApiKey] = useState(null);
	const [connectionStage, setConnectionStage] = useState("waiting");
	const [hasNavigated, setHasNavigated] = useState(false);
	const [windowsIgnoreSsl, setWindowsIgnoreSsl] = useState(false);
	const [windowsUseCurl, setWindowsUseCurl] = useState(false);
	const [macTools, setMacTools] = useState(true);
	const [allowReboot, setAllowReboot] = useState(true);
	const [allowDockerChoice, setAllowDocker] = useState(null);
	const allowDocker = allowDockerChoice ?? Boolean(formData.docker_enabled);
	const transitionTimeoutRef = useRef(null);
	const panelRef = useRef(null);
	const navigate = useNavigate();
	const queryClient = useQueryClient();
	const macGate = useMacLicenceGate();

	const groupsQuery = useQuery({
		queryKey: ["hostGroups"],
		queryFn: () => hostGroupsAPI.list().then((res) => res.data),
		enabled: isOpen,
	});

	const { data: hostGroups } = groupsQuery;

	const { data: serverUrlData } = useQuery({
		queryKey: ["serverUrl"],
		queryFn: () => settingsAPI.getServerUrl().then((res) => res.data),
		enabled: isOpen,
	});

	const { data: settings } = useQuery({
		queryKey: ["settings"],
		queryFn: () => settingsAPI.get().then((res) => res.data),
		enabled: isOpen,
	});

	// Sync Windows SSL bypass with global setting when it loads
	useEffect(() => {
		if (settings?.ignore_ssl_self_signed !== undefined) {
			setWindowsIgnoreSsl(settings.ignore_ssl_self_signed);
		}
	}, [settings?.ignore_ssl_self_signed]);

	const serverUrl =
		serverUrlData?.server_url ||
		(import.meta.env.PROD
			? `${window.location.protocol}//${window.location.host}`
			: "http://localhost:3001");
	const curlFlags = settings?.ignore_ssl_self_signed ? "-sk" : "-s";

	const buildInstallUrl = (force = false) => {
		const base = `${serverUrl}/api/v1/hosts/install`;
		const params = new URLSearchParams();
		if (platform === "freebsd") params.set("os", "freebsd");
		if (platform === "windows") params.set("os", "windows");
		if (platform === MACOS_PLATFORM) params.set("os", "darwin");
		if (platform === MACOS_PLATFORM && macTools) params.set("mac_tools", "1");
		if (force && platform !== "windows" && platform !== MACOS_PLATFORM)
			params.set("force", "true");
		const qs = params.toString();
		return qs ? `${base}?${qs}` : base;
	};

	const getWindowsInstallCommand = (
		includeSslBypass = false,
		useCurl = false,
	) => {
		return windowsInstallCommand({
			installUrl: buildInstallUrl(false),
			apiId: createdHost?.api_id,
			apiKey: plaintextApiKey,
			ignoreSsl: includeSslBypass,
			useCurl,
		});
	};

	const getShellCommand = (force) =>
		installShellCommand({ platform, allowReboot, allowDocker, force });

	const policyToggles = (
		<InstallPolicyToggles
			allowReboot={allowReboot}
			setAllowReboot={setAllowReboot}
			allowDocker={allowDocker}
			setAllowDocker={setAllowDocker}
		/>
	);

	const pollFromStep = platform === MACOS_PLATFORM ? 3 : 4;

	useEffect(() => {
		if (step === 3 && pollFromStep === 3 && connectionStage !== "waiting")
			setStep(4);
	}, [step, pollFromStep, connectionStage]);

	// Poll for connection (steps 4–7)
	useEffect(() => {
		if (
			step < pollFromStep ||
			!createdHost?.api_id ||
			connectionStage === "done"
		)
			return;
		let isMounted = true;
		let pollInterval;
		const fetchStatus = async () => {
			try {
				const wsResponse = await fetch(
					`/api/v1/ws/status/${createdHost.api_id}`,
					{
						credentials: "include",
					},
				);
				if (!wsResponse.ok || !isMounted) return;
				const wsResult = await wsResponse.json();
				const status = wsResult.data;
				if (status?.connected && connectionStage === "waiting") {
					setConnectionStage("connected");
					queryClient.invalidateQueries({ queryKey: ["host", createdHost.id] });
					invalidateHostScope(queryClient);
				}
				if (
					status?.connected &&
					(connectionStage === "connected" || connectionStage === "receiving")
				) {
					try {
						const hostResponse = await dashboardAPI.getHostDetail(
							createdHost.id,
						);
						if (hasInitialReport(hostResponse.data)) {
							if (connectionStage === "connected") {
								setConnectionStage("receiving");
								if (transitionTimeoutRef.current)
									clearTimeout(transitionTimeoutRef.current);
								transitionTimeoutRef.current = setTimeout(() => {
									if (isMounted) {
										setConnectionStage("done");
										transitionTimeoutRef.current = null;
									}
								}, 1500);
							} else if (
								connectionStage === "receiving" &&
								!transitionTimeoutRef.current
							) {
								transitionTimeoutRef.current = setTimeout(() => {
									if (isMounted) {
										setConnectionStage("done");
										transitionTimeoutRef.current = null;
									}
								}, 500);
							}
						}
					} catch (_err) {}
				}
			} catch (_err) {}
		};
		fetchStatus();
		pollInterval = setInterval(fetchStatus, 2000);
		return () => {
			isMounted = false;
			clearInterval(pollInterval);
			if (transitionTimeoutRef.current) {
				clearTimeout(transitionTimeoutRef.current);
				transitionTimeoutRef.current = null;
			}
		};
	}, [
		step,
		pollFromStep,
		createdHost?.api_id,
		createdHost?.id,
		connectionStage,
		queryClient,
	]);

	// When done, close and navigate
	useEffect(() => {
		if (connectionStage !== "done" || hasNavigated || !createdHost) return;
		setHasNavigated(true);
		onClose();
		onSuccess?.();
		setTimeout(() => {
			navigate(`/hosts/${createdHost.id}`, {
				replace: true,
				state: { fromWizard: true, apiKey: plaintextApiKey },
			});
			setTimeout(() => {
				queryClient.invalidateQueries({ queryKey: ["host", createdHost.id] });
				invalidateHostScope(queryClient);
			}, 2000);
		}, 300);
	}, [
		connectionStage,
		hasNavigated,
		createdHost,
		plaintextApiKey,
		onClose,
		onSuccess,
		navigate,
		queryClient,
	]);

	const { data: newHost } = useQuery({
		queryKey: ["policies", "new-host", formData.hostGroupIds],
		queryFn: () => policiesAPI.newHost(formData.hostGroupIds),
		enabled: isOpen && step === 2,
	});
	const policyMode = newHost?.compliance_mode;
	const groupDecides = newHost?.from_group_policy === true;
	const complianceChoice = groupDecides
		? undefined
		: formData.compliance_enabled;

	const handleStep2Next = async (e) => {
		e.preventDefault();
		setIsSubmitting(true);
		setError("");
		setLicenceLimitHit(false);
		try {
			const response = await adminHostsAPI.create({
				...formData,
				compliance_enabled: complianceChoice,
				expected_platform: platform === "proxmox" ? "linux" : platform,
			});
			const data = response.data;
			setCreatedHost({
				id: data.hostId,
				api_id: data.apiId,
				friendly_name: data.friendlyName,
			});
			setPlaintextApiKey(data.apiKey);
			setStep(3);
		} catch (err) {
			let errorMessage = "Failed to create host";
			if (err.response?.data?.errors)
				errorMessage = err.response.data.errors.map((e) => e.msg).join(", ");
			else if (err.response?.data?.error)
				errorMessage = err.response.data.error;
			else if (err.message) errorMessage = err.message;
			setLicenceLimitHit(isLicenseLimitError(err));
			setError(errorMessage);
		} finally {
			setIsSubmitting(false);
		}
	};

	const handleCopy = async () => {
		const forceInstall = false;
		const command =
			platform === "windows"
				? getWindowsInstallCommand(windowsIgnoreSsl, windowsUseCurl)
				: `curl ${curlFlags} "${buildInstallUrl(forceInstall)}" -H "X-API-ID: ${createdHost.api_id}" -H "X-API-KEY: ${plaintextApiKey}" | ${getShellCommand(forceInstall)}`;
		try {
			if (navigator.clipboard && window.isSecureContext) {
				await navigator.clipboard.writeText(command);
			} else {
				const ta = document.createElement("textarea");
				ta.value = command;
				ta.style.position = "fixed";
				ta.style.left = "-999999px";
				document.body.appendChild(ta);
				ta.focus();
				ta.select();
				const successful = document.execCommand("copy");
				document.body.removeChild(ta);
				if (!successful) throw new Error("Copy command failed");
			}
			setStep(4);
		} catch (_err) {
			prompt("Copy this command:", command);
		}
	};

	const resetWizard = () => {
		setStep(1);
		setPlatform("linux");
		setFormData({
			friendly_name: "",
			hostGroupIds: [],
			docker_enabled: false,
			compliance_enabled: undefined,
		});
		setCreatedHost(null);
		setPlaintextApiKey(null);
		setConnectionStage("waiting");
		setHasNavigated(false);
		setWindowsIgnoreSsl(false);
		setWindowsUseCurl(false);
		setMacTools(true);
		setAllowReboot(true);
		setAllowDocker(null);
		setError("");
		setLicenceLimitHit(false);
	};

	const closeWizard = () => {
		resetWizard();
		onClose();
	};

	useDialogFocus(panelRef, { isOpen, onClose: closeWizard });

	if (!isOpen) return null;

	const sendToMacLicence = () => {
		if (macGate.redirect()) {
			resetWizard();
			onClose();
		}
	};

	const chooseMac = () => {
		if (macGate.locked) {
			sendToMacLicence();
			return;
		}
		setPlatform(MACOS_PLATFORM);
	};

	const currentStepKey = Math.min(step, 4);
	const stepIndicator = (
		<div className="flex items-center gap-2 mb-6 flex-wrap">
			{STEPS.map((s, _i) => (
				<span
					key={s.key}
					className={`text-xs font-medium px-2 py-1 rounded ${
						currentStepKey >= s.key
							? "bg-primary-100 dark:bg-primary-900/30 text-primary-700 dark:text-primary-300"
							: "bg-secondary-100 dark:bg-secondary-700 text-secondary-500"
					}`}
				>
					{s.key}. {s.label}
				</span>
			))}
		</div>
	);

	const modal = (
		<div className="fixed inset-0 bg-black bg-opacity-50 flex items-center justify-center z-[120] p-4">
			<div
				ref={panelRef}
				role="dialog"
				aria-modal="true"
				aria-labelledby="add-host-wizard-title"
				className="bg-white dark:bg-secondary-800 rounded-lg p-4 sm:p-6 w-full max-w-lg max-h-[90vh] overflow-y-auto"
			>
				<div className="flex justify-between items-center mb-2">
					<h3
						id="add-host-wizard-title"
						className="text-lg font-medium text-secondary-900 dark:text-white"
					>
						Add New Host
					</h3>
					<button
						type="button"
						onClick={closeWizard}
						aria-label="Close"
						className="text-secondary-400 hover:text-secondary-600 dark:text-white dark:hover:text-secondary-300"
					>
						<X className="h-5 w-5" />
					</button>
				</div>
				{stepIndicator}

				{/* Step 1: Choose OS */}
				{step === 1 && (
					<div className="space-y-4">
						<p className="text-sm text-secondary-600 dark:text-white">
							Select the operating system of the host you want to add. The
							install command will match this choice.
						</p>
						<div className="grid grid-cols-2 sm:grid-cols-3 gap-3">
							<button
								type="button"
								onClick={() => setPlatform("linux")}
								className={`flex flex-col items-center justify-center p-6 rounded-lg border-2 transition-all ${
									platform === "linux"
										? "border-primary-500 bg-primary-50 dark:bg-primary-900/30"
										: "border-secondary-300 dark:border-secondary-600 hover:border-primary-400"
								}`}
							>
								<SiLinux className="h-12 w-12 text-secondary-700 dark:text-secondary-200 mb-2" />
								<span className="text-sm font-medium">Linux</span>
							</button>
							<button
								type="button"
								onClick={() => setPlatform("proxmox")}
								className={`flex flex-col items-center justify-center p-6 rounded-lg border-2 transition-all ${
									platform === "proxmox"
										? "border-primary-500 bg-primary-50 dark:bg-primary-900/30"
										: "border-secondary-300 dark:border-secondary-600 hover:border-primary-400"
								}`}
							>
								<SiProxmox className="h-12 w-12 text-secondary-700 dark:text-secondary-200 mb-2" />
								<span className="text-sm font-medium">Proxmox</span>
							</button>
							<button
								type="button"
								onClick={() => setPlatform("freebsd")}
								className={`flex flex-col items-center justify-center p-6 rounded-lg border-2 transition-all ${
									platform === "freebsd"
										? "border-primary-500 bg-primary-50 dark:bg-primary-900/30"
										: "border-secondary-300 dark:border-secondary-600 hover:border-primary-400"
								}`}
							>
								<SiFreebsd className="h-12 w-12 text-secondary-700 dark:text-secondary-200 mb-2" />
								<span className="text-sm font-medium">FreeBSD</span>
							</button>
							<button
								type="button"
								onClick={() => setPlatform("windows")}
								className={`flex flex-col items-center justify-center p-6 rounded-lg border-2 transition-all ${
									platform === "windows"
										? "border-primary-500 bg-primary-50 dark:bg-primary-900/30"
										: "border-secondary-300 dark:border-secondary-600 hover:border-primary-400"
								}`}
							>
								<DiWindows className="h-12 w-12 text-secondary-700 dark:text-secondary-200 mb-2" />
								<span className="text-sm font-medium">Windows</span>
							</button>
							<button
								type="button"
								onClick={chooseMac}
								className={`flex flex-col items-center justify-center p-6 rounded-lg border-2 transition-all ${
									platform === MACOS_PLATFORM
										? "border-primary-500 bg-primary-50 dark:bg-primary-900/30"
										: "border-secondary-300 dark:border-secondary-600 hover:border-primary-400"
								}`}
							>
								<SiApple className="h-12 w-12 text-secondary-700 dark:text-secondary-200 mb-2" />
								<span className="text-sm font-medium">macOS</span>
								{macGate.locked && <NoLicenceBadge className="mt-1" />}
							</button>
						</div>
						<div className="flex justify-end pt-2">
							<button
								type="button"
								onClick={() => {
									if (macGate.locked && platform === MACOS_PLATFORM) {
										sendToMacLicence();
										return;
									}
									setStep(2);
								}}
								className="btn-primary px-6 py-3 min-h-[44px]"
							>
								Next
							</button>
						</div>
					</div>
				)}

				{/* Step 2: Host details */}
				{step === 2 && (
					<form onSubmit={handleStep2Next} className="space-y-6">
						<div>
							<label className="block text-sm font-medium text-secondary-700 dark:text-secondary-200 mb-2">
								Friendly Name *
							</label>
							<input
								type="text"
								required
								value={formData.friendly_name}
								onChange={(e) =>
									setFormData({ ...formData, friendly_name: e.target.value })
								}
								className="block w-full px-3 py-2.5 border-2 border-secondary-300 dark:border-secondary-600 rounded-lg bg-white dark:bg-secondary-700 text-secondary-900 dark:text-white min-h-[44px]"
								placeholder="server.example.com"
							/>
							<p className="mt-2 text-sm text-secondary-500 dark:text-white">
								System information will be detected when the agent connects.
							</p>
						</div>
						<div>
							<span className="block text-sm font-medium text-secondary-700 dark:text-secondary-200 mb-3">
								Host Groups
							</span>
							<LoadError
								query={groupsQuery}
								what="the host groups"
								note="Without a choice, the host is added to no group."
								compact
							/>
							<div className="space-y-2 max-h-48 overflow-y-auto">
								{hostGroups?.map((group) => (
									<label
										key={group.id}
										className={`flex items-center gap-3 p-3 border-2 rounded-lg cursor-pointer ${
											formData.hostGroupIds.includes(group.id)
												? "border-primary-500 bg-primary-50 dark:bg-primary-900/30"
												: "border-secondary-300 dark:border-secondary-600 bg-white dark:bg-secondary-700"
										}`}
									>
										<input
											type="checkbox"
											checked={formData.hostGroupIds.includes(group.id)}
											onChange={(e) => {
												if (e.target.checked)
													setFormData({
														...formData,
														hostGroupIds: [...formData.hostGroupIds, group.id],
													});
												else
													setFormData({
														...formData,
														hostGroupIds: formData.hostGroupIds.filter(
															(id) => id !== group.id,
														),
													});
											}}
											className="w-4 h-4 text-primary-600 rounded"
										/>
										{group.color && (
											<div
												className="w-3 h-3 rounded-full flex-shrink-0"
												style={{ backgroundColor: group.color }}
											/>
										)}
										<span className="text-sm font-medium">{group.name}</span>
									</label>
								))}
							</div>
						</div>
						<div>
							<p className="text-xs text-secondary-500 dark:text-white mb-1.5">
								Integrations (Optional)
							</p>
							<ul className="space-y-0 border border-secondary-200 dark:border-secondary-600 rounded-lg divide-y divide-secondary-200 dark:divide-secondary-600 overflow-hidden">
								<li className="flex items-center justify-between gap-3 px-3 py-2.5 bg-white dark:bg-secondary-700/50">
									<Toggle
										size="sm"
										label={
											<span className="text-sm font-medium text-secondary-900 dark:text-white">
												Docker
											</span>
										}
										checked={formData.docker_enabled}
										onChange={(v) =>
											setFormData({ ...formData, docker_enabled: v })
										}
										className="w-full"
									/>
								</li>
								<li className="flex items-center justify-between gap-3 px-3 py-2.5 bg-white dark:bg-secondary-700/50">
									<Toggle
										size="sm"
										label={
											<span className="flex flex-col">
												<span className="text-sm font-medium text-secondary-900 dark:text-white">
													Compliance
												</span>
												{platform === MACOS_PLATFORM && (
													<span className="text-xs text-secondary-500 dark:text-secondary-300">
														{MSCP_SCANNER_LABEL}
													</span>
												)}
												{platform === "windows" && (
													<span className="text-xs text-secondary-500 dark:text-secondary-300">
														{WINDOWS_SCANNER_LABEL}
													</span>
												)}
											</span>
										}
										checked={
											complianceChoice ??
											["on_demand", "scheduled"].includes(policyMode)
										}
										description={
											groupDecides
												? `${COMPLIANCE_START[policyMode]}. The policy of the group you picked decides this.`
												: complianceChoice === undefined
													? newHost
														? `From its policy: ${COMPLIANCE_START[policyMode] ?? "Off"}`
														: "From its policy"
													: complianceChoice
														? "Scheduled"
														: "Off"
										}
										disabled={groupDecides}
										onChange={(v) =>
											setFormData({ ...formData, compliance_enabled: v })
										}
										className="w-full"
									/>
								</li>
							</ul>
						</div>
						{error && (
							<div className="bg-danger-50 dark:bg-danger-900 border border-danger-200 dark:border-danger-700 rounded-md p-3">
								<p className="text-sm text-danger-700 dark:text-danger-300">
									{error}
								</p>
								{licenceLimitHit && canManageLicense() && (
									<Link
										to={LICENCE_SETTINGS_PATH}
										onClick={onClose}
										className="mt-2 inline-flex min-h-[44px] items-center text-sm font-medium text-danger-800 underline dark:text-danger-200 md:min-h-0"
									>
										Open Licence settings
									</Link>
								)}
							</div>
						)}
						<div className="flex justify-between pt-2">
							<button
								type="button"
								onClick={() => setStep(1)}
								className="px-6 py-3 text-sm font-medium text-secondary-700 dark:text-secondary-200 bg-white dark:bg-secondary-700 border-2 border-secondary-300 dark:border-secondary-600 rounded-lg min-h-[44px]"
							>
								Back
							</button>
							<button
								type="submit"
								disabled={isSubmitting}
								className="btn-primary px-6 py-3 min-h-[44px] disabled:opacity-50 disabled:cursor-not-allowed"
							>
								{isSubmitting ? "Creating..." : "Next"}
							</button>
						</div>
					</form>
				)}

				{/* Step 3: Copy command */}
				{step === 3 && createdHost && platform === MACOS_PLATFORM && (
					<div className="space-y-4">
						<p className="text-sm text-secondary-600 dark:text-white">
							Choose how to install the agent on this Mac. The wizard moves on
							by itself once the agent connects.
						</p>
						<ServerUrlCorsWarning enabled={isOpen} />
						<OptionToggle
							checked={macTools}
							onChange={setMacTools}
							label={MAC_TOOLS_LABEL}
							hint={MAC_TOOLS_HINT}
						/>

						<section className="border-2 border-primary-300 dark:border-primary-700 rounded-lg p-4 space-y-3">
							<div className="flex items-center gap-2 flex-wrap">
								<Package className="h-5 w-5 text-primary-600 dark:text-primary-400" />
								<h4 className="text-sm font-semibold text-secondary-900 dark:text-white">
									Installer package
								</h4>
								<span className="badge-primary">Recommended</span>
							</div>
							<MacOSPackageInstall
								hostId={createdHost.id}
								apiKey={plaintextApiKey}
								macTools={macTools}
							/>
						</section>

						<InstallPolicyToggles
							allowReboot={allowReboot}
							setAllowReboot={setAllowReboot}
							allowDocker={allowDocker}
							setAllowDocker={setAllowDocker}
							commandOnly
						/>

						<section className="border border-secondary-200 dark:border-secondary-600 rounded-lg p-4 space-y-3">
							<div className="flex items-center gap-2">
								<Terminal className="h-5 w-5 text-secondary-600 dark:text-secondary-300" />
								<h4 className="text-sm font-semibold text-secondary-900 dark:text-white">
									Terminal
								</h4>
							</div>
							<p className="text-sm text-secondary-600 dark:text-white">
								Run this in Terminal on the Mac. It asks for your administrator
								password.
							</p>
							<input
								type="text"
								readOnly
								aria-label="Install command"
								value={`curl ${curlFlags} "${buildInstallUrl()}" -H "X-API-ID: ${createdHost.api_id}" -H "X-API-KEY: ${plaintextApiKey}" | ${getShellCommand(false)}`}
								className="input font-mono text-xs"
							/>
							<button
								type="button"
								onClick={handleCopy}
								className="btn-outline w-full flex items-center justify-center gap-2 min-h-[44px]"
							>
								<Copy className="h-4 w-4" />
								Copy command
							</button>
						</section>

						<section className="border border-secondary-200 dark:border-secondary-600 rounded-lg p-4 space-y-2">
							<div className="flex items-center gap-2">
								<Server className="h-5 w-5 text-secondary-600 dark:text-secondary-300" />
								<h4 className="text-sm font-semibold text-secondary-900 dark:text-white">
									Fleet / MDM
								</h4>
							</div>
							<p className="text-sm text-secondary-600 dark:text-white">
								For many Macs, create a direct host auto-enrolment token in{" "}
								<Link
									to="/settings/integrations?tab=auto-enrollment-direct"
									className="text-primary-600 hover:text-primary-700 dark:text-primary-400 dark:hover:text-primary-300 underline"
								>
									Settings &gt; Integrations
								</Link>{" "}
								and download its macOS configuration profile. Deploy the profile
								and the package through your MDM, or install the package
								silently:
							</p>
							<code className="block w-full px-3 py-2 rounded-lg bg-secondary-50 dark:bg-secondary-900 text-xs font-mono text-secondary-900 dark:text-white break-all">
								sudo installer -pkg PatchMonAgent.pkg -target /
							</code>
						</section>

						<div className="flex items-center justify-center gap-2 text-xs text-secondary-500 dark:text-secondary-300">
							<RefreshCw className="h-4 w-4 animate-spin" />
							<span>Waiting for the agent to connect...</span>
						</div>

						<div className="flex justify-between pt-2">
							<button
								type="button"
								onClick={() => setStep(2)}
								className="px-6 py-3 text-sm font-medium text-secondary-700 dark:text-secondary-200 bg-white dark:bg-secondary-700 border-2 border-secondary-300 dark:border-secondary-600 rounded-lg min-h-[44px]"
							>
								Back
							</button>
						</div>
					</div>
				)}

				{step === 3 && createdHost && platform !== MACOS_PLATFORM && (
					<div className="space-y-4">
						<p className="text-sm text-secondary-600 dark:text-white">
							Run this command on your{" "}
							{platform === "windows"
								? "Windows"
								: platform === "freebsd"
									? "FreeBSD"
									: platform === "proxmox"
										? "Proxmox"
										: "Linux"}{" "}
							host to install the agent
							{platform === "windows"
								? " (run PowerShell as Administrator)"
								: platform === "proxmox"
									? ", as root"
									: ""}
							. After copying, the wizard will wait for the connection.
						</p>
						<ServerUrlCorsWarning enabled={isOpen} />
						{platform !== "windows" && policyToggles}
						{platform === "windows" && (
							<div className="flex flex-wrap items-center gap-4">
								<Toggle
									size="sm"
									checked={windowsIgnoreSsl}
									onChange={setWindowsIgnoreSsl}
									label="Self-signed certificate (SSL bypass)"
								/>
								<Toggle
									size="sm"
									checked={windowsUseCurl}
									onChange={setWindowsUseCurl}
									label="Use curl instead of Invoke-WebRequest (if download fails)"
								/>
							</div>
						)}
						<div className="flex flex-col gap-2">
							{platform === "windows" ? (
								<textarea
									readOnly
									rows={windowsIgnoreSsl && !windowsUseCurl ? 6 : 2}
									value={getWindowsInstallCommand(
										windowsIgnoreSsl,
										windowsUseCurl,
									)}
									className="w-full px-3 py-2 border-2 border-secondary-300 dark:border-secondary-600 rounded-lg bg-secondary-50 dark:bg-secondary-900 text-xs font-mono break-all resize-none"
								/>
							) : (
								<input
									type="text"
									readOnly
									value={`curl ${curlFlags} "${buildInstallUrl()}" -H "X-API-ID: ${createdHost.api_id}" -H "X-API-KEY: ${plaintextApiKey}" | ${getShellCommand(false)}`}
									className="w-full px-3 py-2 border-2 border-secondary-300 dark:border-secondary-600 rounded-lg bg-secondary-50 dark:bg-secondary-900 text-xs font-mono break-all"
								/>
							)}
							<button
								type="button"
								onClick={handleCopy}
								className="btn-primary flex items-center justify-center gap-2"
							>
								<Copy className="h-4 w-4" />
								Copy command
							</button>
						</div>
						<div className="flex justify-between pt-2">
							<button
								type="button"
								onClick={() => setStep(2)}
								className="px-6 py-3 text-sm font-medium text-secondary-700 dark:text-secondary-200 bg-white dark:bg-secondary-700 border-2 border-secondary-300 dark:border-secondary-600 rounded-lg min-h-[44px]"
							>
								Back
							</button>
						</div>
					</div>
				)}

				{/* Steps 4–7: Connection progress */}
				{step >= 4 && (
					<div className="space-y-6">
						{connectionStage === "waiting" && (
							<div className="flex flex-col items-center py-6">
								<div className="w-16 h-16 rounded-full bg-primary-100 dark:bg-primary-900/30 flex items-center justify-center mb-4">
									<Wifi className="h-8 w-8 text-primary-600 dark:text-primary-400 animate-pulse" />
								</div>
								<h4 className="text-lg font-semibold text-secondary-900 dark:text-white mb-2">
									Waiting for connection
								</h4>
								<p className="text-sm text-secondary-600 dark:text-white text-center">
									Run the installation command on your host. This will update
									automatically when the agent connects.
								</p>
								<div className="mt-4 flex items-center gap-2 text-xs text-secondary-500">
									<RefreshCw className="h-4 w-4 animate-spin" />
									<span>Checking...</span>
								</div>
							</div>
						)}
						{connectionStage === "connected" && (
							<div className="flex flex-col items-center py-6">
								<div className="w-16 h-16 rounded-full bg-green-100 dark:bg-green-900/30 flex items-center justify-center mb-4">
									<CheckCircle className="h-8 w-8 text-green-600 dark:text-green-400" />
								</div>
								<h4 className="text-lg font-semibold text-green-600 dark:text-green-400 mb-2">
									Connected
								</h4>
								<p className="text-sm text-secondary-600 dark:text-white text-center">
									Waiting for initial system report...
								</p>
								<div className="mt-4 flex items-center gap-2 text-xs text-secondary-500">
									<RefreshCw className="h-4 w-4 animate-spin" />
									<span>Waiting for report...</span>
								</div>
							</div>
						)}
						{connectionStage === "receiving" && (
							<div className="flex flex-col items-center py-6">
								<div className="w-16 h-16 rounded-full bg-blue-100 dark:bg-blue-900/30 flex items-center justify-center mb-4">
									<Download className="h-8 w-8 text-blue-600 dark:text-blue-400 animate-pulse" />
								</div>
								<h4 className="text-lg font-semibold text-blue-600 dark:text-blue-400 mb-2">
									Receiving initial report
								</h4>
								<p className="text-sm text-secondary-600 dark:text-white text-center">
									Collecting system information...
								</p>
							</div>
						)}
						{connectionStage === "done" && (
							<div className="flex flex-col items-center py-6">
								<div className="w-16 h-16 rounded-full bg-green-100 dark:bg-green-900/30 flex items-center justify-center mb-4">
									<CheckCircle className="h-8 w-8 text-green-600 dark:text-green-400" />
								</div>
								<h4 className="text-lg font-semibold text-green-600 dark:text-green-400 mb-2">
									Done
								</h4>
								<p className="text-sm text-secondary-600 dark:text-white text-center">
									Redirecting to host page...
								</p>
							</div>
						)}
						{connectionStage !== "done" && (
							<button
								type="button"
								onClick={() => setStep(3)}
								className="btn-outline w-full flex items-center justify-center gap-2"
							>
								<Copy className="h-4 w-4" />
								View command again
							</button>
						)}
					</div>
				)}
			</div>
		</div>
	);

	return <ModalPortal>{modal}</ModalPortal>;
};

export default AddHostWizard;
