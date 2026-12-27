import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import {
	Ban,
	CheckCircle,
	CheckSquare,
	Circle,
	Edit,
	Eye,
	EyeOff,
	Info,
	Key,
	Link2,
	RefreshCw,
	Search,
	Shield,
	ShieldOff,
	Square,
	Trash2,
	User,
	UserCog,
	UserPlus,
	X,
} from "lucide-react";
import { useEffect, useId, useRef, useState } from "react";
import { useSearchParams } from "react-router-dom";
import { useAuth } from "../../contexts/AuthContext";
import { useConfirm } from "../../contexts/ConfirmContext";
import { useSettings } from "../../contexts/SettingsContext";
import { useToast } from "../../contexts/ToastContext";
import { isClientUser } from "../../ee/msp/clientUser";
import {
	EditClientUserModal,
	MakeStaffModal,
	AddUserModal as MspAddUserModal,
	WaitingAccounts,
} from "../../ee/msp/lazy";
import AccessCell from "../../ee/msp/manage/AccessCell";
import AccessFilter, {
	useAccessFilter,
} from "../../ee/msp/manage/AccessFilter";
import AccessSection from "../../ee/msp/manage/AccessSection";
import { NewAccountsNote } from "../../ee/msp/manage/NewAccountsNote";
import {
	useNewAccountsWait,
	useUserAccess,
} from "../../ee/msp/manage/useClientDirectory";
import { useInWorkspace } from "../../ee/msp/workspaces/useInWorkspace";
import { mcpStatusQuery } from "../../queries/pageQueries";
import {
	adminUsersAPI,
	formatDate,
	formatDateOnly,
	permissionsAPI,
	settingsAPI,
} from "../../utils/api";
import { isRenderableAvatarSrc } from "../../utils/avatar";
import {
	calendarAPI,
	feedCheckFailedMessage,
	feedDeletionMessage,
	keepsCalendarFeeds,
} from "../../utils/calendarApi";
import { emailError } from "../../utils/email";
import { failedToLoad, isUnknown, loadState } from "../../utils/loadErrors";
import { usernameAtError } from "../../utils/username";
import LoadError from "../LoadError";
import UserMcpConnectionsModal from "../mcp/UserMcpConnectionsModal";
import ModalPortal from "../ui/ModalPortal";
import TableShell from "../ui/TableShell";
import Toggle from "../ui/Toggle";
import Tooltip from "../ui/Tooltip";
import { useDialogFocus } from "../ui/useDialogFocus";
import ConfirmUserEmail from "./ConfirmUserEmail";

// Mirrors roleCovers and roleOutranks in role_guard.go on the server.
const roleCovers = (roles, callerRole, targetRole) => {
	if (callerRole === "superadmin") return true;
	const caller = roles?.find((r) => r.role === callerRole);
	if (!caller) return false;
	const target = roles.find((r) => r.role === targetRole);
	if (!target) return targetRole !== "admin" && targetRole !== "superadmin";
	return Object.entries(target).every(
		([key, value]) =>
			!key.startsWith("can_") || value !== true || caller[key] === true,
	);
};

const roleOutranks = (roles, callerRole, targetRole) =>
	callerRole === "superadmin" ||
	(roleCovers(roles, callerRole, targetRole) &&
		!roleCovers(roles, targetRole, callerRole));

const outranksUser = (roles, actor, target) =>
	!!actor &&
	actor.id !== target.id &&
	roleOutranks(roles, actor.role, target.role);

const formatRole = (role) => {
	if (!role) return "";
	if (role === "superadmin") return "Super Admin";
	return role.charAt(0).toUpperCase() + role.slice(1).replaceAll("_", " ");
};

const roleBadgeClass = (role) => {
	switch (role) {
		case "superadmin":
			return "bg-amber-100 text-amber-800 dark:bg-amber-900 dark:text-amber-200";
		case "admin":
			return "bg-primary-100 text-primary-800 dark:bg-primary-900 dark:text-primary-200";
		case "host_manager":
			return "bg-green-100 text-green-800 dark:bg-green-900 dark:text-green-200";
		case "readonly":
			return "bg-yellow-100 text-yellow-800 dark:bg-yellow-900 dark:text-yellow-200";
		default:
			return "bg-secondary-100 text-secondary-800 dark:bg-secondary-700 dark:text-secondary-200";
	}
};

const RoleBadge = ({ role }) => (
	<span
		className={`inline-flex items-center px-2 py-0.5 rounded-md text-xs font-medium ${roleBadgeClass(role)}`}
	>
		<Shield className="h-3 w-3 mr-1" />
		{formatRole(role)}
	</span>
);

const StatusIcon = ({ active }) =>
	active ? (
		<span
			role="img"
			aria-label="Active"
			title="Active"
			className="inline-flex text-success-600 dark:text-success-400"
		>
			<CheckCircle className="h-5 w-5" aria-hidden="true" />
		</span>
	) : (
		<span
			role="img"
			aria-label="Inactive"
			title="Inactive"
			className="inline-flex text-secondary-400 dark:text-secondary-500"
		>
			<Ban className="h-5 w-5" aria-hidden="true" />
		</span>
	);

const ACTION_TONES = {
	neutral:
		"text-secondary-500 hover:text-secondary-900 dark:text-secondary-300 dark:hover:text-white",
	primary:
		"text-primary-600 hover:text-primary-800 dark:text-primary-400 dark:hover:text-primary-300",
	warning:
		"text-warning-600 hover:text-warning-700 dark:text-warning-400 dark:hover:text-warning-300",
	danger:
		"text-danger-600 hover:text-danger-700 dark:text-danger-400 dark:hover:text-danger-300",
};

const unavailableName = (label, disabled, reason) =>
	disabled && reason
		? `${label} (unavailable: ${reason.charAt(0).toLowerCase()}${reason.slice(1)})`
		: label;

const RowAction = ({
	icon: Icon,
	label,
	reason,
	onClick,
	disabled = false,
	tone,
}) => {
	const button = (
		<button
			type="button"
			onClick={onClick}
			disabled={disabled}
			aria-label={unavailableName(label, disabled, reason)}
			className={`inline-flex h-8 w-8 items-center justify-center rounded-md hover:bg-secondary-100 dark:hover:bg-secondary-700 disabled:opacity-40 disabled:cursor-not-allowed ${
				disabled ? "pointer-events-none" : ""
			} ${ACTION_TONES[tone]}`}
		>
			<Icon className="h-4 w-4" />
		</button>
	);
	return (
		<Tooltip
			content={disabled && reason ? reason : label}
			side="top"
			variant="label"
		>
			{disabled ? <span className="inline-flex">{button}</span> : button}
		</Tooltip>
	);
};

export const DEFAULT_PASSWORD_POLICY = {
	min_length: 8,
	require_uppercase: true,
	require_lowercase: true,
	require_number: true,
	require_special: true,
};

export const usePasswordPolicy = () =>
	useQuery({
		queryKey: ["passwordPolicy"],
		queryFn: async () => {
			const res = await fetch("/api/v1/settings/login-settings");
			const data = res.ok ? await res.json() : {};
			const p = data?.password_policy;
			if (!p || typeof p.min_length !== "number")
				return DEFAULT_PASSWORD_POLICY;
			return {
				min_length: p.min_length,
				require_uppercase: p.require_uppercase !== false,
				require_lowercase: p.require_lowercase !== false,
				require_number: p.require_number !== false,
				require_special: p.require_special !== false,
			};
		},
		staleTime: 5 * 60 * 1000,
	});

export const passwordRules = (policy) =>
	[
		{
			key: "length",
			label: `At least ${policy.min_length} characters`,
			test: (v) => v.length >= policy.min_length,
		},
		policy.require_uppercase && {
			key: "upper",
			label: "An uppercase letter",
			test: (v) => /[A-Z]/.test(v),
		},
		policy.require_lowercase && {
			key: "lower",
			label: "A lowercase letter",
			test: (v) => /[a-z]/.test(v),
		},
		policy.require_number && {
			key: "number",
			label: "A number",
			test: (v) => /[0-9]/.test(v),
		},
		policy.require_special && {
			key: "special",
			label: "A special character",
			test: (v) => /[^A-Za-z0-9]/.test(v),
		},
	].filter(Boolean);

export const ModalShell = ({
	title,
	icon: Icon,
	onClose,
	onSubmit,
	footer,
	initialFocusRef,
	children,
}) => {
	const panelRef = useRef(null);
	const titleId = useId();
	useDialogFocus(panelRef, { isOpen: true, onClose, initialFocusRef });

	return (
		<ModalPortal>
			<div className="fixed inset-0 bg-black/50 flex items-center justify-center z-[120] p-4">
				<button
					type="button"
					tabIndex={-1}
					onClick={onClose}
					className="fixed inset-0 cursor-default"
					aria-label="Close dialog"
				/>
				<div
					ref={panelRef}
					role="dialog"
					aria-modal="true"
					aria-labelledby={titleId}
					className="relative z-10 bg-white dark:bg-secondary-800 rounded-lg shadow-xl w-full max-w-lg max-h-[90vh] flex flex-col"
				>
					<form
						onSubmit={onSubmit}
						noValidate
						className="flex flex-col min-h-0 flex-1"
					>
						<div className="px-6 py-4 border-b border-secondary-200 dark:border-secondary-600 flex items-center justify-between flex-shrink-0">
							<h3
								id={titleId}
								className="text-lg font-medium text-secondary-900 dark:text-white flex items-center gap-2"
							>
								<Icon className="h-5 w-5 text-primary-600 dark:text-primary-400" />
								{title}
							</h3>
							<button
								type="button"
								onClick={onClose}
								aria-label="Close"
								className="p-1 rounded hover:bg-secondary-100 dark:hover:bg-secondary-700 text-secondary-400 hover:text-secondary-600 dark:hover:text-secondary-200 min-h-[44px] min-w-[44px] md:min-h-0 md:min-w-0 inline-flex items-center justify-center"
							>
								<X className="h-5 w-5" />
							</button>
						</div>
						<div className="px-6 py-5 space-y-4 overflow-y-auto flex-1">
							{children}
						</div>
						<div className="px-6 py-4 border-t border-secondary-200 dark:border-secondary-600 flex justify-end gap-3 flex-shrink-0">
							{footer}
						</div>
					</form>
				</div>
			</div>
		</ModalPortal>
	);
};

