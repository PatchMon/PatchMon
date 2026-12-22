import { KeyRound, Link2, RefreshCw, X } from "lucide-react";
import { useEffect, useId, useRef, useState } from "react";
import { useAuth } from "../contexts/AuthContext";
import { discordAPI, tfaAPI } from "../utils/api";
import {
	CONNECTIONS_PATH,
	clearDiscordLinkStarted,
	discordLinkErrorText,
	discordOtherAddress,
	markDiscordLinkStarted,
	markDiscordReauth,
} from "../utils/discordLink";
import ModalPortal from "./ui/ModalPortal";
import { useDialogFocus } from "./ui/useDialogFocus";

const FIELDS = {
	password: {
		label: "Current Password",
		param: "currentPassword",
		intro: "Enter your PatchMon password to link Discord.",
		input: { type: "password", autoComplete: "current-password" },
	},
	code: {
		label: "Authenticator code",
		param: "token",
		intro: "Enter your two-factor authentication code to link Discord.",
		help: "Six characters from your authenticator app, or a backup code.",
		input: { type: "text", autoComplete: "one-time-code", maxLength: 6 },
	},
};

const STEP_FOR_CODE = {
	password_required: "password",
	invalid_password: "password",
	tfa_required: "code",
	invalid_tfa_code: "code",
	reauth_required: "reauth",
	discord_linked: "refused",
	use_other_address: "refused",
};

const DiscordLinkDialog = ({
	step,
	error,
	address,
	pending,
	onSubmit,
	onSignIn,
	onClose,
}) => {
	const panelRef = useRef(null);
	const focusRef = useRef(null);
	const titleId = useId();
	const fieldId = useId();
	const helpId = useId();
	const errorId = useId();
	const [secret, setSecret] = useState("");
	const field = FIELDS[step];
	const close = () => {
		if (!pending) onClose();
	};
	useDialogFocus(panelRef, {
		isOpen: true,
		onClose: close,
		initialFocusRef: focusRef,
	});
	// biome-ignore lint/correctness/useExhaustiveDependencies: a new step or error moves focus to the control it needs.
	useEffect(() => {
		if (!pending) focusRef.current?.focus();
	}, [step, error, pending]);

	const submit = (e) => {
		e.preventDefault();
		const value = secret.trim();
		if (!field || !value || pending) return;
		setSecret("");
		onSubmit({ [field.param]: value });
	};

	return (
		<ModalPortal>
			<div className="fixed inset-0 bg-black/50 flex items-center justify-center z-[120] p-4">
				<button
					type="button"
					onClick={close}
					className="fixed inset-0 cursor-default"
					aria-label="Close"
				/>
				<form
					ref={panelRef}
					role="dialog"
					aria-modal="true"
					aria-labelledby={titleId}
					onSubmit={submit}
					className="bg-white dark:bg-secondary-800 rounded-lg shadow-xl max-w-md w-full mx-4 relative z-10"
				>
					<div className="px-6 py-4 border-b border-secondary-200 dark:border-secondary-600 flex items-center justify-between">
						<h3
							id={titleId}
							className="text-lg font-medium text-secondary-900 dark:text-white flex items-center gap-2"
						>
							<KeyRound className="h-5 w-5 text-primary-600 dark:text-primary-400" />
							Link Discord
						</h3>
						<button
							type="button"
							onClick={close}
							disabled={pending}
							className="p-1 rounded hover:bg-secondary-100 dark:hover:bg-secondary-700 text-secondary-400 hover:text-secondary-600 disabled:opacity-50 disabled:cursor-not-allowed"
							aria-label="Close dialog"
						>
							<X className="h-5 w-5" />
						</button>
					</div>
					<div className="px-6 py-4 space-y-3">
						{field && (
							<>
								<p className="text-sm text-secondary-600 dark:text-white/80">
									{`${field.intro} You must have signed in during the last 15 minutes.`}
								</p>
								<div>
									<label htmlFor={fieldId} className="label">
										{field.label}
									</label>
									<input
										key={step}
										ref={focusRef}
										id={fieldId}
										{...field.input}
										value={secret}
										onChange={(e) => setSecret(e.target.value)}
										readOnly={pending}
										required
										aria-invalid={error ? true : undefined}
										aria-describedby={
											[field.help && helpId, error && errorId]
												.filter(Boolean)
												.join(" ") || undefined
										}
										className="input mt-1 w-full dark:bg-secondary-700 dark:border-secondary-600 dark:text-white"
									/>
									{field.help && (
										<p
											id={helpId}
											className="mt-1 text-xs text-secondary-500 dark:text-secondary-400"
										>
											{field.help}
										</p>
									)}
								</div>
							</>
						)}
						{step === "reauth" && (
							<p
								role="alert"
								className="text-sm text-secondary-700 dark:text-secondary-200"
							>
								For your security, sign in again before you link Discord. This
								signs you out here, and you come back to this page afterwards.
							</p>
						)}
						{error && (
							<div
								id={errorId}
								role="alert"
								className="p-3 bg-danger-50 dark:bg-danger-900/40 border border-danger-300 dark:border-danger-700 rounded-md text-sm text-danger-700 dark:text-danger-200"
							>
								{error}
								{address && (
									<a
										href={`${address}${CONNECTIONS_PATH}`}
										className="mt-2 block font-medium underline break-all"
									>
										{address}
									</a>
								)}
							</div>
						)}
					</div>
					<div className="px-6 py-4 border-t border-secondary-200 dark:border-secondary-600 flex justify-end gap-3">
						<button
							ref={step === "refused" ? focusRef : undefined}
							type="button"
							onClick={close}
							disabled={pending}
							className="btn-outline min-h-[44px] disabled:opacity-50 disabled:cursor-not-allowed"
						>
							{step === "refused" ? "Close" : "Cancel"}
						</button>
						{field && (
							<button
								type="submit"
								disabled={!secret.trim() || pending}
								className="btn-primary inline-flex items-center gap-1.5 min-h-[44px] disabled:opacity-50 disabled:cursor-not-allowed"
							>
								{pending ? (
									<RefreshCw className="h-4 w-4 animate-spin" />
								) : (
									<Link2 className="h-4 w-4" />
								)}
								{pending ? "Checking..." : "Continue to Discord"}
							</button>
						)}
						{step === "reauth" && (
							<button
								ref={focusRef}
								type="button"
								onClick={onSignIn}
								disabled={pending}
								className="btn-primary min-h-[44px] disabled:opacity-50 disabled:cursor-not-allowed"
							>
								Sign in again
							</button>
						)}
					</div>
				</form>
			</div>
		</ModalPortal>
	);
};

