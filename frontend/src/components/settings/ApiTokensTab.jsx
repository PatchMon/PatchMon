import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { AlertCircle, Copy, Eye, EyeOff, Key, Plus, X } from "lucide-react";
import { useEffect, useId, useState } from "react";
import { useAuth } from "../../contexts/AuthContext";
import { useConfirm } from "../../contexts/ConfirmContext";
import { useToast } from "../../contexts/ToastContext";
import { apiTokensAPI } from "../../utils/api";
import ModalPortal from "../ui/ModalPortal";

// Mirrors ApiTokenScopes in server-source-code/internal/middleware/api_token.go.
export const API_TOKEN_SCOPES = [
	["can_view_dashboard", "View Dashboard"],
	["can_view_hosts", "View Hosts"],
	["can_manage_hosts", "Manage Hosts"],
	["can_view_packages", "View Packages"],
	["can_view_reports", "View Reports"],
	["can_view_notification_logs", "View Notification Logs"],
	["can_manage_patching", "Manage Patching"],
	["can_manage_compliance", "Manage Compliance"],
	["can_manage_docker", "Manage Docker"],
	["can_manage_alerts", "Manage Alerts"],
	["can_manage_automation", "Manage Automation"],
];
const SCOPE_LABELS = Object.fromEntries(API_TOKEN_SCOPES);

const INPUT =
	"w-full px-3 py-2 border border-secondary-300 dark:border-secondary-600 rounded-md bg-white dark:bg-secondary-700 text-sm text-secondary-900 dark:text-white focus:outline-none focus:ring-2 focus:ring-primary-500";
const LABEL =
	"block text-sm font-medium text-secondary-700 dark:text-secondary-300 mb-1";
const ICON_BUTTON =
	"p-2 text-secondary-600 hover:text-secondary-800 dark:text-secondary-300 dark:hover:text-white flex-shrink-0";

const errorText = (error, fallback) => error?.response?.data?.error || fallback;

const formatDate = (value) => new Date(value).toLocaleString();

const Modal = ({ title, onClose, children }) => {
	const titleId = useId();

	useEffect(() => {
		const onKeyDown = (e) => {
			if (e.key === "Escape") onClose?.();
		};
		document.addEventListener("keydown", onKeyDown);
		return () => document.removeEventListener("keydown", onKeyDown);
	}, [onClose]);

	return (
		<ModalPortal>
			<div className="fixed inset-0 bg-black/50 flex items-center justify-center z-50 p-4">
				<div
					role="dialog"
					aria-modal="true"
					aria-labelledby={titleId}
					className="bg-white dark:bg-secondary-800 rounded-lg max-w-xl w-full max-h-[90vh] overflow-y-auto p-4 md:p-6"
				>
					<div className="flex items-center justify-between mb-4 gap-3">
						<h3
							id={titleId}
							className="text-lg font-bold text-secondary-900 dark:text-white"
						>
							{title}
						</h3>
						{onClose && (
							<button
								type="button"
								onClick={onClose}
								aria-label="Close"
								className={ICON_BUTTON}
							>
								<X className="h-5 w-5" />
							</button>
						)}
					</div>
					{children}
				</div>
			</div>
		</ModalPortal>
	);
};