export const Field = ({ id, label, required, hint, error, children }) => (
	<div>
		<label htmlFor={id} className="label mb-1">
			{label}
			{required && (
				<span
					className="text-danger-600 dark:text-danger-400"
					aria-hidden="true"
				>
					{" "}
					*
				</span>
			)}
		</label>
		{children}
		{error ? (
			<p
				id={`${id}-error`}
				className="mt-1 text-xs text-danger-600 dark:text-danger-400"
			>
				{error}
			</p>
		) : hint ? (
			<p
				id={`${id}-hint`}
				className="mt-1 text-xs text-secondary-500 dark:text-secondary-400"
			>
				{hint}
			</p>
		) : null}
	</div>
);

export const fieldProps = (id, error, hint) => ({
	id,
	"aria-invalid": error ? true : undefined,
	"aria-describedby": error ? `${id}-error` : hint ? `${id}-hint` : undefined,
	className: `input ${
		error
			? "border-danger-500 focus:border-danger-500 focus:ring-danger-500"
			: ""
	}`,
});

const rolesListQuery = {
	queryKey: ["rolePermissions"],
	queryFn: () => permissionsAPI.getRoles().then((res) => res.data),
};

const RolesLoadError = () => (
	<LoadError query={useQuery(rolesListQuery)} what="the roles" compact />
);

const RoleOptions = ({ roles, current }) =>
	roles && Array.isArray(roles) && roles.length > 0 ? (
		roles.map((role) => (
			<option key={role.role} value={role.role}>
				{formatRole(role.role)}
			</option>
		))
	) : (
		<option value={current}>{formatRole(current)}</option>
	);

const MOBILE_ACTION =
	"flex-1 inline-flex items-center justify-center gap-1.5 min-h-[44px] px-2 rounded-md text-sm font-medium hover:bg-secondary-100 dark:hover:bg-secondary-700 disabled:opacity-40 disabled:cursor-not-allowed";

const UserAvatar = ({ user, size }) =>
	isRenderableAvatarSrc(user.avatar_url) ? (
		<img
			src={user.avatar_url}
			alt=""
			className={`${size} rounded-full object-cover flex-shrink-0`}
		/>
	) : (
		<div
			className={`${size} rounded-full bg-primary-100 dark:bg-primary-900 flex items-center justify-center flex-shrink-0`}
		>
			<User className="h-4 w-4 text-primary-600 dark:text-primary-400" />
		</div>
	);

const YouBadge = () => (
	<span className="inline-flex items-center px-1.5 py-0.5 rounded-md text-xs font-medium bg-blue-100 text-blue-800 dark:bg-blue-900 dark:text-blue-200 flex-shrink-0">
		You
	</span>
);

