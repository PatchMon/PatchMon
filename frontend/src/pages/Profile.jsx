import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import {
	AlertCircle,
	Bell,
	CheckCircle,
	Clock,
	Copy,
	Download,
	Eye,
	EyeOff,
	Key,
	Layers,
	Link2,
	LogOut,
	Mail,
	MapPin,
	Monitor,
	Moon,
	PanelsTopLeft,
	Plug,
	RefreshCw,
	Save,
	Shield,
	ShieldCheck,
	Smartphone,
	Sun,
	Trash2,
	Unlink,
	User,
	Wind,
} from "lucide-react";

import { useEffect, useId, useRef, useState } from "react";
import { useLocation, useSearchParams } from "react-router-dom";
import DiscordIcon from "../components/DiscordIcon";
import DiscordLink from "../components/DiscordLink";
import LoadError from "../components/LoadError";
import PageHeader, { HeaderTabs } from "../components/layout/PageHeader";
import MyMcpConnections from "../components/mcp/MyMcpConnections";
import Toggle from "../components/ui/Toggle";
import { useAuth } from "../contexts/AuthContext";
import { THEME_PRESETS, useColorTheme } from "../contexts/ColorThemeContext";
import { useConfirm } from "../contexts/ConfirmContext";
import { useSettings } from "../contexts/SettingsContext";
import { useTheme } from "../contexts/ThemeContext";
import { useToast } from "../contexts/ToastContext";
import ClientName from "../ee/msp/client/ClientName";
import { useClientMode } from "../ee/msp/useClientMode";
import { useInWorkspace } from "../ee/msp/workspaces/useInWorkspace";
import { mcpStatusQuery } from "../queries/pageQueries";
import { rateLimitText, retryAfterSeconds } from "../utils/accountLink";
import {
	authAPI,
	discordAPI,
	formatDate,
	isCorsError,
	tfaAPI,
	trustedDevicesAPI,
} from "../utils/api";
import { isRenderableAvatarSrc } from "../utils/avatar";
import { SET_PASSWORD_HASH } from "../utils/backupPassword";
import {
	clearDiscordLinkStarted,
	DISCORD_LINKED_TEXT,
	discordResultText,
} from "../utils/discordLink";
import { emailError } from "../utils/email";
import { ambientColours } from "../utils/glassStyle";
import { humaniseIdentifier } from "../utils/humanise";
import { failedToLoad, fetchError } from "../utils/loadErrors";
import {
	markPortalReauth,
	PORTAL_BUTTON_TEXT,
	PORTAL_LOGIN_URL,
} from "../utils/portalAssertion";
import { usernameAtError } from "../utils/username";

const UI_STYLE_OPTIONS = [
	{
		value: "classic",
		label: "Classic",
		description: "The original PatchMon look",
		icon: PanelsTopLeft,
	},
	{
		value: "glass",
		label: "Glass",
		description: "Frosted panels and gentle motion",
		icon: Layers,
	},
];

const UiStylePreview = ({ variant, isDark, themeConfig }) => {
	if (variant === "glass") {
		const [a, b, c] = ambientColours(themeConfig, isDark).map((colour) =>
			colour.replace(")", ` / ${isDark ? 0.7 : 0.5})`),
		);
		const panel = {
			backgroundColor: isDark
				? "rgba(255, 255, 255, 0.1)"
				: "rgba(255, 255, 255, 0.6)",
			boxShadow: isDark
				? "0 0 0 1px rgba(255, 255, 255, 0.14)"
				: "0 0 0 1px rgba(255, 255, 255, 0.8)",
			borderRadius: 6,
		};
		return (
			<div
				aria-hidden="true"
				className="h-20 rounded-md mb-3 overflow-hidden flex gap-1.5 p-2"
				style={{
					backgroundColor: isDark ? "#0f172a" : "#eef2f7",
					backgroundImage: `radial-gradient(circle at 15% 20%, ${a}, transparent 55%), radial-gradient(circle at 85% 30%, ${b}, transparent 55%), radial-gradient(circle at 50% 100%, ${c}, transparent 60%)`,
				}}
			>
				<div className="w-5" style={panel} />
				<div className="flex-1 flex flex-col gap-1.5">
					<div className="h-1/3" style={panel} />
					<div className="flex-1" style={panel} />
				</div>
			</div>
		);
	}
	const panel = {
		backgroundColor: isDark ? "#1e293b" : "#ffffff",
		borderRadius: 3,
	};
	return (
		<div
			aria-hidden="true"
			className="h-20 rounded-md mb-3 overflow-hidden flex gap-1.5 p-2"
			style={{ backgroundColor: isDark ? "#0f172a" : "#e2e8f0" }}
		>
			<div className="w-5" style={panel} />
			<div className="flex-1 flex flex-col gap-1.5">
				<div className="h-1/3" style={panel} />
				<div className="flex-1" style={panel} />
			</div>
		</div>
	);
};

