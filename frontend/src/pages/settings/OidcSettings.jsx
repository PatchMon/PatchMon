import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import {
	AlertCircle,
	AlertTriangle,
	Check,
	ChevronDown,
	ChevronUp,
	Eye,
	EyeOff,
	KeyRound,
	Loader2,
	Lock,
	X,
} from "lucide-react";
import { useEffect, useMemo, useState } from "react";
import { Link } from "react-router-dom";
import LoadError from "../../components/LoadError";
import PortalSignInSettings, {
	portalSettingsQuery,
} from "../../components/settings/PortalSignInSettings";
import Toggle from "../../components/ui/Toggle";
import { useAuth } from "../../contexts/AuthContext";
import { useConfirm } from "../../contexts/ConfirmContext";
import { useSettings } from "../../contexts/SettingsContext";
import { useToast } from "../../contexts/ToastContext";
import { NewSsoAccountsNote } from "../../ee/msp/manage/NewAccountsNote";
import { oidcAPI, permissionsAPI } from "../../utils/api";
import { failedToLoad, notAllowed } from "../../utils/loadErrors";

const SSO_FALLBACK_DOCS_URL =
	"https://patchmon.net/docs/patchmon-operator-guide#sso-provider-unreachable-password-login";

// Map PatchMon role to OIDC form field (backend supports these 5 + default)
const ROLE_TO_OIDC_FIELD = {
	superadmin: "oidc_superadmin_group",
	admin: "oidc_admin_group",
	host_manager: "oidc_host_manager_group",
	readonly: "oidc_readonly_group",
	user: "oidc_user_group",
};

// Default placeholders for role mapping (common IdP group names)
const ROLE_MAPPING_DEFAULTS = {
	oidc_default_role: "user",
	oidc_superadmin_group: "superadmin",
	oidc_admin_group: "admin",
	oidc_host_manager_group: "host_manager",
	oidc_readonly_group: "readonly",
	oidc_user_group: "user",
};

const ToggleCard = ({ label, description, checked, onChange, disabled }) => (
	<div className="flex items-start justify-between gap-3 p-3 rounded-lg bg-white dark:bg-secondary-800 border border-secondary-200 dark:border-secondary-600">
		<div className="min-w-0">
			<p className="text-sm font-medium text-secondary-900 dark:text-white">
				{label}
			</p>
			<p className="text-xs text-secondary-500 dark:text-secondary-400 mt-0.5">
				{description}
			</p>
		</div>
		<Toggle
			checked={Boolean(checked)}
			onChange={onChange}
			disabled={disabled}
			ariaLabel={label}
		/>
	</div>
);