const UsersTab = () => {
	const confirm = useConfirm();
	const toast = useToast();
	const [showAddModal, setShowAddModal] = useState(false);
	const [editingUser, setEditingUser] = useState(null);
	const [editingClientUser, setEditingClientUser] = useState(null);
	const [releasedUser, setReleasedUser] = useState(null);
	const userAccess = useUserAccess();
	const accessFilter = useAccessFilter(userAccess);
	const newAccountsWait = useNewAccountsWait();
	const [resetPasswordUser, setResetPasswordUser] = useState(null);
	const [resetTfaUser, setResetTfaUser] = useState(null);
	const [mcpUser, setMcpUser] = useState(null);
	const queryClient = useQueryClient();
	const { user: currentUser, canManageUsers } = useAuth();
	const mayManageUsers = canManageUsers?.() === true;
	const { data: mcpStatus } = useQuery({
		...mcpStatusQuery,
		enabled: mayManageUsers,
	});
	const showMcp = mayManageUsers && mcpStatus?.configured === true;
	const { settings: publicSettings } = useSettings();
	const inWorkspace = useInWorkspace();
	const signupHidden =
		inWorkspace ||
		publicSettings?.admin_mode ||
		publicSettings?.signup_available === false;
	const defaultRoleId = useId();
	const [signupFormData, setSignupFormData] = useState({
		signupEnabled: false,
		defaultUserRole: "user",
	});

	// Fetch OIDC config to determine if OIDC is enabled
	const { data: oidcConfig } = useQuery({
		queryKey: ["oidcConfig"],
		queryFn: async () => {
			const response = await fetch("/api/v1/auth/oidc/config");
			if (response.ok) {
				return response.json();
			}
			return { enabled: false };
		},
	});

	const isOIDCEnabled = oidcConfig?.enabled || false;
	const isOIDCSyncRoles = isOIDCEnabled && (oidcConfig?.syncRoles || false);

	// Listen for the header button event to open add modal (only blocked when OIDC sync roles is active)
	useEffect(() => {
		const handleOpenAddModal = () => {
			if (!isOIDCSyncRoles || userAccess.canManage) {
				setShowAddModal(true);
			}
		};
		window.addEventListener("openAddUserModal", handleOpenAddModal);
		return () =>
			window.removeEventListener("openAddUserModal", handleOpenAddModal);
	}, [isOIDCSyncRoles, userAccess.canManage]);

	// Fetch users
	const usersQuery = useQuery({
		queryKey: ["users"],
		queryFn: () => adminUsersAPI.list().then((res) => res.data.data),
	});

	const { data: users, isLoading } = usersQuery;

	const [searchParams, setSearchParams] = useSearchParams();
	const searchParam = searchParams.get("search");
	const [searchTerm, setSearchTerm] = useState(() => searchParam || "");
	const [debouncedSearch, setDebouncedSearch] = useState(() =>
		(searchParam || "").trim(),
	);

	useEffect(() => {
		if (searchParam === null) return;
		setSearchTerm((prev) => (prev.trim() === searchParam ? prev : searchParam));
	}, [searchParam]);

	useEffect(() => {
		const timer = setTimeout(() => setDebouncedSearch(searchTerm.trim()), 400);
		return () => clearTimeout(timer);
	}, [searchTerm]);

	useEffect(() => {
		if ((searchParam || "") === debouncedSearch) return;
		setSearchParams(
			(prev) => {
				const next = new URLSearchParams(prev);
				if (debouncedSearch) next.set("search", debouncedSearch);
				else next.delete("search");
				return next;
			},
			{ replace: true },
		);
	}, [debouncedSearch, searchParam, setSearchParams]);

	const wantsAdd =
		searchParams.get("add") === "1" && userAccess.canManage === true;
	useEffect(() => {
		if (!wantsAdd) return;
		setShowAddModal(true);
		setSearchParams(
			(prev) => {
				const next = new URLSearchParams(prev);
				next.delete("add");
				return next;
			},
			{ replace: true },
		);
	}, [wantsAdd, setSearchParams]);

	const q = debouncedSearch.toLowerCase();
	const visibleUsers = (Array.isArray(users) ? users : [])
		.filter(accessFilter.matches)
		.filter(
			(u) =>
				!q ||
				[
					u.username,
					u.email,
					u.first_name,
					u.last_name,
					userAccess.of(u).clientName,
				]
					.filter(Boolean)
					.some((v) => v.toLowerCase().includes(q)),
		);

	// Fetch available roles
	const rolesQuery = useQuery(rolesListQuery);

	const { data: roles, isLoading: rolesLoading } = rolesQuery;

	// Fetch current settings for user registration
	const settingsQuery = useQuery({
		queryKey: ["settings"],
		queryFn: () => settingsAPI.get().then((res) => res.data),
	});
	const { data: settings } = settingsQuery;

	useEffect(() => {
		if (!settings) return;
		setSignupFormData({
			signupEnabled: settings.signup_enabled === true,
			defaultUserRole: settings.default_user_role || "user",
		});
	}, [settings]);

	// Delete user mutation
	const deleteUserMutation = useMutation({
		mutationFn: adminUsersAPI.delete,
		onSuccess: () => {
			queryClient.invalidateQueries({ queryKey: ["users"] });
		},
	});

	// Update user mutation
	// The modal awaits this, so it must be mutateAsync: mutate() swallows
	// rejections and the await would resolve on failure.
	const updateUserMutation = useMutation({
		mutationFn: ({ id, data }) => adminUsersAPI.update(id, data),
		onSuccess: () => {
			queryClient.invalidateQueries({ queryKey: ["users"] });
			setEditingUser(null);
		},
		onError: (error) => {
			console.error("Failed to update user:", error);
		},
	});

	const unlinkOidcMutation = useMutation({
		mutationFn: (userId) =>
			adminUsersAPI.unlinkOidc(userId).then((res) => res.data),
		onSuccess: (data, userId) => {
			queryClient.invalidateQueries({ queryKey: ["users"] });
			setEditingUser((current) =>
				current?.id === userId
					? {
							...current,
							oidc_linked: false,
							oidc_provider: undefined,
							oidc_relink_allowed_until: data?.relink_allowed_until,
						}
					: current,
			);
		},
	});

	const unlinkDiscordMutation = useMutation({
		mutationFn: (userId) => adminUsersAPI.unlinkDiscord(userId),
		onSuccess: (_data, userId) => {
			queryClient.invalidateQueries({ queryKey: ["users"] });
			setEditingUser((current) =>
				current?.id === userId
					? { ...current, discord_linked: false }
					: current,
			);
		},
	});

	const unlinkPortalMutation = useMutation({
		mutationFn: (userId) =>
			adminUsersAPI.unlinkPortal(userId).then((res) => res.data),
		onSuccess: (data, userId) => {
			queryClient.invalidateQueries({ queryKey: ["users"] });
			setEditingUser((current) =>
				current?.id === userId
					? {
							...current,
							portal_linked: false,
							portal_relink_allowed_until: data?.relink_allowed_until,
						}
					: current,
			);
		},
	});

	// Reset password mutation
	const resetPasswordMutation = useMutation({
		mutationFn: ({ userId, newPassword }) =>
			adminUsersAPI.resetPassword(userId, newPassword),
		onSuccess: () => {
			queryClient.invalidateQueries({ queryKey: ["users"] });
			setResetPasswordUser(null);
		},
		onError: (error) => {
			console.error("Failed to reset password:", error);
		},
	});

	const resetTfaMutation = useMutation({
		mutationFn: ({ userId, password, tfaToken, newPassword }) =>
			adminUsersAPI.resetTfa(userId, { password, tfaToken, newPassword }),
		onSuccess: () => {
			queryClient.invalidateQueries({ queryKey: ["users"] });
		},
	});

	// Update settings mutation for user registration
	const updateSignupSettingsMutation = useMutation({
		mutationFn: (data) => {
			return settingsAPI.update(data).then((res) => res.data);
		},
		onSuccess: () => {
			queryClient.invalidateQueries({ queryKey: ["settings"] });
			toast.success("Registration settings saved");
		},
		onError: (error) => {
			queryClient.invalidateQueries({ queryKey: ["settings"] });
			toast.error(
				error.response?.data?.error || "Failed to save registration settings",
			);
		},
	});

	const saveSignup = (changes) => {
		const previous = signupFormData;
		const next = { ...previous, ...changes };
		setSignupFormData(next);
		updateSignupSettingsMutation.mutate(
			{
				signupEnabled: next.signupEnabled,
				defaultUserRole: next.defaultUserRole,
			},
			{ onError: () => setSignupFormData(previous) },
		);
	};

	const adminCount = Array.isArray(users)
		? users.filter((u) => u.role === "admin").length
		: 0;
	const deleteBlockedReason = (user) => {
		if (user.id === currentUser?.id) return "Cannot delete your own account";
		if (user.role === "admin" && adminCount === 1)
			return "Cannot delete the last admin user";
		return null;
	};

	const handleDeleteUser = async (userId, username) => {
		const confirmed = await confirm({
			title: "Delete user",
			message: `Are you sure you want to delete user "${username}"?`,
			confirmLabel: "Delete user",
		});
		if (!confirmed) return;

		try {
			await deleteUserMutation.mutateAsync(userId);
			toast.success(`User "${username}" deleted`);
		} catch (error) {
			console.error("Failed to delete user:", error);
			toast.error(error.response?.data?.error || "Failed to delete user");
		}
	};

	const handleUserCreated = () => {
		queryClient.invalidateQueries({ queryKey: ["users"] });
		setShowAddModal(false);
	};

	const handleEditUser = (user) => {
		if (userAccess.editable(user)) {
			setEditingClientUser(user);
			return;
		}
		openAccountDetails(user);
	};

	const openAccessForm = (user, open) => () => {
		setEditingUser(null);
		open(user);
	};

	const accessSection = (user) => {
		if (
			userAccess.canMakeExternal(user) &&
			outranksUser(roles, currentUser, user)
		) {
			return (
				<AccessSection
					access={userAccess.of(user)}
					onMakeExternal={openAccessForm(user, setEditingClientUser)}
				/>
			);
		}
		return userAccess.canMakeInternal(user) && !userAccess.editable(user) ? (
			<AccessSection
				access={userAccess.of(user)}
				onMakeInternal={openAccessForm(user, setReleasedUser)}
			/>
		) : null;
	};

	const openAccountDetails = (user) => {
		setEditingClientUser(null);
		// Reset editingUser first to force re-render with fresh data
		setEditingUser(null);
		// Use setTimeout to ensure the modal re-initializes with fresh data
		setTimeout(() => {
			setEditingUser(user);
		}, 0);
	};

	const handleResetPassword = (user) => {
		setResetPasswordUser(user);
	};

	const handleTfaReset = (username, withTempPassword) => {
		setResetTfaUser(null);
		toast.success(
			withTempPassword
				? `Two-factor authentication reset and temporary password set for "${username}"`
				: `Two-factor authentication reset for "${username}"`,
		);
	};

	const currentUserTfaEnabled = Array.isArray(users)
		? users.find((u) => u.id === currentUser?.id)?.tfa_enabled
		: undefined;

	if (isLoading || accessFilter.loading) {
		return (
			<div className="flex items-center justify-center h-64">
				<RefreshCw className="h-8 w-8 animate-spin text-primary-600" />
			</div>
		);
	}

	if (failedToLoad(usersQuery)) {
		return <LoadError query={usersQuery} what="the users" />;
	}

	return (
		<div className="space-y-6">
			{userAccess.someWait && <WaitingAccounts />}

			{Array.isArray(users) && users.length > 0 && (
				<div className="flex flex-col gap-2 sm:flex-row">
					<div className="relative min-w-0 flex-1">
						<Search className="absolute left-3 top-1/2 transform -translate-y-1/2 h-4 w-4 text-secondary-400 dark:text-white" />
						<input
							type="text"
							value={searchTerm}
							onChange={(e) => setSearchTerm(e.target.value)}
							placeholder="Search users..."
							aria-label="Search users"
							className="pl-10 pr-4 py-2 w-full min-h-[44px] md:min-h-0 border border-secondary-300 dark:border-secondary-600 rounded-lg focus:ring-2 focus:ring-primary-500 focus:border-primary-500 bg-white dark:bg-secondary-800 text-secondary-900 dark:text-white placeholder-secondary-500 dark:placeholder-secondary-400"
						/>
					</div>
					{userAccess.shown && (
						<AccessFilter filter={accessFilter} clients={userAccess.clients} />
					)}
				</div>
			)}

			{/* Users Table */}
			<div className="bg-white dark:bg-secondary-800 shadow overflow-hidden sm:rounded-lg">
				{visibleUsers.length > 0 ? (
					<>
						{/* Mobile Card Layout */}
						<div className="md:hidden space-y-3 p-2">
							{visibleUsers.map((user) => {
								const deleteBlocked = deleteBlockedReason(user);
								return (
									<div key={user.id} className="card p-4 space-y-3">
										<div className="flex items-center gap-3">
											<UserAvatar user={user} size="h-10 w-10" />
											<div className="flex-1 min-w-0">
												<div className="flex items-center gap-2">
													<div className="text-base font-semibold text-secondary-900 dark:text-white truncate">
														{user.username}
													</div>
													{user.id === currentUser?.id && <YouBadge />}
												</div>
												<div className="text-sm text-secondary-500 dark:text-secondary-400 truncate">
													{user.email}
												</div>
											</div>
										</div>

										<div className="flex items-center justify-between gap-2">
											<RoleBadge role={userAccess.of(user).role} />
											<span className="inline-flex items-center gap-1.5 text-sm text-secondary-700 dark:text-secondary-200">
												<StatusIcon active={user.is_active} />
												<span aria-hidden="true">
													{user.is_active ? "Active" : "Inactive"}
												</span>
											</span>
										</div>

										<dl className="grid grid-cols-2 gap-2 pt-2 border-t border-secondary-200 dark:border-secondary-600 text-sm">
											{userAccess.shown && (
												<div className="col-span-2">
													<dt className="text-secondary-500 dark:text-secondary-400">
														Access
													</dt>
													<dd className="mt-1 text-secondary-900 dark:text-white">
														<AccessCell
															user={user}
															access={userAccess.of(user)}
															canManage={userAccess.canManage}
														/>
													</dd>
												</div>
											)}
											<div>
												<dt className="text-secondary-500 dark:text-secondary-400">
													Created
												</dt>
												<dd className="text-secondary-900 dark:text-white">
													{formatDateOnly(user.created_at)}
												</dd>
											</div>
											<div>
												<dt className="text-secondary-500 dark:text-secondary-400">
													Last login
												</dt>
												<dd className="text-secondary-900 dark:text-white">
													{user.last_login
														? formatDateOnly(user.last_login)
														: "Never"}
												</dd>
											</div>
										</dl>

										<div className="flex flex-wrap gap-1 pt-2 border-t border-secondary-200 dark:border-secondary-600">
											<button
												type="button"
												onClick={() => handleEditUser(user)}
												aria-label={`Edit ${user.username}`}
												className={`${MOBILE_ACTION} ${ACTION_TONES.neutral}`}
											>
												<Edit className="h-4 w-4" />
												Edit
											</button>
											{user.id !== currentUser?.id && (
												<button
													type="button"
													onClick={() => handleResetPassword(user)}
													disabled={!user.is_active}
													aria-label={unavailableName(
														`Reset password for ${user.username}`,
														!user.is_active,
														"Cannot reset password for inactive user",
													)}
													className={`${MOBILE_ACTION} ${ACTION_TONES.primary}`}
												>
													<Key className="h-4 w-4" />
													Password
												</button>
											)}
											{user.tfa_enabled &&
												outranksUser(roles, currentUser, user) && (
													<button
														type="button"
														onClick={() => setResetTfaUser(user)}
														aria-label={`Reset two-factor authentication for ${user.username}`}
														className={`${MOBILE_ACTION} ${ACTION_TONES.warning}`}
													>
														<ShieldOff className="h-4 w-4" />
														2FA
													</button>
												)}
											{showMcp && (
												<button
													type="button"
													onClick={() => setMcpUser(user)}
													aria-label={`AI assistant connections for ${user.username}`}
													className={`${MOBILE_ACTION} ${ACTION_TONES.neutral}`}
												>
													<Link2 className="h-4 w-4" />
													AI apps
												</button>
											)}
											<button
												type="button"
												onClick={() => handleDeleteUser(user.id, user.username)}
												disabled={Boolean(deleteBlocked)}
												aria-label={unavailableName(
													`Delete ${user.username}`,
													Boolean(deleteBlocked),
													deleteBlocked,
												)}
												className={`${MOBILE_ACTION} ${ACTION_TONES.danger}`}
											>
												<Trash2 className="h-4 w-4" />
												Delete
											</button>
										</div>
									</div>
								);
							})}
						</div>

						{/* Desktop Table Layout */}
						<TableShell className="hidden md:block">
							<table className="min-w-full divide-y divide-secondary-200 dark:divide-secondary-600">
								<thead className="bg-secondary-50 dark:bg-secondary-700">
									<tr>
										<th
											scope="col"
											className="px-4 py-2.5 text-left text-xs font-medium text-secondary-500 dark:text-white"
										>
											User
										</th>
										<th
											scope="col"
											className="px-4 py-2.5 text-left text-xs font-medium text-secondary-500 dark:text-white"
										>
											Role
										</th>
										{userAccess.shown && (
											<th
												scope="col"
												className="px-4 py-2.5 text-left text-xs font-medium text-secondary-500 dark:text-white"
											>
												Access
											</th>
										)}
										<th
											scope="col"
											className="w-px px-3 py-2.5 text-left text-xs font-medium text-secondary-500 dark:text-white"
										>
											Status
										</th>
										<th
											scope="col"
											className="px-4 py-2.5 text-left text-xs font-medium text-secondary-500 dark:text-white"
										>
											Created
										</th>
										<th
											scope="col"
											className="px-4 py-2.5 text-left text-xs font-medium text-secondary-500 dark:text-white"
										>
											Last login
										</th>
										<th
											scope="col"
											className="px-4 py-2.5 text-right text-xs font-medium text-secondary-500 dark:text-white"
										>
											Actions
										</th>
									</tr>
								</thead>
								<tbody className="bg-white dark:bg-secondary-800 divide-y divide-secondary-200 dark:divide-secondary-600">
									{visibleUsers.map((user) => {
										const deleteBlocked = deleteBlockedReason(user);
										return (
											<tr
												key={user.id}
												className="hover:bg-secondary-50 dark:hover:bg-secondary-700"
											>
												<td className="px-4 py-2.5 whitespace-nowrap">
													<div className="flex items-center gap-3 min-w-0">
														<UserAvatar user={user} size="h-8 w-8" />
														<div className="min-w-0">
															<div className="flex items-center gap-2">
																<span className="text-sm font-medium text-secondary-900 dark:text-white">
																	{user.username}
																</span>
																{user.id === currentUser?.id && <YouBadge />}
															</div>
															<div className="text-xs text-secondary-500 dark:text-secondary-400 truncate max-w-[18rem]">
																{user.email}
															</div>
														</div>
													</div>
												</td>
												<td className="px-4 py-2.5 whitespace-nowrap">
													<RoleBadge role={userAccess.of(user).role} />
												</td>
												{userAccess.shown && (
													<td className="px-4 py-2.5 text-sm text-secondary-900 dark:text-white">
														<AccessCell
															user={user}
															access={userAccess.of(user)}
															canManage={userAccess.canManage}
														/>
													</td>
												)}
												<td className="px-3 py-2.5 whitespace-nowrap">
													<StatusIcon active={user.is_active} />
												</td>
												<td className="px-4 py-2.5 whitespace-nowrap text-sm text-secondary-600 dark:text-secondary-300">
													{formatDateOnly(user.created_at)}
												</td>
												<td className="px-4 py-2.5 whitespace-nowrap text-sm text-secondary-600 dark:text-secondary-300">
													{user.last_login ? (
														formatDateOnly(user.last_login)
													) : (
														<span className="text-secondary-400 dark:text-secondary-500">
															Never
														</span>
													)}
												</td>
												<td className="px-4 py-2.5 whitespace-nowrap">
													<div className="flex items-center justify-end gap-1">
														<RowAction
															icon={Edit}
															label={`Edit ${user.username}`}
															onClick={() => handleEditUser(user)}
															tone="neutral"
														/>
														{user.id !== currentUser?.id && (
															<RowAction
																icon={Key}
																label={`Reset password for ${user.username}`}
																reason="Cannot reset password for inactive user"
																onClick={() => handleResetPassword(user)}
																disabled={!user.is_active}
																tone="primary"
															/>
														)}
														{user.tfa_enabled &&
															outranksUser(roles, currentUser, user) && (
																<RowAction
																	icon={ShieldOff}
																	label={`Reset two-factor authentication for ${user.username}`}
																	onClick={() => setResetTfaUser(user)}
																	tone="warning"
																/>
															)}
														{showMcp && (
															<RowAction
																icon={Link2}
																label={`AI assistant connections for ${user.username}`}
																onClick={() => setMcpUser(user)}
																tone="neutral"
															/>
														)}
														<RowAction
															icon={Trash2}
															label={`Delete ${user.username}`}
															reason={deleteBlocked}
															onClick={() =>
																handleDeleteUser(user.id, user.username)
															}
															disabled={Boolean(deleteBlocked)}
															tone="danger"
														/>
													</div>
												</td>
											</tr>
										);
									})}
								</tbody>
							</table>
						</TableShell>
					</>
				) : (
					<div className="p-12 text-center">
						{accessFilter.client && !q ? (
							<>
								<User className="h-12 w-12 text-secondary-400 mx-auto mb-4" />
								<p className="text-secondary-500 dark:text-white">
									{accessFilter.client.name} has no users yet
								</p>
							</>
						) : Array.isArray(users) && users.length > 0 ? (
							<>
								<Search className="h-12 w-12 text-secondary-400 mx-auto mb-4" />
								<p className="text-secondary-500 dark:text-white">
									No users match your{" "}
									{accessFilter.value ? "filters" : "search"}
								</p>
								<p className="text-sm text-secondary-400 dark:text-white mt-2">
									Try adjusting your search terms
									{accessFilter.value && " or filters"}
								</p>
							</>
						) : (
							<>
								<User className="h-12 w-12 text-secondary-400 mx-auto mb-4" />
								<p className="text-secondary-500 dark:text-white">
									No users found
								</p>
								<p className="text-sm text-secondary-400 dark:text-white mt-2">
									Click "Add User" to create the first user
								</p>
							</>
						)}
					</div>
				)}
			</div>

			{/* Add User Modal - only hidden when OIDC sync roles is active */}
			{userAccess.canManage
				? showAddModal && (
						<MspAddUserModal
							clientId={accessFilter.client?.id}
							onlyExternal={isOIDCSyncRoles}
							onClose={() => setShowAddModal(false)}
						/>
					)
				: !isOIDCSyncRoles && (
						<AddUserModal
							isOpen={showAddModal}
							onClose={() => setShowAddModal(false)}
							onUserCreated={handleUserCreated}
							roles={roles}
						/>
					)}

			{editingClientUser && (
				<EditClientUserModal
					user={editingClientUser}
					onClose={() => setEditingClientUser(null)}
					onAccountDetails={openAccountDetails}
				/>
			)}

			{releasedUser && (
				<MakeStaffModal
					user={releasedUser}
					onClose={() => setReleasedUser(null)}
				/>
			)}

			{/* Edit User Modal */}
			{editingUser && (
				<EditUserModal
					user={editingUser}
					isOpen={!!editingUser}
					onClose={() => setEditingUser(null)}
					onUpdateUser={updateUserMutation.mutateAsync}
					isLoading={updateUserMutation.isPending}
					onUnlinkOidc={unlinkOidcMutation.mutateAsync}
					isUnlinkingOidc={unlinkOidcMutation.isPending}
					canUnlinkDiscord={outranksUser(roles, currentUser, editingUser)}
					onUnlinkDiscord={unlinkDiscordMutation.mutateAsync}
					isUnlinkingDiscord={unlinkDiscordMutation.isPending}
					onResetPassword={() => handleResetPassword(editingUser)}
					canUnlinkPortal={
						currentUser?.role === "superadmin" &&
						currentUser?.id !== editingUser.id
					}
					onUnlinkPortal={unlinkPortalMutation.mutateAsync}
					isUnlinkingPortal={unlinkPortalMutation.isPending}
					roles={roles}
					accessSection={accessSection(editingUser)}
				/>
			)}

			{/* Reset Password Modal */}
			{resetPasswordUser && (
				<ResetPasswordModal
					user={resetPasswordUser}
					isOpen={!!resetPasswordUser}
					onClose={() => setResetPasswordUser(null)}
					onPasswordReset={resetPasswordMutation.mutateAsync}
					isLoading={resetPasswordMutation.isPending}
				/>
			)}

			{mcpUser && showMcp && (
				<UserMcpConnectionsModal
					user={mcpUser}
					onClose={() => setMcpUser(null)}
				/>
			)}

			{resetTfaUser && (
				<ResetTfaModal
					user={resetTfaUser}
					onClose={() => setResetTfaUser(null)}
					onReset={resetTfaMutation.mutateAsync}
					onSuccess={handleTfaReset}
					isLoading={resetTfaMutation.isPending}
					actorHasPassword={currentUser?.has_password !== false}
					actorTfaEnabled={currentUserTfaEnabled}
				/>
			)}

			{/* OIDC Info Banner - only show when OIDC sync roles is active */}
			{isOIDCSyncRoles && (
				<div className="bg-blue-50 dark:bg-blue-900/20 border border-blue-200 dark:border-blue-800 rounded-lg p-4">
					<div className="flex">
						<Info className="h-5 w-5 text-blue-500 dark:text-blue-400 flex-shrink-0" />
						<div className="ml-3">
							<h3 className="text-sm font-medium text-blue-800 dark:text-blue-200">
								OIDC Authentication Enabled
							</h3>
							<p className="mt-1 text-sm text-blue-700 dark:text-blue-300">
								User management is handled by your Identity Provider (IdP).
								Users are created automatically when they log in via OIDC. Roles
								are assigned based on IdP group membership configured in your
								environment variables.
							</p>
						</div>
					</div>
				</div>
			)}

			{/* User Registration Settings - hidden in managed/multi-context mode or when OIDC sync roles is active */}
			{!signupHidden &&
				!isOIDCSyncRoles &&
				loadState(settingsQuery) !== "forbidden" && (
					<div className="bg-white dark:bg-secondary-800 shadow overflow-hidden sm:rounded-lg">
						<div className="px-6 py-4 border-b border-secondary-200 dark:border-secondary-600">
							<h3 className="text-lg font-medium text-secondary-900 dark:text-white">
								User Registration Settings
							</h3>
						</div>
						<div className="px-6 py-4 space-y-4">
							<LoadError query={settingsQuery} what="these settings" compact />
							<Toggle
								checked={signupFormData.signupEnabled}
								onChange={(value) => saveSignup({ signupEnabled: value })}
								disabled={isUnknown(settingsQuery)}
								loading={updateSignupSettingsMutation.isPending}
								label="Enable user self-registration"
								description={
									<>
										When enabled, users can create their own accounts through
										the signup page. When disabled, only administrators can
										create user accounts.
										<NewAccountsNote />
									</>
								}
							/>

							{signupFormData.signupEnabled && (
								<div>
									<label htmlFor={defaultRoleId} className="label mb-1">
										Default role for new users
									</label>
									<select
										id={defaultRoleId}
										value={signupFormData.defaultUserRole}
										onChange={(e) =>
											saveSignup({ defaultUserRole: e.target.value })
										}
										aria-describedby={`${defaultRoleId}-hint`}
										className="input max-w-xs"
										disabled={
											rolesLoading || updateSignupSettingsMutation.isPending
										}
									>
										{rolesLoading ? (
											<option>Loading roles...</option>
										) : (
											<RoleOptions
												roles={roles}
												current={signupFormData.defaultUserRole}
											/>
										)}
									</select>
									<LoadError query={rolesQuery} what="the roles" compact />
									<p
										id={`${defaultRoleId}-hint`}
										className="mt-1 text-xs text-secondary-500 dark:text-secondary-400"
									>
										{newAccountsWait
											? "Not used, because new accounts wait for access."
											: "New users will be assigned this role when they register."}{" "}
										Changes save automatically.
									</p>
								</div>
							)}

							{/* Security Notice */}
							<div className="bg-blue-50 dark:bg-blue-900 border border-blue-200 dark:border-blue-700 rounded-md p-4">
								<div className="flex">
									<Shield className="h-5 w-5 text-blue-400 dark:text-blue-300" />
									<div className="ml-3">
										<h3 className="text-sm font-medium text-blue-800 dark:text-blue-200">
											Security Notice
										</h3>
										<p className="mt-1 text-sm text-blue-700 dark:text-blue-300">
											When enabling user self-registration, exercise caution on
											internal networks. Consider restricting access to trusted
											networks only and ensure proper role assignments to
											prevent unauthorised access to sensitive systems.
										</p>
									</div>
								</div>
							</div>
						</div>
					</div>
				)}
		</div>
	);
};