const Profile = () => {
	const usernameId = useId();
	const emailId = useId();
	const firstNameId = useId();
	const reduceMotionLabelId = useId();
	const themeLabelId = useId();
	const lastNameId = useId();
	const currentPasswordId = useId();
	const newPasswordId = useId();
	const newPasswordHintId = useId();
	const confirmPasswordId = useId();
	const { user, updateProfile, changePassword, refetchUser, logout } =
		useAuth();
	const {
		toggleTheme,
		isDark,
		uiStyle,
		setUiStyle,
		reduceMotion,
		setReduceMotion,
	} = useTheme();
	const { colorTheme, setColorTheme, themeConfig } = useColorTheme();
	const { settings: publicSettings } = useSettings();
	const { success: toastSuccess, error: toastError } = useToast();
	const [searchParams, setSearchParams] = useSearchParams();
	const [activeTab, setActiveTab] = useState(
		() => searchParams.get("tab") || "profile",
	);
	const { hash } = useLocation();
	const passwordHeadingRef = useRef(null);
	useEffect(() => {
		if (hash === SET_PASSWORD_HASH && activeTab === "password") {
			passwordHeadingRef.current?.focus();
		}
	}, [hash, activeTab]);
	const [isLoading, setIsLoading] = useState(false);
	const [message, setMessage] = useState({ type: "", text: "" });
	const [newsletterLoading, setNewsletterLoading] = useState(false);
	const clientMode = useClientMode();
	const { data: mcpStatus, isPending: mcpStatusPending } = useQuery({
		...mcpStatusQuery,
		enabled: !clientMode,
	});
	const mcpConfigured = !clientMode && mcpStatus?.configured === true;

	// Self-hosted only — hidden under SaaS/managed (admin_mode === true)
	const inWorkspace = useInWorkspace();
	const showNewsletterSection =
		!clientMode && !inWorkspace && !publicSettings?.admin_mode;
	const isNewsletterSubscribed = !!user?.newsletter_subscribed;
	const newsletterSubscribedAt = user?.newsletter_subscribed_at;

	const handleNewsletterSubscribe = async () => {
		setNewsletterLoading(true);
		try {
			await authAPI.subscribeNewsletter();
			await refetchUser?.();
			toastSuccess("Subscribed to release & product notifications");
		} catch (err) {
			const apiMessage = err?.response?.data?.error;
			toastError(
				apiMessage || "Could not subscribe right now. Please try again.",
			);
		} finally {
			setNewsletterLoading(false);
		}
	};

	// Check if user is OIDC user
	const isOIDCUser = user?.oidc_sub || user?.oidc_provider;
	const providerManaged = clientMode && !isOIDCUser;
	const accountFieldProps = (id) => ({
		id,
		disabled: isOIDCUser,
		readOnly: providerManaged,
		"aria-describedby": providerManaged ? `${id}-hint` : undefined,
		className: `input pl-10 min-h-[44px] md:min-h-0 ${
			isOIDCUser || providerManaged
				? "bg-secondary-100 dark:bg-transparent text-secondary-500 dark:text-white cursor-not-allowed"
				: ""
		} ${providerManaged ? "!bg-secondary-100 dark:!bg-transparent" : ""}`,
	});
	const providerHint = (id) =>
		providerManaged && (
			<p
				id={`${id}-hint`}
				className="mt-1 text-xs text-secondary-500 dark:text-white"
			>
				Ask your provider to change this.
			</p>
		);
	const settingFirstPassword = user?.can_set_first_password === true;
	const tfaCodeId = useId();
	const [firstPasswordCode, setFirstPasswordCode] = useState("");
	const [needsTfaCode, setNeedsTfaCode] = useState(false);
	const [reauthNeeded, setReauthNeeded] = useState(false);
	const { data: passwordTfaStatus } = useQuery({
		queryKey: ["tfaStatus"],
		queryFn: () => tfaAPI.status().then((res) => res.data),
		enabled: settingFirstPassword,
	});
	const askForTfaCode =
		settingFirstPassword &&
		(passwordTfaStatus?.enabled === true || needsTfaCode);

	const [profileData, setProfileData] = useState({
		username: user?.username || "",
		email: user?.email || "",
		first_name: user?.first_name || "",
		last_name: user?.last_name || "",
	});

	// Update profileData when user data changes
	useEffect(() => {
		if (user) {
			setProfileData({
				username: user.username || "",
				email: user.email || "",
				first_name: user.first_name || "",
				last_name: user.last_name || "",
			});
		}
	}, [user]);

	useEffect(clearDiscordLinkStarted, []);

	const discordResult = searchParams.get("discord_linked");
	const discordResultCode = searchParams.get("error");
	useEffect(() => {
		if (discordResult === null) return;
		const linked = discordResult === "true";
		setMessage({
			type: linked ? "success" : "error",
			text: linked ? DISCORD_LINKED_TEXT : discordResultText(discordResultCode),
		});
		setActiveTab("connections");
		setSearchParams({ tab: "connections" }, { replace: true });
		refetchUser?.();
	}, [discordResult, discordResultCode, setSearchParams, refetchUser]);

	const [passwordData, setPasswordData] = useState({
		currentPassword: "",
		newPassword: "",
		confirmPassword: "",
	});

	const [discordUnlinking, setDiscordUnlinking] = useState(false);

	const [showPasswords, setShowPasswords] = useState({
		current: false,
		new: false,
		confirm: false,
	});

	const handleProfileSubmit = async (e) => {
		e.preventDefault();

		// Prevent submission if user is OIDC user trying to modify OIDC-managed fields
		if (isOIDCUser) {
			setMessage({
				type: "error",
				text: "Username, email, and name fields are managed by your OIDC provider and cannot be modified here.",
			});
			return;
		}

		const atError = usernameAtError(profileData.username, user?.username);
		if (atError) {
			setMessage({ type: "error", text: atError });
			return;
		}
		const mailError = emailError(profileData.email, user?.email);
		if (mailError) {
			setMessage({ type: "error", text: mailError });
			return;
		}

		setIsLoading(true);
		setMessage({ type: "", text: "" });

		try {
			const { first_name, last_name } = profileData;
			const result = await updateProfile(
				clientMode ? { first_name, last_name } : profileData,
			);
			if (result.success) {
				setMessage({ type: "success", text: "Profile updated successfully!" });
			} else {
				if (result.status === 409) {
					setProfileData((prev) => ({ ...prev, email: user?.email || "" }));
				}
				setMessage({
					type: "error",
					text: result.error || "Failed to update profile",
				});
			}
		} catch (error) {
			if (isCorsError(error)) {
				setMessage({
					type: "error",
					text: "CORS_ORIGIN mismatch - please set your URL in your environment variable",
				});
			} else {
				setMessage({ type: "error", text: "Network error occurred" });
			}
		} finally {
			setIsLoading(false);
		}
	};

	const handlePasswordSubmit = async (e) => {
		e.preventDefault();
		setIsLoading(true);
		setMessage({ type: "", text: "" });

		if (passwordData.newPassword !== passwordData.confirmPassword) {
			setMessage({ type: "error", text: "New passwords do not match" });
			setIsLoading(false);
			return;
		}

		try {
			const result = await changePassword(
				settingFirstPassword ? "" : passwordData.currentPassword,
				passwordData.newPassword,
				askForTfaCode ? firstPasswordCode.trim() : undefined,
			);
			if (!result.success && result.code === "reauth_required") {
				setReauthNeeded(true);
				return;
			}
			if (!result.success && result.code === "tfa_required") {
				setNeedsTfaCode(true);
			}
			if (result.success) {
				setReauthNeeded(false);
				setFirstPasswordCode("");
				setMessage({
					type: "success",
					text: settingFirstPassword
						? "Password set. You can now also sign in with your username and password."
						: "Password changed successfully!",
				});
				setPasswordData({
					currentPassword: "",
					newPassword: "",
					confirmPassword: "",
				});
				if (settingFirstPassword) await refetchUser?.();
			} else {
				setMessage({
					type: "error",
					text:
						result.error ||
						(settingFirstPassword
							? "Failed to set password"
							: "Failed to change password"),
				});
			}
		} catch (error) {
			if (isCorsError(error)) {
				setMessage({
					type: "error",
					text: "CORS_ORIGIN mismatch - please set your URL in your environment variable",
				});
			} else {
				setMessage({ type: "error", text: "Network error occurred" });
			}
		} finally {
			setIsLoading(false);
		}
	};

	const handleInputChange = (e) => {
		const { name, value } = e.target;
		if (activeTab === "profile") {
			setProfileData((prev) => ({ ...prev, [name]: value }));
		} else {
			setPasswordData((prev) => ({ ...prev, [name]: value }));
		}
	};

	const togglePasswordVisibility = (field) => {
		setShowPasswords((prev) => ({ ...prev, [field]: !prev[field] }));
	};

	const tabs = [
		{
			id: "profile",
			name: "Profile Information",
			short: "Profile",
			icon: User,
		},
		{
			id: "password",
			name: settingFirstPassword ? "Set a Password" : "Change Password",
			short: "Password",
			icon: Key,
		},
		...(isOIDCUser
			? []
			: [
					{
						id: "tfa",
						name: "Multi-Factor Authentication",
						short: "Multi-factor",
						icon: Smartphone,
					},
				]), // Hide TFA tab for OIDC users
		{
			id: "sessions",
			name: "Active Sessions",
			short: "Sessions",
			icon: Monitor,
		},
		...(isOIDCUser
			? []
			: [
					{
						id: "trusted-devices",
						name: "Trusted Devices",
						short: "Trusted devices",
						icon: ShieldCheck,
					},
				]),
		...(clientMode
			? []
			: [
					{
						id: "connections",
						name: "Connected Accounts",
						short: "Connected accounts",
						icon: Link2,
					},
				]),
		...(mcpConfigured
			? [
					{
						id: "applications",
						name: "Connected applications",
						short: "Connected applications",
						icon: Plug,
					},
				]
			: []),
	];

	const tabIds = tabs.map((t) => t.id).join(",");
	useEffect(() => {
		if (!clientMode && mcpStatusPending && activeTab === "applications") return;
		if (!tabIds.split(",").includes(activeTab)) setActiveTab("profile");
	}, [tabIds, activeTab, mcpStatusPending, clientMode]);

	const handleTabChange = (id) => {
		setActiveTab(id);
		setSearchParams(
			(prev) => {
				const next = new URLSearchParams(prev);
				if (id === "profile") next.delete("tab");
				else next.set("tab", id);
				return next;
			},
			{ replace: true },
		);
	};

	return (
		<div className="space-y-6">
			<PageHeader
				tabs={
					<HeaderTabs
						tabs={tabs.map((t) => ({ id: t.id, label: t.short, icon: t.icon }))}
						active={activeTab}
						onChange={handleTabChange}
						label="Profile sections"
					/>
				}
			/>

			{/* User Info Card */}
			<div className="bg-white dark:bg-secondary-800 shadow rounded-lg p-4 md:p-6">
				<div className="flex items-center space-x-3 md:space-x-4">
					<div className="flex-shrink-0">
						{isRenderableAvatarSrc(user?.avatar_url) ? (
							<img
								src={user.avatar_url}
								alt={user.username}
								className="h-12 w-12 md:h-16 md:w-16 rounded-full object-cover"
							/>
						) : (
							<div className="h-12 w-12 md:h-16 md:w-16 rounded-full bg-primary-100 dark:bg-primary-900 flex items-center justify-center">
								<User className="h-6 w-6 md:h-8 md:w-8 text-primary-600 dark:text-primary-400" />
							</div>
						)}
					</div>
					<div className="flex-1 min-w-0">
						<h3 className="text-base md:text-lg font-medium text-secondary-900 dark:text-white truncate">
							{user?.first_name && user?.last_name
								? `${user.first_name} ${user.last_name}`
								: user?.first_name || user?.username}
						</h3>
						<p className="text-sm text-secondary-600 dark:text-white truncate">
							{user?.email}
						</p>
						<div className="mt-2">
							{clientMode ? (
								<div className="w-fit max-w-full">
									<ClientName />
								</div>
							) : (
								<span
									className={`inline-flex items-center px-2.5 py-0.5 rounded-md text-xs font-medium ${
										user?.role === "superadmin"
											? "bg-amber-100 text-amber-800 dark:bg-amber-900 dark:text-amber-200"
											: user?.role === "admin"
												? "bg-primary-100 text-primary-800 dark:bg-primary-900 dark:text-primary-200"
												: user?.role === "host_manager"
													? "bg-green-100 text-green-800 dark:bg-green-900 dark:text-green-200"
													: user?.role === "readonly"
														? "bg-yellow-100 text-yellow-800 dark:bg-yellow-900 dark:text-yellow-200"
														: "bg-secondary-100 text-secondary-800 dark:bg-secondary-700 dark:text-secondary-200"
									}`}
								>
									<Shield className="h-3 w-3 mr-1" />
									{user?.role === "superadmin"
										? "Super Admin"
										: humaniseIdentifier(user?.role)}
								</span>
							)}
						</div>
					</div>
				</div>
			</div>

			{/* Tabs */}
			<div className="bg-white dark:bg-secondary-800 shadow rounded-lg">
				<div className="p-4 md:p-6">
					{/* Success/Error Message */}
					{message.text && (
						<div
							role={message.type === "error" ? "alert" : "status"}
							className={`mb-6 rounded-md p-4 ${
								message.type === "success"
									? "bg-green-50 dark:bg-green-900 border border-green-200 dark:border-green-700"
									: "bg-red-50 dark:bg-red-900 border border-red-200 dark:border-red-700"
							}`}
						>
							<div className="flex">
								{message.type === "success" ? (
									<CheckCircle className="h-5 w-5 text-green-400 dark:text-green-300" />
								) : (
									<AlertCircle className="h-5 w-5 text-red-400 dark:text-red-300" />
								)}
								<div className="ml-3">
									<p
										className={`text-sm font-medium ${
											message.type === "success"
												? "text-green-800 dark:text-green-200"
												: "text-red-800 dark:text-red-200"
										}`}
									>
										{message.text}
									</p>
								</div>
							</div>
						</div>
					)}

					{/* Profile Information Tab */}
					{activeTab === "profile" && (
						<div className="space-y-6">
							<form onSubmit={handleProfileSubmit} className="space-y-6">
								<div>
									<h3 className="text-lg font-medium text-secondary-900 dark:text-white mb-4">
										Profile Information
									</h3>
									<div className="grid max-w-2xl grid-cols-1 gap-4 sm:grid-cols-2">
										<div>
											<label
												htmlFor={usernameId}
												className="block text-sm font-medium text-secondary-700 dark:text-secondary-200"
											>
												Username
												{isOIDCUser && (
													<span className="ml-2 text-xs text-secondary-500 dark:text-white italic">
														(Managed by OIDC provider)
													</span>
												)}
											</label>
											<div className="mt-1 relative">
												<input
													type="text"
													name="username"
													value={profileData.username}
													onChange={handleInputChange}
													{...accountFieldProps(usernameId)}
													required
												/>
												<User className="absolute left-3 top-1/2 transform -translate-y-1/2 h-4 w-4 text-secondary-400 dark:text-white" />
											</div>
											{providerHint(usernameId)}
										</div>

										<div>
											<label
												htmlFor={emailId}
												className="block text-sm font-medium text-secondary-700 dark:text-secondary-200"
											>
												Email Address
												{isOIDCUser && (
													<span className="ml-2 text-xs text-secondary-500 dark:text-white italic">
														(Managed by OIDC provider)
													</span>
												)}
											</label>
											<div className="mt-1 relative">
												<input
													type="email"
													name="email"
													value={profileData.email}
													onChange={handleInputChange}
													{...accountFieldProps(emailId)}
													required
												/>
												<Mail className="absolute left-3 top-1/2 transform -translate-y-1/2 h-4 w-4 text-secondary-400 dark:text-white" />
											</div>
											{providerHint(emailId)}
										</div>

										<div>
											<label
												htmlFor={firstNameId}
												className="block text-sm font-medium text-secondary-700 dark:text-secondary-200"
											>
												First Name
												{isOIDCUser && (
													<span className="ml-2 text-xs text-secondary-500 dark:text-white italic">
														(Managed by OIDC provider)
													</span>
												)}
											</label>
											<div className="mt-1">
												<input
													type="text"
													name="first_name"
													id={firstNameId}
													value={profileData.first_name}
													onChange={handleInputChange}
													disabled={isOIDCUser}
													className={`input min-h-[44px] md:min-h-0 ${
														isOIDCUser
															? "bg-secondary-100 dark:bg-transparent text-secondary-500 dark:text-white cursor-not-allowed"
															: ""
													}`}
												/>
											</div>
										</div>

										<div>
											<label
												htmlFor={lastNameId}
												className="block text-sm font-medium text-secondary-700 dark:text-secondary-200"
											>
												Last Name
												{isOIDCUser && (
													<span className="ml-2 text-xs text-secondary-500 dark:text-white italic">
														(Managed by OIDC provider)
													</span>
												)}
											</label>
											<div className="mt-1">
												<input
													type="text"
													name="last_name"
													id={lastNameId}
													value={profileData.last_name}
													onChange={handleInputChange}
													disabled={isOIDCUser}
													className={`input min-h-[44px] md:min-h-0 ${
														isOIDCUser
															? "bg-secondary-100 dark:bg-transparent text-secondary-500 dark:text-white cursor-not-allowed"
															: ""
													}`}
												/>
											</div>
										</div>
									</div>
								</div>

								{/* Theme Settings */}
								<div className="border-t border-secondary-200 dark:border-secondary-600 pt-4 md:pt-6">
									<h4 className="text-sm font-medium text-secondary-700 dark:text-secondary-200 mb-3">
										Appearance
									</h4>
									<div className="max-w-md">
										<div className="flex items-center justify-between gap-3">
											<div className="flex items-center space-x-2 md:space-x-3 flex-1 min-w-0">
												<div className="flex-shrink-0">
													{isDark ? (
														<Moon className="h-5 w-5 text-secondary-600 dark:text-white" />
													) : (
														<Sun className="h-5 w-5 text-secondary-600 dark:text-white" />
													)}
												</div>
												<div className="min-w-0">
													<p
														id={themeLabelId}
														className="text-sm font-medium text-secondary-900 dark:text-white truncate"
													>
														{isDark ? "Dark Mode" : "Light Mode"}
													</p>
													<p className="text-xs text-secondary-500 dark:text-white truncate">
														{isDark
															? "Switch to light mode"
															: "Switch to dark mode"}
													</p>
												</div>
											</div>
											<Toggle
												checked={isDark}
												onChange={toggleTheme}
												ariaLabelledby={themeLabelId}
											/>
										</div>
									</div>

									<div className="mt-4 md:mt-6 pt-4 md:pt-6 border-t border-secondary-200 dark:border-secondary-600">
										<h4 className="text-sm font-medium text-secondary-900 dark:text-white mb-2">
											Interface style
										</h4>
										<p className="text-xs text-secondary-500 dark:text-white mb-4">
											Choose how panels, navigation and motion look across the
											application
										</p>
										<div className="grid grid-cols-2 gap-3 md:gap-4 max-w-md">
											{UI_STYLE_OPTIONS.map((option) => {
												const isSelected = uiStyle === option.value;
												return (
													<button
														key={option.value}
														type="button"
														onClick={() => setUiStyle(option.value)}
														aria-pressed={isSelected}
														className={`relative p-3 md:p-4 rounded-lg border-2 text-left transition-all min-h-[44px] cursor-pointer focus:outline-none focus-visible:ring-2 focus-visible:ring-primary-500 ${
															isSelected
																? "border-primary-500 ring-2 ring-primary-200 dark:ring-primary-800"
																: "border-secondary-200 dark:border-secondary-600 hover:border-primary-300"
														}`}
													>
														<UiStylePreview
															variant={option.value}
															isDark={isDark}
															themeConfig={themeConfig}
														/>
														<div className="flex items-center gap-2 text-sm font-medium text-secondary-900 dark:text-white">
															<option.icon className="h-4 w-4 flex-shrink-0" />
															{option.label}
														</div>
														<p className="mt-1 text-xs text-secondary-500 dark:text-white/80">
															{option.description}
														</p>
														{isSelected && (
															<div className="absolute top-2 right-2 bg-primary-500 text-white rounded-full p-1">
																<CheckCircle className="w-4 h-4" />
															</div>
														)}
													</button>
												);
											})}
										</div>

										{uiStyle === "glass" && (
											<div className="max-w-md mt-4 md:mt-6">
												<div className="flex items-center justify-between gap-3 min-h-[44px]">
													<div className="flex items-center space-x-2 md:space-x-3 flex-1 min-w-0">
														<div className="flex-shrink-0">
															<Wind className="h-5 w-5 text-secondary-600 dark:text-white" />
														</div>
														<div className="min-w-0">
															<p
																id={reduceMotionLabelId}
																className="text-sm font-medium text-secondary-900 dark:text-white"
															>
																Reduce motion
															</p>
															<p className="text-xs text-secondary-500 dark:text-white">
																Turn off animations
															</p>
														</div>
													</div>
													<Toggle
														checked={reduceMotion}
														onChange={setReduceMotion}
														ariaLabelledby={reduceMotionLabelId}
													/>
												</div>
											</div>
										)}
									</div>

									{/* Color Theme Settings */}
									<div className="mt-4 md:mt-6 pt-4 md:pt-6 border-t border-secondary-200 dark:border-secondary-600">
										<h4 className="text-sm font-medium text-secondary-900 dark:text-white mb-2">
											Color Theme
										</h4>
										<p className="text-xs text-secondary-500 dark:text-white mb-4">
											Choose your preferred color scheme for the application
										</p>

										<div className="grid grid-cols-2 md:grid-cols-3 gap-3 md:gap-4">
											{Object.entries(THEME_PRESETS).map(
												([themeKey, theme]) => {
													const isSelected = colorTheme === themeKey;
													const gradientColors = theme.login.xColors;

													return (
														<button
															key={themeKey}
															type="button"
															onClick={() => setColorTheme(themeKey)}
															className={`relative p-4 rounded-lg border-2 transition-all ${
																isSelected
																	? "border-primary-500 ring-2 ring-primary-200 dark:ring-primary-800"
																	: "border-secondary-200 dark:border-secondary-600 hover:border-primary-300"
															} cursor-pointer`}
														>
															{/* Theme Preview */}
															<div
																className="h-20 rounded-md mb-3 overflow-hidden"
																style={{
																	background: `linear-gradient(135deg, ${gradientColors.join(", ")})`,
																}}
															/>

															{/* Theme Name */}
															<div className="text-sm font-medium text-secondary-900 dark:text-white mb-1">
																{theme.name}
															</div>

															{/* Selected Indicator */}
															{isSelected && (
																<div className="absolute top-2 right-2 bg-primary-500 text-white rounded-full p-1">
																	<svg
																		className="w-4 h-4"
																		fill="currentColor"
																		viewBox="0 0 20 20"
																		aria-label="Selected theme"
																	>
																		<title>Selected</title>
																		<path
																			fillRule="evenodd"
																			d="M16.707 5.293a1 1 0 010 1.414l-8 8a1 1 0 01-1.414 0l-4-4a1 1 0 011.414-1.414L8 12.586l7.293-7.293a1 1 0 011.414 0z"
																			clipRule="evenodd"
																		/>
																	</svg>
																</div>
															)}
														</button>
													);
												},
											)}
										</div>
									</div>
								</div>

								<div className="flex justify-start">
									<button
										type="submit"
										disabled={isLoading || isOIDCUser}
										className="btn-primary w-full sm:w-auto min-h-[44px] md:min-h-0 disabled:opacity-50 disabled:cursor-not-allowed"
									>
										<Save className="h-4 w-4 mr-2" />
										{isLoading ? "Saving..." : "Save Changes"}
									</button>
								</div>
								{isOIDCUser && (
									<div className="mt-4 rounded-md p-4 bg-blue-50 dark:bg-blue-900 border border-blue-200 dark:border-blue-700">
										<div className="flex">
											<AlertCircle className="h-5 w-5 text-blue-400 dark:text-blue-300" />
											<div className="ml-3">
												<p className="text-sm font-medium text-blue-800 dark:text-blue-200">
													Profile information is managed by your OIDC provider.
													To update your username, email, or name, please
													contact your administrator or update your information
													in the OIDC provider.
												</p>
											</div>
										</div>
									</div>
								)}
							</form>

							{/* Email notifications (self-hosted only) */}
							{showNewsletterSection && (
								<div className="card p-4 sm:p-6">
									<div className="flex items-start gap-3 mb-4">
										<Bell className="h-5 w-5 text-primary-600 dark:text-primary-400 flex-shrink-0 mt-0.5" />
										<div>
											<h3 className="text-lg font-medium text-secondary-900 dark:text-white">
												Email notifications
											</h3>
											<p className="text-sm text-secondary-600 dark:text-white mt-1">
												Stay informed about new releases and product updates.
											</p>
										</div>
									</div>

									<div className="flex flex-col sm:flex-row sm:items-center sm:justify-between gap-3 pt-4 border-t border-secondary-200 dark:border-secondary-600">
										<div className="flex items-center gap-3 flex-wrap">
											{isNewsletterSubscribed ? (
												<span className="inline-flex items-center px-2 py-0.5 rounded text-xs font-medium bg-green-100 text-green-800 dark:bg-green-900 dark:text-green-200">
													Subscribed
												</span>
											) : (
												<span className="inline-flex items-center px-2 py-0.5 rounded text-xs font-medium bg-secondary-100 text-secondary-800 dark:bg-secondary-700 dark:text-secondary-200">
													Not subscribed
												</span>
											)}
											{isNewsletterSubscribed && newsletterSubscribedAt && (
												<span className="text-xs text-secondary-500 dark:text-white">
													since {formatDate(newsletterSubscribedAt)}
												</span>
											)}
										</div>
										{isNewsletterSubscribed ? (
											<span className="text-xs text-secondary-600 dark:text-secondary-300 sm:text-right">
												To unsubscribe, email{" "}
												<a
													href="mailto:support@patchmon.net"
													className="text-primary-600 dark:text-primary-400 hover:underline"
												>
													support@patchmon.net
												</a>
											</span>
										) : (
											<button
												type="button"
												onClick={handleNewsletterSubscribe}
												disabled={newsletterLoading}
												className="btn-primary inline-flex items-center justify-center gap-2 min-h-[44px] disabled:opacity-50 disabled:cursor-not-allowed w-full sm:w-auto"
											>
												{newsletterLoading ? (
													<>
														<RefreshCw className="h-4 w-4 animate-spin" />
														Subscribing...
													</>
												) : (
													"Subscribe"
												)}
											</button>
										)}
									</div>
								</div>
							)}
						</div>
					)}

					{/* Change Password Tab */}
					{activeTab === "password" && (
						<form onSubmit={handlePasswordSubmit} className="space-y-6">
							<div>
								<h3
									ref={passwordHeadingRef}
									tabIndex={-1}
									className="scroll-mt-32 text-lg font-medium text-secondary-900 dark:text-white mb-4 focus:outline-none"
								>
									{settingFirstPassword ? "Set a Password" : "Change Password"}
								</h3>
								{settingFirstPassword && (
									<p className="-mt-2 mb-4 max-w-2xl text-sm text-secondary-600 dark:text-secondary-300">
										Your account has no PatchMon password yet. Set one so you
										can also sign in with your username and password. Setting it
										signs you out on your other devices and removes your
										remembered devices
										{clientMode
											? "."
											: ", AI assistant connections and calendar feeds."}
										{(isOIDCUser || user?.discord_id) &&
											" It keeps working if your sign-in provider removes your access. To end it, deactivate the account in PatchMon."}
									</p>
								)}
								<div className="max-w-md space-y-4">
									{!settingFirstPassword && (
										<div>
											<label
												htmlFor={currentPasswordId}
												className="block text-sm font-medium text-secondary-700 dark:text-secondary-200"
											>
												Current Password
											</label>
											<div className="mt-1 relative">
												<input
													type={showPasswords.current ? "text" : "password"}
													name="currentPassword"
													id={currentPasswordId}
													value={passwordData.currentPassword}
													onChange={handleInputChange}
													className="input pl-10 pr-10 min-h-[44px] md:min-h-0"
													required
												/>
												<Key className="absolute left-3 top-1/2 transform -translate-y-1/2 h-4 w-4 text-secondary-400 dark:text-white" />
												<button
													type="button"
													onClick={() => togglePasswordVisibility("current")}
													aria-label={
														showPasswords.current
															? "Hide password"
															: "Show password"
													}
													className="absolute inset-y-0 right-0 flex items-center px-3 text-secondary-400 dark:text-white hover:text-secondary-600 dark:hover:text-secondary-300"
												>
													{showPasswords.current ? (
														<EyeOff className="h-4 w-4" />
													) : (
														<Eye className="h-4 w-4" />
													)}
												</button>
											</div>
										</div>
									)}

									<div>
										<label
											htmlFor={newPasswordId}
											className="block text-sm font-medium text-secondary-700 dark:text-secondary-200"
										>
											New Password
										</label>
										<div className="mt-1 relative">
											<input
												type={showPasswords.new ? "text" : "password"}
												name="newPassword"
												id={newPasswordId}
												value={passwordData.newPassword}
												onChange={handleInputChange}
												aria-describedby={newPasswordHintId}
												className="input pl-10 pr-10 min-h-[44px] md:min-h-0"
												required
											/>
											<Key className="absolute left-3 top-1/2 transform -translate-y-1/2 h-4 w-4 text-secondary-400 dark:text-white" />
											<button
												type="button"
												onClick={() => togglePasswordVisibility("new")}
												aria-label={
													showPasswords.new ? "Hide password" : "Show password"
												}
												className="absolute inset-y-0 right-0 flex items-center px-3 text-secondary-400 dark:text-white hover:text-secondary-600 dark:hover:text-secondary-300"
											>
												{showPasswords.new ? (
													<EyeOff className="h-4 w-4" />
												) : (
													<Eye className="h-4 w-4" />
												)}
											</button>
										</div>
										<p
											id={newPasswordHintId}
											className="mt-1 text-xs text-secondary-500 dark:text-secondary-300"
										>
											At least 8 characters, with an uppercase letter, a
											lowercase letter, a number and a special character.
										</p>
									</div>

									<div>
										<label
											htmlFor={confirmPasswordId}
											className="block text-sm font-medium text-secondary-700 dark:text-secondary-200"
										>
											Confirm New Password
										</label>
										<div className="mt-1 relative">
											<input
												type={showPasswords.confirm ? "text" : "password"}
												name="confirmPassword"
												id={confirmPasswordId}
												value={passwordData.confirmPassword}
												onChange={handleInputChange}
												className="input pl-10 pr-10 min-h-[44px] md:min-h-0"
												required
											/>
											<Key className="absolute left-3 top-1/2 transform -translate-y-1/2 h-4 w-4 text-secondary-400 dark:text-white" />
											<button
												type="button"
												onClick={() => togglePasswordVisibility("confirm")}
												aria-label={
													showPasswords.confirm
														? "Hide password"
														: "Show password"
												}
												className="absolute inset-y-0 right-0 flex items-center px-3 text-secondary-400 dark:text-white hover:text-secondary-600 dark:hover:text-secondary-300"
											>
												{showPasswords.confirm ? (
													<EyeOff className="h-4 w-4" />
												) : (
													<Eye className="h-4 w-4" />
												)}
											</button>
										</div>
									</div>

									{askForTfaCode && (
										<div>
											<label
												htmlFor={tfaCodeId}
												className="block text-sm font-medium text-secondary-700 dark:text-secondary-200"
											>
												Authenticator code
											</label>
											<input
												id={tfaCodeId}
												type="text"
												autoComplete="one-time-code"
												maxLength={6}
												value={firstPasswordCode}
												onChange={(e) => setFirstPasswordCode(e.target.value)}
												className="input mt-1 w-40 min-h-[44px] md:min-h-0"
												required
											/>
											<p className="mt-1 text-xs text-secondary-500 dark:text-white">
												Six characters from your authenticator app, or a backup
												code.
											</p>
										</div>
									)}
								</div>
							</div>

							{settingFirstPassword && reauthNeeded && (
								<div
									role="alert"
									className="p-4 rounded-md bg-warning-50 dark:bg-warning-900/20 border border-warning-200 dark:border-warning-800"
								>
									<p className="text-sm text-warning-800 dark:text-warning-200">
										For your security, sign in again before you set a password.
										You come back to this page afterwards.
									</p>
									{isOIDCUser || user?.discord_id ? (
										<button
											type="button"
											onClick={async () => {
												await logout();
												markPortalReauth(user.id);
											}}
											className="btn-outline mt-3 min-h-[44px] md:min-h-0"
										>
											Sign in again
										</button>
									) : (
										<button
											type="button"
											onClick={() => {
												markPortalReauth(user.id);
												window.location.href = PORTAL_LOGIN_URL;
											}}
											className="btn-outline mt-3 gap-2 min-h-[44px] md:min-h-0"
										>
											<img
												src="/assets/logo_square_default.svg"
												alt=""
												className="h-5 w-5"
											/>
											{PORTAL_BUTTON_TEXT}
										</button>
									)}
								</div>
							)}

							<div className="flex justify-start">
								<button
									type="submit"
									disabled={isLoading}
									className="btn-primary w-full sm:w-auto min-h-[44px] md:min-h-0 disabled:opacity-50 disabled:cursor-not-allowed"
								>
									<Key className="h-4 w-4 mr-2" />
									{settingFirstPassword
										? isLoading
											? "Setting..."
											: "Set Password"
										: isLoading
											? "Changing..."
											: "Change Password"}
								</button>
							</div>
						</form>
					)}

					{/* Multi-Factor Authentication Tab */}
					{activeTab === "tfa" && <TfaTab />}

					{/* Sessions Tab */}
					{activeTab === "sessions" && <SessionsTab />}

					{/* Trusted Devices Tab */}
					{activeTab === "trusted-devices" && <TrustedDevicesTab />}

					{activeTab === "applications" && mcpConfigured && (
						<MyMcpConnections />
					)}

					{/* Connected Accounts Tab */}
					{activeTab === "connections" && !clientMode && (
						<div className="space-y-6">
							<div>
								<h3 className="text-lg font-medium text-secondary-900 dark:text-white mb-1">
									Connected Accounts
								</h3>
								<p className="text-sm text-secondary-500 dark:text-white">
									Manage your linked external accounts
								</p>
							</div>

							{/* Discord Connection */}
							<div className="border border-secondary-200 dark:border-secondary-700 rounded-lg p-4">
								<div className="flex items-center justify-between">
									<div className="flex items-center gap-3">
										<div
											className="p-2 rounded-lg"
											style={{ backgroundColor: "#5865F2" }}
										>
											<DiscordIcon className="h-5 w-5 text-white" />
										</div>
										<div>
											<h4 className="font-medium text-secondary-900 dark:text-white">
												Discord
											</h4>
											{user?.discord_id ? (
												<p className="text-sm text-secondary-500 dark:text-white">
													{user.discord_username || `ID: ${user.discord_id}`}
												</p>
											) : (
												<p className="text-sm text-secondary-500 dark:text-white">
													Not connected
												</p>
											)}
										</div>
									</div>
									<div>
										{user?.discord_id ? (
											<button
												type="button"
												onClick={async () => {
													if (!user?.has_password && !user?.oidc_sub) {
														setMessage({
															type: "error",
															text: "Cannot unlink Discord - you need at least one login method. Set a password first.",
														});
														return;
													}
													setDiscordUnlinking(true);
													try {
														await discordAPI.unlink();
														setMessage({
															type: "success",
															text: "Discord account unlinked.",
														});
														window.location.reload();
													} catch (err) {
														setMessage({
															type: "error",
															text:
																err.response?.data?.error ||
																"Failed to unlink Discord account.",
														});
													} finally {
														setDiscordUnlinking(false);
													}
												}}
												disabled={
													discordUnlinking ||
													(!user?.has_password && !user?.oidc_sub)
												}
												className="btn-danger gap-1.5 px-3 py-1.5 disabled:opacity-50 disabled:cursor-not-allowed"
												title={
													!user?.has_password && !user?.oidc_sub
														? "Cannot unlink - no other login method available"
														: ""
												}
											>
												{discordUnlinking ? (
													<RefreshCw className="h-4 w-4 animate-spin" />
												) : (
													<Unlink className="h-4 w-4" />
												)}
												Unlink
											</button>
										) : (
											<DiscordLink />
										)}
									</div>
								</div>
							</div>

							{/* OIDC Connection (read-only) */}
							{user?.oidc_sub && (
								<div className="border border-secondary-200 dark:border-secondary-700 rounded-lg p-4">
									<div className="flex items-center justify-between">
										<div className="flex items-center gap-3">
											<div className="p-2 bg-primary-100 dark:bg-primary-900/30 rounded-lg">
												<Shield className="h-5 w-5 text-primary-600 dark:text-primary-400" />
											</div>
											<div>
												<h4 className="font-medium text-secondary-900 dark:text-white">
													SSO / OIDC
												</h4>
												<p className="text-sm text-secondary-500 dark:text-white">
													{user.oidc_provider || "Connected"}
												</p>
											</div>
										</div>
										<span className="inline-flex items-center px-2.5 py-0.5 rounded text-xs font-medium bg-green-100 text-green-800 dark:bg-green-900 dark:text-green-200">
											Active
										</span>
									</div>
								</div>
							)}
						</div>
					)}
				</div>
			</div>
		</div>
	);
};

