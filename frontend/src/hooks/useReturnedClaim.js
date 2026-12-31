import { useCallback, useEffect, useRef, useState } from "react";
import {
	clearWaitingClaim,
	keepWaitingClaim,
	readWaitingClaim,
} from "../utils/licenceClaimHandoff";
import {
	checkLicenceReach,
	isReachBlocked,
	isUnreachableError,
} from "../utils/licenceReach";
import { useClaimInstall } from "./useClaimInstall";

const IDLE = { phase: "idle" };
const STILL_USABLE = ["license_online_disabled", "provision_in_progress"];

const mayTryAgain = (error) => {
	const status = error?.response?.status;
	const code = error?.response?.data?.code;
	if (code === "activation_document_rejected") return false;
	return (
		!status || status === 429 || status >= 500 || STILL_USABLE.includes(code)
	);
};

export const useReturnedClaim = (status, userId, onChanged) => {
	const [view, setView] = useState(() => {
		const claim = readWaitingClaim(userId);
		return claim ? { phase: "waiting", stored: true, ...claim } : IDLE;
	});
	const running = useRef(false);
	const { install } = useClaimInstall(status, onChanged);

	const attempt = useCallback(
		async (claim, { onInstalled } = {}) => {
			if (running.current) return;
			running.current = true;
			const { code, trusted } = claim;
			const kept = { code, trusted, at: claim.at ?? Date.now() };
			const wait = (problem) => {
				const waiting = { ...kept, ...problem };
				const stored = keepWaitingClaim(waiting, userId);
				setView({ phase: "waiting", stored, ...waiting });
			};
			keepWaitingClaim(kept, userId);
			setView({ phase: "working", ...kept });
			try {
				const state = await checkLicenceReach();
				if (isReachBlocked(state)) {
					wait({ state });
					return;
				}
				const { result, error, message } = await install({ code, trusted });
				if (result === "left") return;
				if (result === "failed" && mayTryAgain(error)) {
					const unreachable = isUnreachableError(error);
					wait({
						state: unreachable && state === "failing" ? state : null,
						message,
						unreachable,
					});
					return;
				}
				clearWaitingClaim();
				setView(result === "failed" ? { phase: "failed", message } : IDLE);
				if (result === "installed") onInstalled?.();
			} finally {
				running.current = false;
			}
		},
		[install, userId],
	);

	const retry = () => attempt(view);
	const dismiss = useCallback(() => {
		clearWaitingClaim();
		setView(IDLE);
	}, []);

	// biome-ignore lint/correctness/useExhaustiveDependencies: a new status is what may have ended the wait
	useEffect(() => {
		if (running.current) return;
		setView((current) =>
			current.phase === "waiting" && current.stored && !readWaitingClaim(userId)
				? IDLE
				: current,
		);
	}, [status, userId]);

	return { view, attempt, retry, dismiss, install };
};