export const usernameError = (value, original) => {
	const v = value.trim();
	if (!v) return "Enter a username";
	if (v.length < 3) return "Username must be at least 3 characters";
	return usernameAtError(v, original);
};

export const PasswordField = ({
	id,
	label,
	name,
	value,
	onChange,
	error,
	policy,
	inputRef,
}) => {
	const rulesId = useId();
	const [visible, setVisible] = useState(false);
	const base = fieldProps(id, error);
	return (
		<>
			<Field id={id} label={label} required error={error}>
				<div className="relative">
					<input
						ref={inputRef}
						{...base}
						aria-describedby={`${error ? `${id}-error ` : ""}${rulesId}`}
						className={`${base.className} pr-10`}
						type={visible ? "text" : "password"}
						name={name}
						autoComplete="new-password"
						value={value}
						onChange={onChange}
					/>
					<button
						type="button"
						onClick={() => setVisible((v) => !v)}
						aria-label={visible ? "Hide password" : "Show password"}
						aria-pressed={visible}
						className="absolute inset-y-0 right-0 flex items-center px-3 text-secondary-400 hover:text-secondary-600 dark:hover:text-secondary-200"
					>
						{visible ? (
							<EyeOff className="h-4 w-4" />
						) : (
							<Eye className="h-4 w-4" />
						)}
					</button>
				</div>
			</Field>
			<ul
				id={rulesId}
				className="-mt-2 grid grid-cols-1 sm:grid-cols-2 gap-x-4 gap-y-1"
			>
				{passwordRules(policy).map((rule) => {
					const met = rule.test(value);
					return (
						<li
							key={rule.key}
							className={`flex items-center gap-1.5 text-xs ${
								met
									? "text-success-700 dark:text-success-400"
									: "text-secondary-500 dark:text-secondary-400"
							}`}
						>
							{met ? (
								<CheckCircle
									className="h-3.5 w-3.5 flex-shrink-0"
									aria-hidden="true"
								/>
							) : (
								<Circle
									className="h-3.5 w-3.5 flex-shrink-0"
									aria-hidden="true"
								/>
							)}
							{rule.label}
							<span className="sr-only">{met ? " (met)" : " (not met)"}</span>
						</li>
					);
				})}
			</ul>
		</>
	);
};