const limitText = (error) =>
	error.response?.status === 429 && rateLimitText(retryAfterSeconds(error));

// TFA Tab Component
const TfaTab = () => {
	const { user } = useAuth();
	const isOIDCUser = user?.oidc_sub || user?.oidc_provider;
	const verificationTokenId = useId();
	const disablePasswordId = useId();
	const newCodesId = useId();
	const newCodesHelpId = useId();
	const [setupStep, setSetupStep] = useState("status"); // 'status', 'setup', 'verify', 'new-codes', 'backup-codes', 'disable'
	const [verificationToken, setVerificationToken] = useState("");
	const [password, setPassword] = useState("");
	const [newCodesSecret, setNewCodesSecret] = useState("");
	const [backupCodes, setBackupCodes] = useState([]);
	const [message, setMessage] = useState({ type: "", text: "" });
	const queryClient = useQueryClient();

	// Fetch TFA status
	const statusQuery = useQuery({
		queryKey: ["tfaStatus"],
		queryFn: () => tfaAPI.status().then((res) => res.data),
	});
	const { data: tfaStatus, isLoading: statusLoading } = statusQuery;

	// Setup TFA mutation
	const setupMutation = useMutation({
		mutationFn: () => tfaAPI.setup().then((res) => res.data),
		onSuccess: () => {
			setSetupStep("setup");
			setMessage({
				type: "info",
				text: "Scan the QR code with your authenticator app and enter the verification code below.",
			});
		},
		onError: (error) => {
			setMessage({
				type: "error",
				text: error.response?.data?.error || "Failed to setup TFA",
			});
		},
	});

	// Verify setup mutation
	const verifyMutation = useMutation({
		mutationFn: (data) => tfaAPI.verifySetup(data).then((res) => res.data),
		onSuccess: (data) => {
			setBackupCodes(data.backupCodes);
			setSetupStep("backup-codes");
			setMessage({
				type: "success",
				text: "Two-factor authentication has been enabled successfully!",
			});
		},
		onError: (error) => {
			setMessage({
				type: "error",
				text: error.response?.data?.error || "Failed to verify TFA setup",
			});
		},
	});

	// Disable TFA mutation
	const disableMutation = useMutation({
		mutationFn: (data) => tfaAPI.disable(data).then((res) => res.data),
		onSuccess: () => {
			queryClient.invalidateQueries({ queryKey: ["tfaStatus"] });
			setSetupStep("status");
			setMessage({
				type: "success",
				text: "Two-factor authentication has been disabled successfully!",
			});
		},
		onError: (error) => {
			setMessage({
				type: "error",
				text:
					limitText(error) ||
					error.response?.data?.error ||
					"Failed to disable TFA",
			});
		},
	});

	// Regenerate backup codes mutation
	const regenerateBackupCodesMutation = useMutation({
		mutationFn: (data) =>
			tfaAPI.regenerateBackupCodes(data).then((res) => res.data),
		onSettled: () => setNewCodesSecret(""),
		onSuccess: (data) => {
			setBackupCodes(data.backupCodes);
			setSetupStep("backup-codes");
			setMessage({
				type: "success",
				text: "Backup codes have been regenerated successfully!",
			});
		},
		onError: (error) => {
			setMessage({
				type: "error",
				text:
					limitText(error) ||
					error.response?.data?.error ||
					"Failed to regenerate backup codes",
			});
		},
	});

	const handleSetup = () => {
		setupMutation.mutate();
	};

	const handleVerify = (e) => {
		e.preventDefault();
		if (verificationToken.length !== 6) {
			setMessage({
				type: "error",
				text: "Please enter a 6-digit verification code",
			});
			return;
		}
		verifyMutation.mutate({ token: verificationToken });
	};

	const handleDisable = (e) => {
		e.preventDefault();
		if (!password) {
			setMessage({
				type: "error",
				text: "Please enter your password to disable TFA",
			});
			return;
		}
		disableMutation.mutate({ password });
	};

	const newCodesField = user?.has_password ? "password" : "token";

	const askForNewCodes = () => {
		setNewCodesSecret("");
		setMessage({ type: "", text: "" });
		setSetupStep("new-codes");
	};

	const handleRegenerateBackupCodes = (e) => {
		e.preventDefault();
		const value = newCodesSecret.trim();
		if (!value) return;
		regenerateBackupCodesMutation.mutate({ [newCodesField]: value });
	};

	const copyToClipboard = async (text) => {
		try {
			// Try modern clipboard API first
			if (navigator.clipboard && window.isSecureContext) {
				await navigator.clipboard.writeText(text);
				setMessage({ type: "success", text: "Copied to clipboard!" });
				return;
			}

			// Fallback for older browsers or non-secure contexts
			const textArea = document.createElement("textarea");
			textArea.value = text;
			textArea.style.position = "fixed";
			textArea.style.left = "-999999px";
			textArea.style.top = "-999999px";
			document.body.appendChild(textArea);
			textArea.focus();
			textArea.select();

			try {
				const successful = document.execCommand("copy");
				if (successful) {
					setMessage({ type: "success", text: "Copied to clipboard!" });
				} else {
					throw new Error("Copy command failed");
				}
			} catch {
				// If all else fails, show the text in a prompt
				prompt("Copy this text:", text);
				setMessage({
					type: "info",
					text: "Text shown in prompt for manual copying",
				});
			} finally {
				document.body.removeChild(textArea);
			}
		} catch (err) {
			console.error("Failed to copy to clipboard:", err);
			// Show the text in a prompt as last resort
			prompt("Copy this text:", text);
			setMessage({
				type: "info",
				text: "Text shown in prompt for manual copying",
			});
		}
	};

	const downloadBackupCodes = () => {
		const content = `PatchMon Backup Codes\n\n${backupCodes.map((code, index) => `${index + 1}. ${code}`).join("\n")}\n\nKeep these codes safe! Each code can only be used once.`;
		const blob = new Blob([content], { type: "text/plain" });
		const url = URL.createObjectURL(blob);
		const a = document.createElement("a");
		a.href = url;
		a.download = "patchmon-backup-codes.txt";
		document.body.appendChild(a);
		a.click();
		document.body.removeChild(a);
		URL.revokeObjectURL(url);
	};

	if (statusLoading) {
		return (
			<div className="flex items-center justify-center h-64">
				<div className="animate-spin rounded-full h-8 w-8 border-b-2 border-primary-600"></div>
			</div>
		);
	}

	// Show message for OIDC users
	if (isOIDCUser) {
		return (
			<div className="space-y-6">
				<div>
					<h3 className="text-lg font-medium text-secondary-900 dark:text-white mb-4">
						Multi-Factor Authentication
					</h3>
					<div className="rounded-md p-4 bg-blue-50 dark:bg-blue-900 border border-blue-200 dark:border-blue-700">
						<div className="flex">
							<AlertCircle className="h-5 w-5 text-blue-400 dark:text-blue-300" />
							<div className="ml-3">
								<p className="text-sm font-medium text-blue-800 dark:text-blue-200">
									Multi-factor authentication is managed by your OIDC provider.
									Please configure MFA settings in your identity provider.
								</p>
							</div>
						</div>
					</div>
				</div>
			</div>
		);
	}

	return (
		<div className="space-y-6">
			<div>
				<h3 className="text-lg font-medium text-secondary-900 dark:text-white mb-4">
					Multi-Factor Authentication
				</h3>
				<p className="text-sm text-secondary-600 dark:text-white mb-6">
					Add an extra layer of security to your account by enabling two-factor
					authentication.
				</p>
			</div>

			{/* Status Message */}
			{message.text && (
				<div
					className={`rounded-md p-4 ${
						message.type === "success"
							? "bg-green-50 dark:bg-green-900 border border-green-200 dark:border-green-700"
							: message.type === "error"
								? "bg-red-50 dark:bg-red-900 border border-red-200 dark:border-red-700"
								: "bg-blue-50 dark:bg-blue-900 border border-blue-200 dark:border-blue-700"
					}`}
				>
					<div className="flex">
						{message.type === "success" ? (
							<CheckCircle className="h-5 w-5 text-green-400 dark:text-green-300" />
						) : message.type === "error" ? (
							<AlertCircle className="h-5 w-5 text-red-400 dark:text-red-300" />
						) : (
							<AlertCircle className="h-5 w-5 text-blue-400 dark:text-blue-300" />
						)}
						<div className="ml-3">
							<p
								className={`text-sm font-medium ${
									message.type === "success"
										? "text-green-800 dark:text-green-200"
										: message.type === "error"
											? "text-red-800 dark:text-red-200"
											: "text-blue-800 dark:text-blue-200"
								}`}
							>
								{message.text}
							</p>
						</div>
					</div>
				</div>
			)}

			{setupStep === "status" && failedToLoad(statusQuery) && (
				<LoadError
					query={statusQuery}
					what="the state of multi-factor authentication"
				/>
			)}

			{/* TFA Status */}
			{setupStep === "status" && !failedToLoad(statusQuery) && (
				<div className="space-y-4 md:space-y-6">
					<div className="bg-white dark:bg-secondary-800 border border-secondary-200 dark:border-secondary-600 rounded-lg p-4 md:p-6">
						<div className="flex flex-col sm:flex-row sm:items-center sm:justify-between gap-4">
							<div className="flex items-center space-x-3 flex-1 min-w-0">
								<div
									className={`p-2 rounded-full flex-shrink-0 ${tfaStatus?.enabled ? "bg-green-100 dark:bg-green-900" : "bg-secondary-100 dark:bg-secondary-700"}`}
								>
									<Smartphone
										className={`h-5 w-5 md:h-6 md:w-6 ${tfaStatus?.enabled ? "text-green-600 dark:text-green-400" : "text-secondary-600 dark:text-white"}`}
									/>
								</div>
								<div className="min-w-0">
									<h4 className="text-base md:text-lg font-medium text-secondary-900 dark:text-white">
										{tfaStatus?.enabled
											? "Two-Factor Authentication Enabled"
											: "Two-Factor Authentication Disabled"}
									</h4>
									<p className="text-sm text-secondary-600 dark:text-white">
										{tfaStatus?.enabled
											? "Your account is protected with two-factor authentication."
											: "Add an extra layer of security to your account."}
									</p>
								</div>
							</div>
							<div className="flex-shrink-0">
								{tfaStatus?.enabled ? (
									<button
										type="button"
										onClick={() => setSetupStep("disable")}
										className="btn-outline text-danger-600 border-danger-300 hover:bg-danger-50 w-full sm:w-auto"
									>
										<Trash2 className="h-4 w-4 mr-2" />
										Disable TFA
									</button>
								) : (
									<button
										type="button"
										onClick={handleSetup}
										disabled={setupMutation.isPending}
										className="btn-primary w-full sm:w-auto"
									>
										<Smartphone className="h-4 w-4 mr-2" />
										{setupMutation.isPending ? "Setting up..." : "Enable TFA"}
									</button>
								)}
							</div>
						</div>
					</div>

					{tfaStatus?.enabled && (
						<div className="bg-white dark:bg-secondary-800 border border-secondary-200 dark:border-secondary-600 rounded-lg p-4 md:p-6">
							<h4 className="text-base md:text-lg font-medium text-secondary-900 dark:text-white mb-3 md:mb-4">
								Backup Codes
							</h4>
							<p className="text-sm text-secondary-600 dark:text-white mb-4">
								Use these backup codes to access your account if you lose your
								authenticator device.
							</p>
							<button
								type="button"
								onClick={askForNewCodes}
								className="btn-outline w-full sm:w-auto"
							>
								<RefreshCw className="h-4 w-4 mr-2" />
								Regenerate Codes
							</button>
						</div>
					)}
				</div>
			)}

			{/* TFA Setup */}
			{setupStep === "setup" && setupMutation.data && (
				<div className="space-y-4 md:space-y-6">
					<div className="bg-white dark:bg-secondary-800 border border-secondary-200 dark:border-secondary-600 rounded-lg p-4 md:p-6">
						<h4 className="text-base md:text-lg font-medium text-secondary-900 dark:text-white mb-4">
							Setup Two-Factor Authentication
						</h4>
						<div className="space-y-4">
							<div className="text-center">
								<img
									src={setupMutation.data.qrCode}
									alt="QR Code"
									className="mx-auto h-40 w-40 md:h-48 md:w-48 border border-secondary-200 dark:border-secondary-600 rounded-lg"
								/>
								<p className="text-sm text-secondary-600 dark:text-white mt-2">
									Scan this QR code with your authenticator app
								</p>
							</div>

							<div className="bg-secondary-50 dark:bg-secondary-700 p-3 md:p-4 rounded-lg">
								<p className="text-sm font-medium text-secondary-900 dark:text-white mb-2">
									Manual Entry Key:
								</p>
								<div className="flex items-center gap-2">
									<code className="flex-1 bg-white dark:bg-secondary-800 px-2 md:px-3 py-2 rounded border text-xs md:text-sm font-mono break-all">
										{setupMutation.data.manualEntryKey}
									</code>
									<button
										type="button"
										onClick={() =>
											copyToClipboard(setupMutation.data.manualEntryKey)
										}
										className="p-2 text-secondary-400 hover:text-secondary-600 dark:hover:text-secondary-300 flex-shrink-0"
										title="Copy to clipboard"
									>
										<Copy className="h-4 w-4" />
									</button>
								</div>
							</div>

							<div className="text-center">
								<button
									type="button"
									onClick={() => setSetupStep("verify")}
									className="btn-primary w-full sm:w-auto"
								>
									Continue to Verification
								</button>
							</div>
						</div>
					</div>
				</div>
			)}

			{/* TFA Verification */}
			{setupStep === "verify" && (
				<div className="space-y-4 md:space-y-6">
					<div className="bg-white dark:bg-secondary-800 border border-secondary-200 dark:border-secondary-600 rounded-lg p-4 md:p-6">
						<h4 className="text-base md:text-lg font-medium text-secondary-900 dark:text-white mb-4">
							Verify Setup
						</h4>
						<p className="text-sm text-secondary-600 dark:text-white mb-4">
							Enter the 6-digit code from your authenticator app to complete the
							setup.
						</p>
						<form onSubmit={handleVerify} className="space-y-4">
							<div>
								<label
									htmlFor={verificationTokenId}
									className="block text-sm font-medium text-secondary-700 dark:text-secondary-200 mb-1"
								>
									Verification Code
								</label>
								<input
									id={verificationTokenId}
									type="text"
									value={verificationToken}
									onChange={(e) =>
										setVerificationToken(
											e.target.value.replace(/\D/g, "").slice(0, 6),
										)
									}
									placeholder="000000"
									className="input w-40 min-h-[44px] md:min-h-0 text-center font-mono tracking-widest"
									maxLength="6"
									required
								/>
							</div>
							<div className="flex flex-col sm:flex-row gap-3">
								<button
									type="submit"
									disabled={
										verifyMutation.isPending || verificationToken.length !== 6
									}
									className="btn-primary w-full sm:w-auto"
								>
									{verifyMutation.isPending
										? "Verifying..."
										: "Verify & Enable"}
								</button>
								<button
									type="button"
									onClick={() => setSetupStep("status")}
									className="btn-outline w-full sm:w-auto"
								>
									Cancel
								</button>
							</div>
						</form>
					</div>
				</div>
			)}

			{setupStep === "new-codes" && (
				<div className="bg-white dark:bg-secondary-800 border border-secondary-200 dark:border-secondary-600 rounded-lg p-4 md:p-6">
					<h4 className="text-base md:text-lg font-medium text-secondary-900 dark:text-white mb-4">
						Regenerate Backup Codes
					</h4>
					<p className="text-sm text-secondary-600 dark:text-white mb-4">
						{newCodesField === "password"
							? "Enter your password to get new backup codes."
							: "Enter a code from your authenticator app to get new backup codes."}{" "}
						Your current backup codes stop working.
					</p>
					<form onSubmit={handleRegenerateBackupCodes} className="space-y-4">
						<div>
							<label
								htmlFor={newCodesId}
								className="block text-sm font-medium text-secondary-700 dark:text-secondary-200 mb-1"
							>
								{newCodesField === "password"
									? "Current Password"
									: "Authenticator code"}
							</label>
							<input
								key={newCodesField}
								id={newCodesId}
								{...(newCodesField === "password"
									? { type: "password", autoComplete: "current-password" }
									: {
											type: "text",
											autoComplete: "one-time-code",
											maxLength: 6,
											"aria-describedby": newCodesHelpId,
										})}
								value={newCodesSecret}
								onChange={(e) => setNewCodesSecret(e.target.value)}
								className={`input min-h-[44px] md:min-h-0 ${
									newCodesField === "password"
										? "max-w-md"
										: "w-40 text-center font-mono tracking-widest"
								}`}
								required
							/>
							{newCodesField === "token" && (
								<p
									id={newCodesHelpId}
									className="mt-1 text-xs text-secondary-500 dark:text-secondary-400"
								>
									Six characters from your authenticator app, or a backup code.
								</p>
							)}
						</div>
						<div className="flex flex-col sm:flex-row gap-3">
							<button
								type="submit"
								disabled={
									regenerateBackupCodesMutation.isPending ||
									!newCodesSecret.trim()
								}
								className="btn-primary w-full sm:w-auto"
							>
								{regenerateBackupCodesMutation.isPending
									? "Regenerating..."
									: "Regenerate Codes"}
							</button>
							<button
								type="button"
								onClick={() => setSetupStep("status")}
								className="btn-outline w-full sm:w-auto"
							>
								Cancel
							</button>
						</div>
					</form>
				</div>
			)}

			{/* Backup Codes */}
			{setupStep === "backup-codes" && backupCodes.length > 0 && (
				<div className="space-y-4 md:space-y-6">
					<div className="bg-white dark:bg-secondary-800 border border-secondary-200 dark:border-secondary-600 rounded-lg p-4 md:p-6">
						<h4 className="text-base md:text-lg font-medium text-secondary-900 dark:text-white mb-4">
							Backup Codes
						</h4>
						<p className="text-sm text-secondary-600 dark:text-white mb-4">
							Save these backup codes in a safe place. Each code can only be
							used once.
						</p>
						<div className="bg-secondary-50 dark:bg-secondary-700 p-3 md:p-4 rounded-lg mb-4">
							<div className="grid grid-cols-1 sm:grid-cols-2 gap-2 font-mono text-xs md:text-sm">
								{backupCodes.map((code, index) => (
									<div
										key={code}
										className="flex items-center justify-between py-1"
									>
										<span className="text-secondary-600 dark:text-white">
											{index + 1}.
										</span>
										<span className="text-secondary-900 dark:text-white break-all ml-2">
											{code}
										</span>
									</div>
								))}
							</div>
						</div>
						<div className="flex flex-col sm:flex-row gap-3">
							<button
								type="button"
								onClick={downloadBackupCodes}
								className="btn-outline w-full sm:w-auto"
							>
								<Download className="h-4 w-4 mr-2" />
								Download Codes
							</button>
							<button
								type="button"
								onClick={() => {
									setSetupStep("status");
									queryClient.invalidateQueries({ queryKey: ["tfaStatus"] });
								}}
								className="btn-primary w-full sm:w-auto"
							>
								Done
							</button>
						</div>
					</div>
				</div>
			)}

			{/* Disable TFA */}
			{setupStep === "disable" && (
				<div className="space-y-4 md:space-y-6">
					<div className="bg-white dark:bg-secondary-800 border border-secondary-200 dark:border-secondary-600 rounded-lg p-4 md:p-6">
						<h4 className="text-base md:text-lg font-medium text-secondary-900 dark:text-white mb-4">
							Disable Two-Factor Authentication
						</h4>
						<p className="text-sm text-secondary-600 dark:text-white mb-4">
							Enter your password to disable two-factor authentication.
						</p>
						<form onSubmit={handleDisable} className="space-y-4">
							<div>
								<label
									htmlFor={disablePasswordId}
									className="block text-sm font-medium text-secondary-700 dark:text-secondary-200 mb-1"
								>
									Password
								</label>
								<input
									id={disablePasswordId}
									type="password"
									value={password}
									onChange={(e) => setPassword(e.target.value)}
									className="input max-w-md min-h-[44px] md:min-h-0"
									required
								/>
							</div>
							<div className="flex flex-col sm:flex-row gap-3">
								<button
									type="submit"
									disabled={disableMutation.isPending || !password}
									className="btn-danger w-full sm:w-auto"
								>
									{disableMutation.isPending ? "Disabling..." : "Disable TFA"}
								</button>
								<button
									type="button"
									onClick={() => setSetupStep("status")}
									className="btn-outline w-full sm:w-auto"
								>
									Cancel
								</button>
							</div>
						</form>
					</div>
				</div>
			)}
		</div>
	);
};