const CreateTokenModal = ({ onClose, onCreated }) => {
	const { hasPermission } = useAuth();
	const [name, setName] = useState("");
	const [scopes, setScopes] = useState([]);
	const [expiresAt, setExpiresAt] = useState("");
	const nameId = useId();
	const expiresId = useId();
	const available = API_TOKEN_SCOPES.filter(([key]) => hasPermission(key));

	const createMutation = useMutation({
		mutationFn: (data) => apiTokensAPI.create(data).then((r) => r.data),
		onSuccess: onCreated,
	});

	const handleSubmit = (e) => {
		e.preventDefault();
		createMutation.mutate({
			name: name.trim(),
			scopes,
			// datetime-local has no zone; the server needs an absolute time.
			expires_at: expiresAt ? new Date(expiresAt).toISOString() : null,
		});
	};

	const toggle = (key) =>
		setScopes((s) =>
			s.includes(key) ? s.filter((k) => k !== key) : [...s, key],
		);

	return (
		<Modal
			title="Create API Token"
			onClose={createMutation.isPending ? undefined : onClose}
		>
			<form onSubmit={handleSubmit} className="space-y-4">
				<div>
					<label htmlFor={nameId} className={LABEL}>
						Token name
					</label>
					<input
						id={nameId}
						type="text"
						required
						maxLength={100}
						placeholder="e.g. ansible-prod"
						value={name}
						onChange={(e) => setName(e.target.value)}
						className={INPUT}
					/>
				</div>
				<fieldset>
					<legend className={LABEL}>Scopes</legend>
					<p className="text-xs text-secondary-500 dark:text-secondary-400 mb-2">
						Pick only what the script needs. A token can never do more than your
						role allows.
					</p>
					<div className="grid grid-cols-1 sm:grid-cols-2 gap-2">
						{available.map(([key, label]) => (
							<label
								key={key}
								className="flex items-center gap-2 text-sm text-secondary-900 dark:text-white"
							>
								<input
									type="checkbox"
									checked={scopes.includes(key)}
									onChange={() => toggle(key)}
								/>
								{label}
							</label>
						))}
					</div>
					{available.length === 0 && (
						<p className="text-sm text-secondary-600 dark:text-secondary-300">
							Your role has no permissions that can be given to a token.
						</p>
					)}
				</fieldset>
				<div>
					<label htmlFor={expiresId} className={LABEL}>
						Expiry date (optional)
					</label>
					<input
						id={expiresId}
						type="datetime-local"
						value={expiresAt}
						onChange={(e) => setExpiresAt(e.target.value)}
						className={INPUT}
					/>
					<p className="mt-1 text-xs text-secondary-500 dark:text-secondary-400">
						Your local time. Leave empty for a token that does not expire.
					</p>
				</div>
				{createMutation.error && (
					<p
						role="alert"
						className="text-sm text-danger-600 dark:text-danger-400"
					>
						{errorText(createMutation.error, "Failed to create the token.")}
					</p>
				)}
				<div className="flex justify-end gap-3">
					<button
						type="button"
						onClick={onClose}
						disabled={createMutation.isPending}
						className="btn-outline"
					>
						Cancel
					</button>
					<button
						type="submit"
						disabled={
							createMutation.isPending || !name.trim() || scopes.length === 0
						}
						className="btn-primary disabled:opacity-50"
					>
						{createMutation.isPending ? "Creating…" : "Create Token"}
					</button>
				</div>
			</form>
		</Modal>
	);
};

// No close button or Escape: the token cannot be shown again.
const NewTokenModal = ({ token, onClose }) => {
	const toast = useToast();
	const [visible, setVisible] = useState(false);
	const tokenId = useId();
	const exampleId = useId();
	const example = `curl -H "Authorization: Bearer <token>" ${window.location.origin}/api/v1/hosts`;

	const copy = async (text) => {
		try {
			await navigator.clipboard.writeText(text);
			toast.success("Copied");
		} catch {
			// Clipboard access needs HTTPS.
			setVisible(true);
			toast.error("Could not copy. Select the text and copy it yourself.");
		}
	};

	return (
		<Modal title="API Token Created">
			<p className="flex items-center gap-2 mb-4 p-3 text-sm rounded-lg bg-warning-50 text-warning-800 dark:bg-warning-900/20 dark:text-warning-200">
				<AlertCircle className="h-4 w-4 flex-shrink-0" />
				Save this token now. It won't be shown again.
			</p>
			<label htmlFor={tokenId} className={LABEL}>
				{token.name}
			</label>
			<div className="flex items-center gap-2 mb-4">
				<input
					id={tokenId}
					type={visible ? "text" : "password"}
					autoComplete="off"
					readOnly
					value={token.token}
					className={`${INPUT} font-mono`}
				/>
				<button
					type="button"
					onClick={() => setVisible((v) => !v)}
					aria-label={visible ? "Hide token" : "Show token"}
					className={ICON_BUTTON}
				>
					{visible ? (
						<EyeOff className="h-4 w-4" />
					) : (
						<Eye className="h-4 w-4" />
					)}
				</button>
				<button
					type="button"
					onClick={() => copy(token.token)}
					aria-label="Copy token"
					className={ICON_BUTTON}
				>
					<Copy className="h-4 w-4" />
				</button>
			</div>
			<label htmlFor={exampleId} className={LABEL}>
				Example (needs View Hosts)
			</label>
			<input
				id={exampleId}
				readOnly
				value={example}
				className={`${INPUT} font-mono mb-4`}
			/>
			<button type="button" onClick={onClose} className="btn-primary w-full">
				I've saved the token
			</button>
		</Modal>
	);
};