const EMPTY_NEW_USER = {
	username: "",
	email: "",
	password: "",
	first_name: "",
	last_name: "",
	role: "user",
};

const AddUserModal = ({ isOpen, onClose, onUserCreated, roles }) => {
	if (!isOpen) return null;
	return (
		<AddUserForm
			onClose={onClose}
			onUserCreated={onUserCreated}
			roles={roles}
		/>
	);
};

const AddUserForm = ({ onClose, onUserCreated, roles }) => {
	const toast = useToast();
	const usernameId = useId();
	const emailId = useId();
	const firstNameId = useId();
	const lastNameId = useId();
	const passwordId = useId();
	const roleId = useId();
	const usernameRef = useRef(null);
	const { data: policy = DEFAULT_PASSWORD_POLICY } = usePasswordPolicy();
	const [formData, setFormData] = useState(EMPTY_NEW_USER);
	const [submitted, setSubmitted] = useState(false);
	const [isLoading, setIsLoading] = useState(false);
	const [error, setError] = useState("");

	const rules = passwordRules(policy);
	const errors = {
		username: usernameError(formData.username),
		email: !formData.email.trim()
			? "Enter an email address"
			: emailError(formData.email),
		password: rules.every((r) => r.test(formData.password))
			? ""
			: "The password does not meet the requirements below",
	};
	const shown = (key) => (submitted ? errors[key] : "");

	const handleChange = (e) => {
		const { name, value } = e.target;
		setFormData((prev) => ({ ...prev, [name]: value }));
	};

	const handleSubmit = async (e) => {
		e.preventDefault();
		setSubmitted(true);
		setError("");
		if (Object.values(errors).some(Boolean)) return;
		setIsLoading(true);
		try {
			const payload = {
				username: formData.username.trim(),
				email: formData.email.trim(),
				password: formData.password,
				first_name: formData.first_name.trim(),
				last_name: formData.last_name.trim(),
			};
			if (roles && Array.isArray(roles) && roles.length > 0) {
				payload.role = formData.role;
			}
			await adminUsersAPI.create(payload);
			toast.success(`User "${payload.username}" created`);
			onUserCreated();
		} catch (err) {
			setError(err.response?.data?.error || "Failed to create user");
		} finally {
			setIsLoading(false);
		}
	};

	return (
		<ModalShell
			title="Add user"
			icon={UserPlus}
			initialFocusRef={usernameRef}
			onClose={onClose}
			onSubmit={handleSubmit}
			footer={
				<>
					<button type="button" onClick={onClose} className="btn-outline">
						Cancel
					</button>
					<button
						type="submit"
						disabled={isLoading}
						className="btn-primary gap-2 disabled:opacity-50 disabled:cursor-not-allowed"
					>
						{isLoading && <RefreshCw className="h-4 w-4 animate-spin" />}
						{isLoading ? "Creating..." : "Create user"}
					</button>
				</>
			}
		>
			<Field
				id={usernameId}
				label="Username"
				required
				error={shown("username")}
			>
				<input
					ref={usernameRef}
					{...fieldProps(usernameId, shown("username"))}
					type="text"
					name="username"
					autoComplete="off"
					value={formData.username}
					onChange={handleChange}
				/>
			</Field>

			<Field
				id={emailId}
				label="Email"
				required
				error={shown("email")}
				hint="Users can sign in with their username or this email address."
			>
				<input
					{...fieldProps(
						emailId,
						shown("email"),
						"Users can sign in with their username or this email address.",
					)}
					type="email"
					name="email"
					autoComplete="off"
					value={formData.email}
					onChange={handleChange}
				/>
			</Field>

			<div className="grid grid-cols-1 sm:grid-cols-2 gap-4">
				<Field id={firstNameId} label="First name">
					<input
						{...fieldProps(firstNameId)}
						type="text"
						name="first_name"
						value={formData.first_name}
						onChange={handleChange}
					/>
				</Field>
				<Field id={lastNameId} label="Last name">
					<input
						{...fieldProps(lastNameId)}
						type="text"
						name="last_name"
						value={formData.last_name}
						onChange={handleChange}
					/>
				</Field>
			</div>

			<PasswordField
				id={passwordId}
				label="Password"
				name="password"
				value={formData.password}
				onChange={handleChange}
				error={shown("password")}
				policy={policy}
			/>

			<Field
				id={roleId}
				label="Role"
				hint="Controls what this user can see and change."
			>
				<select
					{...fieldProps(
						roleId,
						"",
						"Controls what this user can see and change.",
					)}
					name="role"
					value={formData.role}
					onChange={handleChange}
				>
					<RoleOptions roles={roles} current={formData.role} />
				</select>
				<RolesLoadError />
			</Field>

			{error && (
				<div
					role="alert"
					className="bg-danger-50 dark:bg-danger-900/30 border border-danger-200 dark:border-danger-700 rounded-md p-3"
				>
					<p className="text-sm text-danger-700 dark:text-danger-300">
						{error}
					</p>
				</div>
			)}
		</ModalShell>
	);
};