const DiscordLink = () => {
	const { user, logout, refetchUser } = useAuth();
	const [pending, setPending] = useState(false);
	const [dialog, setDialog] = useState(null);

	useEffect(() => {
		// Going back from Discord can restore this page as it was left.
		const onPageShow = (e) => {
			if (!e.persisted) return;
			clearDiscordLinkStarted();
			setPending(false);
			setDialog(null);
		};
		window.addEventListener("pageshow", onPageShow);
		return () => window.removeEventListener("pageshow", onPageShow);
	}, []);

	const send = async (body) => {
		setPending(true);
		setDialog((open) => open && { ...open, error: null });
		markDiscordLinkStarted();
		try {
			const { data } = await discordAPI.link(body);
			window.location.href = data.url;
		} catch (err) {
			// A 401 leads to the sign-in page, which uses the marker to say why.
			if (err?.response?.status !== 401) clearDiscordLinkStarted();
			const code = err?.response?.data?.code;
			setDialog((open) => {
				const step = STEP_FOR_CODE[code] ?? open?.step ?? "refused";
				return {
					step,
					error: step === "reauth" ? null : discordLinkErrorText(err),
					address: discordOtherAddress(err),
					alreadyLinked: code === "discord_linked",
				};
			});
			setPending(false);
		}
	};

	const start = async () => {
		if (pending) return;
		setPending(true);
		let twoFactor = false;
		try {
			twoFactor = (await tfaAPI.status()).data?.enabled === true;
		} catch {
			// The server's answer says what is missing.
		}
		if (!twoFactor && !user?.has_password) {
			await send({});
			return;
		}
		setPending(false);
		setDialog({ step: twoFactor ? "code" : "password" });
	};

	const closeDialog = () => {
		if (dialog?.alreadyLinked) refetchUser?.();
		setDialog(null);
	};

	const signInAgain = async () => {
		setPending(true);
		await logout();
		markDiscordReauth();
	};

	return (
		<>
			<button
				type="button"
				onClick={start}
				aria-disabled={pending}
				className="inline-flex items-center gap-1.5 px-3 py-1.5 text-sm font-medium rounded-md text-white hover:opacity-90 aria-disabled:opacity-50"
				style={{ backgroundColor: "#5865F2" }}
			>
				{pending ? (
					<RefreshCw className="h-4 w-4 animate-spin" />
				) : (
					<Link2 className="h-4 w-4" />
				)}
				Link
			</button>
			{dialog && (
				<DiscordLinkDialog
					step={dialog.step}
					error={dialog.error}
					address={dialog.address}
					pending={pending}
					onSubmit={send}
					onSignIn={signInAgain}
					onClose={closeDialog}
				/>
			)}
		</>
	);
};

export default DiscordLink;
