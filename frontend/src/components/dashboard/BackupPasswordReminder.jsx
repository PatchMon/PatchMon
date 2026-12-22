import { useMutation } from "@tanstack/react-query";
import { KeyRound, X } from "lucide-react";
import { useEffect, useId, useRef, useState } from "react";
import { Link } from "react-router-dom";
import { useAuth } from "../../contexts/AuthContext";
import { useToast } from "../../contexts/ToastContext";
import { userPreferencesAPI } from "../../utils/api";
import { SET_PASSWORD_PATH } from "../../utils/backupPassword";

const BackupPasswordReminder = () => {
	const { user, setBackupPasswordReminder } = useAuth();
	const toast = useToast();
	const titleId = useId();
	const dismissedRef = useRef(null);
	const dismissButtonRef = useRef(null);
	const restoreFocus = useRef(false);
	const [dismissedHere, setDismissedHere] = useState(false);
	const shown = user?.show_backup_password_reminder === true;

	const dismiss = useMutation({
		mutationFn: () =>
			userPreferencesAPI.update({ backup_password_reminder_dismissed: true }),
		onMutate: () => {
			setDismissedHere(true);
			setBackupPasswordReminder(false);
		},
		onSuccess: () => setBackupPasswordReminder(false),
		onError: () => {
			const focused = document.activeElement;
			restoreFocus.current =
				!focused ||
				focused === document.body ||
				focused === dismissedRef.current;
			setDismissedHere(false);
			setBackupPasswordReminder(true);
			toast.error("Could not dismiss the reminder. Please try again.");
		},
	});

	useEffect(() => {
		if (dismissedHere) {
			dismissedRef.current?.focus();
		} else if (restoreFocus.current) {
			restoreFocus.current = false;
			dismissButtonRef.current?.focus();
		}
	}, [dismissedHere]);

	if (!shown) {
		return dismissedHere ? (
			<p ref={dismissedRef} tabIndex={-1} className="sr-only">
				Reminder dismissed. You can still set a password in My Profile.
			</p>
		) : null;
	}

	return (
		<section
			aria-labelledby={titleId}
			className="mb-4 flex flex-col gap-3 rounded-md border border-primary-200 bg-primary-50 p-3 text-sm text-primary-900 sm:flex-row sm:items-center dark:border-primary-700 dark:bg-primary-900/30 dark:text-primary-100"
		>
			<div className="flex min-w-0 flex-1 items-center gap-2">
				<KeyRound className="h-5 w-5 flex-shrink-0" aria-hidden="true" />
				<div className="min-w-0">
					<h2 id={titleId} className="font-medium">
						Set a backup password, so you can always sign in.
					</h2>
					<p>
						If the client portal is unavailable, sign in with your email address
						and this password instead.
					</p>
				</div>
			</div>
			<div className="flex items-center gap-2">
				<Link
					to={SET_PASSWORD_PATH}
					className="btn-primary min-h-[44px] w-fit whitespace-nowrap"
				>
					Set a password
				</Link>
				<button
					ref={dismissButtonRef}
					type="button"
					onClick={() => dismiss.mutate()}
					aria-label="Dismiss the backup password reminder"
					className="flex min-h-[44px] min-w-[44px] items-center justify-center rounded p-1 hover:bg-primary-100 focus:outline-none focus:ring-2 focus:ring-primary-500 dark:hover:bg-primary-800/50"
				>
					<X className="h-4 w-4" aria-hidden="true" />
				</button>
			</div>
		</section>
	);
};

export default BackupPasswordReminder;