const ApiTokensTab = () => {
	const [creating, setCreating] = useState(false);
	const [newToken, setNewToken] = useState(null);
	const queryClient = useQueryClient();
	const confirm = useConfirm();
	const toast = useToast();

	const {
		data: tokens,
		isLoading,
		error,
	} = useQuery({
		queryKey: ["apiTokens"],
		queryFn: () => apiTokensAPI.list().then((r) => r.data),
	});

	const refresh = () =>
		queryClient.invalidateQueries({ queryKey: ["apiTokens"] });

	const revokeMutation = useMutation({
		mutationFn: (id) => apiTokensAPI.revoke(id),
		onSuccess: () => toast.success("API token revoked"),
		onError: (e) => toast.error(errorText(e, "Failed to revoke the token")),
		onSettled: refresh,
	});

	const handleRevoke = async (token) => {
		const ok = await confirm({
			title: "Revoke API token",
			message: `Revoke "${token.name}"? Anything using it stops working immediately.`,
			confirmLabel: "Revoke",
			variant: "danger",
		});
		if (ok) revokeMutation.mutate(token.id);
	};

	return (
		<div>
			<div className="flex flex-col sm:flex-row sm:items-center justify-between gap-3 mb-6">
				<div>
					<h2 className="text-xl font-semibold text-secondary-900 dark:text-white">
						API Tokens
					</h2>
					<p className="text-sm text-secondary-600 dark:text-secondary-300">
						Personal tokens for scripts and automation. Changing your password
						revokes them all.
					</p>
				</div>
				<button
					type="button"
					onClick={() => setCreating(true)}
					className="btn-primary flex items-center justify-center gap-2"
				>
					<Plus className="h-4 w-4" />
					New Token
				</button>
			</div>

			{isLoading && (
				<p className="text-sm text-secondary-600 dark:text-secondary-300">
					Loading…
				</p>
			)}
			{error && (
				<p
					role="alert"
					className="text-sm text-danger-600 dark:text-danger-400"
				>
					{errorText(error, "Failed to load tokens.")}
				</p>
			)}
			{tokens?.length === 0 && (
				<div className="text-center py-12 text-secondary-500 dark:text-secondary-400">
					<Key className="h-10 w-10 mx-auto mb-3 opacity-40" />
					<p className="text-sm">No API tokens yet.</p>
				</div>
			)}
			<ul className="space-y-3">
				{tokens?.map((t) => {
					const expired = t.expires_at && new Date(t.expires_at) <= new Date();
					return (
						<li
							key={t.id}
							className="flex justify-between items-start gap-3 border border-secondary-200 dark:border-secondary-600 rounded-lg p-4"
						>
							<div className="min-w-0 text-sm text-secondary-600 dark:text-secondary-300 space-y-1">
								<h4 className="font-medium text-secondary-900 dark:text-white break-words">
									{t.name}
									{expired && (
										<span className="ml-2 text-danger-600 dark:text-danger-400">
											Expired
										</span>
									)}
								</h4>
								<p>{t.scopes.map((s) => SCOPE_LABELS[s] || s).join(", ")}</p>
								<p>Created: {formatDate(t.created_at)}</p>
								<p>
									Expires: {t.expires_at ? formatDate(t.expires_at) : "Never"}
								</p>
								<p>
									Last used:{" "}
									{t.last_used_at ? formatDate(t.last_used_at) : "Never"}
								</p>
							</div>
							<button
								type="button"
								onClick={() => handleRevoke(t)}
								disabled={revokeMutation.isPending}
								aria-label={`Revoke ${t.name}`}
								className="btn-outline text-danger-600 dark:text-danger-400 flex-shrink-0 disabled:opacity-50"
							>
								Revoke
							</button>
						</li>
					);
				})}
			</ul>

			{creating && (
				<CreateTokenModal
					onClose={() => setCreating(false)}
					onCreated={(token) => {
						setCreating(false);
						setNewToken(token);
						refresh();
					}}
				/>
			)}
			{newToken && (
				<NewTokenModal token={newToken} onClose={() => setNewToken(null)} />
			)}
		</div>
	);
};

export default ApiTokensTab;