// Edit User Modal Component
const EditUserModal = ({
	user,
	isOpen,
	onClose,
	onUpdateUser,
	isLoading,
	onUnlinkOidc,
	isUnlinkingOidc,
	canUnlinkDiscord,
	onUnlinkDiscord,
	isUnlinkingDiscord,
	onResetPassword,
	canUnlinkPortal,
	onUnlinkPortal,
	isUnlinkingPortal,
	roles,
	accessSection,
}) => {
	const confirm = useConfirm();
	const toast = useToast();
	const editUsernameId = useId();
	const editEmailId = useId();
	const editFirstNameId = useId();
	const editLastNameId = useId();
	const editRoleId = useId();

	const [formData, setFormData] = useState({
		username: user?.username || "",
		email: user?.email || "",
		first_name: user?.first_name || "",
		last_name: user?.last_name || "",
		role: user?.role || "user",
		is_active: user?.is_active ?? true,
	});
	const [submitted, setSubmitted] = useState(false);
	const [checkingTokens, setCheckingTokens] = useState(false);
	const submittingRef = useRef(false);
	const [error, setError] = useState("");
	const [discordRefusal, setDiscordRefusal] = useState("");
	const unlinkDiscordRef = useRef(null);

	useEffect(() => {
		if (user && isOpen) {
			setFormData({
				username: user.username || "",
				email: user.email || "",
				first_name: user.first_name || "",
				last_name: user.last_name || "",
				role: user.role || "user",
				is_active: user.is_active ?? true,
			});
			setSubmitted(false);
			setError("");
		}
	}, [user, isOpen]);

	const errors = {
		username: usernameError(formData.username, user?.username),
		email: !formData.email.trim()
			? "Enter an email address"
			: emailError(formData.email, user?.email),
	};
	const shown = (key) => (submitted ? errors[key] : "");

	const handleSubmit = async (e) => {
		e.preventDefault();
		setSubmitted(true);
		setError("");
		if (Object.values(errors).some(Boolean)) return;
		if (submittingRef.current) return;
		submittingRef.current = true;
		try {
			await submitEdit();
		} finally {
			submittingRef.current = false;
		}
	};

	const submitEdit = async () => {
		if (user.is_active && !formData.is_active) {
			setCheckingTokens(true);
			const proceed = await confirmDisableWithTokens().finally(() =>
				setCheckingTokens(false),
			);
			if (!proceed) return;
		}
		setCheckingTokens(true);
		const keep = await confirmFeedDeletion().finally(() =>
			setCheckingTokens(false),
		);
		if (!keep) return;
		try {
			await onUpdateUser({
				id: user.id,
				data: {
					...formData,
					username: formData.username.trim(),
					email: formData.email.trim(),
				},
			});
			toast.success(`User "${formData.username.trim()}" updated`);
		} catch (err) {
			if (err.response?.status === 409) {
				setFormData((prev) => ({ ...prev, email: user.email || "" }));
			}
			setError(err.response?.data?.error || "Failed to update user");
		}
	};

	const confirmFeedDeletion = async () => {
		const deactivating = user.is_active && !formData.is_active;
		const newRole =
			formData.role !== user.role
				? roles?.find((r) => r.role === formData.role)
				: null;
		const losesCalendar =
			formData.role !== user.role && !keepsCalendarFeeds(newRole);
		if (!deactivating && !losesCalendar) return true;
		let counts = null;
		try {
			counts = await calendarAPI.userFeedCount(user.id);
		} catch {
			counts = null;
		}
		if (counts && !(counts.feeds > 0)) return true;
		return confirm({
			title: `Delete ${user.username}'s calendar feeds`,
			message: counts
				? feedDeletionMessage(counts.feeds, 1)
				: feedCheckFailedMessage(`${user.username} has`),
			confirmLabel: "Save and delete feeds",
		});
	};

	const confirmDisableWithTokens = async () => {
		let tokens = null;
		try {
			const res = await adminUsersAPI.createdTokens(user.id);
			tokens = res.data?.tokens ?? [];
		} catch {
			tokens = null;
		}
		if (tokens?.length === 0) return true;
		const warning =
			"Disabling the account does not stop API tokens it created. They keep working until they expire or are disabled in Settings > API integrations, so review them there.";
		return confirm({
			title: `Disable ${user.username}`,
			subtitle: null,
			message: tokens
				? `${user.username} created ${tokens.length === 1 ? "an active API token" : `${tokens.length} active API tokens`}: ${tokens
						.map((t) =>
							t.integration_type ? `${t.name} (${t.integration_type})` : t.name,
						)
						.join(", ")}.`
				: `Could not check whether ${user.username} created any API tokens.`,
			warning,
			confirmLabel: "Disable user",
		});
	};

	const handleUnlinkOidc = async () => {
		const confirmed = await confirm({
			title: "Unlink SSO identity",
			subtitle: null,
			message: `Unlink "${user.username}" from their SSO identity? For the next 24 hours, their next SSO sign-in with the verified email address on this account links it again without asking for its PatchMon password. After that, if the account has a PatchMon password or two-factor authentication, they confirm the link once with it.`,
			warning:
				"Whoever next signs in with SSO using this account's email address in the next 24 hours, verified by your identity provider, gets the account. If the account has no PatchMon password or two-factor authentication and Trust unverified email is on in Settings > OIDC, that includes addresses the provider has not verified, with no time limit. Ask the user to sign in straight after you unlink.",
			confirmLabel: "Unlink SSO identity",
		});
		if (!confirmed) return;
		try {
			await onUnlinkOidc(user.id);
			toast.success(`SSO identity unlinked from "${user.username}"`);
		} catch (err) {
			toast.error(err.response?.data?.error || "Failed to unlink SSO identity");
		}
	};

	const handleUnlinkDiscord = async () => {
		setDiscordRefusal("");
		const confirmed = await confirm({
			title: "Unlink Discord",
			subtitle: null,
			message: `Unlink "${user.username}" from their Discord account? This signs them out everywhere and removes their remembered devices, AI assistant connections and calendar feeds. They can link Discord again from My Profile.`,
			warning:
				"If Discord is this user's only way to sign in, use Reset password on their row first.",
			confirmLabel: "Unlink Discord",
		});
		if (!confirmed) return;
		try {
			await onUnlinkDiscord(user.id);
			toast.success(`Discord unlinked from "${user.username}"`);
		} catch (err) {
			const message = err.response?.data?.error || "Failed to unlink Discord";
			if (err.response?.data?.code === "no_other_sign_in") {
				setDiscordRefusal(message);
			} else {
				toast.error(message);
			}
		}
	};

	const portalRelinkUntil = user.portal_relink_allowed_until
		? new Date(user.portal_relink_allowed_until)
		: null;
	const portalRelinkOpen =
		!user.portal_linked &&
		portalRelinkUntil !== null &&
		portalRelinkUntil.getTime() > Date.now();
	const reopeningPortal = !user.portal_linked && portalRelinkUntil !== null;
	const portalBlockedByOtherSignIn =
		reopeningPortal && Boolean(user.oidc_linked || user.discord_linked);
	const oidcRelinkUntil = user.oidc_relink_allowed_until
		? new Date(user.oidc_relink_allowed_until)
		: null;
	const portalWaitsForOidcRelink =
		reopeningPortal &&
		!portalBlockedByOtherSignIn &&
		oidcRelinkUntil !== null &&
		oidcRelinkUntil.getTime() > Date.now();

	const handleUnlinkPortal = async () => {
		const reconnect =
			"For the next 24 hours, their next sign-in with Continue with your PatchMon account connects it again by email address; if the account has a PatchMon password or two-factor authentication, they confirm the connection once with it.";
		const revoked =
			"This signs them out everywhere and removes their remembered devices, AI assistant connections and calendar feeds.";
		const confirmed = await confirm({
			title: reopeningPortal
				? "Reopen client portal sign-in"
				: "Unlink client portal sign-in",
			subtitle: null,
			message: reopeningPortal
				? `Let "${user.username}" connect their client portal account again? ${reconnect} They are not signed out.`
				: `Unlink "${user.username}" from their client portal account? ${revoked} ${reconnect} After that, sign-in through the client portal is refused until a superadmin reopens it.`,
			warning:
				"If this account has no PatchMon password and no two-factor authentication, whoever next signs in through the client portal with its email address gets the account. Ask the user to sign in straight after.",
			confirmLabel: reopeningPortal
				? "Reopen client portal sign-in"
				: "Unlink client portal sign-in",
		});
		if (!confirmed) return;
		try {
			await onUnlinkPortal(user.id);
			toast.success(
				reopeningPortal
					? `Client portal sign-in reopened for "${user.username}" for 24 hours`
					: `Client portal sign-in unlinked from "${user.username}"`,
			);
		} catch (err) {
			toast.error(
				err.response?.data?.error ||
					(reopeningPortal
						? "Failed to reopen client portal sign-in"
						: "Failed to unlink client portal sign-in"),
			);
		}
	};

	const handleChange = (e) => {
		const { name, value } = e.target;
		setFormData((prev) => ({ ...prev, [name]: value }));
	};

	if (!isOpen || !user) return null;

	return (
		<ModalShell
			title={`Edit ${user.username}`}
			icon={UserCog}
			onClose={onClose}
			onSubmit={handleSubmit}
			footer={
				<>
					<button type="button" onClick={onClose} className="btn-outline">
						Cancel
					</button>
					<button
						type="submit"
						disabled={isLoading || checkingTokens}
						className="btn-primary gap-2 disabled:opacity-50 disabled:cursor-not-allowed"
					>
						{(isLoading || checkingTokens) && (
							<RefreshCw className="h-4 w-4 animate-spin" />
						)}
						{isLoading || checkingTokens ? "Saving..." : "Save changes"}
					</button>
				</>
			}
		>
			<Field
				id={editUsernameId}
				label="Username"
				required
				error={shown("username")}
			>
				<input
					{...fieldProps(editUsernameId, shown("username"))}
					type="text"
					name="username"
					autoComplete="off"
					value={formData.username}
					onChange={handleChange}
				/>
			</Field>

			<Field id={editEmailId} label="Email" required error={shown("email")}>
				<input
					{...fieldProps(editEmailId, shown("email"))}
					type="email"
					name="email"
					autoComplete="off"
					value={formData.email}
					onChange={handleChange}
				/>
			</Field>

			<div className="grid grid-cols-1 sm:grid-cols-2 gap-4">
				<Field id={editFirstNameId} label="First name">
					<input
						{...fieldProps(editFirstNameId)}
						type="text"
						name="first_name"
						value={formData.first_name}
						onChange={handleChange}
					/>
				</Field>
				<Field id={editLastNameId} label="Last name">
					<input
						{...fieldProps(editLastNameId)}
						type="text"
						name="last_name"
						value={formData.last_name}
						onChange={handleChange}
					/>
				</Field>
			</div>

			{!isClientUser(user) && (
				<Field id={editRoleId} label="Role">
					<select
						{...fieldProps(editRoleId)}
						name="role"
						value={formData.role}
						onChange={handleChange}
					>
						<RoleOptions roles={roles} current={formData.role} />
					</select>
					<RolesLoadError />
				</Field>
			)}

			<Toggle
				checked={formData.is_active}
				onChange={(value) =>
					setFormData((prev) => ({ ...prev, is_active: value }))
				}
				label="Account active"
				description="Inactive users cannot sign in."
			/>

			{accessSection}

			{user.oidc_linked && (
				<div className="border-t border-secondary-200 dark:border-secondary-600 pt-4">
					<p className="text-sm font-medium text-secondary-700 dark:text-secondary-200">
						SSO identity
					</p>
					<p className="mt-1 text-sm text-secondary-500 dark:text-secondary-400">
						Linked
						{user.oidc_provider ? ` via ${user.oidc_provider}` : ""}. Unlink it
						if the user was re-created at the identity provider, or you changed
						provider, and their SSO login is refused.
					</p>
					<button
						type="button"
						onClick={handleUnlinkOidc}
						disabled={isUnlinkingOidc}
						className="btn-danger mt-3 inline-flex items-center gap-2 min-h-[44px] md:min-h-0"
					>
						{isUnlinkingOidc && <RefreshCw className="h-4 w-4 animate-spin" />}
						{isUnlinkingOidc ? "Unlinking..." : "Unlink SSO identity"}
					</button>
				</div>
			)}

			{canUnlinkDiscord && user.discord_linked && (
				<div className="border-t border-secondary-200 dark:border-secondary-600 pt-4">
					<p className="text-sm font-medium text-secondary-700 dark:text-secondary-200">
						Discord sign-in
					</p>
					<p className="mt-1 text-sm text-secondary-500 dark:text-secondary-400">
						Linked to a Discord account. Resetting the user's password does not
						remove it. Unlink it if the Discord account is not theirs or may be
						compromised.
					</p>
					<button
						ref={unlinkDiscordRef}
						type="button"
						onClick={handleUnlinkDiscord}
						disabled={isUnlinkingDiscord}
						className="btn-danger mt-3 inline-flex items-center gap-2 min-h-[44px] md:min-h-0"
					>
						{isUnlinkingDiscord && (
							<RefreshCw className="h-4 w-4 animate-spin" />
						)}
						{isUnlinkingDiscord ? "Unlinking..." : "Unlink Discord"}
					</button>
					{discordRefusal && (
						<div
							role="alert"
							className="mt-3 bg-danger-50 dark:bg-danger-900/30 border border-danger-200 dark:border-danger-700 rounded-md p-3"
						>
							<p className="text-sm text-danger-700 dark:text-danger-300">
								{discordRefusal}
								{!user.is_active &&
									" This user is inactive: turn on Account active and save first."}
							</p>
							{user.is_active && (
								<button
									type="button"
									onClick={() => {
										unlinkDiscordRef.current?.focus();
										setDiscordRefusal("");
										onResetPassword();
									}}
									className="btn-outline mt-3 inline-flex items-center gap-2 min-h-[44px] md:min-h-0"
								>
									<Key className="h-4 w-4" />
									Reset password
								</button>
							)}
						</div>
					)}
				</div>
			)}

			{user.email_confirmable === true && (
				<ConfirmUserEmail user={user} onStale={onClose} />
			)}

			{canUnlinkPortal && (user.portal_linked || portalRelinkUntil) && (
				<div className="border-t border-secondary-200 dark:border-secondary-600 pt-4">
					<p className="text-sm font-medium text-secondary-700 dark:text-secondary-200">
						Client portal sign-in
					</p>
					<p className="mt-1 text-sm text-secondary-500 dark:text-secondary-400">
						{user.portal_linked
							? "Linked to a client portal account. Unlink it if the user's client portal account was replaced and their sign-in with Continue with your PatchMon account is refused."
							: portalBlockedByOtherSignIn
								? "Unlinked. This user now signs in with SSO or Discord, so sign-in through the client portal is refused while that sign-in is linked."
								: portalWaitsForOidcRelink
									? `Unlinked. Until ${formatDate(user.oidc_relink_allowed_until)}, this account is waiting to be connected again through SSO, so sign-in through the client portal is refused until then.`
									: portalRelinkOpen
										? `Unlinked. Until ${formatDate(user.portal_relink_allowed_until)}, their next sign-in with Continue with your PatchMon account connects it again by email address.`
										: "Unlinked, and the 24 hours to connect again have passed, so sign-in through the client portal is refused. Reopen it to give the user another 24 hours."}
					</p>
					{!portalRelinkOpen &&
						!portalBlockedByOtherSignIn &&
						!portalWaitsForOidcRelink && (
							<button
								type="button"
								onClick={handleUnlinkPortal}
								disabled={isUnlinkingPortal}
								className="btn-danger mt-3 inline-flex items-center gap-2 min-h-[44px] md:min-h-0"
							>
								{isUnlinkingPortal && (
									<RefreshCw className="h-4 w-4 animate-spin" />
								)}
								{isUnlinkingPortal
									? reopeningPortal
										? "Reopening..."
										: "Unlinking..."
									: reopeningPortal
										? "Reopen client portal sign-in"
										: "Unlink client portal sign-in"}
							</button>
						)}
				</div>
			)}

			{error && (
				<div
					role="alert"
					className="bg-danger-50 dark:bg-danger-900/30 border border-danger-200 dark:border-danger-700 rounded-md p-3"
				>
					<p className="text-sm text-danger-700 dark:text-danger-300">
						{error}
					</p>
				</div>
			)}
		</ModalShell>
	);
};