const OidcSettings = () => {
	const queryClient = useQueryClient();
	const toast = useToast();
	const confirm = useConfirm();
	const { hasPermission } = useAuth();
	const { settings: publicSettings } = useSettings();
	const [showSecret, setShowSecret] = useState(false);
	const [secretInput, setSecretInput] = useState("");
	const [showRoleMapping, setShowRoleMapping] = useState(false);
	const [showSetupGuide, setShowSetupGuide] = useState(false);
	const [refusal, setRefusal] = useState("");

	// Local form state - only saved when user clicks Apply
	const [isDirty, setIsDirty] = useState(false);
	// Last values loaded from the server; Apply sends only fields that differ from it.
	const [baseline, setBaseline] = useState(null);
	const [form, setForm] = useState({
		oidc_issuer_url: "",
		oidc_client_id: "",
		oidc_redirect_uri: "",
		oidc_scopes: "openid email profile groups",
		oidc_button_text: "Login with SSO",
		oidc_sync_roles: false,
		oidc_default_role: "user",
		oidc_superadmin_group: "",
		oidc_admin_group: "",
		oidc_host_manager_group: "",
		oidc_readonly_group: "",
		oidc_user_group: "",
		oidc_disable_local_auth: false,
		oidc_auto_create_users: true,
		oidc_enforce_https: true,
		oidc_trust_unverified_email: false,
		oidc_local_auth_fallback: false,
	});

	// Fetch OIDC settings
	const settingsQuery = useQuery({
		queryKey: ["oidcSettings"],
		queryFn: () => oidcAPI.getSettings().then((res) => res.data),
	});
	const { data: settings, isLoading: settingsLoading } = settingsQuery;

	const portalSettings = useQuery(portalSettingsQuery);
	const portalFirstLoad =
		portalSettings.isLoading && portalSettings.errorUpdateCount === 0;

	// Fetch roles for dynamic role mapping table
	const rolesQuery = useQuery({
		queryKey: ["rolePermissions"],
		queryFn: () => permissionsAPI.getRoles().then((res) => res.data),
	});

	const rolesData = rolesQuery.data;

	// Sort roles: superadmin > admin > host_manager > user > readonly, then custom alphabetically
	const sortedRoles = useMemo(() => {
		if (!rolesData) return [];
		const order = {
			superadmin: 0,
			admin: 1,
			host_manager: 2,
			user: 3,
			readonly: 4,
		};
		return [...rolesData].sort((a, b) => {
			const aOrder = order[a.role] ?? 999;
			const bOrder = order[b.role] ?? 999;
			if (aOrder !== bOrder) return aOrder - bOrder;
			return a.role.localeCompare(b.role);
		});
	}, [rolesData]);

	// Sync form from server; pre-fill redirect URI from callback_url when empty.
	// Never hydrate over unsaved edits: a refetch would otherwise discard them.
	useEffect(() => {
		if (!settings || isDirty) return;
		const loaded = {
			oidc_issuer_url: settings.oidc_issuer_url || "",
			oidc_client_id: settings.oidc_client_id || "",
			oidc_redirect_uri:
				settings.oidc_redirect_uri || settings?.callback_url || "",
			oidc_scopes: settings.oidc_scopes || "openid email profile groups",
			oidc_button_text: settings.oidc_button_text || "Login with SSO",
			oidc_sync_roles: settings.oidc_sync_roles ?? false,
			oidc_default_role: settings.oidc_default_role || "user",
			oidc_superadmin_group: settings.oidc_superadmin_group || "",
			oidc_admin_group: settings.oidc_admin_group || "",
			oidc_host_manager_group: settings.oidc_host_manager_group || "",
			oidc_readonly_group: settings.oidc_readonly_group || "",
			oidc_user_group: settings.oidc_user_group || "",
			oidc_disable_local_auth: settings.oidc_disable_local_auth ?? false,
			oidc_auto_create_users: settings.oidc_auto_create_users ?? true,
			oidc_enforce_https: settings.oidc_enforce_https ?? true,
			oidc_trust_unverified_email:
				settings.oidc_trust_unverified_email ?? false,
			oidc_local_auth_fallback: settings.oidc_local_auth_fallback ?? false,
		};
		setForm(loaded);
		setBaseline(loaded);
	}, [settings, isDirty]);

	// Update settings mutation
	const updateMutation = useMutation({
		mutationFn: (data) => oidcAPI.updateSettings(data),
		onMutate: () => setRefusal(""),
		onSuccess: () => {
			queryClient.invalidateQueries({ queryKey: ["oidcSettings"] });
			setSecretInput("");
			setIsDirty(false);
			toast.success("OIDC settings saved");
		},
		onError: (err, payload) => {
			if (err.response?.status === 409) {
				setRefusal(err.response.data?.error || "OIDC settings were refused");
				if (payload && "oidc_disable_local_auth" in payload) {
					setForm((prev) => ({
						...prev,
						oidc_disable_local_auth: baseline?.oidc_disable_local_auth ?? false,
					}));
				}
				return;
			}
			toast.error(err.response?.data?.error || "Failed to save OIDC settings");
		},
	});

	// Import from .env mutation
	const importMutation = useMutation({
		mutationFn: () => oidcAPI.importFromEnv(),
		onMutate: () => setRefusal(""),
		onSuccess: () => {
			queryClient.invalidateQueries({ queryKey: ["oidcSettings"] });
			// The imported values are meant to land in the form, so drop the guard.
			setIsDirty(false);
			toast.success("OIDC settings imported from .env");
		},
		onError: (err) => {
			if (err.response?.status === 409) {
				setRefusal(err.response.data?.error || "Import from .env was refused");
				return;
			}
			toast.error(err.response?.data?.error || "Failed to import from .env");
		},
	});

	const locked = settings?.custom_sso_locked === true;
	const formDisabled = updateMutation.isPending || locked;
	const canOpenLicence =
		publicSettings?.admin_mode === true && hasPermission("can_manage_license");
	const upgradeUrl =
		typeof settings?.upgrade_url === "string" &&
		settings.upgrade_url.startsWith("https://")
			? settings.upgrade_url
			: null;

	const handleToggleEnabled = async () => {
		if (locked) {
			if (!settings?.oidc_enabled) return;
			const confirmed = await confirm({
				title: "Switch off SSO",
				message:
					"Your plan does not include single sign-on with your own identity provider. If you switch it off, you will not be able to switch it back on.",
				confirmLabel: "Switch off SSO",
			});
			if (!confirmed) return;
		}
		updateMutation.mutate({
			oidc_enabled: !settings?.oidc_enabled,
		});
	};

	const handleFieldChange = (field, value) => {
		setIsDirty(true);
		setForm((prev) => ({ ...prev, [field]: value }));
	};

	const toPayload = (f) => ({
		oidc_issuer_url: f.oidc_issuer_url || "",
		oidc_client_id: f.oidc_client_id || "",
		oidc_redirect_uri: f.oidc_redirect_uri || settings?.callback_url || "",
		oidc_scopes: f.oidc_scopes || "openid email profile groups",
		oidc_button_text: f.oidc_button_text || "Login with SSO",
		oidc_sync_roles: f.oidc_sync_roles,
		oidc_default_role: f.oidc_default_role || "user",
		oidc_superadmin_group: f.oidc_superadmin_group || "",
		oidc_admin_group: f.oidc_admin_group || "",
		oidc_host_manager_group: f.oidc_host_manager_group || "",
		oidc_readonly_group: f.oidc_readonly_group || "",
		oidc_user_group: f.oidc_user_group || "",
		oidc_disable_local_auth: f.oidc_disable_local_auth,
		oidc_auto_create_users: f.oidc_auto_create_users,
		oidc_enforce_https: f.oidc_enforce_https ?? true,
		oidc_trust_unverified_email: f.oidc_trust_unverified_email ?? false,
		oidc_local_auth_fallback: f.oidc_local_auth_fallback ?? false,
	});

	const handleApply = () => {
		// Without loaded values the form holds blanks, and a blank clears the setting.
		if (!baseline) {
			toast.error("The SSO settings have not loaded. Reload the page.");
			return;
		}
		const next = toPayload(form);
		const prev = toPayload(baseline);
		const payload = Object.fromEntries(
			Object.entries(next).filter(([key, value]) => prev[key] !== value),
		);
		if (secretInput.trim()) {
			payload.oidc_client_secret = secretInput.trim();
		}
		if (Object.keys(payload).length === 0) {
			setIsDirty(false);
			return;
		}
		updateMutation.mutate(payload);
	};

	const handleSaveSecret = () => {
		if (secretInput.trim()) {
			updateMutation.mutate({ oidc_client_secret: secretInput.trim() });
		}
	};

	const handleClearSecret = () => {
		updateMutation.mutate({ oidc_client_secret: "" });
	};

	if (settingsLoading || portalFirstLoad) {
		return (
			<div className="flex items-center justify-center h-64">
				<Loader2 className="h-8 w-8 animate-spin text-primary-500" />
			</div>
		);
	}

	if (failedToLoad(settingsQuery)) {
		return (
			<div className="space-y-6">
				<PortalSignInSettings />
				<LoadError query={settingsQuery} what="the SSO settings" />
			</div>
		);
	}

	return (
		<div className="space-y-6">
			<PortalSignInSettings />
			{locked && (
				<div
					role="status"
					className="bg-primary-50 dark:bg-primary-900/20 border border-primary-200 dark:border-primary-800 rounded-lg p-4"
				>
					<div className="flex items-start gap-3">
						<Lock className="h-5 w-5 text-primary-600 dark:text-primary-400 flex-shrink-0 mt-0.5" />
						<div className="flex-1 min-w-0">
							<h3 className="font-medium text-primary-800 dark:text-primary-200">
								Single sign-on with your own identity provider is not included
								in your plan
							</h3>
							<p className="text-sm text-primary-700 dark:text-primary-300 mt-1">
								{settings?.oidc_enabled
									? "Sign-in through the provider already set up here keeps working. You can switch it off, but you cannot change it or switch it back on."
									: "Upgrade your plan to connect your own identity provider. The settings below cannot be changed until then."}
							</p>
							{canOpenLicence ? (
								<Link
									to="/settings/licence"
									className="btn-primary inline-flex items-center min-h-[44px] mt-3"
								>
									Open Licence settings
								</Link>
							) : upgradeUrl ? (
								<a
									href={upgradeUrl}
									target="_blank"
									rel="noopener noreferrer"
									className="btn-primary inline-flex items-center min-h-[44px] mt-3"
								>
									View plans
								</a>
							) : (
								<p className="text-sm text-primary-700 dark:text-primary-300 mt-2">
									Ask the person who manages billing for your account.
								</p>
							)}
						</div>
					</div>
				</div>
			)}

			{settings?.managed_by_server && (
				<div className="flex items-start gap-3 bg-amber-50 dark:bg-amber-900/20 border border-amber-200 dark:border-amber-800 rounded-lg p-4">
					<AlertTriangle className="h-5 w-5 text-amber-600 dark:text-amber-400 flex-shrink-0 mt-0.5" />
					<p className="text-sm text-amber-800 dark:text-amber-200">
						Single sign-on is managed by the server. What you save here takes
						effect only when the server no longer sets it.
					</p>
				</div>
			)}

			{/* Import banner when configured via .env */}
			{settings?.configured_via_env && (
				<div className="bg-amber-50 dark:bg-amber-900/20 border border-amber-200 dark:border-amber-800 rounded-lg p-4">
					<div className="flex items-start gap-3">
						<AlertTriangle className="h-5 w-5 text-amber-600 dark:text-amber-400 flex-shrink-0 mt-0.5" />
						<div className="flex-1 min-w-0">
							<h3 className="font-medium text-amber-800 dark:text-amber-200">
								OIDC is configured via .env
							</h3>
							<p className="text-sm text-amber-700 dark:text-amber-300 mt-1">
								<strong>
									Every OIDC setting below is read from the environment, so
									changes saved here take no effect yet.
								</strong>{" "}
								That includes the toggles. They are still saved, and they start
								applying the moment the OIDC_* variables are removed from .env,
								so check them before you do. Import these settings and save to
								database to manage from the UI.
							</p>
							{settings?.env_preview &&
								Object.keys(settings.env_preview).length > 0 && (
									<dl className="mt-2 text-xs text-amber-600 dark:text-amber-400 space-y-1">
										{Object.entries(settings.env_preview).map(([k, v]) => (
											<div key={k}>
												<span className="font-mono">{k}:</span>{" "}
												<span className="font-mono">{v}</span>
											</div>
										))}
									</dl>
								)}
							<button
								type="button"
								onClick={() => importMutation.mutate()}
								disabled={importMutation.isPending || locked}
								className="mt-3 px-4 py-2 text-sm font-medium text-amber-800 dark:text-amber-200 bg-amber-100 dark:bg-amber-900/40 border border-amber-300 dark:border-amber-700 rounded-md hover:bg-amber-200 dark:hover:bg-amber-900/60 disabled:opacity-50 disabled:cursor-not-allowed"
							>
								{importMutation.isPending ? (
									<>
										<Loader2 className="inline h-4 w-4 animate-spin mr-2" />
										Importing...
									</>
								) : (
									"Load from .env"
								)}
							</button>
						</div>
					</div>
				</div>
			)}

			{/* Toggles - all configurable options at top */}
			<div className="bg-secondary-50 dark:bg-secondary-900/50 rounded-lg p-4 border border-secondary-200 dark:border-secondary-700">
				<h3 className="font-medium text-secondary-900 dark:text-white mb-4">
					Configuration
				</h3>
				{refusal && (
					<div
						role="alert"
						className="mb-4 flex gap-2 bg-danger-50 dark:bg-danger-900/30 border border-danger-200 dark:border-danger-700 rounded-md p-3"
					>
						<AlertCircle className="h-5 w-5 flex-shrink-0 text-danger-600 dark:text-danger-400" />
						<p className="text-sm text-danger-700 dark:text-danger-300">
							{refusal}
						</p>
					</div>
				)}
				<div className="grid grid-cols-1 sm:grid-cols-2 lg:grid-cols-3 xl:grid-cols-6 gap-4">
					{/* Enable OIDC */}
					<ToggleCard
						label="Enable OIDC / SSO"
						description="Allow users to log in with IdP"
						checked={settings?.oidc_enabled ?? false}
						onChange={handleToggleEnabled}
						disabled={
							updateMutation.isPending || (locked && !settings?.oidc_enabled)
						}
					/>
					{/* Enforce HTTPS */}
					<ToggleCard
						label="Enforce HTTPS"
						description="Require HTTPS for OIDC (recommended)"
						checked={form.oidc_enforce_https}
						onChange={() =>
							handleFieldChange("oidc_enforce_https", !form.oidc_enforce_https)
						}
						disabled={formDisabled}
					/>
					{/* Sync roles */}
					<ToggleCard
						label="Sync roles from IdP"
						description="Map IdP groups to PatchMon roles"
						checked={form.oidc_sync_roles}
						onChange={() =>
							handleFieldChange("oidc_sync_roles", !form.oidc_sync_roles)
						}
						disabled={formDisabled}
					/>
					{/* Disable local auth */}
					<ToggleCard
						label="Disable local auth"
						description="Hide username/password when OIDC enabled"
						checked={form.oidc_disable_local_auth}
						onChange={() =>
							handleFieldChange(
								"oidc_disable_local_auth",
								!form.oidc_disable_local_auth,
							)
						}
						disabled={formDisabled}
					/>
					{/* Password login while the IdP is unreachable */}
					<ToggleCard
						label="Superadmin password login if SSO is down"
						description={
							<>
								Superadmins with 2FA, while local auth is disabled.{" "}
								<a
									href={SSO_FALLBACK_DOCS_URL}
									target="_blank"
									rel="noopener noreferrer"
									className="text-primary-600 dark:text-primary-400 hover:underline"
								>
									How SSO fallback works
								</a>
							</>
						}
						checked={form.oidc_local_auth_fallback}
						onChange={() =>
							handleFieldChange(
								"oidc_local_auth_fallback",
								!form.oidc_local_auth_fallback,
							)
						}
						disabled={formDisabled || !form.oidc_disable_local_auth}
					/>
					{/* Auto-create users */}
					<ToggleCard
						label="Auto-create users"
						description="Create users on first OIDC login"
						checked={form.oidc_auto_create_users}
						onChange={() =>
							handleFieldChange(
								"oidc_auto_create_users",
								!form.oidc_auto_create_users,
							)
						}
						disabled={formDisabled}
					/>
					{/* Trust unverified email */}
					<ToggleCard
						label="Trust unverified email"
						description="Only if your IdP cannot confirm addresses"
						checked={form.oidc_trust_unverified_email}
						onChange={() =>
							handleFieldChange(
								"oidc_trust_unverified_email",
								!form.oidc_trust_unverified_email,
							)
						}
						disabled={formDisabled}
					/>
				</div>
				<NewSsoAccountsNote />
				{form.oidc_trust_unverified_email && (
					<div className="mt-4 p-3 rounded-md bg-amber-50 dark:bg-amber-900/20 border border-amber-200 dark:border-amber-800">
						<p className="text-sm font-medium text-amber-800 dark:text-amber-200">
							Trust unverified email is on. Anyone who can set their own email
							address at your identity provider can sign in as an existing
							PatchMon user. Only leave this on if you control who can change
							addresses in your directory.
						</p>
					</div>
				)}
				{form.oidc_disable_local_auth && form.oidc_local_auth_fallback && (
					<div className="mt-4 p-3 rounded-md bg-amber-50 dark:bg-amber-900/20 border border-amber-200 dark:border-amber-800">
						<p className="text-sm font-medium text-amber-800 dark:text-amber-200">
							Superadmins with two-factor authentication can sign in with a
							password whenever PatchMon cannot reach your identity provider.
							Anyone who can cut PatchMon off from your provider, and holds a
							superadmin password and second factor, can use that to get in.
						</p>
					</div>
				)}
				{!form.oidc_enforce_https && (
					<div className="mt-4 p-3 rounded-md bg-amber-50 dark:bg-amber-900/20 border border-amber-200 dark:border-amber-800">
						<p className="text-sm font-medium text-amber-800 dark:text-amber-200">
							Development only - Enforce HTTPS is disabled. Only use for local
							testing.
						</p>
					</div>
				)}
			</div>

			{/* OAuth2 Configuration */}
			<div className="bg-white dark:bg-secondary-800 rounded-lg p-4 border border-secondary-200 dark:border-secondary-700">
				<h3 className="font-medium text-secondary-900 dark:text-white mb-4">
					OAuth2 Configuration
				</h3>

				<div className="space-y-4">
					{/* Issuer URL */}
					<div>
						<label
							htmlFor="oidc-issuer-url"
							className="block text-sm font-medium text-secondary-700 dark:text-white mb-1"
						>
							Issuer URL
						</label>
						<input
							id="oidc-issuer-url"
							type="url"
							value={form.oidc_issuer_url}
							onChange={(e) =>
								handleFieldChange("oidc_issuer_url", e.target.value)
							}
							disabled={formDisabled}
							placeholder="https://your-idp.com/realms/your-realm"
							className="w-full px-3 py-2 bg-white dark:bg-secondary-900 border border-secondary-300 dark:border-secondary-600 rounded-md text-secondary-900 dark:text-white focus:ring-2 focus:ring-primary-500 focus:border-primary-500 placeholder-secondary-400"
						/>
					</div>

					{/* Client ID */}
					<div>
						<label
							htmlFor="oidc-client-id"
							className="block text-sm font-medium text-secondary-700 dark:text-white mb-1"
						>
							Client ID
						</label>
						<input
							id="oidc-client-id"
							type="text"
							value={form.oidc_client_id}
							onChange={(e) =>
								handleFieldChange("oidc_client_id", e.target.value)
							}
							disabled={formDisabled}
							placeholder="Enter your OIDC Client ID"
							className="w-full px-3 py-2 bg-white dark:bg-secondary-900 border border-secondary-300 dark:border-secondary-600 rounded-md text-secondary-900 dark:text-white focus:ring-2 focus:ring-primary-500 focus:border-primary-500 placeholder-secondary-400"
						/>
					</div>

					{/* Client Secret */}
					<div>
						<label
							htmlFor="oidc-client-secret"
							className="block text-sm font-medium text-secondary-700 dark:text-white mb-1"
						>
							Client Secret
							{settings?.oidc_client_secret_set ? (
								<span className="ml-2 inline-flex items-center px-2 py-0.5 rounded text-xs font-medium bg-green-100 text-green-800 dark:bg-green-900 dark:text-green-200">
									<Check className="h-3 w-3 mr-1" />
									Set
								</span>
							) : (
								<span className="ml-2 inline-flex items-center px-2 py-0.5 rounded text-xs font-medium bg-secondary-100 text-secondary-600 dark:bg-secondary-700 dark:text-white">
									Not set
								</span>
							)}
						</label>
						<div className="flex gap-2">
							<div className="relative flex-1">
								<input
									id="oidc-client-secret"
									type={showSecret ? "text" : "password"}
									value={secretInput}
									onChange={(e) => setSecretInput(e.target.value)}
									disabled={formDisabled}
									placeholder={
										settings?.oidc_client_secret_set
											? "Enter new secret to replace"
											: "Enter your OIDC Client Secret"
									}
									className="w-full px-3 py-2 pr-10 bg-white dark:bg-secondary-900 border border-secondary-300 dark:border-secondary-600 rounded-md text-secondary-900 dark:text-white focus:ring-2 focus:ring-primary-500 focus:border-primary-500 placeholder-secondary-400"
								/>
								<button
									type="button"
									onClick={() => setShowSecret(!showSecret)}
									className="absolute right-2 top-1/2 -translate-y-1/2 text-secondary-400 hover:text-secondary-600 dark:hover:text-secondary-300"
								>
									{showSecret ? (
										<EyeOff className="h-4 w-4" />
									) : (
										<Eye className="h-4 w-4" />
									)}
								</button>
							</div>
							<button
								type="button"
								onClick={handleSaveSecret}
								disabled={!secretInput.trim() || formDisabled}
								className="btn-primary disabled:opacity-50 disabled:cursor-not-allowed"
							>
								Save
							</button>
							{settings?.oidc_client_secret_set && (
								<button
									type="button"
									onClick={handleClearSecret}
									disabled={formDisabled}
									className="px-3 py-2 text-sm font-medium text-red-700 dark:text-red-400 border border-red-300 dark:border-red-700 rounded-md hover:bg-red-50 dark:hover:bg-red-900/20"
								>
									<X className="h-4 w-4" />
								</button>
							)}
						</div>
					</div>

					{/* Callback URL */}
					<div>
						<label className="block text-sm font-medium text-secondary-700 dark:text-white mb-1">
							Callback URL
						</label>
						<div className="px-3 py-2 bg-secondary-50 dark:bg-secondary-900 border border-secondary-200 dark:border-secondary-600 rounded-md">
							<code className="text-sm text-secondary-700 dark:text-white break-all">
								{settings?.callback_url || " -"}
							</code>
						</div>
						<p className="mt-1 text-xs text-secondary-500 dark:text-white">
							Add this URL to your IdP&apos;s allowed redirect URIs
						</p>
					</div>

					{/* Redirect URI (optional override) */}
					<div>
						<label
							htmlFor="oidc-redirect-uri"
							className="block text-sm font-medium text-secondary-700 dark:text-white mb-1"
						>
							Redirect URI (optional override)
						</label>
						<input
							id="oidc-redirect-uri"
							type="url"
							value={form.oidc_redirect_uri}
							onChange={(e) =>
								handleFieldChange("oidc_redirect_uri", e.target.value)
							}
							disabled={formDisabled}
							placeholder="Leave empty to use callback URL above"
							className="w-full px-3 py-2 bg-white dark:bg-secondary-900 border border-secondary-300 dark:border-secondary-600 rounded-md text-secondary-900 dark:text-white focus:ring-2 focus:ring-primary-500 focus:border-primary-500 placeholder-secondary-400"
						/>
					</div>

					{/* Scopes */}
					<div>
						<label
							htmlFor="oidc-scopes"
							className="block text-sm font-medium text-secondary-700 dark:text-white mb-1"
						>
							Scopes
						</label>
						<input
							id="oidc-scopes"
							type="text"
							value={form.oidc_scopes}
							onChange={(e) => handleFieldChange("oidc_scopes", e.target.value)}
							disabled={formDisabled}
							placeholder="openid email profile groups"
							className="w-full px-3 py-2 bg-white dark:bg-secondary-900 border border-secondary-300 dark:border-secondary-600 rounded-md text-secondary-900 dark:text-white focus:ring-2 focus:ring-primary-500 focus:border-primary-500 placeholder-secondary-400"
						/>
					</div>

					{/* Button Text */}
					<div>
						<label
							htmlFor="oidc-button-text"
							className="block text-sm font-medium text-secondary-700 dark:text-white mb-1"
						>
							Button Text
						</label>
						<input
							id="oidc-button-text"
							type="text"
							value={form.oidc_button_text}
							onChange={(e) =>
								handleFieldChange("oidc_button_text", e.target.value)
							}
							disabled={formDisabled}
							placeholder="Login with SSO"
							className="w-full px-3 py-2 bg-white dark:bg-secondary-900 border border-secondary-300 dark:border-secondary-600 rounded-md text-secondary-900 dark:text-white focus:ring-2 focus:ring-primary-500 focus:border-primary-500 placeholder-secondary-400"
						/>
					</div>

					{/* Apply Button */}
					<div className="pt-2">
						<button
							type="button"
							onClick={handleApply}
							disabled={formDisabled}
							className="btn-primary disabled:opacity-50 disabled:cursor-not-allowed"
						>
							{updateMutation.isPending ? (
								<>
									<Loader2 className="inline h-4 w-4 animate-spin mr-2" />
									Applying...
								</>
							) : (
								"Apply"
							)}
						</button>
					</div>
				</div>
			</div>

			{/* Role Mapping */}
			<div className="bg-white dark:bg-secondary-800 rounded-lg border border-secondary-200 dark:border-secondary-700">
				<button
					type="button"
					onClick={() => setShowRoleMapping(!showRoleMapping)}
					className="w-full flex items-center justify-between p-4 text-left"
				>
					<div className="flex items-center gap-2">
						<KeyRound className="h-5 w-5 text-primary-500" />
						<h3 className="font-medium text-secondary-900 dark:text-white">
							Role Mapping
						</h3>
					</div>
					{showRoleMapping ? (
						<ChevronUp className="h-5 w-5 text-secondary-400" />
					) : (
						<ChevronDown className="h-5 w-5 text-secondary-400" />
					)}
				</button>

				{showRoleMapping && (
					<div className="px-4 pb-4 border-t border-secondary-200 dark:border-secondary-700 pt-4">
						<p className="text-sm text-secondary-500 dark:text-secondary-400 mb-4">
							Map IdP group names to PatchMon roles. Users are assigned the
							highest matching role. Default role is used when no group matches.
						</p>
						{form.oidc_sync_roles && !form.oidc_superadmin_group?.trim() && (
							<div className="mb-4 p-3 rounded-md bg-amber-50 dark:bg-amber-900/20 border border-amber-200 dark:border-amber-800">
								<p className="text-sm font-medium text-amber-800 dark:text-amber-200">
									Superadmin group is not configured
								</p>
								<p className="text-xs text-amber-700 dark:text-amber-300 mt-1">
									Role sync is enabled but no Superadmin IdP group is set. OIDC
									will not grant superadmin to any user, and existing
									superadmins will not be demoted on login. Set the Superadmin
									group below to manage the superadmin role via OIDC.
								</p>
							</div>
						)}
						{!notAllowed(rolesQuery) && (
							<LoadError query={rolesQuery} what="the roles" compact />
						)}
						<div className="overflow-x-auto rounded-xl border border-secondary-200 dark:border-secondary-600">
							<table className="min-w-full divide-y divide-secondary-200 dark:divide-secondary-600">
								<thead className="bg-secondary-50 dark:bg-secondary-700">
									<tr>
										<th className="px-4 py-3 text-left text-xs font-medium text-secondary-500 dark:text-secondary-300">
											PatchMon Role
										</th>
										<th className="px-4 py-3 text-left text-xs font-medium text-secondary-500 dark:text-secondary-300">
											OIDC Mapped Role (IdP Group Name)
										</th>
									</tr>
								</thead>
								<tbody className="bg-white dark:bg-secondary-800 divide-y divide-secondary-200 dark:divide-secondary-600">
									<tr className="hover:bg-secondary-50 dark:hover:bg-secondary-700/50">
										<td className="px-4 py-3 text-sm font-medium text-secondary-900 dark:text-white">
											Default (fallback)
										</td>
										<td className="px-4 py-3">
											<input
												id="oidc-default-role"
												type="text"
												value={form.oidc_default_role}
												onChange={(e) =>
													handleFieldChange("oidc_default_role", e.target.value)
												}
												disabled={formDisabled}
												placeholder={ROLE_MAPPING_DEFAULTS.oidc_default_role}
												className="w-full max-w-xs px-3 py-2 text-sm bg-white dark:bg-secondary-900 border border-secondary-300 dark:border-secondary-600 rounded-md text-secondary-900 dark:text-white focus:ring-2 focus:ring-primary-500 focus:border-primary-500"
											/>
											<p className="text-xs text-secondary-500 mt-1">
												Role when no IdP group matches
											</p>
											{settings?.managed_server && (
												<p className="text-xs text-secondary-500 mt-1">
													As the default role, superadmin counts as user.
												</p>
											)}
										</td>
									</tr>
									{sortedRoles.map((r) => {
										const fieldName = ROLE_TO_OIDC_FIELD[r.role];
										const isConfigurable = !!fieldName;
										return (
											<tr
												key={r.role}
												className="hover:bg-secondary-50 dark:hover:bg-secondary-700/50"
											>
												<td className="px-4 py-3 text-sm font-medium text-secondary-900 dark:text-white">
													{r.role.replace(/_/g, " ")}
												</td>
												<td className="px-4 py-3">
													{isConfigurable ? (
														<input
															id={`oidc-${r.role}-group`}
															type="text"
															value={form[fieldName] || ""}
															onChange={(e) =>
																handleFieldChange(fieldName, e.target.value)
															}
															disabled={formDisabled}
															placeholder={
																ROLE_MAPPING_DEFAULTS[fieldName] || r.role
															}
															className="w-full max-w-xs px-3 py-2 text-sm bg-white dark:bg-secondary-900 border border-secondary-300 dark:border-secondary-600 rounded-md text-secondary-900 dark:text-white focus:ring-2 focus:ring-primary-500 focus:border-primary-500"
														/>
													) : (
														<span className="text-sm text-secondary-400 dark:text-secondary-300 italic">
															- Not configurable via OIDC
														</span>
													)}
												</td>
											</tr>
										);
									})}
								</tbody>
							</table>
						</div>
					</div>
				)}
			</div>

			{/* Setup Instructions */}
			<div className="bg-white dark:bg-secondary-800 rounded-lg border border-secondary-200 dark:border-secondary-700">
				<button
					type="button"
					onClick={() => setShowSetupGuide(!showSetupGuide)}
					className="w-full flex items-center justify-between p-4 text-left"
				>
					<div className="flex items-center gap-2">
						<AlertTriangle className="h-5 w-5 text-amber-500" />
						<h3 className="font-medium text-secondary-900 dark:text-white">
							Setup Instructions
						</h3>
					</div>
					{showSetupGuide ? (
						<ChevronUp className="h-5 w-5 text-secondary-400" />
					) : (
						<ChevronDown className="h-5 w-5 text-secondary-400" />
					)}
				</button>

				{showSetupGuide && (
					<div className="px-4 pb-4 border-t border-secondary-200 dark:border-secondary-700 pt-4">
						<ol className="space-y-3 text-sm text-secondary-700 dark:text-white">
							<li className="flex gap-3">
								<span className="flex-shrink-0 flex items-center justify-center h-6 w-6 rounded-full text-xs font-medium text-white bg-primary-600">
									1
								</span>
								<span>
									Configure your IdP (Keycloak, Okta, Auth0, etc.) with a new
									OAuth2 client
								</span>
							</li>
							<li className="flex gap-3">
								<span className="flex-shrink-0 flex items-center justify-center h-6 w-6 rounded-full text-xs font-medium text-white bg-primary-600">
									2
								</span>
								<span>
									Add the callback URL to allowed redirect URIs:{" "}
									<code className="bg-secondary-100 dark:bg-secondary-700 px-1 rounded">
										{settings?.callback_url ||
											"{server_url}/api/v1/auth/oidc/callback"}
									</code>
								</span>
							</li>
							<li className="flex gap-3">
								<span className="flex-shrink-0 flex items-center justify-center h-6 w-6 rounded-full text-xs font-medium text-white bg-primary-600">
									3
								</span>
								<span>
									Request scopes:{" "}
									<code className="bg-secondary-100 dark:bg-secondary-700 px-1 rounded">
										openid email profile groups
									</code>{" "}
									(or equivalent for your IdP)
								</span>
							</li>
							<li className="flex gap-3">
								<span className="flex-shrink-0 flex items-center justify-center h-6 w-6 rounded-full text-xs font-medium text-white bg-primary-600">
									4
								</span>
								<span>
									<strong>Authentik users:</strong> Create a Scope Mapping to
									add groups to the token. Go to Customization &gt; Property
									Mappings &gt; Create &gt; Scope Mapping. Use scope
									&quot;profile&quot; and expression:{" "}
									<code className="bg-secondary-100 dark:bg-secondary-700 px-1 rounded block mt-1">
										{`return {"groups": [str(g.name) for g in request.user.ak_groups.all()]}`}
									</code>
									Assign this mapping to your OAuth2 provider.
								</span>
							</li>
							<li className="flex gap-3">
								<span className="flex-shrink-0 flex items-center justify-center h-6 w-6 rounded-full text-xs font-medium text-white bg-primary-600">
									5
								</span>
								<span>
									Copy Issuer URL, Client ID, and Client Secret into the fields
									above
								</span>
							</li>
						</ol>
					</div>
				)}
			</div>
		</div>
	);
};

export default OidcSettings;
