import { useMutation, useQueryClient } from "@tanstack/react-query";
import { useCallback, useEffect, useRef, useState } from "react";
import { useAuth } from "../contexts/AuthContext";
import {
	licenseEntitlementsQuery,
	licenseStatusQuery,
	licenseSupportQuery,
} from "../queries/pageQueries";
import { licenseAPI } from "../utils/api";
import { isUsableState } from "../utils/licenceDisplay";
import { LICENSE_QUERY_KEY, LICENSE_REFRESH_KEY } from "../utils/license";

export const WAIT_POLL_MS = 15 * 1000;
export const WAIT_LIMIT_MS = 10 * 60 * 1000;
export const WAIT_MAX_REFRESHES = 3;

const SOURCES = [
	{
		name: "entitlements",
		query: licenseEntitlementsQuery,
		mark: (e) => ({
			usable: isUsableState(e?.state),
			identity: [e?.plan || null, e?.licence_id || null],
			allowance: [],
		}),
	},
	{
		name: "status",
		query: licenseStatusQuery,
		permission: "can_manage_license",
		mark: (s) => ({
			usable: isUsableState(s?.state),
			identity: [
				s?.licence?.plan ?? null,
				s?.licence?.licence_id ?? null,
				s?.licence?.term_end ?? null,
			],
			allowance: [
				s?.support_tier ?? null,
				s?.seats?.max_hosts ?? null,
				(s?.limits ?? []).map((l) => [l.key, l.limit ?? null]),
			],
		}),
	},
	{
		name: "support",
		query: licenseSupportQuery,
		permission: "can_use_support",
		mark: (s) => ({
			usable: Boolean(s?.support_tier),
			identity: [],
			allowance: [s?.support_tier ?? null],
		}),
	},
];

const differs = (a, b) => JSON.stringify(a) !== JSON.stringify(b);

// The server drops the plan and allowances of a licence that stops being usable.
const compareMarks = (before, after) => {
	const identity = after.usable
		? after.identity
		: after.identity.map((value, i) => value ?? before.identity[i]);
	return {
		mark: { ...after, identity },
		changed:
			(after.usable && !before.usable) ||
			differs(before.identity, identity) ||
			(after.usable === before.usable &&
				differs(before.allowance, after.allowance)),
	};
};

const canRefreshLicence = (queryClient, hasPermission) => {
	const status = queryClient.getQueryData(licenseStatusQuery.queryKey);
	return (
		hasPermission("can_manage_license") &&
		status?.managed !== true &&
		status?.actions?.refresh === true
	);
};

const stoppedAdvice = (queryClient, hasPermission) => {
	if (canRefreshLicence(queryClient, hasPermission)) return "refresh";
	const cloud = queryClient.getQueryData(
		licenseEntitlementsQuery.queryKey,
	)?.cloud;
	return cloud || hasPermission("can_manage_license") ? "check" : "ask";
};

const isVisible = () => document.visibilityState !== "hidden";