// Reset Password Modal Component
const ResetPasswordModal = ({
	user,
	isOpen,
	onClose,
	onPasswordReset,
	isLoading,
}) => {
	const newPasswordId = useId();
	const confirmPasswordId = useId();
	const newPasswordRef = useRef(null);
	const { data: policy = DEFAULT_PASSWORD_POLICY } = usePasswordPolicy();
	const [newPassword, setNewPassword] = useState("");
	const [confirmPassword, setConfirmPassword] = useState("");
	const [submitted, setSubmitted] = useState(false);
	const [error, setError] = useState("");

	const errors = {
		newPassword: passwordRules(policy).every((r) => r.test(newPassword))
			? ""
			: "The password does not meet the requirements below",
		confirmPassword: !confirmPassword
			? "Confirm the new password"
			: confirmPassword === newPassword
				? ""
				: "Passwords do not match",
	};
	const shown = (key) => (submitted ? errors[key] : "");

	const handleSubmit = async (e) => {
		e.preventDefault();
		setSubmitted(true);
		setError("");
		if (Object.values(errors).some(Boolean)) return;
		try {
			await onPasswordReset({ userId: user.id, newPassword });
		} catch (err) {
			setError(err.response?.data?.error || "Failed to reset password");
		}
	};

	if (!isOpen) return null;

	return (
		<ModalShell
			title={`Reset password for ${user.username}`}
			icon={Key}
			initialFocusRef={newPasswordRef}
			onClose={onClose}
			onSubmit={handleSubmit}
			footer={
				<>
					<button type="button" onClick={onClose} className="btn-outline">
						Cancel
					</button>
					<button
						type="submit"
						disabled={isLoading}
						className="btn-primary gap-2 disabled:opacity-50 disabled:cursor-not-allowed"
					>
						{isLoading && <RefreshCw className="h-4 w-4 animate-spin" />}
						{isLoading ? "Resetting..." : "Reset password"}
					</button>
				</>
			}
		>
			<PasswordField
				id={newPasswordId}
				label="New password"
				name="newPassword"
				value={newPassword}
				onChange={(e) => setNewPassword(e.target.value)}
				error={shown("newPassword")}
				policy={policy}
				inputRef={newPasswordRef}
			/>

			<Field
				id={confirmPasswordId}
				label="Confirm password"
				required
				error={shown("confirmPassword")}
			>
				<input
					{...fieldProps(confirmPasswordId, shown("confirmPassword"))}
					type="password"
					name="confirmPassword"
					autoComplete="new-password"
					value={confirmPassword}
					onChange={(e) => setConfirmPassword(e.target.value)}
				/>
			</Field>

			<div className="bg-warning-50 dark:bg-warning-900/30 border border-warning-200 dark:border-warning-700 rounded-md p-3 flex gap-3">
				<Key className="h-5 w-5 text-warning-500 flex-shrink-0" />
				<p className="text-sm text-warning-800 dark:text-warning-200">
					This changes the user's password straight away and signs them out on
					every device. They must sign in with the new password.
				</p>
			</div>

			{error && (
				<div
					role="alert"
					className="bg-danger-50 dark:bg-danger-900/30 border border-danger-200 dark:border-danger-700 rounded-md p-3"
				>
					<p className="text-sm text-danger-700 dark:text-danger-300">
						{error}
					</p>
				</div>
			)}
		</ModalShell>
	);
};