// Sessions Tab Component
const SessionsTab = () => {
	const confirm = useConfirm();
	const [message, setMessage] = useState({ type: "", text: "" });

	// Fetch user sessions
	const sessionsQuery = useQuery({
		queryKey: ["user-sessions"],
		queryFn: async () => {
			const response = await fetch("/api/v1/auth/sessions", {
				credentials: "include",
			});
			if (!response.ok) throw await fetchError(response);
			return response.json();
		},
	});
	const {
		data: sessionsData,
		isLoading: sessionsLoading,
		refetch,
	} = sessionsQuery;

	// Revoke individual session mutation
	const revokeSessionMutation = useMutation({
		mutationFn: async (sessionId) => {
			const response = await fetch(`/api/v1/auth/sessions/${sessionId}`, {
				method: "DELETE",
				credentials: "include",
			});
			if (!response.ok) throw new Error("Failed to revoke session");
			return response.json();
		},
		onSuccess: () => {
			setMessage({ type: "success", text: "Session revoked successfully" });
			refetch();
		},
		onError: (error) => {
			setMessage({ type: "error", text: error.message });
		},
	});

	// Revoke all sessions mutation
	const revokeAllSessionsMutation = useMutation({
		mutationFn: async () => {
			const response = await fetch("/api/v1/auth/sessions", {
				method: "DELETE",
				credentials: "include",
			});
			if (!response.ok) throw new Error("Failed to revoke sessions");
			return response.json();
		},
		onSuccess: () => {
			setMessage({
				type: "success",
				text: "All other sessions revoked successfully",
			});
			refetch();
		},
		onError: (error) => {
			setMessage({ type: "error", text: error.message });
		},
	});

	const formatRelativeTime = (dateString) => {
		const now = new Date();
		const date = new Date(dateString);
		const diff = now - date;
		const minutes = Math.floor(diff / 60000);
		const hours = Math.floor(diff / 3600000);
		const days = Math.floor(diff / 86400000);

		if (days > 0) return `${days} day${days > 1 ? "s" : ""} ago`;
		if (hours > 0) return `${hours} hour${hours > 1 ? "s" : ""} ago`;
		if (minutes > 0) return `${minutes} minute${minutes > 1 ? "s" : ""} ago`;
		return "Just now";
	};

	const handleRevokeSession = async (sessionId) => {
		const confirmed = await confirm({
			title: "Revoke session",
			subtitle: "The device using it will be signed out",
			message: "Are you sure you want to revoke this session?",
			confirmLabel: "Revoke session",
		});
		if (confirmed) revokeSessionMutation.mutate(sessionId);
	};

	const handleRevokeAllSessions = async () => {
		const confirmed = await confirm({
			title: "Revoke all other sessions",
			subtitle: "You will stay signed in on this device",
			message:
				"Are you sure you want to revoke all other sessions? This will log you out of all other devices.",
			confirmLabel: "Revoke all",
		});
		if (confirmed) revokeAllSessionsMutation.mutate();
	};

	return (
		<div className="space-y-6">
			{/* Header */}
			<div>
				<h3 className="text-lg font-medium text-secondary-900 dark:text-secondary-100">
					Active Sessions
				</h3>
				<p className="text-sm text-secondary-600 dark:text-white">
					Manage your active sessions and devices. You can see where you're
					logged in and revoke access for any device.
				</p>
			</div>

			{/* Message */}
			{message.text && (
				<div
					className={`rounded-md p-4 ${
						message.type === "success"
							? "bg-success-50 border border-success-200 text-success-700"
							: "bg-danger-50 border border-danger-200 text-danger-700"
					}`}
				>
					<div className="flex">
						{message.type === "success" ? (
							<CheckCircle className="h-5 w-5" />
						) : (
							<AlertCircle className="h-5 w-5" />
						)}
						<div className="ml-3">
							<p className="text-sm">{message.text}</p>
						</div>
					</div>
				</div>
			)}

			{/* Sessions List */}
			{sessionsLoading ? (
				<div className="flex items-center justify-center py-8">
					<div className="animate-spin rounded-full h-8 w-8 border-b-2 border-primary-600"></div>
				</div>
			) : failedToLoad(sessionsQuery) ? (
				<LoadError query={sessionsQuery} what="your sessions" />
			) : sessionsData?.sessions?.length > 0 ? (
				<div className="space-y-4">
					{/* Revoke All Button */}
					{sessionsData.sessions.filter((s) => !s.is_current_session).length >
						0 && (
						<div className="flex justify-end">
							<button
								type="button"
								onClick={handleRevokeAllSessions}
								disabled={revokeAllSessionsMutation.isPending}
								className="btn-danger w-full sm:w-auto disabled:opacity-50 disabled:cursor-not-allowed"
							>
								<LogOut className="h-4 w-4 mr-2" />
								{revokeAllSessionsMutation.isPending
									? "Revoking..."
									: "Revoke All Other Sessions"}
							</button>
						</div>
					)}

					{/* Sessions */}
					{sessionsData.sessions.map((session) => (
						<div
							key={session.id}
							className={`border rounded-lg p-3 md:p-4 ${
								session.is_current_session
									? "border-primary-200 bg-primary-50 dark:border-primary-800 dark:bg-primary-900/20"
									: "border-secondary-200 bg-white dark:border-secondary-700 dark:bg-secondary-800"
							}`}
						>
							<div className="flex items-start justify-between gap-3">
								<div className="flex-1 min-w-0">
									<div className="flex items-start space-x-2 md:space-x-3">
										<Monitor className="h-4 w-4 md:h-5 md:w-5 text-secondary-500 flex-shrink-0 mt-0.5" />
										<div className="flex-1 min-w-0">
											<div className="flex flex-wrap items-center gap-2">
												<h4 className="text-sm font-medium text-secondary-900 dark:text-secondary-100">
													{session.device_info?.browser} on{" "}
													{session.device_info?.os}
												</h4>
												{session.is_current_session && (
													<span className="inline-flex items-center px-2 py-1 rounded-md text-xs font-medium bg-primary-100 text-primary-800 dark:bg-primary-900 dark:text-primary-200 flex-shrink-0">
														Current Session
													</span>
												)}
												{session.tfa_remember_me && (
													<span className="inline-flex items-center px-2 py-1 rounded-md text-xs font-medium bg-success-100 text-success-800 dark:bg-success-900 dark:text-success-200 flex-shrink-0">
														Remembered
													</span>
												)}
											</div>
											<p className="text-sm text-secondary-600 dark:text-white mt-1">
												{session.device_info?.device} • {session.ip_address}
											</p>
										</div>
									</div>

									<div className="mt-3 space-y-2 text-sm text-secondary-600 dark:text-white">
										<div className="flex items-center space-x-2">
											<MapPin className="h-4 w-4 flex-shrink-0" />
											<span className="truncate">
												{session.location_info?.city},{" "}
												{session.location_info?.country}
											</span>
										</div>
										<div className="flex items-center space-x-2">
											<Clock className="h-4 w-4 flex-shrink-0" />
											<span>
												Last active: {formatRelativeTime(session.last_activity)}
											</span>
										</div>
										<div className="text-xs md:text-sm">
											<span>Created: {formatDate(session.created_at)}</span>
										</div>
										<div className="text-xs md:text-sm">
											<span>Login count: {session.login_count}</span>
										</div>
									</div>
								</div>

								{!session.is_current_session && (
									<button
										type="button"
										onClick={() => handleRevokeSession(session.id)}
										disabled={revokeSessionMutation.isPending}
										aria-label="Revoke this session"
										title="Revoke this session"
										className="btn-danger px-3 flex-shrink-0 disabled:opacity-50 disabled:cursor-not-allowed"
									>
										<LogOut className="h-4 w-4" />
									</button>
								)}
							</div>
						</div>
					))}
				</div>
			) : (
				<div className="text-center py-8">
					<Monitor className="mx-auto h-12 w-12 text-secondary-400" />
					<h3 className="mt-2 text-sm font-medium text-secondary-900 dark:text-secondary-100">
						No active sessions
					</h3>
					<p className="mt-1 text-sm text-secondary-600 dark:text-white">
						You don't have any active sessions at the moment.
					</p>
				</div>
			)}
		</div>
	);
};