export const usePurchaseWait = () => {
	const queryClient = useQueryClient();
	const { hasPermission } = useAuth();
	const [phase, setPhase] = useState("idle");
	const [checking, setChecking] = useState(false);
	const [problem, setProblem] = useState("");
	const [rateLimited, setRateLimited] = useState(false);
	const { mutateAsync: refreshLicence } = useMutation({
		mutationKey: LICENSE_REFRESH_KEY,
		mutationFn: () => licenseAPI.refresh(),
		networkMode: "always",
	});
	const waitRef = useRef(null);
	const permissionRef = useRef(hasPermission);
	permissionRef.current = hasPermission;

	const check = useCallback(async () => {
		const wait = waitRef.current;
		if (!wait || wait.busy) return;
		wait.busy = true;
		setChecking(true);
		let failure = "";

		if (
			wait.refreshDue &&
			wait.refreshes < WAIT_MAX_REFRESHES &&
			queryClient.isMutating({ mutationKey: LICENSE_REFRESH_KEY }) === 0 &&
			canRefreshLicence(queryClient, permissionRef.current)
		) {
			wait.refreshDue = false;
			wait.refreshes += 1;
			try {
				await refreshLicence();
				wait.refreshFailure = "";
				wait.rateLimited = false;
			} catch (error) {
				wait.rateLimited = error?.response?.status === 429;
				wait.refreshFailure = wait.rateLimited
					? "The licence was refreshed too often. Wait a few minutes, then check again."
					: "The licence could not be refreshed.";
			}
		}

		const sources = SOURCES.filter(
			(s) => !s.permission || permissionRef.current(s.permission),
		);
		const results = await Promise.allSettled(
			sources.map((s) =>
				queryClient.fetchQuery({ ...s.query, staleTime: 0, retry: false }),
			),
		);
		if (waitRef.current !== wait) return;

		let changed = false;
		results.forEach((result, i) => {
			if (result.status !== "fulfilled") {
				failure ||= "Your plan could not be checked.";
				return;
			}
			const { name, mark } = sources[i];
			const next = mark(result.value);
			const compared = wait.marks[name]
				? compareMarks(wait.marks[name], next)
				: { mark: next, changed: false };
			wait.marks[name] = compared.mark;
			if (compared.changed) changed = true;
		});

		wait.busy = false;
		setChecking(false);
		setProblem(changed ? "" : wait.refreshFailure || failure);
		setRateLimited(wait.rateLimited);
		if (changed) {
			waitRef.current = null;
			setPhase("changed");
			queryClient.invalidateQueries({ queryKey: LICENSE_QUERY_KEY });
		}
	}, [queryClient, refreshLicence]);

	const checkNow = useCallback(() => {
		if (!waitRef.current || waitRef.current.busy) return undefined;
		waitRef.current.refreshDue = true;
		return check();
	}, [check]);

	const start = useCallback(() => {
		if (waitRef.current && Date.now() < waitRef.current.deadline) return;
		const marks = {};
		for (const { name, query, mark } of SOURCES) {
			const data = queryClient.getQueryData(query.queryKey);
			if (data !== undefined) marks[name] = mark(data);
		}
		waitRef.current = {
			marks,
			deadline: Date.now() + WAIT_LIMIT_MS,
			refreshes: 0,
			refreshDue: false,
			refreshFailure: "",
			rateLimited: false,
			busy: false,
		};
		setChecking(false);
		setProblem("");
		setRateLimited(false);
		setPhase("waiting");
	}, [queryClient]);

	const dismiss = useCallback(() => {
		waitRef.current = null;
		setChecking(false);
		setProblem("");
		setRateLimited(false);
		setPhase("idle");
	}, []);

	useEffect(() => {
		if (phase !== "waiting") return undefined;
		let away = false;

		const tick = async () => {
			const wait = waitRef.current;
			if (!wait || !isVisible()) return;
			const expired = Date.now() >= wait.deadline;
			if (!expired || wait.refreshDue) await check();
			if (expired && waitRef.current === wait) setPhase("stopped");
		};
		const leave = () => {
			away = true;
		};
		const comeBack = () => {
			if (!away || !isVisible() || !waitRef.current) return;
			away = false;
			waitRef.current.refreshDue = true;
			tick();
		};
		const onVisibility = () => (isVisible() ? comeBack() : leave());

		const timer = setInterval(tick, WAIT_POLL_MS);
		document.addEventListener("visibilitychange", onVisibility);
		window.addEventListener("blur", leave);
		window.addEventListener("focus", comeBack);
		return () => {
			clearInterval(timer);
			document.removeEventListener("visibilitychange", onVisibility);
			window.removeEventListener("blur", leave);
			window.removeEventListener("focus", comeBack);
		};
	}, [phase, check]);

	useEffect(
		() => () => {
			waitRef.current = null;
		},
		[],
	);

	return {
		phase,
		checking,
		problem,
		advice: rateLimited ? "check" : stoppedAdvice(queryClient, hasPermission),
		start,
		checkNow,
		dismiss,
	};
};