const ResetTfaModal = ({
	user,
	onClose,
	onReset,
	onSuccess,
	isLoading,
	actorHasPassword,
	actorTfaEnabled,
}) => {
	const titleId = useId();
	const passwordId = useId();
	const tokenId = useId();
	const tempId = useId();
	const tempConfirmId = useId();
	const [password, setPassword] = useState("");
	const [tfaToken, setTfaToken] = useState("");
	const [setTemp, setSetTemp] = useState(false);
	const [tempPassword, setTempPassword] = useState("");
	const [tempConfirm, setTempConfirm] = useState("");
	const [error, setError] = useState("");
	const askForCode = actorTfaEnabled !== false;
	const panelRef = useRef(null);
	useDialogFocus(panelRef, { isOpen: true, onClose });

	const handleSubmit = async (e) => {
		e.preventDefault();
		setError("");
		if (!password) {
			setError("Enter your password to confirm");
			return;
		}
		if (actorTfaEnabled && !tfaToken.trim()) {
			setError("Enter your two-factor code to confirm");
			return;
		}
		if (setTemp && !tempPassword) {
			setError("Enter a temporary password for the user");
			return;
		}
		if (setTemp && tempPassword !== tempConfirm) {
			setError("The temporary passwords do not match");
			return;
		}
		try {
			await onReset({
				userId: user.id,
				password,
				tfaToken: tfaToken.trim(),
				newPassword: setTemp ? tempPassword : undefined,
			});
			onSuccess(user.username, setTemp);
		} catch (err) {
			setError(
				err.response?.data?.error ||
					err.response?.data?.message ||
					"Failed to reset two-factor authentication",
			);
		}
	};

	const modal = (
		<div className="fixed inset-0 bg-black/50 flex items-center justify-center p-4 z-[120]">
			<button
				type="button"
				onClick={onClose}
				className="fixed inset-0 cursor-default"
				aria-label="Close"
			/>
			<div
				ref={panelRef}
				role="dialog"
				aria-modal="true"
				aria-labelledby={titleId}
				className="bg-white dark:bg-secondary-800 rounded-lg shadow-xl max-w-md w-full relative z-10 max-h-[85vh] flex flex-col"
			>
				<div className="px-6 py-4 border-b border-secondary-200 dark:border-secondary-600 flex-shrink-0">
					<div className="flex items-center justify-between">
						<h3
							id={titleId}
							className="text-lg font-medium text-secondary-900 dark:text-white flex items-center gap-2"
						>
							<ShieldOff className="h-5 w-5 text-warning-600" />
							Reset 2FA for {user.username}
						</h3>
						<button
							type="button"
							onClick={onClose}
							className="p-1 rounded hover:bg-secondary-100 dark:hover:bg-secondary-700 text-secondary-400 hover:text-secondary-600 min-h-[44px] min-w-[44px] md:min-h-0 md:min-w-0 flex items-center justify-center"
							aria-label="Close"
						>
							<X className="h-5 w-5" />
						</button>
					</div>
				</div>

				<form onSubmit={handleSubmit} className="flex flex-col min-h-0">
					<div className="px-6 py-4 space-y-4 overflow-y-auto">
						<div className="p-3 bg-danger-50 dark:bg-danger-900 border border-danger-200 dark:border-danger-700 rounded-md">
							<p className="text-sm text-danger-700 dark:text-danger-300">
								This removes {user.username}'s authenticator and backup codes,
								forgets their trusted devices and signs them out everywhere. The
								next time they sign in with their password they must set up
								two-factor authentication again before they can use PatchMon.
								Accounts that sign in through single sign-on are not asked to
								set it up again.
							</p>
							<p className="mt-2 text-sm font-medium text-danger-700 dark:text-danger-300">
								If you suspect the account is compromised, also set a temporary
								password below.
							</p>
						</div>

						{!actorHasPassword ? (
							<p className="text-sm text-secondary-700 dark:text-secondary-200">
								Your account signs in through single sign-on and has no local
								password, so it cannot confirm this action. Ask an administrator
								with a local password to reset it.
							</p>
						) : (
							<>
								<div>
									<label
										htmlFor={passwordId}
										className="block text-sm font-medium text-secondary-700 dark:text-white mb-1"
									>
										Your password
									</label>
									<input
										id={passwordId}
										type="password"
										autoComplete="current-password"
										value={password}
										onChange={(e) => setPassword(e.target.value)}
										className="w-full px-3 py-2 bg-white dark:bg-secondary-900 border border-secondary-300 dark:border-secondary-600 rounded-md text-secondary-900 dark:text-white focus:ring-2 focus:ring-primary-500 focus:border-primary-500 placeholder-secondary-400"
									/>
								</div>
								{askForCode && (
									<div>
										<label
											htmlFor={tokenId}
											className="block text-sm font-medium text-secondary-700 dark:text-white mb-1"
										>
											Your two-factor code
											{actorTfaEnabled === undefined && " (if enabled)"}
										</label>
										<input
											id={tokenId}
											type="text"
											inputMode="text"
											autoComplete="one-time-code"
											maxLength={6}
											value={tfaToken}
											onChange={(e) => setTfaToken(e.target.value)}
											placeholder="6-digit or backup code"
											className="w-full px-3 py-2 bg-white dark:bg-secondary-900 border border-secondary-300 dark:border-secondary-600 rounded-md text-secondary-900 dark:text-white focus:ring-2 focus:ring-primary-500 focus:border-primary-500 placeholder-secondary-400 font-mono"
										/>
									</div>
								)}
								<div className="pt-2 border-t border-secondary-200 dark:border-secondary-600">
									<button
										type="button"
										aria-pressed={setTemp}
										onClick={() => setSetTemp((v) => !v)}
										className="flex items-start gap-2 text-left min-h-[44px] md:min-h-0"
									>
										{setTemp ? (
											<CheckSquare className="h-5 w-5 text-primary-600 flex-shrink-0" />
										) : (
											<Square className="h-5 w-5 text-secondary-400 flex-shrink-0" />
										)}
										<span>
											<span className="block text-sm font-medium text-secondary-900 dark:text-white">
												Also set a new temporary password
											</span>
											<span className="block text-xs text-secondary-500 dark:text-secondary-300">
												Their current password stops working. They must replace
												the temporary one when they next sign in, before setting
												up two-factor authentication.
											</span>
										</span>
									</button>
								</div>
								{setTemp && (
									<>
										<div>
											<label
												htmlFor={tempId}
												className="block text-sm font-medium text-secondary-700 dark:text-white mb-1"
											>
												Temporary password
											</label>
											<input
												id={tempId}
												type="password"
												autoComplete="new-password"
												value={tempPassword}
												onChange={(e) => setTempPassword(e.target.value)}
												className="w-full px-3 py-2 bg-white dark:bg-secondary-900 border border-secondary-300 dark:border-secondary-600 rounded-md text-secondary-900 dark:text-white focus:ring-2 focus:ring-primary-500 focus:border-primary-500 placeholder-secondary-400"
											/>
										</div>
										<div>
											<label
												htmlFor={tempConfirmId}
												className="block text-sm font-medium text-secondary-700 dark:text-white mb-1"
											>
												Confirm temporary password
											</label>
											<input
												id={tempConfirmId}
												type="password"
												autoComplete="new-password"
												value={tempConfirm}
												onChange={(e) => setTempConfirm(e.target.value)}
												className="w-full px-3 py-2 bg-white dark:bg-secondary-900 border border-secondary-300 dark:border-secondary-600 rounded-md text-secondary-900 dark:text-white focus:ring-2 focus:ring-primary-500 focus:border-primary-500 placeholder-secondary-400"
											/>
										</div>
										<p className="text-xs text-secondary-500 dark:text-secondary-300">
											Give it to the user over a separate, secure channel.
										</p>
									</>
								)}
							</>
						)}

						{error && (
							<p
								role="alert"
								className="text-sm text-danger-600 dark:text-danger-400"
							>
								{error}
							</p>
						)}
					</div>

					<div className="px-6 py-4 border-t border-secondary-200 dark:border-secondary-600 flex flex-col-reverse sm:flex-row sm:justify-end gap-3 flex-shrink-0">
						<button
							type="button"
							onClick={onClose}
							className="btn-outline min-h-[44px] md:min-h-0"
						>
							Cancel
						</button>
						<button
							type="submit"
							disabled={isLoading || !actorHasPassword}
							className="btn-danger min-h-[44px] md:min-h-0 disabled:opacity-50 disabled:cursor-not-allowed"
						>
							{isLoading && <RefreshCw className="h-4 w-4 mr-2 animate-spin" />}
							{isLoading ? "Resetting..." : "Reset 2FA"}
						</button>
					</div>
				</form>
			</div>
		</div>
	);

	return <ModalPortal>{modal}</ModalPortal>;
};

export default UsersTab;