// Trusted Devices Tab Component
// Lists the user's "remember this device" records. These are separate from
// active sessions — they persist across logouts and exist solely to skip MFA
// on this browser until natural expiry or explicit revocation.
const TrustedDevicesTab = () => {
	const confirm = useConfirm();
	const [message, setMessage] = useState({ type: "", text: "" });

	const devicesQuery = useQuery({
		queryKey: ["trusted-devices"],
		queryFn: async () => {
			const res = await trustedDevicesAPI.list();
			return res.data;
		},
	});
	const { data: devicesData, isLoading, refetch } = devicesQuery;

	const revokeMutation = useMutation({
		mutationFn: (id) => trustedDevicesAPI.revoke(id),
		onSuccess: () => {
			setMessage({ type: "success", text: "Trusted device revoked" });
			refetch();
		},
		onError: (error) => {
			setMessage({
				type: "error",
				text: error.response?.data?.error || "Failed to revoke device",
			});
		},
	});

	const revokeAllMutation = useMutation({
		mutationFn: () => trustedDevicesAPI.revokeAll(),
		onSuccess: () => {
			setMessage({ type: "success", text: "All trusted devices revoked" });
			refetch();
		},
		onError: (error) => {
			setMessage({
				type: "error",
				text: error.response?.data?.error || "Failed to revoke devices",
			});
		},
	});

	const handleRevoke = async (id) => {
		const confirmed = await confirm({
			title: "Forget this device",
			subtitle: "It will need your authentication code next time",
			message:
				"Forget this device? You'll need to enter your authentication code on it next time you sign in.",
			confirmLabel: "Forget device",
		});
		if (confirmed) revokeMutation.mutate(id);
	};

	const handleRevokeAll = async () => {
		const confirmed = await confirm({
			title: "Forget all trusted devices",
			subtitle: "Every device will need your authentication code",
			message:
				"Forget all trusted devices? You'll need to enter your authentication code on every device next time you sign in.",
			confirmLabel: "Forget all devices",
		});
		if (confirmed) revokeAllMutation.mutate();
	};

	const devices = devicesData?.trusted_devices || [];

	return (
		<div className="space-y-6">
			<div>
				<h3 className="text-lg font-medium text-secondary-900 dark:text-secondary-100">
					Trusted Devices
				</h3>
				<p className="text-sm text-secondary-600 dark:text-white">
					Browsers you've chosen to skip multi-factor authentication on.
					Revoking a device will require a fresh authentication code on that
					browser next time you sign in.
				</p>
			</div>

			{message.text && (
				<div
					className={`rounded-md p-4 ${
						message.type === "success"
							? "bg-success-50 border border-success-200 text-success-700"
							: "bg-danger-50 border border-danger-200 text-danger-700"
					}`}
				>
					<div className="flex">
						{message.type === "success" ? (
							<CheckCircle className="h-5 w-5" />
						) : (
							<AlertCircle className="h-5 w-5" />
						)}
						<div className="ml-3">
							<p className="text-sm">{message.text}</p>
						</div>
					</div>
				</div>
			)}

			{isLoading ? (
				<div className="flex items-center justify-center py-8">
					<RefreshCw className="h-8 w-8 animate-spin text-primary-600" />
				</div>
			) : failedToLoad(devicesQuery) ? (
				<LoadError query={devicesQuery} what="your trusted devices" />
			) : devices.length > 0 ? (
				<div className="space-y-4">
					{devices.length > 1 && (
						<div className="flex justify-end">
							<button
								type="button"
								onClick={handleRevokeAll}
								disabled={revokeAllMutation.isPending}
								className="btn-danger w-full sm:w-auto disabled:opacity-50 disabled:cursor-not-allowed"
							>
								<LogOut className="h-4 w-4 mr-2" />
								{revokeAllMutation.isPending
									? "Revoking..."
									: "Forget All Devices"}
							</button>
						</div>
					)}

					{devices.map((device) => (
						<div
							key={device.id}
							className={`border rounded-lg p-3 md:p-4 ${
								device.is_current
									? "border-primary-200 bg-primary-50 dark:border-primary-800 dark:bg-primary-900/20"
									: "border-secondary-200 bg-white dark:border-secondary-700 dark:bg-secondary-800"
							}`}
						>
							<div className="flex items-start justify-between gap-3">
								<div className="flex-1 min-w-0">
									<div className="flex items-start space-x-2 md:space-x-3">
										<ShieldCheck className="h-4 w-4 md:h-5 md:w-5 text-secondary-500 flex-shrink-0 mt-0.5" />
										<div className="flex-1 min-w-0">
											<div className="flex flex-wrap items-center gap-2">
												<h4 className="text-sm font-medium text-secondary-900 dark:text-secondary-100">
													{device.label || "Unknown device"}
												</h4>
												{device.is_current && (
													<span className="inline-flex items-center px-2 py-1 rounded-md text-xs font-medium bg-primary-100 text-primary-800 dark:bg-primary-900 dark:text-primary-200 flex-shrink-0">
														This device
													</span>
												)}
											</div>
											{device.ip_address && (
												<p className="text-sm text-secondary-600 dark:text-white mt-1">
													IP at trust: {device.ip_address}
												</p>
											)}
										</div>
									</div>

									<div className="mt-3 space-y-2 text-sm text-secondary-600 dark:text-white">
										<div className="flex items-center space-x-2">
											<Clock className="h-4 w-4 flex-shrink-0" />
											<span>Last used: {formatDate(device.last_used_at)}</span>
										</div>
										<div className="text-xs md:text-sm">
											<span>
												Trusted since: {formatDate(device.created_at)}
											</span>
										</div>
										<div className="text-xs md:text-sm">
											<span>Expires: {formatDate(device.expires_at)}</span>
										</div>
									</div>
								</div>

								<button
									type="button"
									onClick={() => handleRevoke(device.id)}
									disabled={revokeMutation.isPending}
									title="Forget this device"
									aria-label="Forget this device"
									className="btn-danger px-3 flex-shrink-0 disabled:opacity-50 disabled:cursor-not-allowed"
								>
									<Trash2 className="h-4 w-4" />
								</button>
							</div>
						</div>
					))}
				</div>
			) : (
				<div className="text-center py-8">
					<ShieldCheck className="mx-auto h-12 w-12 text-secondary-400" />
					<h3 className="mt-2 text-sm font-medium text-secondary-900 dark:text-secondary-100">
						No trusted devices
					</h3>
					<p className="mt-1 text-sm text-secondary-600 dark:text-white">
						When signing in, check "Remember this device" to skip MFA on
						browsers you trust.
					</p>
				</div>
			)}
		</div>
	);
};

export default Profile;
