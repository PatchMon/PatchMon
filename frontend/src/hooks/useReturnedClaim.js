import { useQueryClient } from "@tanstack/react-query";
import { useCallback, useEffect, useRef, useState } from "react";
import { useToast } from "../contexts/ToastContext";
import { licenseStatusQuery } from "../queries/pageQueries";
import {
	clearWaitingClaim,
	keepWaitingClaim,
	readWaitingClaim,
} from "../utils/licenceClaimHandoff";
import { checkLicenceReach, isUnreachableError } from "../utils/licenceReach";
import { useClaimInstall } from "./useClaimInstall";

const IDLE = { phase: "idle" };
const CHANGED =
	"The licence on this server has changed meanwhile, so the portal's link was not used.";

const errorCode = (error) => error?.response?.data?.code;

const mayTryAgain = (error) => {
	const status = error?.response?.status;
	const code = errorCode(error);
	if (code === "activation_document_rejected") return false;
	return (
		!status ||
		status === 429 ||
		status >= 500 ||
		code === "license_online_disabled" ||
		code === "provision_in_progress"
	);
};

// A claim can replace the key of the same licence, so the key counts too.
const heldLicence = (status) =>
	[status?.licence?.licence_id ?? "", status?.licence?.key_hint ?? ""].join(
		" ",
	);

export const useReturnedClaim = (
	status,
	userId,
	{ onChanged, onInstalled },
) => {
	const toast = useToast();
	const queryClient = useQueryClient();
	const [view, setView] = useState(() => {
		const claim = readWaitingClaim(userId);
		return claim ? { phase: "waiting", stored: true, ...claim } : IDLE;
	});
	const running = useRef(false);
	const { install } = useClaimInstall(status, onChanged);
	const latest = useRef({});
	latest.current = { status, onChanged, onInstalled };

	const attempt = useCallback(
		async (claim, { again = false } = {}) => {
			if (running.current) return;
			running.current = true;
			const { code, trusted, fromWizard = false } = claim;
			const kept = {
				code,
				trusted,
				fromWizard,
				held: claim.held ?? heldLicence(latest.current.status),
				at: claim.at ?? Date.now(),
			};
			const keptAtStart = keepWaitingClaim(kept, userId);
			setView({ phase: "working", ...kept });
			const wait = (problem) => {
				if (keptAtStart && !readWaitingClaim(userId)) {
					setView(IDLE);
					return;
				}
				const waiting = { ...kept, ...problem };
				const stored = keepWaitingClaim(waiting, userId);
				setView({ phase: "waiting", stored, ...waiting });
			};
			try {
				let ask = !trusted;
				if (again) {
					try {
						const now = await queryClient.fetchQuery({
							...licenseStatusQuery,
							staleTime: 0,
							retry: false,
						});
						if (heldLicence(now) !== kept.held) {
							clearWaitingClaim();
							setView(IDLE);
							toast.info(CHANGED);
							return;
						}
					} catch {
						ask = true;
					}
				}
				const { result, error, message } = await install({
					code,
					trusted: !ask,
				});
				if (result === "left") return;
				if (result === "failed" && mayTryAgain(error)) {
					const unreachable = isUnreachableError(error);
					const state =
						unreachable || errorCode(error) === "license_online_disabled"
							? await checkLicenceReach()
							: null;
					wait({
						state: state === "reachable" ? null : state,
						message,
						unreachable,
					});
					latest.current.onChanged();
					return;
				}
				clearWaitingClaim();
				setView(result === "failed" ? { phase: "failed", message } : IDLE);
				if (result === "installed") {
					latest.current.onInstalled({ fromWizard });
				}
			} finally {
				running.current = false;
			}
		},
		[install, userId, queryClient, toast],
	);

	const retry = () => attempt(view, { again: true });
	const dismiss = useCallback(() => {
		clearWaitingClaim();
		setView(IDLE);
	}, []);

	useEffect(() => {
		if (running.current || !status || view.phase !== "waiting") return;
		const gone = view.stored && !readWaitingClaim(userId);
		if (gone || heldLicence(status) !== view.held) dismiss();
	}, [status, userId, view, dismiss]);

	return { view, attempt, retry, dismiss, install };
};
